package engine

import (
	"errors"
	"math"
	"strconv"
)

/*
MaxReply is the most bytes of elements one reply may hold, and each element
counts replyOverhead bytes more for its framing and score. A command whose
reply would be larger fails with ErrReplyTooLarge and changes nothing.
*/
const (
	MaxReply      = 64 << 20
	replyOverhead = 16
)

var ErrReplyTooLarge = errors.New("the reply would be too large, ask for a smaller range")

/*
budget is what is left of MaxReply while a reply is being built.
*/
type budget int

/*
@take counts an element of n bytes and reports whether the reply still fits.
*/
func (b *budget) take(n int) bool {
	*b -= budget(n + replyOverhead)

	return *b >= 0
}

/*
@capacity is how much room to reserve for n elements of a reply: a reply that
turns out too large should not have allocated room for all of them first.
*/
func capacity(n int) int {
	return min(n, 1024)
}

/*
@clampRange turns start and stop, where -1 is the last of n elements, into the
indexes lo ≤ hi of the elements between them, both included. ok is false if
there are none.
*/
func clampRange(start, stop int64, n int) (lo, hi int, ok bool) {
	if start < 0 {
		start += int64(n)
	}

	if stop < 0 {
		stop += int64(n)
	}

	start = max(start, 0)
	stop = min(stop, int64(n)-1)

	if start > stop {
		return 0, 0, false
	}

	return int(start), int(stop), true
}

/*
@addInt returns n + delta, or ErrOverflow if that does not fit into int64.
*/
func addInt(n, delta int64) (int64, error) {
	if (delta > 0 && n > math.MaxInt64-delta) || (delta < 0 && n < math.MinInt64-delta) {
		return 0, ErrOverflow
	}

	return n + delta, nil
}

type typeCmd struct {
	key string
}

type scanCmd struct {
	cursor uint64
	count  int
	filter ScanFilter
}

/*
lenCmd counts the elements of the collection of type T at key.
*/
type lenCmd[T collection] struct {
	key string
}

type hsetCmd struct {
	key    string
	fields []FieldValue
}

type hgetCmd struct {
	key, field string
}

type hdelCmd struct {
	key    string
	fields []string
}

type hgetallCmd struct {
	key string
}

type hincrCmd struct {
	key, field string
	delta      int64
}

type pushCmd struct {
	key    string
	values [][]byte
	head   bool
}

type popCmd struct {
	key   string
	count int
	head  bool
	spent int // of MaxReply, by the earlier replies of a batch
}

type lrangeCmd struct {
	key         string
	start, stop int64
}

type ltrimCmd struct {
	key         string
	start, stop int64
}

type saddCmd struct {
	key     string
	members []string
}

type sremCmd struct {
	key     string
	members []string
}

type sismemberCmd struct {
	key, member string
}

type smembersCmd struct {
	key string
}

type zaddCmd struct {
	key     string
	members []ScoredMember
}

type zremCmd struct {
	key     string
	members []string
}

type zscoreCmd struct {
	key, member string
}

type zincrCmd struct {
	key, member string
	delta       float64
}

type zrankCmd struct {
	key, member string
	rev         bool
}

type zrangeCmd struct {
	key         string
	start, stop int64
	rev         bool
}

type zrangeByScoreCmd struct {
	key           string
	r             ScoreRange
	rev           bool
	offset, count int
}

func (c typeCmd) apply(s *Store, now int64) result {
	kind, found := s.Type(c.key, now)

	return result{kind: kind, found: found}
}

func (c scanCmd) apply(s *Store, now int64) result {
	keys, next := s.Scan(c.cursor, c.count, c.filter, now)

	return result{keys: keys, cursor: next}
}

func (c lenCmd[T]) apply(s *Store, now int64) result {
	coll, ok, err := find[T](s, c.key, now)

	if err != nil || !ok {
		return result{err: err}
	}

	return result{count: coll.len()}
}

/*
@apply counts the fields that are new.
*/
func (c hsetCmd) apply(s *Store, now int64) result {
	n := 0

	for _, f := range c.fields {
		added, err := s.HSet(c.key, f.Field, f.Value, now)

		if err != nil {
			return result{err: err}
		}

		if added {
			n++
		}
	}

	return result{count: n}
}

