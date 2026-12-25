/*
Package engine holds the data and runs commands on it one at a time.
It knows nothing about networking or the wire protocol.
*/
package engine

import (
	"fmt"
	"hash/maphash"
	"iter"
	"maps"
	"math"
	"time"

	"github.com/sparewheel/glovebox/internal/storage"
)

/*
NoTTL is the TTL of a key that does not expire.
*/
const NoTTL time.Duration = -1

/*
shardCount is how many maps the keyspace is split into, by a hash of the key.
A key never moves to another shard, which is what lets Scan walk the keyspace
shard by shard.
*/
const shardCount = 4096

/*
entry is what a key holds: a string in value, or a collection in coll.
*/
type entry struct {
	value    []byte
	coll     collection // nil for a string
	touched  uint64     // when it was last used, by Store.clock; kept only for EvictLRU
	expireAt int64      // unix milliseconds; 0 if the key does not expire
}

func (e entry) expired(now int64) bool {
	return e.expireAt != 0 && e.expireAt <= now
}

func (e entry) kind() Kind {
	if e.coll == nil {
		return KindString
	}

	return e.coll.kind()
}

/*
Store is the keyspace. It is not safe for concurrent use: Engine owns it and
touches it from a single goroutine.

The store has no clock: every method takes the current time in unix
milliseconds, so tests decide what "now" is. An expired key is deleted by the
first method that comes across it.

Strings are never modified in place, so a value returned by Get stays valid
after the key is overwritten or deleted. Collections are changed in place,
but one that a snapshot may still be reading is copied first, see Snapshot.

With logging on, every change is also recorded as a storage.Record for the
journal, and so is the deletion of an expired key, see Apply.
*/
type Store struct {
	shards   [shardCount]map[string]entry // each made when first needed
	seed     maphash.Seed
	expiring map[string]struct{} // keys with a TTL, for SweepExpired
	epoch    uint64              // the number of snapshots taken

	logging bool
	changes []storage.Record // recorded since the last flushChanges

	used      int    // about how many bytes the data takes, see entrySize
	maxMemory int    // the limit for used; 0 if there is none
	lru       bool   // evict keys to stay under maxMemory
	clock     uint64 // see touch
	evicted   uint64 // keys evicted so far
	expired   uint64 // keys deleted because their time was up
}

func NewStore() *Store {
	return &Store{
		seed:     maphash.MakeSeed(),
		expiring: make(map[string]struct{}),
	}
}

/*
@Len returns the number of keys, counting expired keys not deleted yet.
*/
func (s *Store) Len() int {
	n := 0

	for i := range s.shards {
		n += len(s.shards[i])
	}

	return n
}

/*
@Get returns the value of a string. A key that holds a collection gives ErrWrongType.
*/
func (s *Store) Get(key string, now int64) ([]byte, bool, error) {
	e, ok := s.lookup(key, now)

	if ok && e.coll != nil {
		return nil, false, ErrWrongType
	}

	return e.value, ok, nil
}

/*
@Set stores value without copying it, in place of whatever the key held, and
replaces the key's TTL: expireAt 0 means the key does not expire.
The caller must not modify value afterwards.
*/
func (s *Store) Set(key string, value []byte, expireAt int64) {
	s.put(key, entry{value: value, expireAt: expireAt})

	s.record(storage.Record{
		Op:       storage.OpSet,
		Key:      key,
		Value:    value,
		ExpireAt: expireAt,
	})
}

/*
Del removes key and reports whether it existed.
*/
func (s *Store) Del(key string, now int64) bool {
	if _, ok := s.lookup(key, now); !ok {
		return false
	}

	s.remove(key)
	s.record(storage.Record{Op: storage.OpDel, Key: key})

	return true
}

func (s *Store) Exists(key string, now int64) bool {
	_, ok := s.lookup(key, now)

	return ok
}

/*
@Type returns the kind of value key holds.
*/
func (s *Store) Type(key string, now int64) (Kind, bool) {
	e, ok := s.lookup(key, now)

	if !ok {
		return 0, false
	}

	return e.kind(), true
}

