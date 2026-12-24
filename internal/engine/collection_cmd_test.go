package engine

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sparewheel/glovebox/internal/storage"
)

func bytesOf(vs ...string) [][]byte {
	out := make([][]byte, len(vs))

	for i, v := range vs {
		out[i] = []byte(v)
	}

	return out
}

func joinValues(vs [][]byte) string {
	return string(bytes.Join(vs, []byte(",")))
}

func showScored(ms []ScoredMember) string {
	parts := make([]string, len(ms))

	for i, m := range ms {
		parts[i] = fmt.Sprintf("%s=%g", m.Member, m.Score)
	}

	return strings.Join(parts, ",")
}

func TestClampRange(t *testing.T) {
	tests := []struct {
		start, stop int64
		n           int
		lo, hi      int
		ok          bool
	}{
		{0, -1, 5, 0, 4, true},
		{1, 2, 5, 1, 2, true},
		{-2, -1, 5, 3, 4, true},
		{-100, 100, 5, 0, 4, true},
		{-1, -1, 1, 0, 0, true},
		{math.MinInt64, math.MaxInt64, 3, 0, 2, true},
		{3, 1, 5, 0, 0, false},
		{5, 10, 5, 0, 0, false},
		{0, -1, 0, 0, 0, false},
		{0, -6, 5, 0, 0, false},
	}

	for _, tt := range tests {
		lo, hi, ok := clampRange(tt.start, tt.stop, tt.n)

		if lo != tt.lo || hi != tt.hi || ok != tt.ok {
			t.Errorf("clampRange(%d, %d, %d) = %d, %d, %v; want %d, %d, %v",
				tt.start, tt.stop, tt.n, lo, hi, ok, tt.lo, tt.hi, tt.ok)
		}
	}
}

func TestHashCommands(t *testing.T) {
	s := NewStore()

	r := hsetCmd{key: "h", fields: []FieldValue{{"a", []byte("1")}, {"b", []byte("2")}, {"a", []byte("3")}}}.apply(s, now)

	if r.err != nil || r.count != 2 {
		t.Fatalf("HSET: %d new, %v; want 2", r.count, r.err)
	}

	if r := (hgetCmd{key: "h", field: "a"}).apply(s, now); !r.found || string(r.value) != "3" {
		t.Fatalf("HGET a: %q, %v; want 3", r.value, r.found)
	}

	if r := (hgetCmd{key: "h", field: "x"}).apply(s, now); r.found || r.err != nil {
		t.Fatalf("HGET of a missing field: %v, %v", r.found, r.err)
	}

	if r := (hincrCmd{key: "h", field: "n", delta: 5}).apply(s, now); r.err != nil || r.number != 5 {
		t.Fatalf("HINCRBY of a new field: %d, %v", r.number, r.err)
	}

	if r := (hincrCmd{key: "new", field: "n", delta: -2}).apply(s, now); r.err != nil || r.number != -2 {
		t.Fatalf("HINCRBY of a new key: %d, %v", r.number, r.err)
	}

	s.HSet("h", "max", []byte("9223372036854775807"), now)
	s.HSet("h", "text", []byte("x"), now)

	for field, want := range map[string]error{"b": nil, "max": ErrOverflow, "text": ErrNotInteger} {
		if r := (hincrCmd{key: "h", field: field, delta: 1}).apply(s, now); !errors.Is(r.err, want) {
			t.Errorf("HINCRBY %s: got %v, want %v", field, r.err, want)
		}
	}

	r = hgetallCmd{key: "h"}.apply(s, now)
	slices.SortFunc(r.pairs, func(a, b FieldValue) int { return strings.Compare(a.Field, b.Field) })

	var all []string

	for _, p := range r.pairs {
		all = append(all, p.Field+"="+string(p.Value))
	}

	if got := strings.Join(all, ","); got != "a=3,b=3,max=9223372036854775807,n=5,text=x" {
		t.Fatalf("HGETALL: %s", got)
	}

	if r := (hdelCmd{key: "h", fields: []string{"a", "a", "x"}}).apply(s, now); r.count != 1 {
		t.Fatalf("HDEL removed %d, want 1", r.count)
	}

	if r := (lenCmd[*hash]{key: "h"}).apply(s, now); r.count != 4 {
		t.Fatalf("HLEN: %d, want 4", r.count)
	}

	if r := (lenCmd[*hash]{key: "missing"}).apply(s, now); r.count != 0 || r.err != nil {
		t.Fatalf("HLEN of a missing key: %d, %v", r.count, r.err)
	}
}

