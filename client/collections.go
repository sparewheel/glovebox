package client

import (
	"context"

	"github.com/sparewheel/glovebox/protocol"
)

/*
FieldValue is a field of a hash with its value, for HSet.
*/
type FieldValue = protocol.FieldValue

/*
ScoredMember is a member of a sorted set with its score.
*/
type ScoredMember = protocol.ScoredMember

/*
The kinds of value that Type returns and ScanOptions.Kind selects.
*/
const (
	KindString = protocol.KindString
	KindHash   = protocol.KindHash
	KindList   = protocol.KindList
	KindSet    = protocol.KindSet
	KindZSet   = protocol.KindZSet
)

/*
ScanOptions narrow a Scan. The zero value looks at about
protocol.DefaultScanCount keys and returns all of them.
*/
type ScanOptions struct {
	Count int    // roughly how many keys to look at, at most protocol.MaxScanCount
	Match string // a glob pattern: * ? [abc] [a-z] [^a] \x
	Kind  string // such as KindHash
}

/*
ScoreRange selects members of a sorted set by score, for ZRangeByScore.
*/
type ScoreRange struct {
	Min, Max                   float64
	MinExclusive, MaxExclusive bool
	Rev                        bool // from the highest score; Min stays the lower bound
	Offset                     int  // how many members to skip
	Count                      int  // the most members to return, 0 for all
}

/*
@Type returns the kind of value key holds, such as KindHash, or ErrNotFound.
*/
func (c *Client) Type(ctx context.Context, key string) (string, error) {
	reply, err := c.do(ctx, protocol.Type{Key: key})

	if err != nil {
		return "", err
	}

	return reply.Kind()
}

/*
@Scan returns some of the keys and the cursor for the next call. Start with
cursor 0 and go on until the cursor is 0 again. A key that exists for the
whole scan is returned exactly once. A cursor is good only until the server
restarts.
*/
func (c *Client) Scan(ctx context.Context, cursor uint64, opts ScanOptions) (keys []string, next uint64, err error) {
	reply, err := c.do(ctx, protocol.Scan{Cursor: cursor, Count: opts.Count, Match: opts.Match, Kind: opts.Kind})

	if err != nil {
		return nil, 0, err
	}

	next, keys, err = reply.Scan()

	return keys, next, err
}

/*
@HSet sets fields of the hash at key and returns how many of them are new.
*/
func (c *Client) HSet(ctx context.Context, key string, fields ...FieldValue) (int, error) {
	return c.count(ctx, protocol.HSet{Key: key, Fields: fields})
}

/*
@HGet returns the value of a field, or ErrNotFound.
*/
func (c *Client) HGet(ctx context.Context, key, field string) ([]byte, error) {
	reply, err := c.do(ctx, protocol.HGet{Key: key, Field: field})

	if err != nil {
		return nil, err
	}

	return reply.Value()
}

/*
@HDel removes fields and returns how many of them were there.
*/
func (c *Client) HDel(ctx context.Context, key string, fields ...string) (int, error) {
	return c.count(ctx, protocol.HDel{Key: key, Fields: fields})
}

func (c *Client) HLen(ctx context.Context, key string) (int, error) {
	return c.count(ctx, protocol.HLen{Key: key})
}

/*
@HGetAll returns every field of the hash, empty for a missing key.
*/
func (c *Client) HGetAll(ctx context.Context, key string) (map[string][]byte, error) {
	reply, err := c.do(ctx, protocol.HGetAll{Key: key})

	if err != nil {
		return nil, err
	}

	pairs, err := reply.Pairs()

	if err != nil {
		return nil, err
	}

	fields := make(map[string][]byte, len(pairs))

	for _, p := range pairs {
		fields[p.Field] = p.Value
	}

	return fields, nil
}

/*
@HIncrBy adds delta to the integer in a field and returns the new value.
A missing field counts as 0.
*/
func (c *Client) HIncrBy(ctx context.Context, key, field string, delta int64) (int64, error) {
	reply, err := c.do(ctx, protocol.HIncrBy{Key: key, Field: field, Delta: delta})

	if err != nil {
		return 0, err
	}

	return reply.Int()
}

/*
@LPush adds values one by one at the head of the list and returns its new
length, so LPush(a, b) leaves b first.
*/
func (c *Client) LPush(ctx context.Context, key string, values ...[]byte) (int, error) {
	return c.count(ctx, protocol.Push{Key: key, Values: values, Head: true})
}

/*
@RPush adds values at the tail of the list and returns its new length.
*/
func (c *Client) RPush(ctx context.Context, key string, values ...[]byte) (int, error) {
	return c.count(ctx, protocol.Push{Key: key, Values: values})
}

/*
@LPop removes up to count values from the head of the list and returns them.
*/
func (c *Client) LPop(ctx context.Context, key string, count int) ([][]byte, error) {
	return c.values(ctx, protocol.Pop{Key: key, Count: count, Head: true})
}

/*
@RPop removes up to count values from the tail of the list and returns them,
the last value first.
*/
func (c *Client) RPop(ctx context.Context, key string, count int) ([][]byte, error) {
	return c.values(ctx, protocol.Pop{Key: key, Count: count})
}

