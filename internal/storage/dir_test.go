package storage

import (
	"bytes"
	"errors"
	"fmt"
	"iter"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

/*
keyspace is the simplest store that records can be replayed into.
*/
type keyspace map[string]Record

func (ks keyspace) apply(rec Record) error {
	switch rec.Op {
	case OpSet:
		ks[rec.Key] = rec
	case OpDel:
		delete(ks, rec.Key)
	case OpExpireAt:
		if r, ok := ks[rec.Key]; ok {
			r.ExpireAt = rec.ExpireAt
			ks[rec.Key] = r
		}
	default:
		return fmt.Errorf("unexpected op %d", rec.Op)
	}

	return nil
}

func (ks keyspace) records() iter.Seq[Record] {
	return func(yield func(Record) bool) {
		for _, key := range slices.Sorted(maps.Keys(ks)) {
			if !yield(ks[key]) {
				return
			}
		}
	}
}

func (ks keyspace) equal(other keyspace) bool {
	return maps.EqualFunc(ks, other, func(a, b Record) bool {
		return equalRecords([]Record{a}, []Record{b})
	})
}

var testChanges = testRecords[:len(testRecords)-1] // all but the End record

func openTest(t *testing.T, dir string, opts Options) (*Storage, keyspace) {
	t.Helper()

	ks := keyspace{}
	s, err := Open(dir, opts, ks.apply)

	if err != nil {
		t.Fatal(err)
	}

	return s, ks
}

/*
@write writes recs to s as one batch and applies them to want.
*/
func write(t *testing.T, s *Storage, want keyspace, recs []Record) {
	t.Helper()

	for _, r := range recs {
		if err := s.Append(r); err != nil {
			t.Fatal(err)
		}

		want.apply(r)
	}

	if err := s.Commit(); err != nil {
		t.Fatal(err)
	}
}

func closeTest(t *testing.T, s *Storage) {
	t.Helper()

	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}

/*
@reload opens dir, checks that it holds want and closes it again.
*/
func reload(t *testing.T, dir string, want keyspace) {
	t.Helper()

	s, got := openTest(t, dir, Options{})
	closeTest(t, s)

	if !got.equal(want) {
		t.Fatalf("loaded %v, want %v", got, want)
	}
}

func files(t *testing.T, dir string) []string {
	t.Helper()

	entries, err := os.ReadDir(dir)

	if err != nil {
		t.Fatal(err)
	}

	var names []string

	for _, e := range entries {
		names = append(names, e.Name())
	}

	return names
}

func makeJournal(t *testing.T, dir string, gen uint64, recs []Record) {
	t.Helper()

	j, err := openJournal(filepath.Join(dir, journalName(gen)), 0, SyncNo)

	if err != nil {
		t.Fatal(err)
	}

	appendAll(t, j, recs)

	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestStorageReopen(t *testing.T) {
	dir := t.TempDir()
	want := keyspace{}

	s, got := openTest(t, dir, Options{})

	if len(got) != 0 {
		t.Fatalf("a new directory has %v", got)
	}

	write(t, s, want, testChanges)
	closeTest(t, s)
	reload(t, dir, want)

	s, _ = openTest(t, dir, Options{})
	write(t, s, want, []Record{{Op: OpSet, Key: "later", Value: []byte("1")}})
	closeTest(t, s)
	reload(t, dir, want)

	if names := files(t, dir); !slices.Equal(names, []string{"LOCK", journalName(1)}) {
		t.Fatalf("files: %v", names)
	}
}

func TestStorageLocked(t *testing.T) {
	dir := t.TempDir()
	s, _ := openTest(t, dir, Options{})

	if _, err := Open(dir, Options{}, keyspace{}.apply); !errors.Is(err, ErrLocked) {
		t.Fatalf("second Open: got %v, want %v", err, ErrLocked)
	}

	closeTest(t, s)

	s, _ = openTest(t, dir, Options{})
	closeTest(t, s)
}

func TestStorageTornTail(t *testing.T) {
	dir := t.TempDir()
	want := keyspace{}

	s, _ := openTest(t, dir, Options{})
	write(t, s, want, testChanges)
	closeTest(t, s)

	f, err := os.OpenFile(filepath.Join(dir, journalName(1)), os.O_WRONLY|os.O_APPEND, 0)

	if err != nil {
		t.Fatal(err)
	}

	tail := []byte{0, 0, 1, 0, 9}

	if _, err := f.Write(tail); err != nil {
		t.Fatal(err)
	}

	f.Close()

	s, got := openTest(t, dir, Options{})

	if !got.equal(want) {
		t.Fatalf("loaded %v, want %v", got, want)
	}

	write(t, s, want, testChanges[:1])
	closeTest(t, s)
	reload(t, dir, want)

	saved, err := filepath.Glob(filepath.Join(dir, journalName(1)+".torn-*"))

	if err != nil || len(saved) != 1 {
		t.Fatalf("saved ends: %v, %v, want one", saved, err)
	}

	if got, err := os.ReadFile(saved[0]); err != nil || !bytes.Equal(got, tail) {
		t.Fatalf("saved %v, %v, want %v", got, err, tail)
	}
}

/*
@TestStorageDamagedLength: a wrong length in the middle of the journal looks
like a record cut short, but must stop Open and leave the file as it is.
*/
func TestStorageDamagedLength(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, journalName(1))

	s, _ := openTest(t, dir, Options{})
	write(t, s, keyspace{}, testChanges)
	closeTest(t, s)

	data, err := os.ReadFile(path)

	if err != nil {
		t.Fatal(err)
	}

	data[magicSize] ^= 0x40 // the length of the first record

	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}

	_, err = Open(dir, Options{}, keyspace{}.apply)

	var ce *CorruptError

	if !errors.As(err, &ce) || ce.Torn {
		t.Fatalf("got %v, want a corrupt record that is not torn", err)
	}

	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(after, data) {
		t.Fatalf("Open changed the damaged journal, %v", err)
	}
}