func TestListCommands(t *testing.T) {
	s := NewStore()

	if r := (pushCmd{key: "l", values: bytesOf("a", "b", "c")}).apply(s, now); r.count != 3 {
		t.Fatalf("RPUSH: length %d, want 3", r.count)
	}

	// LPUSH x y pushes x first, so y ends up at the head.
	if r := (pushCmd{key: "l", values: bytesOf("x", "y"), head: true}).apply(s, now); r.count != 5 {
		t.Fatalf("LPUSH: length %d, want 5", r.count)
	}

	for _, tt := range []struct {
		start, stop int64
		want        string
	}{
		{0, -1, "y,x,a,b,c"},
		{-2, -1, "b,c"},
		{1, 1, "x"},
		{3, 1, ""},
	} {
		if r := (lrangeCmd{key: "l", start: tt.start, stop: tt.stop}).apply(s, now); joinValues(r.values) != tt.want {
			t.Errorf("LRANGE %d %d: %q, want %q", tt.start, tt.stop, joinValues(r.values), tt.want)
		}
	}

	ltrimCmd{key: "l", start: 1, stop: -2}.apply(s, now)

	if r := (lrangeCmd{key: "l", start: 0, stop: -1}).apply(s, now); joinValues(r.values) != "x,a,b" {
		t.Fatalf("after LTRIM 1 -2: %q, want x,a,b", joinValues(r.values))
	}

	if r := (popCmd{key: "l", count: 2, head: true}).apply(s, now); joinValues(r.values) != "x,a" {
		t.Fatalf("LPOP 2: %q, want x,a", joinValues(r.values))
	}

	if r := (popCmd{key: "l", count: 5}).apply(s, now); joinValues(r.values) != "b" {
		t.Fatalf("RPOP 5: %q, want b", joinValues(r.values))
	}

	if s.Exists("l", now) {
		t.Fatal("the emptied list is still there")
	}

	s.Push("t", []byte("1"), false, now)
	ltrimCmd{key: "t", start: 5, stop: 10}.apply(s, now)

	if s.Exists("t", now) {
		t.Fatal("LTRIM to an empty range left the key")
	}

	if r := (lrangeCmd{key: "missing", start: 0, stop: -1}).apply(s, now); r.err != nil || len(r.values) != 0 {
		t.Fatalf("LRANGE of a missing key: %q, %v", r.values, r.err)
	}
}

func TestSetCommands(t *testing.T) {
	s := NewStore()

	if r := (saddCmd{key: "s", members: []string{"a", "b", "a"}}).apply(s, now); r.count != 2 {
		t.Fatalf("SADD: %d new, want 2", r.count)
	}

	if r := (sismemberCmd{key: "s", member: "b"}).apply(s, now); !r.found {
		t.Fatal("SISMEMBER b: false")
	}

	if r := (sismemberCmd{key: "s", member: "c"}).apply(s, now); r.found {
		t.Fatal("SISMEMBER c: true")
	}

	r := smembersCmd{key: "s"}.apply(s, now)
	slices.Sort(r.keys)

	if !slices.Equal(r.keys, []string{"a", "b"}) {
		t.Fatalf("SMEMBERS: %v", r.keys)
	}

	if r := (sremCmd{key: "s", members: []string{"a", "c"}}).apply(s, now); r.count != 1 {
		t.Fatalf("SREM removed %d, want 1", r.count)
	}

	if r := (lenCmd[*set]{key: "s"}).apply(s, now); r.count != 1 {
		t.Fatalf("SCARD: %d, want 1", r.count)
	}
}