/*
@Expire sets the key's deadline and reports whether the key exists.
A deadline that has already passed deletes the key.
*/
func (s *Store) Expire(key string, expireAt, now int64) bool {
	e, ok := s.lookup(key, now)

	if !ok {
		return false
	}

	if expireAt <= now {
		s.remove(key)
		s.record(storage.Record{Op: storage.OpDel, Key: key})

		return true
	}

	e.expireAt = expireAt
	s.put(key, e)
	s.record(storage.Record{Op: storage.OpExpireAt, Key: key, ExpireAt: expireAt})

	return true
}

/*
@TTL returns the key's remaining time to live, or NoTTL if it does not expire.
*/
func (s *Store) TTL(key string, now int64) (time.Duration, bool) {
	e, ok := s.lookup(key, now)

	if !ok {
		return 0, false
	}

	if e.expireAt == 0 {
		return NoTTL, true
	}

	return time.Duration(e.expireAt-now) * time.Millisecond, true
}

/*
@Persist removes the key's TTL and reports whether it had one.
*/
func (s *Store) Persist(key string, now int64) bool {
	e, ok := s.lookup(key, now)

	if !ok || e.expireAt == 0 {
		return false
	}

	e.expireAt = 0
	s.put(key, e)
	s.record(storage.Record{Op: storage.OpExpireAt, Key: key})

	return true
}

/*
@HSet sets a field of the hash at key, creating the hash if the key does not
exist, and reports whether the field is new.
The caller must not modify value afterwards.
*/
func (s *Store) HSet(key, field string, value []byte, now int64) (bool, error) {
	h, err := open(s, key, now, newHash)

	if err != nil {
		return false, err
	}

	old, had := h.fields[field]
	h.fields[field] = value
	grown := len(value) - len(old)

	if !had {
		grown += fieldOverhead + len(field)
	}

	s.resize(h, grown)
	s.record(storage.Record{Op: storage.OpHSet, Key: key, Field: field, Value: value})

	return !had, nil
}

/*
@HDel removes a field of the hash at key and reports whether it was there.
*/
func (s *Store) HDel(key, field string, now int64) (bool, error) {
	h, ok, err := find[*hash](s, key, now)

	if err != nil || !ok {
		return false, err
	}

	old, had := h.fields[field]

	if !had {
		return false, nil
	}

	h = own(s, key, h)
	delete(h.fields, field)
	s.resize(h, -(fieldOverhead + len(field) + len(old)))
	s.record(storage.Record{Op: storage.OpHDel, Key: key, Field: field})
	s.dropEmpty(key, h)

	return true, nil
}

/*
@Push adds value at the head or the tail of the list at key, creating the list
if the key does not exist, and returns the new length.
The caller must not modify value afterwards.
*/
func (s *Store) Push(key string, value []byte, head bool, now int64) (int, error) {
	l, err := open(s, key, now, newList)

	if err != nil {
		return 0, err
	}

	rec := storage.Record{Op: storage.OpRPush, Key: key, Value: value}

	if head {
		rec.Op = storage.OpLPush
		l.pushHead(value)
	} else {
		l.pushTail(value)
	}

	s.resize(l, valueOverhead+len(value))
	s.record(rec)

	return l.len(), nil
}

/*
@Pop removes up to count values from the head or the tail of the list at key
and returns them in the order they came off.
*/
func (s *Store) Pop(key string, head bool, count int, now int64) ([][]byte, error) {
	l, ok, err := find[*list](s, key, now)

	if err != nil || !ok || count <= 0 {
		return nil, err
	}

	l = own(s, key, l)
	values := make([][]byte, min(count, l.len()))

	for i := range values {
		if head {
			values[i] = l.popHead()
		} else {
			values[i] = l.popTail()
		}

		s.resize(l, -(valueOverhead + len(values[i])))
	}

	rec := storage.Record{Op: storage.OpRPop, Key: key, Count: uint64(len(values))}

	if head {
		rec.Op = storage.OpLPop
	}

	s.record(rec)
	s.dropEmpty(key, l)

	return values, nil
}

