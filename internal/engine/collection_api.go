package engine

import "context"

/*
FieldValue is a field of a hash with its value.
*/
type FieldValue struct {
	Field string
	Value []byte
}

/*
ScoredMember is a member of a sorted set with its score.
*/
type ScoredMember struct {
	Member string
	Score  float64
}

/*
ScoreRange is an interval of scores; an exclusive bound is not part of it.
*/
type ScoreRange struct {
	Min, Max                   float64
	MinExclusive, MaxExclusive bool
}

func (r ScoreRange) internal() scoreRange {
	return scoreRange{min: r.Min, max: r.Max, minExcl: r.MinExclusive, maxExcl: r.MaxExclusive}
}

/*
@do runs cmd and returns its result, with the command's own error, such as
ErrWrongType, as the error.
*/
func (e Commands) do(ctx context.Context, cmd command) (result, error) {
	r, err := e.exec(ctx, cmd)

	if err != nil {
		return result{}, err
	}

	return r, r.err
}

/*
@Type returns the kind of value key holds; found is false if the key does not exist.
*/
func (e Commands) Type(ctx context.Context, key string) (kind Kind, found bool, err error) {
	r, err := e.do(ctx, typeCmd{key: key})

	return r.kind, r.found, err
}

/*
@Scan returns some of the keys that pass f, and the cursor for the next call:
start with 0 and go on until the cursor is 0 again. count is roughly how many
keys one call looks at. A key that exists for the whole scan is returned
exactly once. A cursor is good only until the server restarts.
A bad Match pattern gives ErrBadPattern.
*/
func (e Commands) Scan(ctx context.Context, cursor uint64, count int, f ScanFilter) (keys []string, next uint64, err error) {
	if err := checkGlob(f.Match); err != nil {
		return nil, 0, err
	}

	r, err := e.do(ctx, scanCmd{cursor: cursor, count: max(count, 1), filter: f})

	return r.keys, r.cursor, err
}

/*
@HSet sets fields of the hash at key and returns how many of them are new.
The caller must not modify the values afterwards.
*/
func (e Commands) HSet(ctx context.Context, key string, fields ...FieldValue) (int, error) {
	r, err := e.do(ctx, hsetCmd{key: key, fields: fields})

	return r.count, err
}

/*
@HGet returns the value of a field. The caller must not modify it.
*/
func (e Commands) HGet(ctx context.Context, key, field string) ([]byte, bool, error) {
	r, err := e.do(ctx, hgetCmd{key: key, field: field})

	return r.value, r.found, err
}

/*
@HDel removes fields and returns how many of them were there.
*/
func (e Commands) HDel(ctx context.Context, key string, fields ...string) (int, error) {
	r, err := e.do(ctx, hdelCmd{key: key, fields: fields})

	return r.count, err
}

func (e Commands) HLen(ctx context.Context, key string) (int, error) {
	r, err := e.do(ctx, lenCmd[*hash]{key: key})

	return r.count, err
}

/*
@HGetAll returns every field of the hash, in no particular order.
The caller must not modify the values.
*/
func (e Commands) HGetAll(ctx context.Context, key string) ([]FieldValue, error) {
	r, err := e.do(ctx, hgetallCmd{key: key})

	return r.pairs, err
}

/*
@HIncrBy adds delta to the integer in a field and returns the new value.
It fails with ErrNotInteger or ErrOverflow.
*/
func (e Commands) HIncrBy(ctx context.Context, key, field string, delta int64) (int64, error) {
	r, err := e.do(ctx, hincrCmd{key: key, field: field, delta: delta})

	return r.number, err
}

/*
@Push adds values one by one at the head or the tail of the list and returns
its new length. The caller must not modify the values afterwards.
*/
func (e Commands) Push(ctx context.Context, key string, head bool, values ...[]byte) (int, error) {
	r, err := e.do(ctx, pushCmd{key: key, values: values, head: head})

	return r.count, err
}

/*
@Pop removes up to count values from the head or the tail of the list and
returns them in the order they came off.
*/
func (e Commands) Pop(ctx context.Context, key string, head bool, count int) ([][]byte, error) {
	r, err := e.do(ctx, popCmd{key: key, count: count, head: head})

	return r.values, err
}

