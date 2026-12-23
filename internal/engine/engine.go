package engine

import (
	"context"
	"errors"
	"sync"
)

var ErrClosed = errors.New("engine is closed")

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

	for {
		select {
		case j := <-e.jobs:
			j.done <- j.cmd.apply(store)
		case <-e.quit:
			return
		}
	}
}

/*
@exec hands cmd to the loop and waits for the result. ctx can cancel the wait
for the loop, but once the loop has taken a command, it runs to the end, and
exec returns its result.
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
@Set stores value without copying it. The caller must not modify it afterwards.
*/
func (e *Engine) Set(ctx context.Context, key string, value []byte) error {
	_, err := e.exec(ctx, setCmd{key: key, value: value})

	return err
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
