package engine

import (
	"context"
	"errors"
	"sync"
	"time"
)

var ErrClosed = errors.New("engine is closed")

const (
	sweepInterval = 100 * time.Millisecond
	sweepSample   = 20
	sweepRounds   = 16
)

/*
Engine runs commands on a Store in a single goroutine, one at a time.
Its methods are safe for concurrent use.
*/
type Engine struct {
	jobs    chan job
	quit    chan struct{}
	stopped chan struct{}
	once    sync.Once
}

type job struct {
	cmd  command
	done chan result
}

/*
SetOptions are the conditions of Set.
*/
type SetOptions struct {
	TTL time.Duration // 0: the key does not expire
	NX  bool          // store only if the key does not exist
}

/*
@New starts an engine that owns store. Call Close to stop it.
*/
func New(store *Store) *Engine {
	e := &Engine{
		jobs:    make(chan job),
		quit:    make(chan struct{}),
		stopped: make(chan struct{}),
	}

	go e.run(store)

	return e
}

func (e *Engine) run(store *Store) {
	defer close(e.stopped)

	ticker := time.NewTicker(sweepInterval)
	defer ticker.Stop()

	for {
		select {
		case j := <-e.jobs:
			j.done <- j.cmd.apply(store, time.Now().UnixMilli())
		case <-ticker.C:
			sweep(store, time.Now().UnixMilli())
		case <-e.quit:
			return
		}
	}
}

/*
@sweep deletes expired keys that nobody reads.
It checks a random sample of keys with a TTL and repeats while more than a quarter of the sample had expired,
at most sweepRounds times, so one tick never holds the loop for long.
*/
func sweep(s *Store, now int64) {
	for range sweepRounds {
		checked, removed := s.SweepExpired(now, sweepSample)

		if removed*4 <= checked {
			return
		}
	}
}

/*
@exec hands cmd to the loop and waits for the result.
ctx can cancel the wait for the loop, but once the loop has taken a command, it runs to the end, and exec returns its result.
*/
func (e *Engine) exec(ctx context.Context, cmd command) (result, error) {
	j := job{cmd: cmd, done: make(chan result, 1)}

	select {
	case e.jobs <- j:
	case <-ctx.Done():
		return result{}, ctx.Err()
	case <-e.quit:
		return result{}, ErrClosed
	}

	return <-j.done, nil
}

/*
@Close stops the loop and waits for it. Commands sent after it fail with ErrClosed.
It is safe to call more than once.
*/
func (e *Engine) Close() {
	e.once.Do(func() {
		close(e.quit)
	})

	<-e.stopped
}

/*
@Get returns the value of key. The caller must not modify it.
*/
func (e *Engine) Get(ctx context.Context, key string) ([]byte, bool, error) {
	r, err := e.exec(ctx, getCmd{key: key})

	return r.value, r.found, err
}

/*
@Set stores value without copying it and reports whether it was stored:
with NX it is not stored if the key exists. It replaces any TTL the key had.
The caller must not modify value afterwards.
*/
func (e *Engine) Set(ctx context.Context, key string, value []byte, opts SetOptions) (bool, error) {
	r, err := e.exec(ctx, setCmd{key: key, value: value, ttl: opts.TTL, nx: opts.NX})

	return r.count == 1, err
}

/*
@Del removes keys and returns how many of them existed.
*/
func (e *Engine) Del(ctx context.Context, keys ...string) (int, error) {
	r, err := e.exec(ctx, delCmd{keys: keys})

	return r.count, err
}

/*
@Exists returns how many of keys exist, counting a repeated key each time.
*/
func (e *Engine) Exists(ctx context.Context, keys ...string) (int, error) {
	r, err := e.exec(ctx, existsCmd{keys: keys})

	return r.count, err
}

/*
@Expire sets the key's time to live and reports whether the key exists.
A ttl of 0 or less deletes the key at once.
*/
func (e *Engine) Expire(ctx context.Context, key string, ttl time.Duration) (bool, error) {
	r, err := e.exec(ctx, expireCmd{key: key, ttl: ttl})

	return r.count == 1, err
}

/*
@TTL returns the key's remaining time to live, or NoTTL if it does not expire.
found is false if the key does not exist.
*/
func (e *Engine) TTL(ctx context.Context, key string) (ttl time.Duration, found bool, err error) {
	r, err := e.exec(ctx, ttlCmd{key: key})

	return r.ttl, r.found, err
}

/*
@Persist removes the key's TTL and reports whether it had one.
*/
func (e *Engine) Persist(ctx context.Context, key string) (bool, error) {
	r, err := e.exec(ctx, persistCmd{key: key})

	return r.count == 1, err
}

/*
@Incr adds delta to the integer stored at key and returns the new value. A
missing key counts as 0, and the key keeps its TTL. It fails with
ErrNotInteger or ErrOverflow.
*/
func (e *Engine) Incr(ctx context.Context, key string, delta int64) (int64, error) {
	r, err := e.exec(ctx, incrCmd{key: key, delta: delta})

	if err != nil {
		return 0, err
	}

	return r.number, r.err
}
