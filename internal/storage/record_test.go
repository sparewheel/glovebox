package storage

import (
	"bytes"
	"errors"
	"io"
	"slices"
	"testing"
)

var testRecords = []Record{
	{Op: OpSet, Key: "a", Value: []byte("hello")},
	{Op: OpSet, Key: "session", Value: bytes.Repeat([]byte{'x'}, 300), ExpireAt: 1_800_000_000_000},
	{Op: OpSet, Key: "empty"},
	{Op: OpExpireAt, Key: "a", ExpireAt: 1_800_000_000_000},
	{Op: OpDel, Key: "session"},
	{Op: OpEnd, Count: 2},
}

/*
@encodeFile builds a file from magic and recs.
It also returns the offset where each record starts.
*/
func encodeFile(tb testing.TB, magic string, recs []Record) ([]byte, []int) {
	tb.Helper()

	data := []byte(magic)
	starts := make([]int, 0, len(recs))

	for _, r := range recs {
		starts = append(starts, len(data))

		var err error

		data, err = appendRecord(data, r)

		if err != nil {
			tb.Fatal(err)
		}
	}

	return data, starts
}

/*
@readFile reads all records of data. The error is the one that stopped reading,
nil at a clean end.
*/
func readFile(data []byte, magic string) ([]Record, error) {
	rd, err := newReader(bytes.NewReader(data), int64(len(data)), magic)

	if err != nil {
		return nil, err
	}

	var recs []Record

	for {
		rec, err := rd.next()

		if err == io.EOF {
			return recs, nil
		}

		if err != nil {
			return recs, err
		}

		recs = append(recs, rec)
	}
}

func equalRecords(a, b []Record) bool {
	return slices.EqualFunc(a, b, func(x, y Record) bool {
		return x.Op == y.Op &&
			x.Key == y.Key &&
			bytes.Equal(x.Value, y.Value) &&
			x.ExpireAt == y.ExpireAt &&
			x.Count == y.Count
	})
}

func TestRecordRoundTrip(t *testing.T) {
	data, _ := encodeFile(t, journalMagic, testRecords)

	recs, err := readFile(data, journalMagic)

	if err != nil {
		t.Fatal(err)
	}

	if !equalRecords(recs, testRecords) {
		t.Fatalf("got %v, want %v", recs, testRecords)
	}
}

func TestAppendRecordUnknownOp(t *testing.T) {
	buf, err := appendRecord([]byte("x"), Record{Op: 99})

	if err == nil {
		t.Fatal("no error for an unknown op")
	}

	if string(buf) != "x" {
		t.Fatalf("buf changed to %q", buf)
	}
}

func TestDecodeBodyErrors(t *testing.T) {
	tests := []struct {
		name string
		body []byte
	}{
		{"empty", nil},
		{"unknown op", []byte{99}},
		{"key cut short", []byte{byte(OpDel), 5, 'a'}},
		{"no expireAt", []byte{byte(OpExpireAt), 1, 'a'}},
		{"extra bytes", []byte{byte(OpDel), 1, 'a', 'x'}},
		{"bad uvarint", []byte{byte(OpDel), 0x80}},
	}

	for _, tt := range tests {
		if _, err := decodeBody(tt.body); !errors.Is(err, errMalformed) {
			t.Errorf("%s: got %v, want errMalformed", tt.name, err)
		}
	}
}

/*
@FuzzDecodeBody checks that any body either fails to decode or survives
encoding and decoding again unchanged.
*/
func FuzzDecodeBody(f *testing.F) {
	for _, r := range testRecords {
		buf, err := appendRecord(nil, r)

		if err != nil {
			f.Fatal(err)
		}

		f.Add(buf[recordHeader:])
	}

	f.Fuzz(func(t *testing.T, body []byte) {
		rec, err := decodeBody(body)

		if err != nil {
			return
		}

		buf, err := appendRecord(nil, rec)

		if err != nil {
			t.Fatalf("encoding a decoded record: %v", err)
		}

		again, err := decodeBody(buf[recordHeader:])

		if err != nil {
			t.Fatalf("decoding an encoded record: %v", err)
		}

		if !equalRecords([]Record{rec}, []Record{again}) {
			t.Fatalf("got %v after a round trip, want %v", again, rec)
		}
	})
}
