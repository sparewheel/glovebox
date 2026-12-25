package protocol

import (
	"bytes"
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"
)

/*
collectionRequests are valid requests on collections. TestRequestRoundTrip
and FuzzDecodeRequest use them too.
*/
var collectionRequests = []Request{
	Type{Key: "k"},
	Scan{},
	Scan{Cursor: 7, Count: MaxScanCount, Match: "user:*", Kind: KindHash},
	HSet{Key: "h", Fields: []FieldValue{{"a", []byte("1")}, {"", []byte{}}}},
	HGet{Key: "h", Field: "a"},
	HGet{Key: "h", Field: ""},
	HDel{Key: "h", Fields: []string{"a", "b"}},
	HLen{Key: "h"},
	HGetAll{Key: "h"},
	HIncrBy{Key: "h", Field: "n", Delta: -5},
	Push{Key: "l", Values: [][]byte{[]byte("a"), {}}, Head: true},
	Push{Key: "l", Values: [][]byte{[]byte("b")}},
	Pop{Key: "l", Count: 1, Head: true},
	Pop{Key: "l", Count: math.MaxInt},
	LLen{Key: "l"},
	LRange{Key: "l", Start: 0, Stop: -1},
	LTrim{Key: "l", Start: math.MinInt64, Stop: math.MaxInt64},
	SAdd{Key: "s", Members: []string{"a", ""}},
	SRem{Key: "s", Members: []string{"a"}},
	SIsMember{Key: "s", Member: "a"},
	SCard{Key: "s"},
	SMembers{Key: "s"},
	ZAdd{Key: "z", Members: []ScoredMember{{"a", 1.5}, {"b", math.Inf(-1)}}},
	ZRem{Key: "z", Members: []string{"a"}},
	ZScore{Key: "z", Member: "a"},
	ZIncrBy{Key: "z", Member: "a", Delta: -0.25},
	ZCard{Key: "z"},
	ZRank{Key: "z", Member: "a"},
	ZRank{Key: "z", Member: "a", Rev: true},
	ZRange{Key: "z", Start: 0, Stop: -1, Rev: true},
	ZRangeByScore{Key: "z", Min: math.Inf(-1), Max: 10, MaxExclusive: true, Offset: 2, Count: 3},
	ZRangeByScore{Key: "z", Min: 1, Max: 1, MinExclusive: true, Rev: true},
}

/*
invalidCollectionRequests are added to TestInvalidRequests.
*/
var invalidCollectionRequests = []struct {
	name string
	req  Request
}{
	{"type without a key", Type{}},
	{"scan count over the limit", Scan{Count: MaxScanCount + 1}},
	{"negative scan count", Scan{Count: -1}},
	{"scan pattern too long", Scan{Match: strings.Repeat("*", MaxKey+1)}},
	{"unknown kind", Scan{Kind: "tree"}},
	{"hset without fields", HSet{Key: "h"}},
	{"field too long", HGet{Key: "h", Field: strings.Repeat("f", MaxKey+1)}},
	{"too many fields", HSet{Key: "h", Fields: make([]FieldValue, MaxArgs/2)}},
	{"values too large in all", Push{Key: "l", Values: [][]byte{make([]byte, MaxValue), {0}}}},
	{"push without values", Push{Key: "l", Head: true}},
	{"pop of nothing", Pop{Key: "l"}},
	{"negative pop count", Pop{Key: "l", Count: -1}},
	{"sadd without members", SAdd{Key: "s"}},
	{"member too long", ZRem{Key: "z", Members: []string{strings.Repeat("m", MaxKey+1)}}},
	{"zadd with NaN", ZAdd{Key: "z", Members: []ScoredMember{{"a", 1}, {"b", math.NaN()}}}},
	{"zincrby with NaN", ZIncrBy{Key: "z", Member: "a", Delta: math.NaN()}},
	{"NaN bound", ZRangeByScore{Key: "z", Min: math.NaN(), Max: 1}},
	{"negative offset", ZRangeByScore{Key: "z", Max: 1, Offset: -1}},
	{"lrange without a key", LRange{Stop: -1}},
}

func TestDecodeCollectionErrors(t *testing.T) {
	var flags Encoder

	flags.PutString("z")
	flags.PutInt(0)
	flags.PutInt(-1)
	flags.PutUint(1 << 5)

	tests := []struct {
		name    string
		op      Op
		payload []byte
	}{
		{"scan without arguments", OpScan, nil},
		{"field without a value", OpHSet, args("h", "a", "1", "b")},
		{"score that is not 8 bytes", OpZAdd, args("z", "a", "1")},
		{"zrank without flags", OpZRank, args("z", "a")},
		{"unknown flags", OpZRange, flags.Payload()},
		{"pop without a count", OpLPop, args("l")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := DecodeRequest(tt.op, tt.payload)
			wantStatus(t, err, StatusBadRequest)
		})
	}
}