func (e Commands) LLen(ctx context.Context, key string) (int, error) {
	r, err := e.do(ctx, lenCmd[*list]{key: key})

	return r.count, err
}

/*
@LRange returns the values from index start to stop, both included; -1 is the
last value. The caller must not modify them.
*/
func (e Commands) LRange(ctx context.Context, key string, start, stop int64) ([][]byte, error) {
	r, err := e.do(ctx, lrangeCmd{key: key, start: start, stop: stop})

	return r.values, err
}

/*
@LTrim keeps the values from index start to stop, both included, and deletes
the rest.
*/
func (e Commands) LTrim(ctx context.Context, key string, start, stop int64) error {
	_, err := e.do(ctx, ltrimCmd{key: key, start: start, stop: stop})

	return err
}

/*
@SAdd adds members to the set and returns how many of them are new.
*/
func (e Commands) SAdd(ctx context.Context, key string, members ...string) (int, error) {
	r, err := e.do(ctx, saddCmd{key: key, members: members})

	return r.count, err
}

/*
@SRem removes members and returns how many of them were there.
*/
func (e Commands) SRem(ctx context.Context, key string, members ...string) (int, error) {
	r, err := e.do(ctx, sremCmd{key: key, members: members})

	return r.count, err
}

func (e Commands) SIsMember(ctx context.Context, key, member string) (bool, error) {
	r, err := e.do(ctx, sismemberCmd{key: key, member: member})

	return r.found, err
}

func (e Commands) SCard(ctx context.Context, key string) (int, error) {
	r, err := e.do(ctx, lenCmd[*set]{key: key})

	return r.count, err
}

/*
@SMembers returns every member of the set, in no particular order.
*/
func (e Commands) SMembers(ctx context.Context, key string) ([]string, error) {
	r, err := e.do(ctx, smembersCmd{key: key})

	return r.keys, err
}

/*
@ZAdd sets the scores of members and returns how many of them are new.
A NaN score gives ErrNaN and changes nothing.
*/
func (e Commands) ZAdd(ctx context.Context, key string, members ...ScoredMember) (int, error) {
	r, err := e.do(ctx, zaddCmd{key: key, members: members})

	return r.count, err
}

/*
@ZRem removes members and returns how many of them were there.
*/
func (e Commands) ZRem(ctx context.Context, key string, members ...string) (int, error) {
	r, err := e.do(ctx, zremCmd{key: key, members: members})

	return r.count, err
}

func (e Commands) ZScore(ctx context.Context, key, member string) (float64, bool, error) {
	r, err := e.do(ctx, zscoreCmd{key: key, member: member})

	return r.score, r.found, err
}

/*
@ZIncrBy adds delta to the member's score and returns the new score.
*/
func (e Commands) ZIncrBy(ctx context.Context, key, member string, delta float64) (float64, error) {
	r, err := e.do(ctx, zincrCmd{key: key, member: member, delta: delta})

	return r.score, err
}

func (e Commands) ZCard(ctx context.Context, key string) (int, error) {
	r, err := e.do(ctx, lenCmd[*zset]{key: key})

	return r.count, err
}

/*
@ZRank returns how many members come before member: from the lowest score, or
from the highest with rev.
*/
func (e Commands) ZRank(ctx context.Context, key, member string, rev bool) (int, bool, error) {
	r, err := e.do(ctx, zrankCmd{key: key, member: member, rev: rev})

	return r.count, r.found, err
}

/*
@ZRange returns the members from rank start to stop, both included; -1 is the
last rank. With rev the ranks count from the highest score.
*/
func (e Commands) ZRange(ctx context.Context, key string, start, stop int64, rev bool) ([]ScoredMember, error) {
	r, err := e.do(ctx, zrangeCmd{key: key, start: start, stop: stop, rev: rev})

	return r.members, err
}

/*
@ZRangeByScore returns the members with scores in sr, from the lowest score or
from the highest with rev. It skips offset of them and returns at most count,
all of them if count is 0.
*/
func (e Commands) ZRangeByScore(ctx context.Context, key string, sr ScoreRange, rev bool, offset, count int) ([]ScoredMember, error) {
	r, err := e.do(ctx, zrangeByScoreCmd{key: key, r: sr, rev: rev, offset: offset, count: count})

	return r.members, err
}
