package engine

import (
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"runtime"
	"strings"
	"testing"
)

/*
The counter must not drift: after any changes it equals that of a store built
anew from a snapshot, and an empty store takes nothing.
*/
func TestUsedMatchesRebuiltStore(t *testing.T) {
	const now = 1000

	s := NewStore()
	rng := rand.New(rand.NewPCG(1, 2))

	for i := range 20_000 {
		kind := rng.IntN(5)
		key := fmt.Sprintf("%d:%d", kind, rng.IntN(5))
		item := strings.Repeat("x", 1+rng.IntN(20))
		value := make([]byte, rng.IntN(50))
		add := rng.IntN(2) == 0

		switch op := rng.IntN(20); {
		case op == 0:
			s.Del(key, now)
		case op == 1:
			s.Expire(key, 5000, now)
		case op == 2:
			s.Persist(key, now)
		case kind == 0:
			s.Set(key, value, int64(rng.IntN(2)*5000))
		case kind == 1 && add:
			s.HSet(key, item, value, now)
		case kind == 1:
			s.HDel(key, item, now)
		case kind == 2 && add:
			s.Push(key, value, rng.IntN(2) == 0, now)
		case kind == 2:
			s.Pop(key, rng.IntN(2) == 0, 1+rng.IntN(3), now)
		case kind == 3 && add:
			s.SAdd(key, item, now)
		case kind == 3:
			s.SRem(key, item, now)
		case add:
			s.ZAdd(key, item, float64(rng.IntN(5)), now)
		default:
			s.ZRem(key, item, now)
		}

		if i%500 != 0 {
			continue
		}

		rebuilt := NewStore()

		for rec := range s.Snapshot(now) {
			if err := rebuilt.Apply(rec); err != nil {
				t.Fatal(err)
			}
		}

		if s.used != rebuilt.used {
			t.Fatalf("step %d: %d bytes used, want %d", i, s.used, rebuilt.used)
		}
	}

	keys, _ := s.Scan(0, math.MaxInt, ScanFilter{}, now)

	for _, key := range keys {
		s.Del(key, now)
	}

	if s.used != 0 {
		t.Fatalf("an empty store uses %d bytes", s.used)
	}
}

/*
The estimate is worth something only while it is near the real heap.
*/
func TestUsedIsCloseToHeap(t *testing.T) {
	const count = 100_000

	value := func() []byte { return []byte("0123456789") }

	tests := []struct {
		name string
		add  func(s *Store, item string)
	}{
		{"strings", func(s *Store, item string) { s.Set(item, value(), 0) }},
		{"hash", func(s *Store, item string) { s.HSet("k", item, value(), 0) }},
		{"list", func(s *Store, _ string) { s.Push("k", value(), false, 0) }},
		{"set", func(s *Store, item string) { s.SAdd("k", item, 0) }},
		{"zset", func(s *Store, item string) { s.ZAdd("k", item, float64(len(item)), 0) }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := NewStore()
			before := heapSize()

			for i := range count {
				tt.add(s, fmt.Sprint("item", i))
			}

			heap := heapSize() - before
			ratio := float64(s.used) / float64(heap)
			t.Logf("counted %d, heap %d, ratio %.2f", s.used, heap, ratio)

			if ratio < 0.5 || ratio > 2 {
				t.Errorf("the estimate is off: ratio %.2f", ratio)
			}

			runtime.KeepAlive(s)
		})
	}
}

func heapSize() int64 {
	var m runtime.MemStats

	runtime.GC()
	runtime.ReadMemStats(&m)

	return int64(m.HeapAlloc)
}

func TestNoEvictionRefusesWrites(t *testing.T) {
	e := New(NewStore(), WithMaxMemory(1000, EvictNone))
	t.Cleanup(e.Close)

	ctx := t.Context()
	value := make([]byte, 500)

	if _, err := e.Set(ctx, "a", value, SetOptions{}); err != nil {
		t.Fatal(err)
	}

	if stored, err := e.Set(ctx, "b", value, SetOptions{}); stored || !errors.Is(err, ErrOutOfMemory) {
		t.Fatalf("set over the limit: got %v, %v", stored, err)
	}

	if _, err := e.SAdd(ctx, "s", string(value)); !errors.Is(err, ErrOutOfMemory) {
		t.Fatalf("sadd over the limit: got %v", err)
	}

	if _, ok, err := e.Get(ctx, "a"); !ok || err != nil {
		t.Fatalf("get: got %v, %v", ok, err)
	}

	if _, err := e.Del(ctx, "a"); err != nil {
		t.Fatal(err)
	}

	if _, err := e.Set(ctx, "b", value, SetOptions{}); err != nil {
		t.Fatalf("set after del: %v", err)
	}
}

func TestLRUKeepsUsedKeys(t *testing.T) {
	s := NewStore()
	WithMaxMemory(100_000, EvictLRU)(s)

	s.run(setCmd{key: "hot", value: []byte("1")}, 0)

	for i := range 2000 {
		r := s.run(setCmd{key: fmt.Sprint("k", i), value: make([]byte, 100)}, 0)

		if r.err != nil {
			t.Fatal(r.err)
		}

		if s.used > s.maxMemory {
			t.Fatalf("%d bytes used, the limit is %d", s.used, s.maxMemory)
		}

		if r := s.run(getCmd{key: "hot"}, 0); !r.found {
			t.Fatalf("the hot key was evicted at step %d", i)
		}
	}

	if s.evicted == 0 {
		t.Fatal("nothing was evicted")
	}

	// A value that can never fit must not empty the store.
	before := s.Len()
	r := s.run(setCmd{key: "big", value: make([]byte, 200_000)}, 0)

	if !errors.Is(r.err, ErrOutOfMemory) || s.Len() != before {
		t.Fatalf("too large a value: got %v, %d keys of %d left", r.err, s.Len(), before)
	}
}

/*
An evicted key must not come back after a restart.
*/
func TestEvictionReachesJournal(t *testing.T) {
	f := &fakeJournal{}
	s := NewStore()
	WithMaxMemory(10_000, EvictLRU)(s)

	e := start(s, f)

	for i := range 200 {
		if _, err := e.Set(t.Context(), fmt.Sprint("k", i), make([]byte, 100), SetOptions{}); err != nil {
			t.Error(err)
		}
	}

	e.Close() // from here on the test may read the store

	replayed := NewStore()

	for _, rec := range f.records {
		if err := replayed.Apply(rec); err != nil {
			t.Fatal(err)
		}
	}

	if s.evicted == 0 || replayed.Len() != s.Len() || replayed.used != s.used {
		t.Fatalf("evicted %d; replayed %d keys, %d bytes; want %d keys, %d bytes",
			s.evicted, replayed.Len(), replayed.used, s.Len(), s.used)
	}
}
