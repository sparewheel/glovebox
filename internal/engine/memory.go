package engine

import (
	"errors"
	"fmt"
	"math/rand/v2"

	"github.com/sparewheel/glovebox/internal/storage"
)

/*
ErrOutOfMemory refuses a command that adds data when there is no room for it.
*/
var ErrOutOfMemory = errors.New("not enough memory: the limit is reached")

/*
What the maps and the headers take besides the bytes of keys, elements and
values. These are averages: a map has more or less spare room as it grows.
*/
const (
	keyOverhead    = 128
	ttlOverhead    = 32
	fieldOverhead  = 72
	valueOverhead  = 40
	memberOverhead = 32
	scoreOverhead  = 128

	hashBase = 320
	listBase = 192
	setBase  = 160
	zsetBase = 832
)

const (
	evictionSample = 8 // keys to choose the least recently used from
	evictionShard  = 2 // the most of them from one shard

	maxDigits = 20 // of an int64 with its sign
)

/*
Eviction says what happens when a command needs more memory than the limit
leaves.
*/
type Eviction uint8

const (
	EvictNone Eviction = iota // refuse the command
	EvictLRU                  // delete keys that were not used for long
)

func (p Eviction) String() string {
	switch p {
	case EvictNone:
		return "none"
	case EvictLRU:
		return "lru"
	default:
		return fmt.Sprintf("Eviction(%d)", uint8(p))
	}
}

/*
@Set makes *Eviction a flag.Value.
*/
func (p *Eviction) Set(name string) error {
	switch name {
	case "none":
		*p = EvictNone
	case "lru":
		*p = EvictLRU
	default:
		return errors.New("must be none or lru")
	}

	return nil
}

/*
Option changes the settings of an engine's store.
*/
type Option func(s *Store)

/*
@WithMaxMemory limits the memory of the data to about limit bytes; 0 means no
limit. The process takes more than that: garbage not collected yet, buffers
of connections and the copy of the maps made for a snapshot do not count.
*/
func WithMaxMemory(limit int, policy Eviction) Option {
	return func(s *Store) {
		s.maxMemory = limit
		s.lru = limit > 0 && policy == EvictLRU
	}
}

/*
grower is a command that adds data. grows returns its key and at most how many
bytes it adds, as if nothing were stored there yet.
*/
type grower interface {
	command
	grows() (key string, n int)
}

/*
@run applies cmd, making room for it first.
*/
func (s *Store) run(cmd command, now int64) result {
	if g, ok := cmd.(grower); ok && s.maxMemory > 0 {
		if key, n := g.grows(); !s.makeRoom(key, n, now) {
			return result{err: ErrOutOfMemory}
		}
	}

	return cmd.apply(s, now)
}

/*
@makeRoom reports whether n more bytes fit, evicting keys if the policy allows.
What cannot fit even into an empty store evicts nothing.
*/
func (s *Store) makeRoom(key string, n int, now int64) bool {
	if s.used+n <= s.maxMemory {
		return true
	}

	if !s.lru || n > s.maxMemory {
		return false
	}

	// The key about to grow counts as just used, so it is the last to go.
	s.lookup(key, now)

	for s.used+n > s.maxMemory {
		if !s.evictOne(now) {
			return false
		}
	}

	return true
}

/*
@evictOne deletes the least recently used key of a random sample, or an
expired key if it meets one. It reports false if there are no keys.
*/
func (s *Store) evictOne(now int64) bool {
	var (
		victim string
		oldest uint64
		seen   int
	)

	first := rand.Uint64N(shardCount)

	for i := uint64(0); i < shardCount && seen < evictionSample; i++ {
		taken := 0

		for key, e := range s.shards[(first+i)%shardCount] {
			if e.expired(now) {
				s.expire(key)

				return true
			}

			if seen == 0 || e.touched < oldest {
				victim, oldest = key, e.touched
			}

			seen++
			taken++

			if taken == evictionShard {
				break
			}
		}
	}

	if seen == 0 {
		return false
	}

	s.remove(victim)
	s.record(storage.Record{Op: storage.OpDel, Key: victim})
	s.evicted++

	return true
}

/*
@touch marks e as the most recently used. Only the order matters, so a counter
serves as the clock.
*/
func (s *Store) touch(e *entry) {
	s.clock++
	e.touched = s.clock
}

/*
@resize counts n more bytes, or fewer if n is negative, in the elements of c.
c must be a collection of the store, ready to be changed.
*/
func (s *Store) resize(c collection, n int) {
	c.gen().bytes += n
	s.used += n
}

func entrySize(key string, e entry) int {
	n := keyOverhead + len(key) + len(e.value)

	if e.coll != nil {
		n += e.coll.gen().bytes
	}

	if e.expireAt != 0 {
		n += ttlOverhead
	}

	return n
}

func (c setCmd) grows() (string, int) {
	return c.key, keyOverhead + ttlOverhead + len(c.key) + len(c.value)
}

func (c incrCmd) grows() (string, int) {
	return c.key, keyOverhead + len(c.key) + maxDigits
}

func (c hsetCmd) grows() (string, int) {
	n := keyOverhead + len(c.key) + hashBase

	for _, f := range c.fields {
		n += fieldOverhead + len(f.Field) + len(f.Value)
	}

	return c.key, n
}

func (c hincrCmd) grows() (string, int) {
	return c.key, keyOverhead + len(c.key) + hashBase + fieldOverhead + len(c.field) + maxDigits
}

func (c pushCmd) grows() (string, int) {
	n := keyOverhead + len(c.key) + listBase

	for _, v := range c.values {
		n += valueOverhead + len(v)
	}

	return c.key, n
}

func (c saddCmd) grows() (string, int) {
	n := keyOverhead + len(c.key) + setBase

	for _, m := range c.members {
		n += memberOverhead + len(m)
	}

	return c.key, n
}

func (c zaddCmd) grows() (string, int) {
	n := keyOverhead + len(c.key) + zsetBase

	for _, m := range c.members {
		n += scoreOverhead + len(m.Member)
	}

	return c.key, n
}

func (c zincrCmd) grows() (string, int) {
	return c.key, keyOverhead + len(c.key) + zsetBase + scoreOverhead + len(c.member)
}
