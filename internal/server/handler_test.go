package server

import (
	"errors"
	"testing"
	"time"

	"github.com/sparewheel/glovebox/internal/engine"
	"github.com/sparewheel/glovebox/protocol"
)

func TestEngineHandler(t *testing.T) {
	eng := engine.New(engine.NewStore())
	t.Cleanup(eng.Close)

	h := NewEngineHandler(eng)
	ctx := t.Context()

	if err := h.Handle(ctx, protocol.Ping{}).Err(); err != nil {
		t.Fatalf("ping: %v", err)
	}

	if _, err := h.Handle(ctx, protocol.Get{Key: "a"}).Value(); !errors.Is(err, protocol.ErrNotFound) {
		t.Fatalf("missing key: got %v, want %v", err, protocol.ErrNotFound)
	}

	if err := h.Handle(ctx, protocol.Set{Key: "a", Value: []byte("1")}).Err(); err != nil {
		t.Fatalf("set: %v", err)
	}

	if value, err := h.Handle(ctx, protocol.Get{Key: "a"}).Value(); err != nil || string(value) != "1" {
		t.Fatalf("get: got %q, %v", value, err)
	}

	if n, err := h.Handle(ctx, protocol.Exists{Keys: []string{"a", "a", "b"}}).Count(); err != nil || n != 2 {
		t.Fatalf("exists: got %d, %v", n, err)
	}

	if n, err := h.Handle(ctx, protocol.Del{Keys: []string{"a", "b"}}).Count(); err != nil || n != 1 {
		t.Fatalf("del: got %d, %v", n, err)
	}
}

func TestEngineHandlerClosedEngine(t *testing.T) {
	eng := engine.New(engine.NewStore())
	eng.Close()

	reply := NewEngineHandler(eng).Handle(t.Context(), protocol.Get{Key: "a"})

	if reply.Status != protocol.StatusUnavailable {
		t.Fatalf("got status %s, want %s", reply.Status, protocol.StatusUnavailable)
	}
}

func TestEngineHandlerTTLAndIncr(t *testing.T) {
	eng := engine.New(engine.NewStore())
	t.Cleanup(eng.Close)

	h := NewEngineHandler(eng)
	ctx := t.Context()

	if n, err := h.Handle(ctx, protocol.Set{Key: "a", Value: []byte("1"), TTL: time.Hour}).Count(); err != nil || n != 1 {
		t.Fatalf("set: got %d, %v", n, err)
	}

	if n, err := h.Handle(ctx, protocol.Set{Key: "a", Value: []byte("2"), NX: true}).Count(); err != nil || n != 0 {
		t.Fatalf("set nx over an existing key: got %d, %v", n, err)
	}

	if ttl, err := h.Handle(ctx, protocol.TTL{Key: "a"}).TTL(); err != nil || ttl <= 0 || ttl > time.Hour {
		t.Fatalf("ttl: got %s, %v", ttl, err)
	}

	if n, err := h.Handle(ctx, protocol.Persist{Key: "a"}).Count(); err != nil || n != 1 {
		t.Fatalf("persist: got %d, %v", n, err)
	}

	if ttl, err := h.Handle(ctx, protocol.TTL{Key: "a"}).TTL(); err != nil || ttl != protocol.NoTTL {
		t.Fatalf("ttl after persist: got %s, %v", ttl, err)
	}

	if _, err := h.Handle(ctx, protocol.TTL{Key: "missing"}).TTL(); !errors.Is(err, protocol.ErrNotFound) {
		t.Fatalf("ttl of a missing key: got %v", err)
	}

	if n, err := h.Handle(ctx, protocol.Incr{Key: "a", Delta: 4}).Int(); err != nil || n != 5 {
		t.Fatalf("incr: got %d, %v", n, err)
	}

	if n, err := h.Handle(ctx, protocol.Expire{Key: "a"}).Count(); err != nil || n != 1 {
		t.Fatalf("expire 0: got %d, %v", n, err)
	}

	if n, err := h.Handle(ctx, protocol.Exists{Keys: []string{"a"}}).Count(); err != nil || n != 0 {
		t.Fatalf("exists after expire 0: got %d, %v", n, err)
	}
}

/*
A value that is not a number is the client's mistake: BAD_REQUEST, not
UNAVAILABLE.
*/
func TestEngineHandlerBadValue(t *testing.T) {
	eng := engine.New(engine.NewStore())
	t.Cleanup(eng.Close)

	h := NewEngineHandler(eng)
	ctx := t.Context()

	h.Handle(ctx, protocol.Set{Key: "text", Value: []byte("abc")})
	h.Handle(ctx, protocol.Set{Key: "max", Value: []byte("9223372036854775807")})

	for _, key := range []string{"text", "max"} {
		if reply := h.Handle(ctx, protocol.Incr{Key: key, Delta: 1}); reply.Status != protocol.StatusBadRequest {
			t.Errorf("incr %s: got status %s, want %s", key, reply.Status, protocol.StatusBadRequest)
		}
	}
}
