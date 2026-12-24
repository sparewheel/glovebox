package engine

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"testing/synctest"
	"time"
)

/*
These tests run in a synctest bubble: time is virtual and moves only when every goroutine in the bubble is waiting.
time.Sleep(10 * time.Second) returns at once, and the engine's ticker fires on exact virtual times, so the tests are fast and never flaky.
*/

func TestKeyExpires(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := New(NewStore())
		defer e.Close()

		ctx := context.Background()

		if _, err := e.Set(ctx, "k", []byte("v"), SetOptions{TTL: 10 * time.Second}); err != nil {
			t.Fatal(err)
		}

		time.Sleep(9 * time.Second)

		if ttl, found, err := e.TTL(ctx, "k"); err != nil || !found || ttl != time.Second {
			t.Fatalf("after 9s: got %s, %v, %v; want 1s left", ttl, found, err)
		}

		time.Sleep(time.Second)

		if _, found, err := e.Get(ctx, "k"); err != nil || found {
			t.Fatalf("after 10s: got %v, %v; want the key gone", found, err)
		}
	})
}

func TestBackgroundSweep(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := NewStore()
		e := New(store)
		ctx := context.Background()

		for i := range 100 {
			if _, err := e.Set(ctx, fmt.Sprint("temp", i), nil, SetOptions{TTL: time.Second}); err != nil {
				t.Fatal(err)
			}
		}

		for i := range 10 {
			if _, err := e.Set(ctx, fmt.Sprint("keep", i), nil, SetOptions{}); err != nil {
				t.Fatal(err)
			}
		}

		// Nobody reads the keys, so only the sweep can delete them.
		time.Sleep(2 * time.Second)
		e.Close()

		// The loop has stopped, so the test may look into the store.
		if len(store.data) != 10 || len(store.expiring) != 0 {
			t.Fatalf("got %d keys, %d with a TTL; want 10 and 0", len(store.data), len(store.expiring))
		}
	})
}

func TestTTLCommands(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := New(NewStore())
		defer e.Close()

		ctx := context.Background()

		if found, err := e.Expire(ctx, "missing", time.Second); err != nil || found {
			t.Fatalf("expire on a missing key: got %v, %v", found, err)
		}

		if _, err := e.Set(ctx, "k", []byte("1"), SetOptions{}); err != nil {
			t.Fatal(err)
		}

		if ttl, _, _ := e.TTL(ctx, "k"); ttl != NoTTL {
			t.Fatalf("new key: got %s, want NoTTL", ttl)
		}

		if found, _ := e.Expire(ctx, "k", 5*time.Second); !found {
			t.Fatal("expire on an existing key reported false")
		}

		time.Sleep(2 * time.Second)

		// INCR keeps the TTL.
		if n, err := e.Incr(ctx, "k", 1); err != nil || n != 2 {
			t.Fatalf("incr: got %d, %v; want 2", n, err)
		}

		if ttl, _, _ := e.TTL(ctx, "k"); ttl != 3*time.Second {
			t.Fatalf("after incr: got %s, want 3s left", ttl)
		}

		if had, _ := e.Persist(ctx, "k"); !had {
			t.Fatal("persist reported no TTL")
		}

		time.Sleep(time.Hour)

		if _, found, _ := e.Get(ctx, "k"); !found {
			t.Fatal("a persisted key expired")
		}

		// SET NX leaves an existing key alone; a plain SET drops the TTL.
		if stored, _ := e.Set(ctx, "k", []byte("x"), SetOptions{NX: true}); stored {
			t.Fatal("SET NX stored over an existing key")
		}

		e.Set(ctx, "k", []byte("x"), SetOptions{TTL: time.Minute})
		e.Set(ctx, "k", []byte("y"), SetOptions{})

		if ttl, _, _ := e.TTL(ctx, "k"); ttl != NoTTL {
			t.Fatalf("SET kept the old TTL: %s", ttl)
		}

		// EXPIRE with 0 deletes the key at once.
		if found, _ := e.Expire(ctx, "k", 0); !found {
			t.Fatal("expire 0 reported a missing key")
		}

		if n, _ := e.Exists(ctx, "k"); n != 0 {
			t.Fatal("expire 0 did not delete the key")
		}
	})
}

func TestIncrErrors(t *testing.T) {
	e := newEngine(t)
	ctx := t.Context()

	if _, err := e.Set(ctx, "text", []byte("abc"), SetOptions{}); err != nil {
		t.Fatal(err)
	}

	if _, err := e.Incr(ctx, "text", 1); !errors.Is(err, ErrNotInteger) {
		t.Fatalf("got %v, want %v", err, ErrNotInteger)
	}
}