/*
@TestStorageTornBatch: a batch cut short by a crash is dropped whole, though
the records before its last one are intact.
*/
func TestStorageTornBatch(t *testing.T) {
	dir := t.TempDir()
	want := keyspace{}

	s, _ := openTest(t, dir, Options{})
	write(t, s, want, testChanges[:1])

	batch := Record{Op: OpBatch, Batch: []Record{
		{Op: OpSet, Key: "b", Value: []byte("2")},
		{Op: OpSet, Key: "c", Value: []byte("3")},
	}}

	if err := s.Append(batch); err != nil {
		t.Fatal(err)
	}

	if err := s.Commit(); err != nil {
		t.Fatal(err)
	}

	closeTest(t, s)

	whole := maps.Clone(want)

	for _, r := range batch.Batch {
		whole.apply(r)
	}

	reload(t, dir, whole)

	path := filepath.Join(dir, journalName(1))
	info, err := os.Stat(path)

	if err != nil {
		t.Fatal(err)
	}

	if err := os.Truncate(path, info.Size()-1); err != nil {
		t.Fatal(err)
	}

	reload(t, dir, want)
}

func TestStorageCorruptMiddle(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, journalName(1))

	s, _ := openTest(t, dir, Options{})
	write(t, s, keyspace{}, testChanges)
	closeTest(t, s)

	data, err := os.ReadFile(path)

	if err != nil {
		t.Fatal(err)
	}

	data[magicSize+recordHeader+2] ^= 0xff // in the body of the first record

	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}

	_, err = Open(dir, Options{}, keyspace{}.apply)

	var ce *CorruptError

	if !errors.As(err, &ce) || ce.Torn {
		t.Fatalf("got %v, want a corrupt record that is not torn", err)
	}
}

func TestStorageCompact(t *testing.T) {
	dir := t.TempDir()
	want := keyspace{}

	s, _ := openTest(t, dir, Options{CompactSize: 1})
	write(t, s, want, testChanges)

	if !s.ShouldCompact() {
		t.Fatal("ShouldCompact is false for a journal past CompactSize")
	}

	if err := s.Compact(maps.Clone(want).records()); err != nil {
		t.Fatal(err)
	}

	if s.ShouldCompact() {
		t.Fatal("ShouldCompact is true right after a compaction")
	}

	write(t, s, want, []Record{{Op: OpDel, Key: "a"}})
	closeTest(t, s)

	wantFiles := []string{"LOCK", journalName(2), snapshotName(2)}

	if names := files(t, dir); !slices.Equal(names, wantFiles) {
		t.Fatalf("files: %v, want %v", names, wantFiles)
	}

	reload(t, dir, want)
}

/*
@TestStorageCrashBeforeSnapshot recovers from a crash after a compaction
started the next journal but before its snapshot got its name.
*/
func TestStorageCrashBeforeSnapshot(t *testing.T) {
	dir := t.TempDir()
	want := keyspace{}

	s, _ := openTest(t, dir, Options{})
	write(t, s, want, testChanges[:3])
	closeTest(t, s)

	makeJournal(t, dir, 2, testChanges[3:])

	for _, r := range testChanges[3:] {
		want.apply(r)
	}

	if err := os.WriteFile(filepath.Join(dir, snapshotName(2)+".tmp"), []byte("half"), 0o600); err != nil {
		t.Fatal(err)
	}

	reload(t, dir, want)

	wantFiles := []string{"LOCK", journalName(1), journalName(2)}

	if names := files(t, dir); !slices.Equal(names, wantFiles) {
		t.Fatalf("files: %v, want %v", names, wantFiles)
	}
}

/*
@TestStorageStaleJournal recovers from a crash after a snapshot was written but
before the journal it replaces was removed. Replaying that journal again on
top of the snapshot would delete a key.
*/
func TestStorageStaleJournal(t *testing.T) {
	dir := t.TempDir()
	want := keyspace{}

	s, _ := openTest(t, dir, Options{CompactSize: 1})
	write(t, s, want, testChanges)

	if err := s.Compact(maps.Clone(want).records()); err != nil {
		t.Fatal(err)
	}

	closeTest(t, s)

	makeJournal(t, dir, 1, []Record{{Op: OpDel, Key: "empty"}})
	reload(t, dir, want)

	if slices.Contains(files(t, dir), journalName(1)) {
		t.Fatal("the stale journal was not removed")
	}
}

func TestStorageMissingJournal(t *testing.T) {
	dir := t.TempDir()

	makeJournal(t, dir, 1, nil)
	makeJournal(t, dir, 3, nil)

	if _, err := Open(dir, Options{}, keyspace{}.apply); err == nil {
		t.Error("no error with journal 2 missing")
	}

	dir = t.TempDir()

	if _, err := writeSnapshot(filepath.Join(dir, snapshotName(2)), keyspace{}.records()); err != nil {
		t.Fatal(err)
	}

	if _, err := Open(dir, Options{}, keyspace{}.apply); err == nil {
		t.Error("no error for a snapshot without its journal")
	}
}
