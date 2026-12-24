package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/sparewheel/glovebox/client"
	"github.com/sparewheel/glovebox/internal/engine"
	"github.com/sparewheel/glovebox/protocol"
)

func TestEndToEnd(t *testing.T) {
	_, addr := startEngineServer(t)
	c := dialClient(t, addr)
	ctx := t.Context()

	if err := c.Ping(ctx); err != nil {
		t.Fatal(err)
	}

	if _, err := c.Get(ctx, "a"); !errors.Is(err, client.ErrNotFound) {
		t.Fatalf("missing key: got %v", err)
	}

	values := [][]byte{[]byte("hello"), {}, bytes.Repeat([]byte{0, 0xff}, 1<<20)}

	for _, value := range values {
		if err := c.Set(ctx, "a", value); err != nil {
			t.Fatal(err)
		}

		got, err := c.Get(ctx, "a")

		if err != nil || !bytes.Equal(got, value) {
			t.Fatalf("got %d bytes, %v; want %d bytes", len(got), err, len(value))
		}
	}

	if n, err := c.Exists(ctx, "a", "b"); err != nil || n != 1 {
		t.Fatalf("exists: got %d, %v", n, err)
	}

	if n, err := c.Del(ctx, "a", "b"); err != nil || n != 1 {
		t.Fatalf("del: got %d, %v", n, err)
	}

	var reqErr *client.Error

	if err := c.Set(ctx, "", nil); !errors.As(err, &reqErr) || reqErr.Status != protocol.StatusBadRequest {
		t.Fatalf("empty key: got %v", err)
	}

	if err := c.Ping(ctx); err != nil {
		t.Fatalf("connection is unusable after a rejected request: %v", err)
	}
}

/*
Run with -race: several clients, and one client shared by all goroutines.
*/
func TestConcurrentClients(t *testing.T) {
	_, addr := startEngineServer(t)
	shared := dialClient(t, addr)
	ctx := t.Context()

	var wg sync.WaitGroup

	for w := range 8 {
		wg.Go(func() {
			own, err := client.Dial(ctx, addr)

			if err != nil {
				t.Error(err)

				return
			}

			defer own.Close()

			for i := range 100 {
				key := fmt.Sprintf("%d-%d", w, i)

				for _, c := range []*client.Client{own, shared} {
					if err := c.Set(ctx, key, []byte(key)); err != nil {
						t.Error(err)

						return
					}

					if value, err := c.Get(ctx, key); err != nil || string(value) != key {
						t.Errorf("got %q, %v; want %q", value, err, key)

						return
					}
				}
			}
		})
	}

	wg.Wait()
}

func TestClientAfterShutdown(t *testing.T) {
	srv, addr := startEngineServer(t)
	c := dialClient(t, addr)

	if err := c.Ping(t.Context()); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	if err := srv.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}

	if err := c.Ping(t.Context()); err == nil {
		t.Fatal("request succeeded after shutdown")
	}
}

func startEngineServer(t *testing.T) (*Server, string) {
	t.Helper()

	eng := engine.New(engine.NewStore())

	// Registered first, so it runs last: after the server has stopped.
	t.Cleanup(eng.Close)

	return startServer(t, NewEngineHandler(eng), Config{})
}

func dialClient(t *testing.T, addr string) *client.Client {
	t.Helper()

	c, err := client.Dial(t.Context(), addr)

	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { c.Close() })

	return c
}

func TestEndToEndTTLAndCounters(t *testing.T) {
	_, addr := startEngineServer(t)
	c := dialClient(t, addr)
	ctx := t.Context()

	if err := c.Set(ctx, "k", []byte("v"), client.WithTTL(time.Hour)); err != nil {
		t.Fatal(err)
	}

	if ttl, err := c.TTL(ctx, "k"); err != nil || ttl <= 0 || ttl > time.Hour {
		t.Fatalf("ttl: got %s, %v", ttl, err)
	}

	if stored, err := c.SetNX(ctx, "k", []byte("other")); err != nil || stored {
		t.Fatalf("set nx over an existing key: got %v, %v", stored, err)
	}

	if stored, err := c.SetNX(ctx, "fresh", []byte("v")); err != nil || !stored {
		t.Fatalf("set nx on a new key: got %v, %v", stored, err)
	}

	if had, err := c.Persist(ctx, "k"); err != nil || !had {
		t.Fatalf("persist: got %v, %v", had, err)
	}

	if ttl, err := c.TTL(ctx, "k"); err != nil || ttl != client.NoTTL {
		t.Fatalf("ttl after persist: got %s, %v", ttl, err)
	}

	if _, err := c.TTL(ctx, "missing"); !errors.Is(err, client.ErrNotFound) {
		t.Fatalf("ttl of a missing key: got %v", err)
	}

	if n, err := c.Incr(ctx, "n"); err != nil || n != 1 {
		t.Fatalf("incr: got %d, %v", n, err)
	}

	if n, err := c.IncrBy(ctx, "n", 10); err != nil || n != 11 {
		t.Fatalf("incrby: got %d, %v", n, err)
	}

	if n, err := c.Decr(ctx, "n"); err != nil || n != 10 {
		t.Fatalf("decr: got %d, %v", n, err)
	}

	var reqErr *client.Error

	if _, err := c.Incr(ctx, "k"); !errors.As(err, &reqErr) || reqErr.Status != protocol.StatusBadRequest {
		t.Fatalf("incr of a non-number: got %v", err)
	}

	if found, err := c.Expire(ctx, "n", 0); err != nil || !found {
		t.Fatalf("expire 0: got %v, %v", found, err)
	}

	if n, err := c.Exists(ctx, "n"); err != nil || n != 0 {
		t.Fatalf("exists after expire 0: got %d, %v", n, err)
	}

	// Rejected by the client before sending; the connection stays usable.
	if err := c.Set(ctx, "k", nil, client.WithTTL(-time.Second)); !errors.As(err, &reqErr) {
		t.Fatalf("negative ttl: got %v", err)
	}

	if err := c.Ping(ctx); err != nil {
		t.Fatal(err)
	}
}
