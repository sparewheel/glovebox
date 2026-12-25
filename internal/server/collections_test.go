package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/sparewheel/glovebox/client"
	"github.com/sparewheel/glovebox/internal/engine"
	"github.com/sparewheel/glovebox/protocol"
)

func joined(values [][]byte) string {
	return string(bytes.Join(values, []byte(",")))
}

func scoredString(members []client.ScoredMember) string {
	parts := make([]string, len(members))

	for i, m := range members {
		parts[i] = fmt.Sprintf("%s=%g", m.Member, m.Score)
	}

	return strings.Join(parts, ",")
}

/*
@TestEndToEndCollections runs every command on collections through the client.
*/
func TestEndToEndCollections(t *testing.T) {
	_, addr := startEngineServer(t)
	c := dialClient(t, addr)
	ctx := t.Context()

	check := func(what string, err error) {
		t.Helper()

		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}

	// Hash.
	n, err := c.HSet(ctx, "h", client.FieldValue{Field: "a", Value: []byte("1")}, client.FieldValue{Field: "b", Value: []byte("2")})
	check("HSET", err)

	if n != 2 {
		t.Fatalf("HSET: %d new, want 2", n)
	}

	if value, err := c.HGet(ctx, "h", "a"); err != nil || string(value) != "1" {
		t.Fatalf("HGET a: %q, %v", value, err)
	}

	if _, err := c.HGet(ctx, "h", "x"); !errors.Is(err, client.ErrNotFound) {
		t.Fatalf("HGET of a missing field: %v", err)
	}

	if n, err := c.HIncrBy(ctx, "h", "a", 9); err != nil || n != 10 {
		t.Fatalf("HINCRBY: %d, %v", n, err)
	}

	all, err := c.HGetAll(ctx, "h")
	check("HGETALL", err)

	if len(all) != 2 || string(all["a"]) != "10" || string(all["b"]) != "2" {
		t.Fatalf("HGETALL: %q", all)
	}

	if n, err := c.HDel(ctx, "h", "b", "x"); err != nil || n != 1 {
		t.Fatalf("HDEL: %d, %v", n, err)
	}

	if n, err := c.HLen(ctx, "h"); err != nil || n != 1 {
		t.Fatalf("HLEN: %d, %v", n, err)
	}

	// List.
	if n, err := c.RPush(ctx, "l", []byte("a"), []byte("b"), []byte("c")); err != nil || n != 3 {
		t.Fatalf("RPUSH: %d, %v", n, err)
	}

	if n, err := c.LPush(ctx, "l", []byte("z")); err != nil || n != 4 {
		t.Fatalf("LPUSH: %d, %v", n, err)
	}

	if got, err := c.LRange(ctx, "l", 0, -1); err != nil || joined(got) != "z,a,b,c" {
		t.Fatalf("LRANGE: %q, %v", got, err)
	}

	check("LTRIM", c.LTrim(ctx, "l", 1, -1))

	if got, err := c.LPop(ctx, "l", 1); err != nil || joined(got) != "a" {
		t.Fatalf("LPOP: %q, %v", got, err)
	}

	if got, err := c.RPop(ctx, "l", 5); err != nil || joined(got) != "c,b" {
		t.Fatalf("RPOP: %q, %v", got, err)
	}

	if n, err := c.LLen(ctx, "l"); err != nil || n != 0 {
		t.Fatalf("LLEN of the emptied list: %d, %v", n, err)
	}

	// Set.
	if n, err := c.SAdd(ctx, "s", "a", "b", "a"); err != nil || n != 2 {
		t.Fatalf("SADD: %d, %v", n, err)
	}

	if ok, err := c.SIsMember(ctx, "s", "b"); err != nil || !ok {
		t.Fatalf("SISMEMBER: %v, %v", ok, err)
	}

	if n, err := c.SRem(ctx, "s", "a"); err != nil || n != 1 {
		t.Fatalf("SREM: %d, %v", n, err)
	}

	if n, err := c.SCard(ctx, "s"); err != nil || n != 1 {
		t.Fatalf("SCARD: %d, %v", n, err)
	}

	if members, err := c.SMembers(ctx, "s"); err != nil || !slices.Equal(members, []string{"b"}) {
		t.Fatalf("SMEMBERS: %q, %v", members, err)
	}

	// Sorted set: b=2, c=3, a=11 after ZINCRBY.
	n, err = c.ZAdd(ctx, "z", client.ScoredMember{Member: "a", Score: 1}, client.ScoredMember{Member: "b", Score: 2}, client.ScoredMember{Member: "c", Score: 3})
	check("ZADD", err)

	if n != 3 {
		t.Fatalf("ZADD: %d new, want 3", n)
	}

	if score, err := c.ZIncrBy(ctx, "z", "a", 10); err != nil || score != 11 {
		t.Fatalf("ZINCRBY: %v, %v", score, err)
	}

	if score, err := c.ZScore(ctx, "z", "b"); err != nil || score != 2 {
		t.Fatalf("ZSCORE: %v, %v", score, err)
	}

	if _, err := c.ZScore(ctx, "z", "x"); !errors.Is(err, client.ErrNotFound) {
		t.Fatalf("ZSCORE of a missing member: %v", err)
	}

	if rank, err := c.ZRank(ctx, "z", "b"); err != nil || rank != 0 {
		t.Fatalf("ZRANK: %d, %v", rank, err)
	}

	if rank, err := c.ZRevRank(ctx, "z", "b"); err != nil || rank != 2 {
		t.Fatalf("ZREVRANK: %d, %v", rank, err)
	}

	if _, err := c.ZRank(ctx, "z", "x"); !errors.Is(err, client.ErrNotFound) {
		t.Fatalf("ZRANK of a missing member: %v", err)
	}

	if got, err := c.ZRange(ctx, "z", 0, -1); err != nil || scoredString(got) != "b=2,c=3,a=11" {
		t.Fatalf("ZRANGE: %s, %v", scoredString(got), err)
	}

	if got, err := c.ZRevRange(ctx, "z", 0, 0); err != nil || scoredString(got) != "a=11" {
		t.Fatalf("ZREVRANGE: %s, %v", scoredString(got), err)
	}

	for _, tt := range []struct {
		r    client.ScoreRange
		want string
	}{
		{client.ScoreRange{Min: 2, Max: 11, MinExclusive: true}, "c=3,a=11"},
		{client.ScoreRange{Min: 0, Max: 100, Rev: true, Count: 1}, "a=11"},
		{client.ScoreRange{Min: 0, Max: 100, Offset: 1}, "c=3,a=11"},
	} {
		if got, err := c.ZRangeByScore(ctx, "z", tt.r); err != nil || scoredString(got) != tt.want {
			t.Errorf("ZRANGEBYSCORE %+v: %s, %v; want %s", tt.r, scoredString(got), err, tt.want)
		}
	}

	if n, err := c.ZRem(ctx, "z", "a", "x"); err != nil || n != 1 {
		t.Fatalf("ZREM: %d, %v", n, err)
	}

	if n, err := c.ZCard(ctx, "z"); err != nil || n != 2 {
		t.Fatalf("ZCARD: %d, %v", n, err)
	}

	// Keys of any kind. The list was emptied, so its key is gone.
	check("SET", c.Set(ctx, "str", []byte("v")))

	for key, want := range map[string]string{"h": client.KindHash, "s": client.KindSet, "z": client.KindZSet, "str": client.KindString} {
		if kind, err := c.Type(ctx, key); err != nil || kind != want {
			t.Errorf("TYPE %s: %q, %v; want %s", key, kind, err, want)
		}
	}

	if _, err := c.Type(ctx, "l"); !errors.Is(err, client.ErrNotFound) {
		t.Fatalf("TYPE of the emptied list: %v", err)
	}

	if keys := scanAll(t, c, client.ScanOptions{Count: 1}); !slices.Equal(keys, []string{"h", "s", "str", "z"}) {
		t.Fatalf("SCAN: %q", keys)
	}

	if keys := scanAll(t, c, client.ScanOptions{Match: "s*", Kind: client.KindString}); !slices.Equal(keys, []string{"str"}) {
		t.Fatalf("SCAN of strings that match s*: %q", keys)
	}
}