/*
@SAdd adds member to the set at key, creating the set if the key does not
exist, and reports whether the member is new.
*/
func (s *Store) SAdd(key, member string, now int64) (bool, error) {
	st, err := open(s, key, now, newSet)

	if err != nil {
		return false, err
	}

	if _, had := st.members[member]; had {
		return false, nil
	}

	st.members[member] = struct{}{}

	s.resize(st, memberOverhead+len(member))
	s.record(storage.Record{Op: storage.OpSAdd, Key: key, Field: member})

	return true, nil
}

/*
@SRem removes member from the set at key and reports whether it was there.
*/
func (s *Store) SRem(key, member string, now int64) (bool, error) {
	st, ok, err := find[*set](s, key, now)

	if err != nil || !ok {
		return false, err
	}

	if _, had := st.members[member]; !had {
		return false, nil
	}

	st = own(s, key, st)
	delete(st.members, member)

	s.resize(st, -(memberOverhead + len(member)))
	s.record(storage.Record{Op: storage.OpSRem, Key: key, Field: member})
	s.dropEmpty(key, st)

	return true, nil
}

/*
@ZAdd sets the score of member in the sorted set at key, creating the set if
the key does not exist, and reports whether the member is new.
*/
func (s *Store) ZAdd(key, member string, score float64, now int64) (bool, error) {
	if math.IsNaN(score) {
		return false, ErrNaN
	}

	z, err := open(s, key, now, newZset)

	if err != nil {
		return false, err
	}

	if old, had := z.score(member); had && old == score {
		return false, nil
	}

	added := z.add(member, score)

	if added {
		s.resize(z, scoreOverhead+len(member))
	}

	s.record(storage.Record{Op: storage.OpZAdd, Key: key, Field: member, Score: score})

	return added, nil
}

/*
@ZRem removes member from the sorted set at key and reports whether it was there.
*/
func (s *Store) ZRem(key, member string, now int64) (bool, error) {
	z, ok, err := find[*zset](s, key, now)

	if err != nil || !ok {
		return false, err
	}

	if _, had := z.score(member); !had {
		return false, nil
	}

	z = own(s, key, z)
	z.remove(member)

	s.resize(z, -(scoreOverhead + len(member)))
	s.record(storage.Record{Op: storage.OpZRem, Key: key, Field: member})
	s.dropEmpty(key, z)

	return true, nil
}

/*
ScanFilter picks the keys Scan returns. The zero value picks every key.
*/
type ScanFilter struct {
	Match string // a glob pattern that passed checkGlob; "" matches every key
	Kind  Kind   // 0 matches every kind
}

/*
@Scan goes through the shards from cursor on, until it has looked at count
keys or there are no shards left, and returns the keys that pass f and the
cursor to go on from: 0 once the last shard is done.

Since a key never changes its shard, a key that exists for the whole scan is
returned exactly once; a key added or removed meanwhile may or may not be.
Scan takes whole shards, so it may look at more than count keys.
*/
func (s *Store) Scan(cursor uint64, count int, f ScanFilter, now int64) (keys []string, next uint64) {
	for i := cursor; i < shardCount; i++ {
		if count <= 0 {
			return keys, i
		}

		count -= len(s.shards[i])

		for key, e := range s.shards[i] {
			switch {
			case e.expired(now):
				s.expire(key)
			case f.Kind != 0 && e.kind() != f.Kind:
			case f.Match != "" && !matchGlob(f.Match, key):
			default:
				keys = append(keys, key)
			}
		}
	}

	return keys, 0
}

/*
@SweepExpired checks up to limit keys that have a TTL, in the map's random order,
and deletes the expired ones. Keys without a TTL are never looked at.
*/
func (s *Store) SweepExpired(now int64, limit int) (checked, removed int) {
	for key := range s.expiring {
		if checked == limit {
			break
		}

		checked++

		if s.shards[s.shardIndex(key)][key].expired(now) {
			s.expire(key)
			removed++
		}
	}

	return checked, removed
}