func TestOpNames(t *testing.T) {
	for _, req := range collectionRequests {
		if name := req.Op().String(); strings.HasPrefix(name, "Op(") {
			t.Errorf("%T has no name: %s", req, name)
		}
	}

	seen := map[string]bool{}

	for op := range 256 {
		name := Op(op).String()

		if !strings.HasPrefix(name, "Op(") && seen[name] {
			t.Errorf("two commands are named %s", name)
		}

		seen[name] = true
	}

	if name := Op(200).String(); name != "Op(200)" {
		t.Errorf("an unknown command is named %s", name)
	}
}

func TestCollectionReplies(t *testing.T) {
	if kind, err := KindReply(KindZSet).Kind(); err != nil || kind != KindZSet {
		t.Errorf("kind: got %q, %v", kind, err)
	}

	for _, f := range []float64{0, -1.5, math.MaxFloat64, math.Inf(-1)} {
		if got, err := FloatReply(f).Float(); err != nil || got != f {
			t.Errorf("float %v: got %v, %v", f, got, err)
		}
	}

	values := [][]byte{[]byte("a"), {}, bytes.Repeat([]byte("v"), 300)}

	if got, err := ValuesReply(values).Values(); err != nil || !reflect.DeepEqual(got, values) {
		t.Errorf("values: got %q, %v", got, err)
	}

	items := []string{"a", "", "c"}

	if got, err := StringsReply(items).Strings(); err != nil || !reflect.DeepEqual(got, items) {
		t.Errorf("strings: got %q, %v", got, err)
	}

	pairs := []FieldValue{{"f", []byte("v")}, {"", []byte{}}}

	if got, err := PairsReply(pairs).Pairs(); err != nil || !reflect.DeepEqual(got, pairs) {
		t.Errorf("pairs: got %v, %v", got, err)
	}

	scored := []ScoredMember{{"a", 1}, {"b", math.Inf(-1)}}

	if got, err := ScoredReply(scored).Scored(); err != nil || !reflect.DeepEqual(got, scored) {
		t.Errorf("scored: got %v, %v", got, err)
	}

	if cursor, keys, err := ScanReply(42, items).Scan(); err != nil || cursor != 42 || !reflect.DeepEqual(keys, items) {
		t.Errorf("scan: got %d, %q, %v", cursor, keys, err)
	}

	if cursor, keys, err := ScanReply(0, nil).Scan(); err != nil || cursor != 0 || len(keys) != 0 {
		t.Errorf("the last scan: got %d, %q, %v", cursor, keys, err)
	}

	if got, err := ValuesReply(nil).Values(); err != nil || len(got) != 0 {
		t.Errorf("no values: got %q, %v", got, err)
	}
}

/*
@TestLongReply checks that a reply may hold more arguments than a request.
*/
func TestLongReply(t *testing.T) {
	items := make([]string, 3*MaxArgs)

	if got, err := StringsReply(items).Strings(); err != nil || len(got) != len(items) {
		t.Fatalf("got %d items, %v; want %d", len(got), err, len(items))
	}
}

func TestBrokenCollectionReplies(t *testing.T) {
	ok := func(payload []byte) Reply {
		return Reply{Status: StatusOK, Payload: payload}
	}

	if _, err := ok(args("f")).Pairs(); !errors.Is(err, ErrMalformed) {
		t.Errorf("a field without a value: got %v", err)
	}

	if _, err := ok(args("m", "1")).Scored(); !errors.Is(err, ErrMalformed) {
		t.Errorf("a score of one byte: got %v", err)
	}

	if _, _, err := ok(nil).Scan(); !errors.Is(err, ErrMalformed) {
		t.Errorf("a scan without a cursor: got %v", err)
	}

	if _, err := ok([]byte{5, 'a'}).Values(); !errors.Is(err, ErrMalformed) {
		t.Errorf("a broken value: got %v", err)
	}

	wrong := ErrorReply(&Error{Status: StatusWrongType, Message: "wrong type"})

	if _, err := wrong.Values(); err == nil || err.Error() != "wrong type" {
		t.Errorf("an error reply: got %v", err)
	}

	_, err := wrong.Scored()
	wantStatus(t, err, StatusWrongType)

	if name := StatusWrongType.String(); name != "WRONG_TYPE" {
		t.Errorf("StatusWrongType is named %s", name)
	}
}
