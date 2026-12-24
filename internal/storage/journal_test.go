package storage

import (
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

var errDisk = errors.New("disk on fire")

func newTestJournal(t *testing.T, mode SyncMode) (*Journal, string) {
	t.Helper()

	path := filepath.Join(t.TempDir(), "journal.log")
	j, err := openJournal(path, 0, mode)

	if err != nil {
		t.Fatal(err)
	}

	return j, path
}

func appendAll(t *testing.T, j *Journal, recs []Record) {
	t.Helper()

	for _, r := range recs {
		if err := j.Append(r); err != nil {
			t.Fatal(err)
		}
	}
}

func readJournal(t *testing.T, path string) ([]Record, error) {
	t.Helper()

	data, err := os.ReadFile(path)

	if err != nil {
		t.Fatal(err)
	}

	return readFile(data, journalMagic)
}

func TestJournalCommit(t *testing.T) {
	j, path := newTestJournal(t, SyncNo)

	appendAll(t, j, testRecords[:2])

	if err := j.Commit(); err != nil {
		t.Fatal(err)
	}

	appendAll(t, j, testRecords[2:])

	if recs, _ := readJournal(t, path); len(recs) != 2 {
		t.Fatalf("before the second Commit: got %d records in the file, want 2", len(recs))
	}

	if err := j.Close(); err != nil {
		t.Fatal(err)
	}

	recs, err := readJournal(t, path)

	if err != nil {
		t.Fatal(err)
	}

	if !equalRecords(recs, testRecords) {
		t.Fatalf("got %v, want %v", recs, testRecords)
	}

	info, err := os.Stat(path)

	if err != nil {
		t.Fatal(err)
	}

	if info.Size() != j.Size() {
		t.Fatalf("Size is %d, the file has %d bytes", j.Size(), info.Size())
	}
}

/*
@TestJournalReopenCutsTail reopens a journal that a crash left with half a
record at the end: the half is cut off and new records follow the intact ones.
*/
func TestJournalReopenCutsTail(t *testing.T) {
	j, path := newTestJournal(t, SyncNo)

	appendAll(t, j, testRecords[:3])

	if err := j.Close(); err != nil {
		t.Fatal(err)
	}

	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)

	if err != nil {
		t.Fatal(err)
	}

	if _, err := f.Write([]byte{0, 0, 0, 40, 1, 2}); err != nil {
		t.Fatal(err)
	}

	f.Close()

	_, err = readJournal(t, path)
	ce := asCorrupt(t, err)

	if !ce.Torn {
		t.Fatalf("got %v, want a torn record", ce)
	}

	j, err = openJournal(path, ce.Offset, SyncNo)

	if err != nil {
		t.Fatal(err)
	}

	appendAll(t, j, testRecords[3:])

	if err := j.Close(); err != nil {
		t.Fatal(err)
	}

	recs, err := readJournal(t, path)

	if err != nil {
		t.Fatal(err)
	}

	if !equalRecords(recs, testRecords) {
		t.Fatalf("got %v, want %v", recs, testRecords)
	}
}

func TestJournalNewHeader(t *testing.T) {
	path := filepath.Join(t.TempDir(), "journal.log")

	if err := os.WriteFile(path, []byte("GLB"), 0o600); err != nil {
		t.Fatal(err)
	}

	j, err := openJournal(path, 3, SyncNo)

	if err != nil {
		t.Fatal(err)
	}

	if err := j.Close(); err != nil {
		t.Fatal(err)
	}

	recs, err := readJournal(t, path)

	if err != nil || len(recs) != 0 {
		t.Fatalf("got %v, %v, want an empty journal", recs, err)
	}

	if j.Size() != magicSize {
		t.Fatalf("Size is %d, want %d", j.Size(), magicSize)
	}
}

