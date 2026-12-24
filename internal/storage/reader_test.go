package storage

import (
	"bytes"
	"errors"
	"testing"
)

func asCorrupt(t *testing.T, err error) *CorruptError {
	t.Helper()

	var ce *CorruptError

	if !errors.As(err, &ce) {
		t.Fatalf("got error %v, want a *CorruptError", err)
	}

	return ce
}

func TestReaderHeader(t *testing.T) {
	recs, err := readFile([]byte(journalMagic), journalMagic)

	if err != nil || len(recs) != 0 {
		t.Fatalf("header only: got %v, %v", recs, err)
	}

	tests := []struct {
		name string
		data []byte
		torn bool
	}{
		{"empty file", nil, true},
		{"header cut short", []byte(journalMagic[:5]), true},
		{"another kind of file", []byte(snapshotMagic), false},
	}

	for _, tt := range tests {
		_, err := readFile(tt.data, journalMagic)
		ce := asCorrupt(t, err)

		if ce.Torn != tt.torn || ce.Offset != 0 {
			t.Errorf("%s: got %v", tt.name, ce)
		}
	}
}

/*
@TestReaderCutAtEveryByte cuts the file at every byte, as a crash in the middle
of a write can. Every complete record must be read, and the cut must be
reported as torn at the start of the incomplete record.
*/
func TestReaderCutAtEveryByte(t *testing.T) {
	data, starts := encodeFile(t, journalMagic, testRecords)

	for cut := magicSize; cut < len(data); cut++ {
		n := 0 // records that end before the cut

		for n+1 < len(starts) && starts[n+1] <= cut {
			n++
		}

		recs, err := readFile(data[:cut], journalMagic)

		if !equalRecords(recs, testRecords[:n]) {
			t.Fatalf("cut at %d: got %d records, want %d", cut, len(recs), n)
		}

		if cut == starts[n] {
			if err != nil {
				t.Fatalf("cut at %d, between records: %v", cut, err)
			}

			continue
		}

		if ce := asCorrupt(t, err); !ce.Torn || ce.Offset != int64(starts[n]) {
			t.Fatalf("cut at %d: got %v, want torn at %d", cut, ce, starts[n])
		}
	}
}

/*
@TestReaderFlipEveryByte damages one byte at a time. Reading must stop at the
damaged record and return every record before it. Damage is torn only in the
last record: a damaged record in the middle must not be cut away silently. A
damaged length field is the exception, since a length that runs past the end
of the file looks exactly like a record cut short.
*/
func TestReaderFlipEveryByte(t *testing.T) {
	data, starts := encodeFile(t, journalMagic, testRecords)
	last := len(starts) - 1

	for i := magicSize; i < len(data); i++ {
		k := last // the record that holds byte i

		for starts[k] > i {
			k--
		}

		bad := bytes.Clone(data)
		bad[i] ^= 0xff

		recs, err := readFile(bad, journalMagic)

		if !equalRecords(recs, testRecords[:k]) {
			t.Fatalf("byte %d: got %d records, want %d", i, len(recs), k)
		}

		ce := asCorrupt(t, err)

		if ce.Offset != int64(starts[k]) {
			t.Fatalf("byte %d: got %v, want offset %d", i, ce, starts[k])
		}

		inLength := i < starts[k]+4

		if !inLength && ce.Torn != (k == last) {
			t.Fatalf("byte %d of record %d of %d: got %v", i, k, len(starts), ce)
		}
	}
}

func TestReaderZeroTail(t *testing.T) {
	data, _ := encodeFile(t, journalMagic, testRecords)
	padded := append(bytes.Clone(data), make([]byte, 4096)...)

	recs, err := readFile(padded, journalMagic)

	if !equalRecords(recs, testRecords) {
		t.Fatalf("zero tail: got %d records, want %d", len(recs), len(testRecords))
	}

	if ce := asCorrupt(t, err); !ce.Torn || ce.Offset != int64(len(data)) {
		t.Fatalf("zero tail: got %v, want torn at %d", ce, len(data))
	}

	padded[len(padded)-1] = 1

	_, err = readFile(padded, journalMagic)

	if ce := asCorrupt(t, err); ce.Torn || ce.Offset != int64(len(data)) {
		t.Fatalf("zeros then data: got %v, want corrupt at %d", ce, len(data))
	}
}

/*
@FuzzReader feeds arbitrary files to the reader. It must not panic, must fail
only with a *CorruptError, and cutting the file at the reported offset must
leave a file that reads cleanly with the same records: recovery relies on that.
*/
func FuzzReader(f *testing.F) {
	data, _ := encodeFile(f, journalMagic, testRecords)

	f.Add(data)
	f.Add(append(bytes.Clone(data), 0, 0, 0, 0, 0, 0, 0, 0, 0))

	f.Fuzz(func(t *testing.T, data []byte) {
		recs, err := readFile(data, journalMagic)

		if err == nil {
			return
		}

		ce := asCorrupt(t, err)

		if ce.Offset < magicSize {
			return
		}

		again, err := readFile(data[:ce.Offset], journalMagic)

		if err != nil {
			t.Fatalf("after cutting at %d: %v", ce.Offset, err)
		}

		if !equalRecords(again, recs) {
			t.Fatalf("after cutting at %d: got %d records, want %d", ce.Offset, len(again), len(recs))
		}
	})
}
