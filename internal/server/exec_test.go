package server

import (
	"errors"
	"sync"
	"testing"

	"github.com/sparewheel/glovebox/client"
	"github.com/sparewheel/glovebox/protocol"
)

func TestExecEndToEnd(t *testing.T) {
	_, addr := startEngineServer(t)
	c := dialClient(t, addr)
	ctx := t.Context()

	if err := c.Set(ctx, "s", []byte("x")); err != nil {
		t.Fatal(err)
	}

	replies, err := c.Exec(ctx,
		protocol.Set{Key: "a", Value: []byte("1")},
		protocol.Incr{Key: "n", Delta: 5},
		protocol.Push{Key: "s", Values: [][]byte{[]byte("v")}}, // fails, and the rest goes on
		protocol.Get{Key: "a"},
		protocol.Get{Key: "missing"},
		protocol.Ping{},
	)

	if err != nil {
		t.Fatal(err)
	}

	if n, err := replies[0].Count(); err != nil || n != 1 {
		t.Errorf("set: got %d, %v", n, err)
	}

	if n, err := replies[1].Int(); err != nil || n != 5 {
		t.Errorf("incr: got %d, %v", n, err)
	}

	var reqErr *client.Error

	if _, err := replies[2].Count(); !errors.As(err, &reqErr) || reqErr.Status != protocol.StatusWrongType {
		t.Errorf("push to a string: got %v", err)
	}

	if value, err := replies[3].Value(); err != nil || string(value) != "1" {
		t.Errorf("get: got %q, %v", value, err)
	}

	if _, err := replies[4].Value(); !errors.Is(err, client.ErrNotFound) {
		t.Errorf("get a missing key: got %v", err)
	}

	if err := replies[5].Err(); err != nil {
		t.Errorf("ping: %v", err)
	}

	// An invalid batch is refused whole, before anything runs.
	for _, reqs := range [][]client.Request{
		{protocol.Set{Key: "b", Value: []byte("2")}, protocol.Get{}},
		{protocol.Set{Key: "b", Value: []byte("2")}, protocol.Publish{Channel: "c"}},
		nil,
	} {
		if _, err := c.Exec(ctx, reqs...); !errors.As(err, &reqErr) || reqErr.Status != protocol.StatusBadRequest {
			t.Errorf("an invalid batch: got %v", err)
		}
	}

	if n, err := c.Exists(ctx, "b"); err != nil || n != 0 {
		t.Fatalf("a refused batch changed something: %d, %v", n, err)
	}
}

/*
@TestExecIsAtomic runs batches that raise two counters together, while another
client reads both in a batch of its own: it must never see one raised without
the other.
*/
func TestExecIsAtomic(t *testing.T) {
	_, addr := startEngineServer(t)
	ctx := t.Context()

	const writers, rounds = 4, 200

	var wg sync.WaitGroup

	for range writers {
		c := dialClient(t, addr)

		wg.Go(func() {
			for range rounds {
				replies, err := c.Exec(ctx, protocol.Incr{Key: "x", Delta: 1}, protocol.Incr{Key: "y", Delta: 1})

				if err != nil {
					t.Error(err)

					return
				}

				x, _ := replies[0].Int()
				y, _ := replies[1].Int()

				if x != y {
					t.Errorf("a batch raised x to %d and y to %d", x, y)

					return
				}
			}
		})
	}

	reader := dialClient(t, addr)

	wg.Go(func() {
		for range rounds {
			replies, err := reader.Exec(ctx, protocol.Get{Key: "x"}, protocol.Get{Key: "y"})

			if err != nil {
				t.Error(err)

				return
			}

			x, errX := replies[0].Value()
			y, errY := replies[1].Value()

			if string(x) != string(y) || (errX == nil) != (errY == nil) {
				t.Errorf("read x = %q (%v), y = %q (%v)", x, errX, y, errY)

				return
			}
		}
	})

	wg.Wait()
}