/*
@scanAll goes through every page of a scan and returns the keys sorted.
*/
func scanAll(t *testing.T, c *client.Client, opts client.ScanOptions) []string {
	t.Helper()

	var (
		keys   []string
		cursor uint64
	)

	for {
		page, next, err := c.Scan(t.Context(), cursor, opts)

		if err != nil {
			t.Fatalf("SCAN %d: %v", cursor, err)
		}

		keys = append(keys, page...)

		if cursor = next; cursor == 0 {
			break
		}
	}

	slices.Sort(keys)

	return keys
}

func TestEndToEndCollectionErrors(t *testing.T) {
	_, addr := startEngineServer(t)
	c := dialClient(t, addr)
	ctx := t.Context()

	if _, err := c.SAdd(ctx, "s", "m"); err != nil {
		t.Fatal(err)
	}

	wantStatus := func(what string, err error, status protocol.Status) {
		t.Helper()

		var reqErr *client.Error

		if !errors.As(err, &reqErr) || reqErr.Status != status {
			t.Errorf("%s: got %v, want status %s", what, err, status)
		}
	}

	_, err := c.Get(ctx, "s")
	wantStatus("GET of a set", err, protocol.StatusWrongType)

	_, err = c.LPush(ctx, "s", []byte("v"))
	wantStatus("LPUSH to a set", err, protocol.StatusWrongType)

	_, err = c.HGetAll(ctx, "s")
	wantStatus("HGETALL of a set", err, protocol.StatusWrongType)

	_, _, err = c.Scan(ctx, 0, client.ScanOptions{Match: "[abc"})
	wantStatus("SCAN with a bad pattern", err, protocol.StatusBadRequest)

	// Rejected by the client before sending.
	_, err = c.LPop(ctx, "l", 0)
	wantStatus("LPOP of 0 values", err, protocol.StatusBadRequest)

	if err := c.Ping(ctx); err != nil {
		t.Fatalf("the connection is unusable after the errors: %v", err)
	}
}

