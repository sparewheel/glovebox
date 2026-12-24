package engine

import (
	"errors"
	"strconv"
	"time"
)

var (
	ErrNotInteger = errors.New("value is not an integer")
	ErrOverflow   = errors.New("increment or decrement would overflow")
)

/*
command is one operation on a Store. now is the current time in unix milliseconds, read once by the loop for the whole command.
Commands are values, not closures, so that the loop can take them in batches and tests can run them on a Store directly.
*/
type command interface {
	apply(s *Store, now int64) result
}

/*
result holds the outcome of any command; each command fills only its fields.
*/
type result struct {
	value   []byte
	found   bool
	count   int
	number  int64
	score   float64
	ttl     time.Duration
	kind    Kind
	cursor  uint64
	values  [][]byte
	keys    []string
	pairs   []FieldValue
	members []ScoredMember
	err     error // the command's own error, such as ErrNotInteger
	fail    error // the engine could not run the command or keep its changes
}

type getCmd struct {
	key string
}

type setCmd struct {
	key   string
	value []byte
	ttl   time.Duration
	nx    bool
}

type delCmd struct {
	keys []string
}

type existsCmd struct {
	keys []string
}

type expireCmd struct {
	key string
	ttl time.Duration
}

type ttlCmd struct {
	key string
}

type persistCmd struct {
	key string
}

type incrCmd struct {
	key   string
	delta int64
}

func (c getCmd) apply(s *Store, now int64) result {
	value, found, err := s.Get(c.key, now)

	return result{
		value: value,
		found: found,
		err:   err,
	}
}

/*
@apply replaces the value and its TTL;
with nx it does nothing if the key exists. count is 1 if the value was stored.
*/
func (c setCmd) apply(s *Store, now int64) result {
	if c.nx && s.Exists(c.key, now) {
		return result{}
	}

	var expireAt int64

	if c.ttl > 0 {
		expireAt = deadline(now, c.ttl)
	}

	s.Set(c.key, c.value, expireAt)

	return result{
		count: 1,
	}
}

func (c delCmd) apply(s *Store, now int64) result {
	n := 0

	for _, key := range c.keys {
		if s.Del(key, now) {
			n++
		}
	}

	return result{
		count: n,
	}
}

/*
@apply counts a repeated key each time.
*/
func (c existsCmd) apply(s *Store, now int64) result {
	n := 0

	for _, key := range c.keys {
		if s.Exists(key, now) {
			n++
		}
	}

	return result{
		count: n,
	}
}

/*
@apply with a TTL of 0 or less deletes the key at once.
*/
func (c expireCmd) apply(s *Store, now int64) result {
	if !s.Expire(c.key, deadline(now, c.ttl), now) {
		return result{}
	}

	return result{
		count: 1,
	}
}

func (c ttlCmd) apply(s *Store, now int64) result {
	ttl, found := s.TTL(c.key, now)

	return result{
		ttl:   ttl,
		found: found,
	}
}

func (c persistCmd) apply(s *Store, now int64) result {
	if !s.Persist(c.key, now) {
		return result{}
	}

	return result{
		count: 1,
	}
}

/*
@apply keeps the key's TTL. A missing key counts as 0.
On an error the value stays as it was.
*/
func (c incrCmd) apply(s *Store, now int64) result {
	e, found := s.lookup(c.key, now)

	if found && e.coll != nil {
		return result{err: ErrWrongType}
	}

	var n int64

	if found {
		v, err := strconv.ParseInt(string(e.value), 10, 64)

		if err != nil {
			return result{err: ErrNotInteger}
		}

		n = v
	}

	n, err := addInt(n, c.delta)

	if err != nil {
		return result{err: err}
	}

	s.Set(c.key, strconv.AppendInt(nil, n, 10), e.expireAt)

	return result{
		number: n,
	}
}

/*
@deadline returns when a key set at now with ttl expires, in unix milliseconds.
ttl is rounded up to a whole millisecond.
*/
func deadline(now int64, ttl time.Duration) int64 {
	return now + int64((ttl+time.Millisecond-1)/time.Millisecond)
}
