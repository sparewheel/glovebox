package storage

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestSnapshotRoundTrip(t *testing.T) {
	want := keyspace{}

	for _, r := range testChanges[:3] {
		want.apply(r)
	}

	path := filepath.Join(t.TempDir(), snapshotName(1))
	size, err := writeSnapshot(path, want.records())

	if err != nil {
		t.Fatal(err)
	}

	got := keyspace{}
	n, err := readSnapshot(path, got.apply)

	if err != nil {
		t.Fatal(err)
	}

	if n != size {
		t.Fatalf("read %d bytes, wrote %d", n, size)
	}

	if !got.equal(want) {
		t.Fatalf("got %v, want %v", got, want)
	}

	if _, err := os.Stat(path + ".tmp"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("temporary file: %v", err)
	}
}

func TestSnapshotOnlyCreations(t *testing.T) {
	// Both lists hold a removal: Del in one, HDel in the other.
	for _, recs := range [][]Record{testChanges, collectionRecords} {
		path := filepath.Join(t.TempDir(), snapshotName(1))

		if _, err := writeSnapshot(path, slices.Values(recs)); err == nil {
			t.Fatalf("no error for %v", recs)
		}

		for _, p := range []string{path, path + ".tmp"} {
			if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("%s after a failed write: %v", p, err)
			}
		}
	}
}

func TestSnapshotCollections(t *testing.T) {
	want := []Record{
		{Op: OpSet, Key: "s", Value: []byte("v"), ExpireAt: 1_800_000_000_000},
		{Op: OpHSet, Key: "h", Field: "f", Value: []byte("v")},
		{Op: OpExpireAt, Key: "h", ExpireAt: 1_800_000_000_000},
		{Op: OpRPush, Key: "l", Value: []byte("a")},
		{Op: OpRPush, Key: "l", Value: []byte("b")},
		{Op: OpSAdd, Key: "set", Field: "m"},
		{Op: OpZAdd, Key: "z", Field: "m", Score: 1.5},
	}

	path := filepath.Join(t.TempDir(), snapshotName(1))

	if _, err := writeSnapshot(path, slices.Values(want)); err != nil {
		t.Fatal(err)
	}

	var got []Record

	_, err := readSnapshot(path, func(rec Record) error {
		got = append(got, rec)

		return nil
	})

	if err != nil {
		t.Fatal(err)
	}

	if !equalRecords(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestSnapshotDamaged(t *testing.T) {
	sets := testChanges[:3]

	tests := []struct {
		name string
		recs []Record
	}{
		{"no end record", sets},
		{"wrong count", append(slices.Clone(sets), Record{Op: OpEnd, Count: 2})},
		{"record after the end", append(slices.Clone(sets), Record{Op: OpEnd, Count: 3}, sets[0])},
		{"not a Set record", []Record{{Op: OpDel, Key: "a"}, {Op: OpEnd, Count: 1}}},
		{"a removal", []Record{{Op: OpHSet, Key: "h", Field: "f"}, {Op: OpHDel, Key: "h", Field: "f"}, {Op: OpEnd, Count: 2}}},
	}

	for _, tt := range tests {
		data, _ := encodeFile(t, snapshotMagic, tt.recs)
		path := filepath.Join(t.TempDir(), snapshotName(1))

		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}

		if _, err := readSnapshot(path, keyspace{}.apply); err == nil {
			t.Errorf("%s: no error", tt.name)
		}
	}
}