func TestErrorReplyStatus(t *testing.T) {
	tests := []struct {
		err  error
		want protocol.Status
	}{
		{engine.ErrWrongType, protocol.StatusWrongType},
		{engine.ErrNotInteger, protocol.StatusBadRequest},
		{engine.ErrOverflow, protocol.StatusBadRequest},
		{engine.ErrNaN, protocol.StatusBadRequest},
		{fmt.Errorf("scan: %w", engine.ErrBadPattern), protocol.StatusBadRequest},
		{engine.ErrReplyTooLarge, protocol.StatusBadRequest},
		{engine.ErrClosed, protocol.StatusUnavailable},
	}

	for _, tt := range tests {
		reply := errorReply(tt.err)

		if reply.Status != tt.want {
			t.Errorf("%v: got status %s, want %s", tt.err, reply.Status, tt.want)
		}

		if err := reply.Err(); err == nil || err.Error() != tt.err.Error() {
			t.Errorf("%v: got message %v", tt.err, err)
		}
	}
}

/*
@TestOversizedReplyKeepsConnection checks that a reply too large for a frame
turns into an error, not into a closed connection.
*/
func TestOversizedReplyKeepsConnection(t *testing.T) {
	huge := protocol.Reply{Status: protocol.StatusOK, Payload: make([]byte, protocol.MaxFrame)}

	_, addr := startServer(t, handlerFunc(func(_ context.Context, req protocol.Request) protocol.Reply {
		if _, ok := req.(protocol.Get); ok {
			return huge
		}

		return protocol.OKReply()
	}), Config{})

	c := dialClient(t, addr)

	var reqErr *client.Error

	if _, err := c.Get(t.Context(), "k"); !errors.As(err, &reqErr) || reqErr.Status != protocol.StatusBadRequest {
		t.Fatalf("got %v, want BAD_REQUEST", err)
	}

	if err := c.Ping(t.Context()); err != nil {
		t.Fatalf("the connection is unusable after an oversized reply: %v", err)
	}
}
