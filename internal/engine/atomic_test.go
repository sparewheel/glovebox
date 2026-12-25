package engine

import (
	"errors"
	"slices"
	"strconv"
	"sync"
	"testing"

	"github.com/sparewheel/glovebox/internal/storage"
)

func TestAtomic(t *testing.T) {
	e := newEngine(t)
	ctx := t.Context()

	var (
		pushErr error
		got     []byte
	)

	err := e.Atomic(ctx, func(tx *Tx) {
		tx.Set(ctx, "a", []byte("1"), SetOptions{})
		_, pushErr = tx.Push(ctx, "a", true, []byte("x")) // fails, and the rest goes on
		tx.Incr(ctx, "n", 5)
		got, _, _ = tx.Get(ctx, "a") // sees the change made before it
	})

	if err != nil {
		t.Fatal(err)
	}

	if !errors.Is(pushErr, ErrWrongType) || string(got) != "1" {
		t.Fatalf("inside: push %v, get %q", pushErr, got)
	}

	if n, err := e.Incr(ctx, "n", 0); err != nil || n != 5 {
		t.Fatalf("after: n is %d, %v", n, err)
	}
}

/*
@TestAtomicIsolation reads and writes a counter in Atomic while plain Incr
commands run: no update is lost, so nothing ran between the read and the
write.
*/
func TestAtomicIsolation(t *testing.T) {
	e := newEngine(t)
	ctx := t.Context()

	const workers, rounds = 4, 200

	var wg sync.WaitGroup

	for range workers {
		wg.Go(func() {
			for range rounds {
				err := e.Atomic(ctx, func(tx *Tx) {
					value, _, _ := tx.Get(ctx, "n")
					n, _ := strconv.Atoi(string(value))
					tx.Set(ctx, "n", strconv.AppendInt(nil, int64(n+1), 10), SetOptions{})
				})

				if err != nil {
					t.Error(err)

					return
				}
			}
		})

		wg.Go(func() {
			for range rounds {
				if _, err := e.Incr(ctx, "n", 1); err != nil {
					t.Error(err)

					return
				}
			}
		})
	}

	wg.Wait()

	if n, err := e.Incr(ctx, "n", 0); err != nil || n != 2*workers*rounds {
		t.Fatalf("n is %d, %v; want %d", n, err, 2*workers*rounds)
	}
}

func TestAtomicReplyBudget(t *testing.T) {
	e := newEngine(t)
	ctx := t.Context()
	big := make([]byte, MaxReply/3)

	if _, err := e.Set(ctx, "s", big, SetOptions{}); err != nil {
		t.Fatal(err)
	}

	if _, err := e.Push(ctx, "l", false, big, big); err != nil {
		t.Fatal(err)
	}

	var (
		errs [5]error
		left int
	)

	err := e.Atomic(ctx, func(tx *Tx) {
		_, _, errs[0] = tx.Get(ctx, "s")
		_, errs[1] = tx.Pop(ctx, "l", true, 1)
		_, _, errs[2] = tx.Get(ctx, "s")       // past the budget
		_, errs[3] = tx.Pop(ctx, "l", true, 1) // past it too, so nothing comes off
		left, _ = tx.LLen(ctx, "l")
		_, errs[4] = tx.Set(ctx, "after", nil, SetOptions{}) // a count takes no budget
	})

	if err != nil {
		t.Fatal(err)
	}

	want := [5]error{nil, nil, ErrReplyTooLarge, ErrReplyTooLarge, nil}

	for i := range errs {
		if !errors.Is(errs[i], want[i]) {
			t.Errorf("command %d: got %v, want %v", i, errs[i], want[i])
		}
	}

	if left != 1 {
		t.Fatalf("the list has %d values, want 1", left)
	}
}

func TestAtomicJournal(t *testing.T) {
	f := &fakeJournal{}
	e := start(NewStore(), f)
	defer e.Close()

	ctx := t.Context()

	atomic := func(fn func(tx *Tx)) {
		t.Helper()

		if err := e.Atomic(ctx, fn); err != nil {
			t.Fatal(err)
		}
	}

	atomic(func(tx *Tx) {
		tx.Set(ctx, "a", []byte("1"), SetOptions{})
		tx.HSet(ctx, "h", FieldValue{Field: "f", Value: []byte("v")})
		tx.Del(ctx, "missing", "a")
	})

	atomic(func(tx *Tx) { tx.Set(ctx, "b", nil, SetOptions{}) })
	atomic(func(tx *Tx) { tx.Get(ctx, "b") })

	if len(f.records) != 2 || f.records[0].Op != storage.OpBatch || f.records[1].Op != storage.OpSet {
		t.Fatalf("journal: %v; want a Batch, then a Set", f.records)
	}

	var got []storage.Op

	for _, r := range f.records[0].Batch {
		got = append(got, r.Op)
	}

	if want := []storage.Op{storage.OpSet, storage.OpHSet, storage.OpDel}; !slices.Equal(got, want) {
		t.Fatalf("the batch holds %v, want %v", got, want)
	}
}

/*
@TestAtomicTooLargeForOneRecord: a batch the journal cannot take as one
record goes in record by record, and the engine goes on.
*/
func TestAtomicTooLargeForOneRecord(t *testing.T) {
	f := &fakeJournal{refuseBatches: true}
	e := start(NewStore(), f)
	defer e.Close()

	ctx := t.Context()

	err := e.Atomic(ctx, func(tx *Tx) {
		tx.Set(ctx, "a", nil, SetOptions{})
		tx.Set(ctx, "b", nil, SetOptions{})
	})

	if err != nil {
		t.Fatal(err)
	}

	if len(f.records) != 2 || f.records[0].Key != "a" || f.records[1].Key != "b" {
		t.Fatalf("journal: %v; want the two Sets", f.records)
	}

	if _, err := e.Set(ctx, "c", nil, SetOptions{}); err != nil {
		t.Fatalf("the engine failed: %v", err)
	}
}

func TestAtomicRestart(t *testing.T) {
	dir := t.TempDir()
	opts := storage.Options{Sync: storage.SyncNo}
	ctx := t.Context()

	e := openEngine(t, dir, opts)

	err := e.Atomic(ctx, func(tx *Tx) {
		tx.Set(ctx, "a", []byte("1"), SetOptions{})
		tx.Push(ctx, "l", false, []byte("x"), []byte("y"))
		tx.SAdd(ctx, "s", "m")
	})

	if err != nil {
		t.Fatal(err)
	}

	e.Close()

	e = openEngine(t, dir, opts)
	defer e.Close()

	if value, ok, err := e.Get(ctx, "a"); err != nil || !ok || string(value) != "1" {
		t.Fatalf("a: got %q, %v, %v", value, ok, err)
	}

	if values, err := e.LRange(ctx, "l", 0, -1); err != nil || len(values) != 2 {
		t.Fatalf("l: got %q, %v", values, err)
	}

	if ok, err := e.SIsMember(ctx, "s", "m"); err != nil || !ok {
		t.Fatalf("s: got %v, %v", ok, err)
	}
}
