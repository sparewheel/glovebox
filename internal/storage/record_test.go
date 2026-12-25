package storage

import (
	"bytes"
	"errors"
	"io"
	"math"
	"slices"
	"strings"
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

var collectionRecords = []Record{
	{Op: OpHSet, Key: "user:1", Field: "name", Value: []byte("Ann")},
	{Op: OpHSet, Key: "user:1", Field: "empty"},
	{Op: OpHDel, Key: "user:1", Field: "name"},
	{Op: OpLPush, Key: "queue", Value: []byte("first")},
	{Op: OpRPush, Key: "queue", Value: []byte("last")},
	{Op: OpLPop, Key: "queue", Count: 1},
	{Op: OpRPop, Key: "queue", Count: 1},
	{Op: OpSAdd, Key: "tags", Field: "go"},
	{Op: OpSRem, Key: "tags", Field: "go"},
	{Op: OpZAdd, Key: "board", Field: "ann", Score: -2.5},
	{Op: OpZAdd, Key: "board", Field: "bob", Score: math.Inf(1)},
	{Op: OpZRem, Key: "board", Field: "ann"},
}

var batchRecords = []Record{
	{Op: OpBatch, Batch: []Record{
		{Op: OpSet, Key: "a", Value: []byte("1")},
		{Op: OpHSet, Key: "h", Field: "f", Value: []byte("v")},
		{Op: OpDel, Key: "b"},
	}},
	{Op: OpBatch},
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
			x.Field == y.Field &&
			bytes.Equal(x.Value, y.Value) &&
			x.ExpireAt == y.ExpireAt &&
			x.Count == y.Count &&
			math.Float64bits(x.Score) == math.Float64bits(y.Score) &&
			equalRecords(x.Batch, y.Batch)
	})
}

func TestRecordRoundTrip(t *testing.T) {
	all := slices.Concat(testRecords, collectionRecords, batchRecords)
	data, _ := encodeFile(t, journalMagic, all)

	recs, err := readFile(data, journalMagic)

	if err != nil {
		t.Fatal(err)
	}

	if !equalRecords(recs, all) {
		t.Fatalf("got %v, want %v", recs, all)
	}
}

func TestOpString(t *testing.T) {
	for op := Op(0); op < 20; op++ {
		_, known := layout(op)

		if got := op.String(); known == strings.HasPrefix(got, "Op(") {
			t.Errorf("op %d is named %q", op, got)
		}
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
		{"op 0", []byte{0}},
		{"no field", []byte{byte(OpHDel), 1, 'a'}},
		{"no count", []byte{byte(OpLPop), 1, 'a'}},
		{"score cut short", []byte{byte(OpZAdd), 1, 'a', 1, 'm', 0, 0, 0}},
	}

	for _, tt := range tests {
		if _, err := decodeBody(tt.body); !errors.Is(err, errMalformed) {
			t.Errorf("%s: got %v, want errMalformed", tt.name, err)
		}
	}
}

func TestBatchRecordErrors(t *testing.T) {
	for _, inner := range []Record{{Op: OpBatch}, {Op: OpEnd, Count: 1}} {
		buf, err := appendRecord([]byte("x"), Record{Op: OpBatch, Batch: []Record{testRecords[0], inner}})

		if err == nil || string(buf) != "x" {
			t.Errorf("a %s record inside a batch: got %v, buf %q", inner.Op, err, buf)
		}
	}

	encode := func(r Record) []byte {
		buf, err := appendRecord(nil, r)

		if err != nil {
			t.Fatal(err)
		}

		return buf
	}

	set := encode(testRecords[0])
	broken := slices.Clone(set)
	broken[len(broken)-1] ^= 1

	inners := map[string][]byte{
		"cut short":      set[:len(set)-1],
		"header cut":     set[:5],
		"bad checksum":   broken,
		"empty record":   make([]byte, recordHeader),
		"an end inside":  encode(Record{Op: OpEnd, Count: 1}),
		"a batch inside": encode(Record{Op: OpBatch}),
	}

	for name, inner := range inners {
		body := append([]byte{byte(OpBatch)}, inner...)

		if _, err := decodeBody(body); !errors.Is(err, errMalformed) {
			t.Errorf("%s: got %v, want errMalformed", name, err)
		}
	}
}

/*
@FuzzDecodeBody checks that any body either fails to decode or survives
encoding and decoding again unchanged.
*/
func FuzzDecodeBody(f *testing.F) {
	for _, r := range slices.Concat(testRecords, collectionRecords, batchRecords) {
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
