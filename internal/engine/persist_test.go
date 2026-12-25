package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"iter"
	"math"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sparewheel/glovebox/internal/storage"
)

/*
fakeJournal keeps the records in memory and fails on demand. The loop calls it
from its goroutine; a test reads it only after a command has returned, and the
loop's answer orders that after the call.
*/
type fakeJournal struct {
	pending       []storage.Record
	records       []storage.Record
	commits       int
	err           error
	refuseBatches bool // Append refuses a Batch, as if it were too large
}

func (f *fakeJournal) Stats() storage.Stats {
	return storage.Stats{}
}

func (f *fakeJournal) Append(rec storage.Record) error {
	if f.refuseBatches && rec.Op == storage.OpBatch {
		return storage.ErrRecordTooLarge
	}

	f.pending = append(f.pending, rec)

	return nil
}

func (f *fakeJournal) Commit() error {
	f.commits++

	if f.err != nil {
		return f.err
	}

	f.records = append(f.records, f.pending...)
	f.pending = nil

	return nil
}

func (f *fakeJournal) ShouldCompact() bool {
	return false
}

func (f *fakeJournal) Compact(iter.Seq[storage.Record]) error {
	return nil
}

func (f *fakeJournal) Close() error {
	return nil
}

func openEngine(t *testing.T, dir string, opts storage.Options) *Engine {
	t.Helper()

	e, err := Open(dir, opts)

	if err != nil {
		t.Fatal(err)
	}

	return e
}

func TestStoreApply(t *testing.T) {
	const now = 1_000_000

	s := NewStore()
	s.logging = true

	recs := []storage.Record{
		{Op: storage.OpSet, Key: "a", Value: []byte("1")},
		{Op: storage.OpSet, Key: "b", Value: []byte("2"), ExpireAt: now + 5000},
		{Op: storage.OpSet, Key: "old", Value: []byte("3"), ExpireAt: now - 1},
		{Op: storage.OpExpireAt, Key: "a", ExpireAt: now + 1000},
		{Op: storage.OpExpireAt, Key: "missing", ExpireAt: now + 1000},
		{Op: storage.OpExpireAt, Key: "b"},
		{Op: storage.OpSet, Key: "c", Value: []byte("4")},
		{Op: storage.OpDel, Key: "c"},
		// Its first deadline is past, but it was moved in time.
		{Op: storage.OpSet, Key: "moved", Value: []byte("5"), ExpireAt: now - 2000},
		{Op: storage.OpExpireAt, Key: "moved", ExpireAt: now + 2000},
		// A list as a snapshot holds it: the values, then the TTL.
		{Op: storage.OpRPush, Key: "l", Value: []byte("x")},
		{Op: storage.OpRPush, Key: "l", Value: []byte("y")},
		{Op: storage.OpLPop, Key: "l", Count: 1},
		{Op: storage.OpExpireAt, Key: "l", ExpireAt: now + 3000},
	}

	for _, rec := range recs {
		if err := s.Apply(rec); err != nil {
			t.Fatal(err)
		}
	}

	if len(s.changes) != 0 {
		t.Fatalf("Apply recorded %v", s.changes)
	}

	s.SweepExpired(now, math.MaxInt)

	for key, want := range map[string]time.Duration{
		"a":     time.Second,
		"b":     NoTTL,
		"moved": 2 * time.Second,
		"l":     3 * time.Second,
	} {
		if ttl, ok := s.TTL(key, now); !ok || ttl != want {
			t.Fatalf("%s: got %v, %v; want %v", key, ttl, ok, want)
		}
	}

	if n := s.Len(); n != 4 {
		t.Fatalf("got %d keys, want a, b, moved and l", n)
	}

	if got, _ := s.Pop("l", true, 5, now); len(got) != 1 || string(got[0]) != "y" {
		t.Fatalf("l holds %q, want y", got)
	}

	for _, rec := range []storage.Record{
		{Op: storage.OpEnd},
		{Op: storage.OpHSet, Key: "a", Field: "f"},
	} {
		if err := s.Apply(rec); err == nil {
			t.Fatalf("no error for %v", rec)
		}
	}
}