func (c hgetCmd) apply(s *Store, now int64) result {
	h, ok, err := find[*hash](s, c.key, now)

	if err != nil || !ok {
		return result{err: err}
	}

	value, found := h.fields[c.field]

	return result{value: value, found: found}
}

func (c hdelCmd) apply(s *Store, now int64) result {
	n := 0

	for _, field := range c.fields {
		removed, err := s.HDel(c.key, field, now)

		if err != nil {
			return result{err: err}
		}

		if removed {
			n++
		}
	}

	return result{count: n}
}

func (c hgetallCmd) apply(s *Store, now int64) result {
	h, ok, err := find[*hash](s, c.key, now)

	if err != nil || !ok {
		return result{err: err}
	}

	b := budget(MaxReply)
	pairs := make([]FieldValue, 0, capacity(h.len()))

	for field, value := range h.fields {
		if !b.take(len(field)) || !b.take(len(value)) {
			return result{err: ErrReplyTooLarge}
		}

		pairs = append(pairs, FieldValue{Field: field, Value: value})
	}

	return result{pairs: pairs}
}

/*
@apply adds delta to the integer in the field, starting from 0 for a missing
field or key. On an error the field stays as it was.
*/
func (c hincrCmd) apply(s *Store, now int64) result {
	h, ok, err := find[*hash](s, c.key, now)

	if err != nil {
		return result{err: err}
	}

	var n int64

	if ok {
		if value, found := h.fields[c.field]; found {
			if n, err = strconv.ParseInt(string(value), 10, 64); err != nil {
				return result{err: ErrNotInteger}
			}
		}
	}

	if n, err = addInt(n, c.delta); err != nil {
		return result{err: err}
	}

	if _, err := s.HSet(c.key, c.field, strconv.AppendInt(nil, n, 10), now); err != nil {
		return result{err: err}
	}

	return result{number: n}
}

/*
@apply pushes the values one by one, so LPUSH a b leaves b at the head.
count is the new length.
*/
func (c pushCmd) apply(s *Store, now int64) result {
	n := 0

	for _, value := range c.values {
		var err error

		if n, err = s.Push(c.key, value, c.head, now); err != nil {
			return result{err: err}
		}
	}

	return result{count: n}
}

func (c popCmd) apply(s *Store, now int64) result {
	l, ok, err := find[*list](s, c.key, now)

	if err != nil || !ok {
		return result{err: err}
	}

	n := min(c.count, l.len())
	b := budget(MaxReply - c.spent)

	// Check the size before taking anything off.
	for i := range n {
		at := i

		if !c.head {
			at = l.len() - 1 - i
		}

		if !b.take(len(l.at(at))) {
			return result{err: ErrReplyTooLarge}
		}
	}

	values, err := s.Pop(c.key, c.head, n, now)

	return result{values: values, err: err}
}

func (c popCmd) withSpent(n int) command {
	c.spent = n

	return c
}

func (c lrangeCmd) apply(s *Store, now int64) result {
	l, ok, err := find[*list](s, c.key, now)

	if err != nil || !ok {
		return result{err: err}
	}

	lo, hi, ok := clampRange(c.start, c.stop, l.len())

	if !ok {
		return result{}
	}

	b := budget(MaxReply)
	values := make([][]byte, 0, capacity(hi-lo+1))

	for i := lo; i <= hi; i++ {
		if !b.take(len(l.at(i))) {
			return result{err: ErrReplyTooLarge}
		}

		values = append(values, l.at(i))
	}

	return result{values: values}
}

/*
@apply keeps the values from start to stop, and deletes the key if that range
is empty.
*/
func (c ltrimCmd) apply(s *Store, now int64) result {
	l, ok, err := find[*list](s, c.key, now)

	if err != nil || !ok {
		return result{err: err}
	}

	n := l.len()
	lo, hi, keep := clampRange(c.start, c.stop, n)

	if !keep {
		s.Del(c.key, now)

		return result{}
	}

	s.Pop(c.key, true, lo, now)
	s.Pop(c.key, false, n-1-hi, now)

	return result{}
}

/*
@apply counts the members that are new.
*/
func (c saddCmd) apply(s *Store, now int64) result {
	n := 0

	for _, member := range c.members {
		added, err := s.SAdd(c.key, member, now)

		if err != nil {
			return result{err: err}
		}

		if added {
			n++
		}
	}

	return result{count: n}
}

