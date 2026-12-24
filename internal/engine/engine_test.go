package engine

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

/*
blockCmd occupies the loop until release is closed, so a test knows exactly
when the loop is busy.
*/
type blockCmd struct {
	started chan struct{}
	release chan struct{}
}

func newBlockCmd() blockCmd {
	return blockCmd{started: make(chan struct{}), release: make(chan struct{})}
}

func (c blockCmd) apply(*Store, int64) result {
	close(c.started)
	<-c.release

	return result{count: 1}
}

func newEngine(t *testing.T) *Engine {
	t.Helper()

	e := New(NewStore())
	t.Cleanup(e.Close)

	return e
}

func TestEngineCommands(t *testing.T) {
	e := newEngine(t)
	ctx := t.Context()

	if _, err := e.Set(ctx, "a", []byte("1"), SetOptions{}); err != nil {
		t.Fatal(err)
	}

	if value, ok, err := e.Get(ctx, "a"); err != nil || !ok || string(value) != "1" {
		t.Fatalf("get: got %q, %v, %v", value, ok, err)
	}

	if n, err := e.Exists(ctx, "a", "a", "b"); err != nil || n != 2 {
		t.Fatalf("exists: got %d, %v", n, err)
	}

	if n, err := e.Del(ctx, "a", "b"); err != nil || n != 1 {
		t.Fatalf("del: got %d, %v", n, err)
	}

	if _, ok, err := e.Get(ctx, "a"); err != nil || ok {
		t.Fatalf("get after del: got %v, %v", ok, err)
	}
}

/*
Run with -race: the store must only be touched from the loop.
*/
func TestEngineConcurrentUse(t *testing.T) {
	e := newEngine(t)
	ctx := t.Context()

	const workers, perWorker = 16, 200

	var wg sync.WaitGroup

	for w := range workers {
		wg.Go(func() {
			for i := range perWorker {
				key := fmt.Sprintf("%d-%d", w, i)

				if _, err := e.Set(ctx, key, []byte(key), SetOptions{}); err != nil {
					t.Error(err)

					return
				}

				if _, _, err := e.Get(ctx, "shared"); err != nil {
					t.Error(err)

					return
				}

				if _, err := e.Set(ctx, "shared", []byte(key), SetOptions{}); err != nil {
					t.Error(err)

					return
				}
			}
		})
	}

	wg.Wait()

	keys := make([]string, 0, workers*perWorker)

	for w := range workers {
		for i := range perWorker {
			keys = append(keys, fmt.Sprintf("%d-%d", w, i))
		}
	}

	if n, err := e.Exists(ctx, keys...); err != nil || n != len(keys) {
		t.Fatalf("got %d keys, %v; want %d", n, err, len(keys))
	}
}

func TestEngineClosed(t *testing.T) {
	e := New(NewStore())
	e.Close()
	e.Close() // a second Close is allowed

	if _, err := e.Set(t.Context(), "a", nil, SetOptions{}); !errors.Is(err, ErrClosed) {
		t.Fatalf("got %v, want %v", err, ErrClosed)
	}
}

/*
While the loop is busy, a cancelled caller gives up instead of waiting.
*/
func TestEngineCancelWhileWaiting(t *testing.T) {
	e := newEngine(t)
	block := newBlockCmd()

	go e.exec(context.Background(), block)

	<-block.started
	defer close(block.release)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if _, _, err := e.Get(ctx, "a"); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want %v", err, context.Canceled)
	}
}

/*
Once the loop has taken a command, the command finishes and its result is
returned even if the caller's context ends meanwhile.
*/
func TestEngineFinishesTakenCommand(t *testing.T) {
	e := newEngine(t)
	block := newBlockCmd()
	ctx, cancel := context.WithCancel(t.Context())

	type outcome struct {
		r   result
		err error
	}

	done := make(chan outcome, 1)

	go func() {
		r, err := e.exec(ctx, block)
		done <- outcome{r, err}
	}()

	<-block.started
	cancel()
	close(block.release)

	select {
	case got := <-done:
		if got.err != nil || got.r.count != 1 {
			t.Fatalf("got %+v, %v; want the command's result", got.r, got.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("exec did not return")
	}
}

/*
Close waits for a running command, so no command is cut off halfway.
*/
func TestEngineCloseWaitsForCommand(t *testing.T) {
	e := New(NewStore())
	block := newBlockCmd()

	go e.exec(context.Background(), block)

	<-block.started

	closed := make(chan struct{})

	go func() {
		e.Close()
		close(closed)
	}()

	select {
	case <-closed:
		t.Fatal("Close returned while a command was running")
	case <-time.After(50 * time.Millisecond):
	}

	close(block.release)

	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not return after the command finished")
	}
}
