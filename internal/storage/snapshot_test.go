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

func TestSnapshotOnlySets(t *testing.T) {
	path := filepath.Join(t.TempDir(), snapshotName(1))

	if _, err := writeSnapshot(path, slices.Values(testChanges)); err == nil {
		t.Fatal("no error for a Del record")
	}

	for _, p := range []string{path, path + ".tmp"} {
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s after a failed write: %v", p, err)
		}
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
