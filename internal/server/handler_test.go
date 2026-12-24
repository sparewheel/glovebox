package server

import (
	"errors"
	"testing"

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
