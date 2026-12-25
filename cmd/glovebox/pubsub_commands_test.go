package main

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

/*
syncBuffer is a bytes.Buffer that a subscribing goroutine and the test may
use at the same time.
*/
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.String()
}

func TestPublishCommand(t *testing.T) {
	c := dialTestServer(t)
	out := captureOutput(t)

	if err := execute(c, []string{"publish", "news", "nobody listens"}); err != nil || out.String() != "0\n" {
		t.Fatalf("publish: got %q, %v", out.String(), err)
	}

	for _, args := range [][]string{{"publish", "news"}, {"subscribe"}} {
		if err := execute(c, args); !errors.Is(err, errUsage) {
			t.Errorf("%q: got %v, want a usage error", args, err)
		}
	}
}

func TestSubscribeCommand(t *testing.T) {
	c := dialTestServer(t)
	captureOutput(t) // puts stdout back when the test ends

	out := &syncBuffer{}
	stdout = out

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)

	go func() { done <- subscribe(ctx, c.Addr(), []string{"news"}) }()

	// The subscriber connects on its own time: publish until it is there.
	deadline := time.Now().Add(5 * time.Second)

	for {
		n, err := c.Publish(t.Context(), "news", []byte("hello world"))

		if err != nil {
			t.Fatal(err)
		}

		if n == 1 {
			break
		}

		if time.Now().After(deadline) {
			t.Fatal("the subscription did not start")
		}

		time.Sleep(10 * time.Millisecond)
	}

	for out.String() != "news\thello world\n" {
		if time.Now().After(deadline) {
			t.Fatalf("printed %q", out.String())
		}

		time.Sleep(10 * time.Millisecond)
	}

	cancel() // what Ctrl+C does

	if err := <-done; err != nil {
		t.Fatalf("subscribe after Ctrl+C: %v", err)
	}
}
