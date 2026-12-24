/*
Package engine holds the data and runs commands on it one at a time.
It knows nothing about networking or the wire protocol.
*/
package engine

import (
	"fmt"
	"iter"
	"maps"
	"time"

	"github.com/sparewheel/glovebox/internal/storage"
)

/*
NoTTL is the TTL of a key that does not expire.
*/
const NoTTL time.Duration = -1

type entry struct {
	value    []byte
	expireAt int64 // unix milliseconds; 0 if the key does not expire
}

func (e entry) expired(now int64) bool {
	return e.expireAt != 0 && e.expireAt <= now
}

/*
Store is the keyspace. It is not safe for concurrent use: Engine owns it and
touches it from a single goroutine.

The store has no clock: every method takes the current time in unix
milliseconds, so tests and journal replay decide what "now" is. An expired key
is deleted by the first method that comes across it.

Values are never modified in place, so a value returned by Get stays valid
after the key is overwritten or deleted.

With logging on, every change is also recorded as a storage.Record for the
journal. Deleting an expired key is not recorded: the record that set the key
holds its absolute expiry time, so after a restart the key is expired anyway.
*/
type Store struct {
	data     map[string]entry
	expiring map[string]struct{} // keys with a TTL, for SweepExpired

	logging bool
	changes []storage.Record // recorded since the last flushChanges
}

func NewStore() *Store {
	return &Store{
		data:     make(map[string]entry),
		expiring: make(map[string]struct{}),
	}
}

func (s *Store) Get(key string, now int64) ([]byte, bool) {
	e, ok := s.lookup(key, now)

	return e.value, ok
}

/*
@Set stores value without copying it and replaces the key's TTL: expireAt 0 means the key does not expire.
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
@SweepExpired checks up to limit keys that have a TTL, in the map's random order,
and deletes the expired ones. Keys without a TTL are never looked at.
*/
func (s *Store) SweepExpired(now int64, limit int) (checked, removed int) {
	for key := range s.expiring {
		if checked == limit {
			break
		}

		checked++

		if s.data[key].expired(now) {
			s.remove(key)
			removed++
		}
	}

	return checked, removed
}

/*
@Apply replays a record from the disk. It records nothing, and a key that has
expired by now is deleted instead of stored.
*/
func (s *Store) Apply(rec storage.Record, now int64) error {
	switch rec.Op {
	case storage.OpSet:
		s.put(rec.Key, entry{value: rec.Value, expireAt: rec.ExpireAt})
	case storage.OpDel:
		s.remove(rec.Key)
	case storage.OpExpireAt:
		e, ok := s.data[rec.Key]

		if !ok {
			return nil
		}

		e.expireAt = rec.ExpireAt
		s.put(rec.Key, e)
	default:
		return fmt.Errorf("engine: cannot apply op %d", rec.Op)
	}

	if e, ok := s.data[rec.Key]; ok && e.expired(now) {
		s.remove(rec.Key)
	}

	return nil
}

/*
@Snapshot returns the keys as they are now, as Set records, leaving out the
ones that have expired by now. It copies the map but not the values, which are
never modified in place, so the result stays the same while the store changes
and may be read from another goroutine.
*/
func (s *Store) Snapshot(now int64) iter.Seq[storage.Record] {
	data := maps.Clone(s.data)

	return func(yield func(storage.Record) bool) {
		for key, e := range data {
			if e.expired(now) {
				continue
			}

			rec := storage.Record{
				Op:       storage.OpSet,
				Key:      key,
				Value:    e.value,
				ExpireAt: e.expireAt,
			}

			if !yield(rec) {
				return
			}
		}
	}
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
@lookup returns the live entry of key, deleting it first if it has expired.
*/
func (s *Store) lookup(key string, now int64) (entry, bool) {
	e, ok := s.data[key]

	if !ok {
		return entry{}, false
	}

	if e.expired(now) {
		s.remove(key)

		return entry{}, false
	}

	return e, true
}

func (s *Store) put(key string, e entry) {
	s.data[key] = e

	if e.expireAt == 0 {
		delete(s.expiring, key)
	} else {
		s.expiring[key] = struct{}{}
	}
}

func (s *Store) remove(key string) {
	delete(s.data, key)
	delete(s.expiring, key)
}