func TestZsetCommands(t *testing.T) {
	s := NewStore()

	r := zaddCmd{key: "z", members: []ScoredMember{{"a", 1}, {"b", 2}, {"c", 3}}}.apply(s, now)

	if r.count != 3 {
		t.Fatalf("ZADD: %d new, want 3", r.count)
	}

	if r := (zaddCmd{key: "z", members: []ScoredMember{{"b", 5}}}).apply(s, now); r.count != 0 {
		t.Fatalf("ZADD of a new score: %d new, want 0", r.count)
	}

	if r := (zincrCmd{key: "z", member: "a", delta: 10}).apply(s, now); r.score != 11 {
		t.Fatalf("ZINCRBY: %v, want 11", r.score)
	}

	// Now c=3, b=5, a=11.
	if r := (zscoreCmd{key: "z", member: "b"}).apply(s, now); !r.found || r.score != 5 {
		t.Fatalf("ZSCORE b: %v, %v", r.score, r.found)
	}

	if r := (zrankCmd{key: "z", member: "c"}).apply(s, now); !r.found || r.count != 0 {
		t.Fatalf("ZRANK c: %d, %v; want 0", r.count, r.found)
	}

	if r := (zrankCmd{key: "z", member: "c", rev: true}).apply(s, now); !r.found || r.count != 2 {
		t.Fatalf("ZRANK c rev: %d, %v; want 2", r.count, r.found)
	}

	if r := (zrankCmd{key: "z", member: "x"}).apply(s, now); r.found {
		t.Fatal("ZRANK of a missing member found it")
	}

	for _, tt := range []struct {
		cmd  command
		want string
	}{
		{zrangeCmd{key: "z", start: 0, stop: -1}, "c=3,b=5,a=11"},
		{zrangeCmd{key: "z", start: 0, stop: 0, rev: true}, "a=11"},
		{zrangeCmd{key: "z", start: -2, stop: -1, rev: true}, "b=5,c=3"},
		{zrangeByScoreCmd{key: "z", r: ScoreRange{Min: 3, Max: 11}}, "c=3,b=5,a=11"},
		{zrangeByScoreCmd{key: "z", r: ScoreRange{Min: 3, Max: 11, MinExclusive: true, MaxExclusive: true}}, "b=5"},
		{zrangeByScoreCmd{key: "z", r: ScoreRange{Min: math.Inf(-1), Max: math.Inf(1)}, rev: true}, "a=11,b=5,c=3"},
		{zrangeByScoreCmd{key: "z", r: ScoreRange{Min: 0, Max: 100}, offset: 1, count: 1}, "b=5"},
		{zrangeByScoreCmd{key: "z", r: ScoreRange{Min: 0, Max: 100}, offset: 5}, ""},
	} {
		if got := showScored(tt.cmd.apply(s, now).members); got != tt.want {
			t.Errorf("%+v: %s, want %s", tt.cmd, got, tt.want)
		}
	}

	// A NaN anywhere in ZADD changes nothing.
	if r := (zaddCmd{key: "z", members: []ScoredMember{{"d", 1}, {"e", math.NaN()}}}).apply(s, now); !errors.Is(r.err, ErrNaN) {
		t.Fatalf("ZADD with NaN: %v", r.err)
	}

	s.ZAdd("z", "inf", math.Inf(1), now)

	if r := (zincrCmd{key: "z", member: "inf", delta: math.Inf(-1)}).apply(s, now); !errors.Is(r.err, ErrNaN) {
		t.Fatalf("ZINCRBY to NaN: %v", r.err)
	}

	if r := (lenCmd[*zset]{key: "z"}).apply(s, now); r.count != 4 {
		t.Fatalf("ZCARD: %d, want 4: a, b, c and inf", r.count)
	}

	if r := (zremCmd{key: "z", members: []string{"a", "inf", "x"}}).apply(s, now); r.count != 2 {
		t.Fatalf("ZREM removed %d, want 2", r.count)
	}
}

func TestCollectionCommandsWrongType(t *testing.T) {
	s := NewStore()
	s.Set("k", []byte("x"), 0)

	for _, cmd := range []command{
		lenCmd[*hash]{key: "k"},
		hsetCmd{key: "k", fields: []FieldValue{{"f", nil}}},
		hgetCmd{key: "k", field: "f"},
		hdelCmd{key: "k", fields: []string{"f"}},
		hgetallCmd{key: "k"},
		hincrCmd{key: "k", field: "f", delta: 1},
		lenCmd[*list]{key: "k"},
		pushCmd{key: "k", values: bytesOf("v")},
		popCmd{key: "k", count: 1},
		lrangeCmd{key: "k", start: 0, stop: -1},
		ltrimCmd{key: "k", start: 0, stop: -1},
		lenCmd[*set]{key: "k"},
		saddCmd{key: "k", members: []string{"m"}},
		sremCmd{key: "k", members: []string{"m"}},
		sismemberCmd{key: "k", member: "m"},
		smembersCmd{key: "k"},
		lenCmd[*zset]{key: "k"},
		zaddCmd{key: "k", members: []ScoredMember{{"m", 1}}},
		zremCmd{key: "k", members: []string{"m"}},
		zscoreCmd{key: "k", member: "m"},
		zincrCmd{key: "k", member: "m", delta: 1},
		zrankCmd{key: "k", member: "m"},
		zrangeCmd{key: "k", start: 0, stop: -1},
		zrangeByScoreCmd{key: "k", r: ScoreRange{Max: 1}},
	} {
		if r := cmd.apply(s, now); !errors.Is(r.err, ErrWrongType) {
			t.Errorf("%T: got %v, want ErrWrongType", cmd, r.err)
		}
	}

	s.HSet("h", "f", nil, now)

	for _, cmd := range []command{getCmd{key: "h"}, incrCmd{key: "h", delta: 1}} {
		if r := cmd.apply(s, now); !errors.Is(r.err, ErrWrongType) {
			t.Errorf("%T on a hash: got %v, want ErrWrongType", cmd, r.err)
		}
	}

	if value, _, _ := s.Get("k", now); string(value) != "x" {
		t.Fatalf("the string changed to %q", value)
	}
}