func (c sremCmd) apply(s *Store, now int64) result {
	n := 0

	for _, member := range c.members {
		removed, err := s.SRem(c.key, member, now)

		if err != nil {
			return result{err: err}
		}

		if removed {
			n++
		}
	}

	return result{count: n}
}

func (c sismemberCmd) apply(s *Store, now int64) result {
	st, ok, err := find[*set](s, c.key, now)

	if err != nil || !ok {
		return result{err: err}
	}

	_, found := st.members[c.member]

	return result{found: found}
}

func (c smembersCmd) apply(s *Store, now int64) result {
	st, ok, err := find[*set](s, c.key, now)

	if err != nil || !ok {
		return result{err: err}
	}

	b := budget(MaxReply)
	members := make([]string, 0, capacity(st.len()))

	for member := range st.members {
		if !b.take(len(member)) {
			return result{err: ErrReplyTooLarge}
		}

		members = append(members, member)
	}

	return result{keys: members}
}

/*
@apply counts the members that are new. A NaN score fails the whole command
before anything changes.
*/
func (c zaddCmd) apply(s *Store, now int64) result {
	for _, m := range c.members {
		if math.IsNaN(m.Score) {
			return result{err: ErrNaN}
		}
	}

	n := 0

	for _, m := range c.members {
		added, err := s.ZAdd(c.key, m.Member, m.Score, now)

		if err != nil {
			return result{err: err}
		}

		if added {
			n++
		}
	}

	return result{count: n}
}

func (c zremCmd) apply(s *Store, now int64) result {
	n := 0

	for _, member := range c.members {
		removed, err := s.ZRem(c.key, member, now)

		if err != nil {
			return result{err: err}
		}

		if removed {
			n++
		}
	}

	return result{count: n}
}

func (c zscoreCmd) apply(s *Store, now int64) result {
	z, ok, err := find[*zset](s, c.key, now)

	if err != nil || !ok {
		return result{err: err}
	}

	score, found := z.score(c.member)

	return result{score: score, found: found}
}

/*
@apply adds delta to the member's score, starting from 0 for a new member.
A sum that is not a number, such as +Inf plus -Inf, gives ErrNaN.
*/
func (c zincrCmd) apply(s *Store, now int64) result {
	z, ok, err := find[*zset](s, c.key, now)

	if err != nil {
		return result{err: err}
	}

	var score float64

	if ok {
		score, _ = z.score(c.member)
	}

	score += c.delta

	if _, err := s.ZAdd(c.key, c.member, score, now); err != nil {
		return result{err: err}
	}

	return result{score: score}
}

/*
@apply gives the rank in count: from the lowest score, or from the highest with rev.
*/
func (c zrankCmd) apply(s *Store, now int64) result {
	z, ok, err := find[*zset](s, c.key, now)

	if err != nil || !ok {
		return result{err: err}
	}

	rank, found := z.rank(c.member)

	if found && c.rev {
		rank = z.len() - 1 - rank
	}

	return result{count: rank, found: found}
}

func (c zrangeCmd) apply(s *Store, now int64) result {
	z, ok, err := find[*zset](s, c.key, now)

	if err != nil || !ok {
		return result{err: err}
	}

	lo, hi, ok := clampRange(c.start, c.stop, z.len())

	if !ok {
		return result{}
	}

	b := budget(MaxReply)
	members := make([]ScoredMember, 0, capacity(hi-lo+1))

	for member, score := range z.byRank(lo, hi, c.rev) {
		if !b.take(len(member)) {
			return result{err: ErrReplyTooLarge}
		}

		members = append(members, ScoredMember{Member: member, Score: score})
	}

	return result{members: members}
}

/*
@apply skips offset members of the range and returns at most count of the
rest, all of them if count is 0.
*/
func (c zrangeByScoreCmd) apply(s *Store, now int64) result {
	z, ok, err := find[*zset](s, c.key, now)

	if err != nil || !ok {
		return result{err: err}
	}

	b := budget(MaxReply)
	skip := c.offset

	var members []ScoredMember

	for member, score := range z.byScore(c.r.internal(), c.rev) {
		if skip > 0 {
			skip--

			continue
		}

		if c.count > 0 && len(members) == c.count {
			break
		}

		if !b.take(len(member)) {
			return result{err: ErrReplyTooLarge}
		}

		members = append(members, ScoredMember{Member: member, Score: score})
	}

	return result{members: members}
}