func TestJournalSyncAlways(t *testing.T) {
	j, _ := newTestJournal(t, SyncAlways)
	syncs := 0
	j.fsync = func() error {
		syncs++

		return nil
	}

	if err := j.Commit(); err != nil || syncs != 0 {
		t.Fatalf("empty batch: err %v, %d syncs", err, syncs)
	}

	appendAll(t, j, testRecords)

	if err := j.Commit(); err != nil || syncs != 1 {
		t.Fatalf("one batch: err %v, %d syncs, want 1", err, syncs)
	}

	if err := j.Close(); err != nil || syncs != 1 {
		t.Fatalf("Close with nothing new: err %v, %d syncs, want 1", err, syncs)
	}
}

func TestJournalSyncEverySec(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		j, _ := newTestJournal(t, SyncEverySec)

		var syncs atomic.Int32

		j.fsync = func() error {
			syncs.Add(1)

			return nil
		}

		appendAll(t, j, testRecords)

		if err := j.Commit(); err != nil || syncs.Load() != 0 {
			t.Fatalf("Commit: err %v, %d syncs, want 0", err, syncs.Load())
		}

		time.Sleep(syncInterval + time.Millisecond)
		synctest.Wait()

		if n := syncs.Load(); n != 1 {
			t.Fatalf("after a second: %d syncs, want 1", n)
		}

		time.Sleep(syncInterval)
		synctest.Wait()

		if n := syncs.Load(); n != 1 {
			t.Fatalf("a second with nothing written: %d syncs, want 1", n)
		}

		if err := j.Close(); err != nil || syncs.Load() != 2 {
			t.Fatalf("Close: err %v, %d syncs, want 2", err, syncs.Load())
		}
	})
}

/*
@TestJournalFailureIsFinal checks that once fsync has failed, the journal keeps
failing even if the disk seems fine again.
*/
func TestJournalFailureIsFinal(t *testing.T) {
	j, _ := newTestJournal(t, SyncAlways)
	j.fsync = func() error {
		return errDisk
	}

	appendAll(t, j, testRecords[:1])

	if err := j.Commit(); !errors.Is(err, errDisk) {
		t.Fatalf("Commit: got %v, want %v", err, errDisk)
	}

	j.fsync = func() error {
		return nil
	}

	appendAll(t, j, testRecords[1:2])

	if err := j.Commit(); !errors.Is(err, errDisk) {
		t.Fatalf("Commit after the failure: got %v, want %v", err, errDisk)
	}

	if err := j.Close(); !errors.Is(err, errDisk) {
		t.Fatalf("Close: got %v, want %v", err, errDisk)
	}
}

func TestJournalBackgroundSyncFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		j, _ := newTestJournal(t, SyncEverySec)
		j.fsync = func() error {
			return errDisk
		}

		appendAll(t, j, testRecords[:1])

		if err := j.Commit(); err != nil {
			t.Fatal(err)
		}

		time.Sleep(syncInterval + time.Millisecond)
		synctest.Wait()

		appendAll(t, j, testRecords[1:2])

		if err := j.Commit(); !errors.Is(err, errDisk) {
			t.Fatalf("Commit after a failed background fsync: got %v, want %v", err, errDisk)
		}

		j.Close()
	})
}

func TestJournalWriteFailure(t *testing.T) {
	j, _ := newTestJournal(t, SyncNo)

	j.f.Close()
	appendAll(t, j, testRecords[:1])

	if err := j.Commit(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("Commit: got %v, want %v", err, os.ErrClosed)
	}

	if err := j.Close(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("Close: got %v, want %v", err, os.ErrClosed)
	}
}

func TestParseSyncMode(t *testing.T) {
	for _, m := range []SyncMode{SyncEverySec, SyncAlways, SyncNo} {
		if got, err := ParseSyncMode(m.String()); err != nil || got != m {
			t.Errorf("%v: got %v, %v", m, got, err)
		}
	}

	if _, err := ParseSyncMode("sometimes"); err == nil {
		t.Error("no error for an unknown mode")
	}

	var m SyncMode

	if err := m.Set("always"); err != nil || m != SyncAlways {
		t.Errorf("Set: got %v, %v", m, err)
	}
}