/*
@Apply replays a record from the disk and records nothing.

It ignores time: every deletion of an expired key is in the journal as a Del,
so each record finds the key just as it was when the record was written, even
if the key's TTL has passed since. Keys that have expired by the end of the
replay are for SweepExpired to delete.
*/
func (s *Store) Apply(rec storage.Record) error {
	const never = math.MinInt64 // a time before every deadline

	// The collection methods record their changes: not while replaying.
	logging := s.logging

	s.logging = false

	defer func() {
		s.logging = logging
	}()

	var err error

	switch rec.Op {
	case storage.OpSet:
		s.put(rec.Key, entry{value: rec.Value, expireAt: rec.ExpireAt})
	case storage.OpDel:
		s.remove(rec.Key)
	case storage.OpExpireAt:
		if e, ok := s.shards[s.shardIndex(rec.Key)][rec.Key]; ok {
			e.expireAt = rec.ExpireAt
			s.put(rec.Key, e)
		}
	case storage.OpHSet:
		_, err = s.HSet(rec.Key, rec.Field, rec.Value, never)
	case storage.OpHDel:
		_, err = s.HDel(rec.Key, rec.Field, never)
	case storage.OpLPush, storage.OpRPush:
		_, err = s.Push(rec.Key, rec.Value, rec.Op == storage.OpLPush, never)
	case storage.OpLPop, storage.OpRPop:
		_, err = s.Pop(rec.Key, rec.Op == storage.OpLPop, int(min(rec.Count, math.MaxInt32)), never)
	case storage.OpSAdd:
		_, err = s.SAdd(rec.Key, rec.Field, never)
	case storage.OpSRem:
		_, err = s.SRem(rec.Key, rec.Field, never)
	case storage.OpZAdd:
		_, err = s.ZAdd(rec.Key, rec.Field, rec.Score, never)
	case storage.OpZRem:
		_, err = s.ZRem(rec.Key, rec.Field, never)
	default:
		return fmt.Errorf("engine: cannot apply a %s record", rec.Op)
	}

	if err != nil {
		return fmt.Errorf("engine: apply %s to %q: %w", rec.Op, rec.Key, err)
	}

	return nil
}

/*
@Snapshot returns the keys as they are now, as the records that rebuild them,
leaving out the ones that have expired by now. It copies the maps of the
keyspace but no values: strings never change in place, and Snapshot starts a
new epoch, so a collection it holds is copied before its next change. The
result stays the same while the store changes and may be read from another
goroutine.
*/
func (s *Store) Snapshot(now int64) iter.Seq[storage.Record] {
	shards := make([]map[string]entry, shardCount)

	for i := range s.shards {
		shards[i] = maps.Clone(s.shards[i])
	}

	s.epoch++

	return func(yield func(storage.Record) bool) {
		for _, m := range shards {
			for key, e := range m {
				if e.expired(now) {
					continue
				}

				if !snapshotEntry(key, e, yield) {
					return
				}
			}
		}
	}
}

/*
@snapshotEntry yields the records that rebuild key: a Set for a string; for a
collection one record per element and then its TTL, if it has one.
*/
func snapshotEntry(key string, e entry, yield func(storage.Record) bool) bool {
	rec := storage.Record{Key: key}

	switch c := e.coll.(type) {
	case nil:
		rec.Op, rec.Value, rec.ExpireAt = storage.OpSet, e.value, e.expireAt

		return yield(rec)
	case *hash:
		rec.Op = storage.OpHSet

		for rec.Field, rec.Value = range c.fields {
			if !yield(rec) {
				return false
			}
		}
	case *list:
		rec.Op = storage.OpRPush

		for rec.Value = range c.values() {
			if !yield(rec) {
				return false
			}
		}
	case *set:
		rec.Op = storage.OpSAdd

		for rec.Field = range c.members {
			if !yield(rec) {
				return false
			}
		}
	case *zset:
		rec.Op = storage.OpZAdd

		for rec.Field, rec.Score = range c.all() {
			if !yield(rec) {
				return false
			}
		}
	}

	return e.expireAt == 0 || yield(storage.Record{Op: storage.OpExpireAt, Key: key, ExpireAt: e.expireAt})
}

