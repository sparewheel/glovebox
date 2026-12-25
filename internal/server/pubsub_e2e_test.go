package server

import (
	"errors"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sparewheel/glovebox/client"
)

func dialSubscriber(t *testing.T, addr string, channels ...string) *client.Subscriber {
	t.Helper()

	s, err := client.DialSubscriber(t.Context(), addr, channels...)

	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { s.Close() })

	return s
}

func nextMessage(t *testing.T, s *client.Subscriber) client.Message {
	t.Helper()

	select {
	case m, ok := <-s.Messages():
		if !ok {
			t.Fatalf("the subscriber stopped: %v", s.Err())
		}

		return m

	case <-time.After(5 * time.Second):
		t.Fatal("no message came")
	}

	return client.Message{}
}

func TestSubscriberEndToEnd(t *testing.T) {
	_, addr := startEngineServer(t)
	c := dialClient(t, addr)
	ctx := t.Context()
	sub := dialSubscriber(t, addr, "news")

	if n, err := c.Publish(ctx, "news", []byte("hello")); err != nil || n != 1 {
		t.Fatalf("publish: got %d, %v", n, err)
	}

	if m := nextMessage(t, sub); m.Channel != "news" || string(m.Payload) != "hello" {
		t.Fatalf("got %q on %q", m.Payload, m.Channel)
	}

	for i := range 100 {
		if _, err := c.Publish(ctx, "news", []byte(strconv.Itoa(i))); err != nil {
			t.Fatal(err)
		}
	}

	// The messages wait to be read, but a request does not wait for them.
	if n, err := sub.Subscribe(ctx, "chat"); err != nil || n != 2 {
		t.Fatalf("subscribe: got %d, %v", n, err)
	}

	for i := range 100 {
		if m := nextMessage(t, sub); string(m.Payload) != strconv.Itoa(i) {
			t.Fatalf("message %d: got %q", i, m.Payload)
		}
	}

	if n, err := c.Publish(ctx, "chat", []byte("hi")); err != nil || n != 1 {
		t.Fatalf("publish to chat: got %d, %v", n, err)
	}

	if m := nextMessage(t, sub); m.Channel != "chat" {
		t.Fatalf("got a message on %q, want chat", m.Channel)
	}

	var reqErr *client.Error

	if _, err := sub.Subscribe(ctx, ""); !errors.As(err, &reqErr) {
		t.Fatalf("an empty channel: got %v", err)
	}

	if n, err := sub.Unsubscribe(ctx); err != nil || n != 0 {
		t.Fatalf("unsubscribe: got %d, %v", n, err)
	}

	if n, err := c.Publish(ctx, "news", nil); err != nil || n != 0 {
		t.Fatalf("publish after unsubscribe: got %d, %v", n, err)
	}

	sub.Close()

	if _, ok := <-sub.Messages(); ok {
		t.Fatal("a message after Close")
	}

	if err := sub.Err(); err != nil {
		t.Fatalf("Err after Close: %v", err)
	}

	if _, err := sub.Subscribe(ctx, "news"); !errors.Is(err, client.ErrClosed) {
		t.Fatalf("subscribe after Close: got %v", err)
	}
}

/*
@TestSlowSubscriberEndToEnd: a Subscriber whose messages nobody reads stops
with an error, while the publisher and a Subscriber that keeps up go on.
*/
func TestSlowSubscriberEndToEnd(t *testing.T) {
	_, addr := startEngineServer(t)
	pub := dialClient(t, addr)
	slow := dialSubscriber(t, addr, "c")
	fast := dialSubscriber(t, addr, "c")

	var received atomic.Int64

	go func() {
		for range fast.Messages() {
			received.Add(1)
		}
	}()

	message := make([]byte, 64<<10)
	start := time.Now()
	published := 0

	for {
		n, err := pub.Publish(t.Context(), "c", message)

		if err != nil {
			t.Fatal(err)
		}

		published++

		if n == 1 {
			break // only the fast subscriber is left
		}

		if n != 2 {
			t.Fatalf("message %d reached %d subscribers", published, n)
		}

		if published == 5000 {
			t.Fatal("the slow subscriber was never dropped")
		}
	}

	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Fatalf("%d messages took %s", published, elapsed)
	}

	// The messages the slow one had read still come, then Messages is closed.
	timeout := time.After(5 * time.Second)

	for open := true; open; {
		select {
		case _, open = <-slow.Messages():
		case <-timeout:
			t.Fatal("the slow subscriber did not stop")
		}
	}

	if slow.Err() == nil {
		t.Fatal("the slow subscriber stopped without an error")
	}

	deadline := time.Now().Add(5 * time.Second)

	for received.Load() < int64(published) {
		if time.Now().After(deadline) {
			t.Fatalf("the fast subscriber got %d of %d messages", received.Load(), published)
		}

		time.Sleep(10 * time.Millisecond)
	}

	t.Logf("the slow subscriber stopped after %d messages of %d KiB: %v", published, len(message)>>10, slow.Err())
}