func TestStoreSnapshot(t *testing.T) {
	s := NewStore()
	s.Set("a", []byte("1"), 0)
	s.Set("b", []byte("2"), 2000)
	s.Set("c", []byte("3"), 500)

	snapshot := s.Snapshot(1000)

	s.Set("a", []byte("changed"), 0)
	s.Set("d", []byte("new"), 0)

	got := map[string]storage.Record{}

	for rec := range snapshot {
		got[rec.Key] = rec
	}

	want := map[string]storage.Record{
		"a": {Op: storage.OpSet, Key: "a", Value: []byte("1")},
		"b": {Op: storage.OpSet, Key: "b", Value: []byte("2"), ExpireAt: 2000},
	}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

/*
@TestEngineJournalsChanges checks the records each command leaves: the result
of the command with absolute times, and nothing for reads, for commands that
change nothing and a Del for an expired key.
*/
func TestEngineJournalsChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeJournal{}
		e := start(NewStore(), f)
		defer e.Close()

		ctx := context.Background()
		now := time.Now().UnixMilli()

		check := func(err error) {
			t.Helper()

			if err != nil {
				t.Fatal(err)
			}
		}

		_, err := e.Set(ctx, "a", []byte("1"), SetOptions{})
		check(err)

		_, err = e.Set(ctx, "s", []byte("x"), SetOptions{TTL: 10 * time.Second})
		check(err)

		_, err = e.Set(ctx, "a", []byte("2"), SetOptions{NX: true})
		check(err)

		_, err = e.Incr(ctx, "n", 5)
		check(err)

		_, err = e.Expire(ctx, "n", time.Minute)
		check(err)

		_, err = e.Persist(ctx, "n")
		check(err)

		_, err = e.Expire(ctx, "a", 0)
		check(err)

		_, err = e.Del(ctx, "a", "missing")
		check(err)

		_, _, err = e.Get(ctx, "s")
		check(err)

		time.Sleep(11 * time.Second)

		_, _, err = e.Get(ctx, "s")
		check(err)

		want := []storage.Record{
			{Op: storage.OpSet, Key: "a", Value: []byte("1")},
			{Op: storage.OpSet, Key: "s", Value: []byte("x"), ExpireAt: now + 10_000},
			{Op: storage.OpSet, Key: "n", Value: []byte("5")},
			{Op: storage.OpExpireAt, Key: "n", ExpireAt: now + 60_000},
			{Op: storage.OpExpireAt, Key: "n"},
			{Op: storage.OpDel, Key: "a"},
			{Op: storage.OpDel, Key: "s"},
		}

		if !reflect.DeepEqual(f.records, want) {
			t.Fatalf("journal:\n got %v\nwant %v", f.records, want)
		}
	})
}

/*
@TestEngineBatchesCommits holds the loop busy while writers line up, then
checks that all of them went to the journal in one commit.
*/
func TestEngineBatchesCommits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeJournal{}
		e := start(NewStore(), f)
		defer e.Close()

		block := newBlockCmd()

		go e.exec(context.Background(), block)

		<-block.started

		const writers = 20

		var wg sync.WaitGroup

		for i := range writers {
			wg.Go(func() {
				if _, err := e.Set(context.Background(), fmt.Sprint(i), nil, SetOptions{}); err != nil {
					t.Error(err)
				}
			})
		}

		synctest.Wait() // every writer waits for the loop
		close(block.release)
		wg.Wait()

		// One commit for the blocking command, one for all the writers.
		if f.commits != 2 || len(f.records) != writers {
			t.Fatalf("got %d commits with %d records, want 2 with %d", f.commits, len(f.records), writers)
		}
	})
}