/*
@flushChanges passes the changes recorded since its last call to fn, oldest
first, and forgets them, even if fn fails.
*/
func (s *Store) flushChanges(fn func(storage.Record) error) error {
	defer func() {
		clear(s.changes)
		s.changes = s.changes[:0]
	}()

	for _, rec := range s.changes {
		if err := fn(rec); err != nil {
			return err
		}
	}

	return nil
}

func (s *Store) record(rec storage.Record) {
	if s.logging {
		s.changes = append(s.changes, rec)
	}
}

/*
@find returns the collection of type T at key; ok is false if the key does not
exist, and a key of another type gives ErrWrongType. To change the collection,
the caller passes it through own first.
*/
func find[T collection](s *Store, key string, now int64) (c T, ok bool, err error) {
	e, found := s.lookup(key, now)

	if !found {
		return c, false, nil
	}

	if c, ok = e.coll.(T); !ok {
		return c, false, ErrWrongType
	}

	return c, true, nil
}

/*
@own returns c, the collection at key, ready to be changed: if a snapshot may
still be reading c, a copy of it takes its place first.
*/
func own[T collection](s *Store, key string, c T) T {
	if c.gen().epoch == s.epoch {
		return c
	}

	size := c.gen().bytes
	c = cloneCollection(c).(T)
	*c.gen() = generation{epoch: s.epoch, bytes: size}

	m := s.shards[s.shardIndex(key)]
	e := m[key]
	e.coll = c
	m[key] = e

	return c
}

/*
@open returns the collection of type T at key ready to be changed, and a new
one made by fresh if the key does not exist.
*/
func open[T collection](s *Store, key string, now int64, fresh func() T) (T, error) {
	c, ok, err := find[T](s, key, now)

	switch {
	case err != nil:
		return c, err
	case ok:
		return own(s, key, c), nil
	}

	c = fresh()
	c.gen().epoch = s.epoch
	s.put(key, entry{coll: c})

	return c, nil
}

/*
@dropEmpty deletes key once its collection is empty: no key holds an empty collection.
*/
func (s *Store) dropEmpty(key string, c collection) {
	if c.len() == 0 {
		s.remove(key)
	}
}

/*
@lookup returns the live entry of key, deleting it first if it has expired.
*/
func (s *Store) lookup(key string, now int64) (entry, bool) {
	m := s.shards[s.shardIndex(key)]
	e, ok := m[key]

	if !ok {
		return entry{}, false
	}

	if e.expired(now) {
		s.expire(key)

		return entry{}, false
	}

	if s.lru {
		s.touch(&e)
		m[key] = e
	}

	return e, true
}

/*
@expire deletes a key whose time is up and records it as a Del: replay ignores
time, so without the record a key that expired and was then made anew would
come back with what it held before.
*/
func (s *Store) expire(key string) {
	s.remove(key)
	s.record(storage.Record{Op: storage.OpDel, Key: key})
	s.expired++
}

func (s *Store) put(key string, e entry) {
	i := s.shardIndex(key)

	if s.shards[i] == nil {
		s.shards[i] = make(map[string]entry)
	}

	if old, ok := s.shards[i][key]; ok {
		s.used -= entrySize(key, old)
	}

	if s.lru {
		s.touch(&e)
	}

	s.used += entrySize(key, e)
	s.shards[i][key] = e

	if e.expireAt == 0 {
		delete(s.expiring, key)
	} else {
		s.expiring[key] = struct{}{}
	}
}

func (s *Store) remove(key string) {
	m := s.shards[s.shardIndex(key)]

	if e, ok := m[key]; ok {
		s.used -= entrySize(key, e)
		delete(m, key)
		delete(s.expiring, key)
	}
}

func (s *Store) shardIndex(key string) uint64 {
	return maphash.String(s.seed, key) & (shardCount - 1)
}