func (c *Client) LLen(ctx context.Context, key string) (int, error) {
	return c.count(ctx, protocol.LLen{Key: key})
}

/*
@LRange returns the values from index start to stop, both included; -1 is
the last value.
*/
func (c *Client) LRange(ctx context.Context, key string, start, stop int64) ([][]byte, error) {
	return c.values(ctx, protocol.LRange{Key: key, Start: start, Stop: stop})
}

/*
@LTrim keeps the values from index start to stop, both included, and removes
the rest.
*/
func (c *Client) LTrim(ctx context.Context, key string, start, stop int64) error {
	reply, err := c.do(ctx, protocol.LTrim{Key: key, Start: start, Stop: stop})

	if err != nil {
		return err
	}

	return reply.Err()
}

/*
@SAdd adds members to the set and returns how many of them are new.
*/
func (c *Client) SAdd(ctx context.Context, key string, members ...string) (int, error) {
	return c.count(ctx, protocol.SAdd{Key: key, Members: members})
}

/*
@SRem removes members and returns how many of them were there.
*/
func (c *Client) SRem(ctx context.Context, key string, members ...string) (int, error) {
	return c.count(ctx, protocol.SRem{Key: key, Members: members})
}

func (c *Client) SIsMember(ctx context.Context, key, member string) (bool, error) {
	return c.flag(ctx, protocol.SIsMember{Key: key, Member: member})
}

func (c *Client) SCard(ctx context.Context, key string) (int, error) {
	return c.count(ctx, protocol.SCard{Key: key})
}

/*
@SMembers returns every member of the set, in no particular order.
*/
func (c *Client) SMembers(ctx context.Context, key string) ([]string, error) {
	reply, err := c.do(ctx, protocol.SMembers{Key: key})

	if err != nil {
		return nil, err
	}

	return reply.Strings()
}

/*
@ZAdd sets the scores of members and returns how many of them are new.
*/
func (c *Client) ZAdd(ctx context.Context, key string, members ...ScoredMember) (int, error) {
	return c.count(ctx, protocol.ZAdd{Key: key, Members: members})
}

/*
@ZRem removes members and returns how many of them were there.
*/
func (c *Client) ZRem(ctx context.Context, key string, members ...string) (int, error) {
	return c.count(ctx, protocol.ZRem{Key: key, Members: members})
}

/*
@ZScore returns the score of a member, or ErrNotFound.
*/
func (c *Client) ZScore(ctx context.Context, key, member string) (float64, error) {
	reply, err := c.do(ctx, protocol.ZScore{Key: key, Member: member})

	if err != nil {
		return 0, err
	}

	return reply.Float()
}

/*
@ZIncrBy adds delta to the score of a member and returns the new score.
A new member starts from 0.
*/
func (c *Client) ZIncrBy(ctx context.Context, key, member string, delta float64) (float64, error) {
	reply, err := c.do(ctx, protocol.ZIncrBy{Key: key, Member: member, Delta: delta})

	if err != nil {
		return 0, err
	}

	return reply.Float()
}

func (c *Client) ZCard(ctx context.Context, key string) (int, error) {
	return c.count(ctx, protocol.ZCard{Key: key})
}

/*
@ZRank returns how many members have a lower score, or ErrNotFound.
*/
func (c *Client) ZRank(ctx context.Context, key, member string) (int, error) {
	return c.count(ctx, protocol.ZRank{Key: key, Member: member})
}

/*
@ZRevRank returns how many members have a higher score, or ErrNotFound.
*/
func (c *Client) ZRevRank(ctx context.Context, key, member string) (int, error) {
	return c.count(ctx, protocol.ZRank{Key: key, Member: member, Rev: true})
}

/*
@ZRange returns the members from rank start to stop, both included, from the
lowest score; -1 is the last rank.
*/
func (c *Client) ZRange(ctx context.Context, key string, start, stop int64) ([]ScoredMember, error) {
	return c.scored(ctx, protocol.ZRange{Key: key, Start: start, Stop: stop})
}

/*
@ZRevRange is ZRange with ranks from the highest score.
*/
func (c *Client) ZRevRange(ctx context.Context, key string, start, stop int64) ([]ScoredMember, error) {
	return c.scored(ctx, protocol.ZRange{Key: key, Start: start, Stop: stop, Rev: true})
}

/*
@ZRangeByScore returns the members with scores in r.
*/
func (c *Client) ZRangeByScore(ctx context.Context, key string, r ScoreRange) ([]ScoredMember, error) {
	return c.scored(ctx, protocol.ZRangeByScore{
		Key:          key,
		Min:          r.Min,
		Max:          r.Max,
		MinExclusive: r.MinExclusive,
		MaxExclusive: r.MaxExclusive,
		Rev:          r.Rev,
		Offset:       r.Offset,
		Count:        r.Count,
	})
}

func (c *Client) values(ctx context.Context, req protocol.Request) ([][]byte, error) {
	reply, err := c.do(ctx, req)

	if err != nil {
		return nil, err
	}

	return reply.Values()
}

func (c *Client) scored(ctx context.Context, req protocol.Request) ([]ScoredMember, error) {
	reply, err := c.do(ctx, req)

	if err != nil {
		return nil, err
	}

	return reply.Scored()
}