/*
@TestReplyTooLarge fills a list with one shared megabyte, so the test needs
little memory for a reply of more than MaxReply.
*/
func TestReplyTooLarge(t *testing.T) {
	s := NewStore()
	mb := make([]byte, 1<<20)
	n := MaxReply>>20 + 1

	for range n {
		s.Push("l", mb, false, now)
	}

	if r := (lrangeCmd{key: "l", start: 0, stop: -1}).apply(s, now); !errors.Is(r.err, ErrReplyTooLarge) {
		t.Fatalf("LRANGE of everything: %v", r.err)
	}

	if r := (popCmd{key: "l", count: n}).apply(s, now); !errors.Is(r.err, ErrReplyTooLarge) {
		t.Fatalf("RPOP of everything: %v", r.err)
	}

	if r := (lenCmd[*list]{key: "l"}).apply(s, now); r.count != n {
		t.Fatalf("a POP that failed took values: %d left of %d", r.count, n)
	}

	if r := (lrangeCmd{key: "l", start: 0, stop: 9}).apply(s, now); r.err != nil || len(r.values) != 10 {
		t.Fatalf("LRANGE of 10: %d values, %v", len(r.values), r.err)
	}
}

func TestEngineScanBadPattern(t *testing.T) {
	e := New(NewStore())
	defer e.Close()

	if _, _, err := e.Scan(t.Context(), 0, 10, ScanFilter{Match: "[abc"}); !errors.Is(err, ErrBadPattern) {
		t.Fatalf("got %v, want ErrBadPattern", err)
	}
}

/*
@TestEngineCollectionsRestart writes every kind of collection through the
engine with a tiny CompactSize, so that snapshots are written while the
collections change, and checks them after a restart.
*/
func TestEngineCollectionsRestart(t *testing.T) {
	dir := t.TempDir()
	opts := storage.Options{Sync: storage.SyncNo, CompactSize: 4 << 10}
	ctx := t.Context()

	e := openEngine(t, dir, opts)

	check := func(err error) {
		t.Helper()

		if err != nil {
			t.Fatal(err)
		}
	}

	for i := range 400 {
		v := fmt.Sprint(i)

		check(second(e.HSet(ctx, "h", FieldValue{Field: v, Value: []byte(v)})))
		check(second(e.Push(ctx, "l", false, []byte(v))))
		check(second(e.SAdd(ctx, "s", v)))
		check(second(e.ZAdd(ctx, "z", ScoredMember{Member: v, Score: float64(i)})))

		if i%2 == 1 {
			check(second(e.HDel(ctx, "h", v)))
			check(second(e.Pop(ctx, "l", true, 1)))
			check(second(e.SRem(ctx, "s", v)))
			check(second(e.ZRem(ctx, "z", v)))
		}
	}

	check(second(e.Expire(ctx, "h", time.Hour)))
	e.Close()

	e = openEngine(t, dir, opts)
	defer e.Close()

	for name, call := range map[string]func() (int, error){
		"HLEN":  func() (int, error) { return e.HLen(ctx, "h") },
		"LLEN":  func() (int, error) { return e.LLen(ctx, "l") },
		"SCARD": func() (int, error) { return e.SCard(ctx, "s") },
		"ZCARD": func() (int, error) { return e.ZCard(ctx, "z") },
	} {
		if n, err := call(); err != nil || n != 200 {
			t.Errorf("%s: %d, %v; want 200", name, n, err)
		}
	}

	// The list lost one value from its head for every odd i: 200 to 399 are left.
	if got, err := e.LRange(ctx, "l", 0, 1); err != nil || joinValues(got) != "200,201" {
		t.Errorf("LRANGE: %q, %v; want 200,201", got, err)
	}

	if got, err := e.ZRange(ctx, "z", 0, 1, true); err != nil || showScored(got) != "398=398,396=396" {
		t.Errorf("ZRANGE rev: %s, %v", showScored(got), err)
	}

	if value, ok, err := e.HGet(ctx, "h", "10"); err != nil || !ok || string(value) != "10" {
		t.Errorf("HGET 10: %q, %v, %v", value, ok, err)
	}

	if ttl, ok, err := e.TTL(ctx, "h"); err != nil || !ok || ttl <= 0 || ttl > time.Hour {
		t.Errorf("TTL of h: %v, %v, %v", ttl, ok, err)
	}

	if kind, ok, err := e.Type(ctx, "z"); err != nil || !ok || kind != KindZSet {
		t.Errorf("TYPE z: %v, %v, %v", kind, ok, err)
	}

	keys, cursor, err := e.Scan(ctx, 0, math.MaxInt, ScanFilter{})
	slices.Sort(keys)

	if err != nil || cursor != 0 || !slices.Equal(keys, []string{"h", "l", "s", "z"}) {
		t.Errorf("SCAN: %v, %d, %v", keys, cursor, err)
	}
}
