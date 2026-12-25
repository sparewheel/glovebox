package pubsub

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"
)

func payloads(msgs []Message) []string {
	out := make([]string, len(msgs))

	for i, m := range msgs {
		out[i] = m.Channel + ":" + string(m.Payload)
	}

	return out
}

func isDone(s *Subscriber) bool {
	select {
	case <-s.Done():
		return true
	default:
		return false
	}
}

func TestSubscriptions(t *testing.T) {
	b := NewBroker(0)
	s := b.NewSubscriber()

	if n := s.Subscribe("a", "b", "a"); n != 2 {
		t.Fatalf("SUBSCRIBE a b a: %d channels, want 2", n)
	}

	if n := s.Unsubscribe("a", "x"); n != 1 {
		t.Fatalf("UNSUBSCRIBE a x: %d left, want 1", n)
	}

	if n := b.Publish("a", []byte("lost")); n != 0 {
		t.Fatalf("a message on a channel nobody listens to reached %d", n)
	}

	if n := b.Publish("b", []byte("1")); n != 1 {
		t.Fatalf("PUBLISH b: reached %d, want 1", n)
	}

	b.Publish("b", []byte("2"))

	if got := payloads(s.Take()); !slices.Equal(got, []string{"b:1", "b:2"}) {
		t.Fatalf("got %q", got)
	}

	if got := s.Take(); len(got) != 0 {
		t.Fatalf("Take again: %d messages", len(got))
	}

	if n := s.Unsubscribe(); n != 0 {
		t.Fatalf("UNSUBSCRIBE of everything: %d left", n)
	}

	if len(b.channels) != 0 {
		t.Fatalf("the broker still knows %d channels", len(b.channels))
	}
}

func TestReady(t *testing.T) {
	b := NewBroker(0)
	s := b.NewSubscriber()
	s.Subscribe("c")

	select {
	case <-s.Ready():
		t.Fatal("ready before any message")
	default:
	}

	b.Publish("c", []byte("1"))
	b.Publish("c", []byte("2"))

	select {
	case <-s.Ready():
	default:
		t.Fatal("not ready after two messages")
	}

	if got := s.Take(); len(got) != 2 {
		t.Fatalf("one signal should bring both messages, got %d", len(got))
	}
}

/*
@TestSlowSubscriberIsDropped is the point of the package: a subscriber that
does not take its messages is dropped, and the others go on.
*/
func TestSlowSubscriberIsDropped(t *testing.T) {
	b := NewBroker(100)
	fast, slow := b.NewSubscriber(), b.NewSubscriber()

	fast.Subscribe("c")
	slow.Subscribe("c", "other")

	payload := make([]byte, 30) // 31 bytes with the channel name

	// 93 bytes wait for slow: still within the limit.
	for i := range 3 {
		if n := b.Publish("c", payload); n != 2 {
			t.Fatalf("message %d reached %d subscribers, want 2", i, n)
		}

		fast.Take()
	}

	if isDone(slow) {
		t.Fatal("dropped within the limit")
	}

	if n := b.Publish("c", payload); n != 1 {
		t.Fatalf("the message over the limit reached %d subscribers, want only the fast one", n)
	}

	if !isDone(slow) || !errors.Is(slow.Err(), ErrSlow) {
		t.Fatalf("slow: done %v, err %v; want dropped with ErrSlow", isDone(slow), slow.Err())
	}

	if got := slow.Take(); len(got) != 0 {
		t.Fatalf("the dropped subscriber kept %d messages", len(got))
	}

	if n := b.Publish("other", payload); n != 0 {
		t.Fatal("the dropped subscriber is still on its other channel")
	}

	if n := slow.Subscribe("c"); n != 0 || b.Publish("c", payload) != 1 {
		t.Fatal("a dropped subscriber subscribed again")
	}

	if got := fast.Take(); len(got) != 2 || fast.Err() != nil {
		t.Fatalf("fast: %d messages, %v; want 2, nil", len(got), fast.Err())
	}
}

func TestLargeMessageFitsEmptyQueue(t *testing.T) {
	b := NewBroker(10)
	s := b.NewSubscriber()
	s.Subscribe("c")

	for i := range 2 {
		if n := b.Publish("c", make([]byte, 100)); n != 1 {
			t.Fatalf("large message %d: reached %d, want 1", i, n)
		}

		s.Take()
	}

	b.Publish("c", make([]byte, 100))

	if n := b.Publish("c", []byte("x")); n != 0 || !isDone(s) {
		t.Fatal("a message after a large one that waits did not drop the subscriber")
	}
}

func TestClose(t *testing.T) {
	b := NewBroker(0)
	s := b.NewSubscriber()

	s.Subscribe("a", "b")
	b.Publish("a", []byte("x"))

	s.Close()
	s.Close()

	if !isDone(s) || s.Err() != nil {
		t.Fatalf("closed: done %v, err %v; want done, nil", isDone(s), s.Err())
	}

	if got := s.Take(); len(got) != 0 {
		t.Fatalf("a closed subscriber kept %d messages", len(got))
	}

	if n := b.Publish("a", nil); n != 0 || len(b.channels) != 0 {
		t.Fatalf("after Close: reached %d, %d channels left", n, len(b.channels))
	}
}

/*
@TestConcurrentPublish runs publishers and subscribers at once; with -race it
checks the locking. Every subscriber must get every message, and the messages
of one publisher in the order it sent them.
*/
func TestConcurrentPublish(t *testing.T) {
	const publishers, subscribers, messages = 4, 4, 500

	b := NewBroker(0)
	got := make([][]Message, subscribers)

	var readers sync.WaitGroup

	for i := range subscribers {
		s := b.NewSubscriber()
		s.Subscribe("c")

		readers.Go(func() {
			for len(got[i]) < publishers*messages {
				select {
				case <-s.Ready():
					got[i] = append(got[i], s.Take()...)
				case <-time.After(5 * time.Second):
					t.Errorf("subscriber %d: %d messages, then nothing", i, len(got[i]))

					return
				}
			}
		})
	}

	var writers sync.WaitGroup

	for p := range publishers {
		writers.Go(func() {
			for i := range messages {
				if n := b.Publish("c", fmt.Appendf(nil, "%d %d", p, i)); n != subscribers {
					t.Errorf("reached %d subscribers, want %d", n, subscribers)
				}
			}
		})
	}

	writers.Wait()
	readers.Wait()

	for i, msgs := range got {
		next := make([]int, publishers)

		for _, m := range msgs {
			var p, n int

			if _, err := fmt.Sscan(string(m.Payload), &p, &n); err != nil {
				t.Fatal(err)
			}

			if n != next[p] {
				t.Fatalf("subscriber %d: message %d of publisher %d came after %d", i, n, p, next[p]-1)
			}

			next[p]++
		}
	}
}