func TestEngineJournalFailure(t *testing.T) {
	errDisk := errors.New("disk on fire")
	f := &fakeJournal{err: errDisk}
	e := start(NewStore(), f)
	defer e.Close()

	ctx := t.Context()

	if _, err := e.Set(ctx, "a", []byte("1"), SetOptions{}); !errors.Is(err, errDisk) {
		t.Fatalf("Set: got %v, want %v", err, errDisk)
	}

	if _, _, err := e.Get(ctx, "a"); !errors.Is(err, errDisk) {
		t.Fatalf("Get after the failure: got %v, want %v", err, errDisk)
	}

	if f.commits != 1 {
		t.Fatalf("%d commits: the engine kept writing to a failed journal", f.commits)
	}
}

/*
@TestEngineRestart stops and starts the engine on the same directory. The data
survives, and a TTL keeps running while the server is off.
*/
func TestEngineRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		opts := storage.Options{Sync: storage.SyncAlways}
		ctx := context.Background()

		e := openEngine(t, dir, opts)

		for _, err := range []error{
			second(e.Set(ctx, "a", []byte("1"), SetOptions{})),
			second(e.Set(ctx, "session", []byte("x"), SetOptions{TTL: 10 * time.Second})),
			second(e.Set(ctx, "moved", []byte("x"), SetOptions{TTL: time.Second})),
			second(e.Expire(ctx, "moved", time.Minute)),
			second(e.Set(ctx, "gone", []byte("x"), SetOptions{})),
			second(e.Incr(ctx, "n", 5)),
			second(e.Del(ctx, "gone")),
		} {
			if err != nil {
				t.Fatal(err)
			}
		}

		e.Close()
		time.Sleep(4 * time.Second)

		e = openEngine(t, dir, opts)

		for key, want := range map[string]string{"a": "1", "n": "5"} {
			if value, ok, err := e.Get(ctx, key); err != nil || !ok || string(value) != want {
				t.Fatalf("%s: got %q, %v, %v; want %q", key, value, ok, err, want)
			}
		}

		if _, ok, err := e.Get(ctx, "gone"); err != nil || ok {
			t.Fatalf("gone: got %v, %v; want it deleted", ok, err)
		}

		if ttl, ok, err := e.TTL(ctx, "session"); err != nil || !ok || ttl != 6*time.Second {
			t.Fatalf("session: got %v, %v, %v; want 6s left", ttl, ok, err)
		}

		if ttl, ok, err := e.TTL(ctx, "moved"); err != nil || !ok || ttl != 56*time.Second {
			t.Fatalf("moved: got %v, %v, %v; want 56s left", ttl, ok, err)
		}

		e.Close()
		time.Sleep(6 * time.Second)

		e = openEngine(t, dir, opts)
		defer e.Close()

		if _, ok, err := e.Get(ctx, "session"); err != nil || ok {
			t.Fatalf("session after its TTL: got %v, %v; want it expired", ok, err)
		}
	})
}

func TestEngineCompaction(t *testing.T) {
	dir := t.TempDir()
	opts := storage.Options{Sync: storage.SyncNo, CompactSize: 4 << 10}
	ctx := t.Context()
	value := bytes.Repeat([]byte("v"), 100)

	e := openEngine(t, dir, opts)

	for round := range 5 {
		for i := range 50 {
			if _, err := e.Set(ctx, fmt.Sprint("key", i), fmt.Appendf(nil, "%d-%s", round, value), SetOptions{}); err != nil {
				t.Fatal(err)
			}
		}
	}

	e.Close()

	snapshots, err := filepath.Glob(filepath.Join(dir, "snapshot-*.snap"))

	if err != nil || len(snapshots) != 1 {
		t.Fatalf("snapshots: %v, %v; want exactly one", snapshots, err)
	}

	e = openEngine(t, dir, opts)
	defer e.Close()

	want := fmt.Sprintf("4-%s", value)

	for i := range 50 {
		if got, ok, err := e.Get(ctx, fmt.Sprint("key", i)); err != nil || !ok || string(got) != want {
			t.Fatalf("key%d: got %q, %v, %v", i, got, ok, err)
		}
	}
}

/*
@second returns the error of a call that also returns a value.
*/
func second[T any](_ T, err error) error {
	return err
}
