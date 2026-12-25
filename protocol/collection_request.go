package protocol

import (
	"encoding/binary"
	"math"
	"slices"
)

/*
Commands on collections and keys of any kind. Each kind has its own range of
codes, with room for more commands.
*/
const (
	OpType          Op = 10
	OpScan          Op = 11
	OpHSet          Op = 20
	OpHGet          Op = 21
	OpHDel          Op = 22
	OpHLen          Op = 23
	OpHGetAll       Op = 24
	OpHIncrBy       Op = 25
	OpLPush         Op = 30
	OpRPush         Op = 31
	OpLPop          Op = 32
	OpRPop          Op = 33
	OpLLen          Op = 34
	OpLRange        Op = 35
	OpLTrim         Op = 36
	OpSAdd          Op = 40
	OpSRem          Op = 41
	OpSIsMember     Op = 42
	OpSCard         Op = 43
	OpSMembers      Op = 44
	OpZAdd          Op = 50
	OpZRem          Op = 51
	OpZScore        Op = 52
	OpZIncrBy       Op = 53
	OpZCard         Op = 54
	OpZRank         Op = 55
	OpZRange        Op = 56
	OpZRangeByScore Op = 57
)

/*
The kinds of value a key may hold, as TYPE names them.
*/
const (
	KindString = "string"
	KindHash   = "hash"
	KindList   = "list"
	KindSet    = "set"
	KindZSet   = "zset"
)

var kinds = []string{KindString, KindHash, KindList, KindSet, KindZSet}

/*
MaxScanCount is the largest Scan.Count. A Count of 0 means DefaultScanCount.
*/
const (
	MaxScanCount     = 1024
	DefaultScanCount = 10
)

/*
Flags of ZRANK, ZRANGE and ZRANGEBYSCORE.
*/
const (
	flagRev     = 1 << 0
	flagMinExcl = 1 << 1
	flagMaxExcl = 1 << 2
)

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
Type asks what kind of value the key holds. The reply is the kind's name,
see Reply.Kind, or NOT_FOUND.
*/
type Type struct {
	Key string
}

/*
Scan returns some of the keys and the cursor for the next call, see
Reply.Scan. Start with cursor 0 and go on until the cursor is 0 again.
Count is roughly how many keys one call looks at: 1 to MaxScanCount, or 0 for
DefaultScanCount. Match is a glob pattern and Kind a kind name, such as
KindHash; an empty one matches every key. The server checks the pattern.
*/
type Scan struct {
	Cursor uint64
	Count  int
	Match  string
	Kind   string
}

/*
HSet sets fields of a hash. The reply is a count of the fields that are new.
*/
type HSet struct {
	Key    string
	Fields []FieldValue
}

/*
HGet asks for the value of a field, see Reply.Value. The reply is NOT_FOUND
if the key or the field does not exist.
*/
type HGet struct {
	Key, Field string
}

/*
HDel removes fields. The reply is a count of the fields that were there.
*/
type HDel struct {
	Key    string
	Fields []string
}

/*
HLen counts the fields of a hash, 0 for a missing key.
*/
type HLen struct {
	Key string
}

/*
HGetAll asks for every field of a hash, see Reply.Pairs.
*/
type HGetAll struct {
	Key string
}

/*
HIncrBy adds Delta to the integer in a field. The reply is the new value, see Reply.Int.
*/
type HIncrBy struct {
	Key, Field string
	Delta      int64
}

/*
Push adds values one by one at the head of a list (LPUSH) or at its tail
(RPUSH), so LPUSH a b leaves b at the head. The reply is a count: the new length.
*/
type Push struct {
	Key    string
	Values [][]byte
	Head   bool
}

/*
Pop removes up to Count values from the head of a list (LPOP) or from its
tail (RPOP). The reply is the values in the order they came off, see Reply.Values.
*/
type Pop struct {
	Key   string
	Count int
	Head  bool
}

/*
LLen counts the values of a list, 0 for a missing key.
*/
type LLen struct {
	Key string
}

/*
LRange asks for the values from index Start to Stop, both included; -1 is the
last value. The reply is the values, see Reply.Values.
*/
type LRange struct {
	Key         string
	Start, Stop int64
}

/*
LTrim keeps the values from index Start to Stop, both included, and removes
the rest. The reply is empty.
*/
type LTrim struct {
	Key         string
	Start, Stop int64
}

/*
SAdd adds members to a set. The reply is a count of the members that are new.
*/
type SAdd struct {
	Key     string
	Members []string
}

/*
SRem removes members. The reply is a count of the members that were there.
*/
type SRem struct {
	Key     string
	Members []string
}

/*
SIsMember asks whether the set has a member. The reply is a count: 1 or 0.
*/
type SIsMember struct {
	Key, Member string
}

/*
SCard counts the members of a set, 0 for a missing key.
*/
type SCard struct {
	Key string
}

/*
SMembers asks for every member of a set, see Reply.Strings.
*/
type SMembers struct {
	Key string
}

/*
ZAdd sets the scores of members. The reply is a count of the members that are new.
*/
type ZAdd struct {
	Key     string
	Members []ScoredMember
}

/*
ZRem removes members. The reply is a count of the members that were there.
*/
type ZRem struct {
	Key     string
	Members []string
}

/*
ZScore asks for the score of a member, see Reply.Float. The reply is
NOT_FOUND if the key or the member does not exist.
*/
type ZScore struct {
	Key, Member string
}

/*
ZIncrBy adds Delta to the score of a member, starting from 0 for a new one.
The reply is the new score, see Reply.Float.
*/
type ZIncrBy struct {
	Key, Member string
	Delta       float64
}

/*
ZCard counts the members of a sorted set, 0 for a missing key.
*/
type ZCard struct {
	Key string
}

/*
ZRank asks how many members come before Member: from the lowest score, or
from the highest with Rev. The reply is a count, or NOT_FOUND.
*/
type ZRank struct {
	Key, Member string
	Rev         bool
}

/*
ZRange asks for the members from rank Start to Stop, both included; -1 is the
last rank. With Rev the ranks count from the highest score. The reply is the
members with their scores, see Reply.Scored.
*/
type ZRange struct {
	Key         string
	Start, Stop int64
	Rev         bool
}

/*
ZRangeByScore asks for the members with scores from Min to Max; an exclusive
bound is not part of the range. They come from the lowest score, or from the
highest with Rev: Min is the lower bound either way. The reply skips Offset
of them and holds at most Count, all of them if Count is 0, see Reply.Scored.
*/
type ZRangeByScore struct {
	Key                        string
	Min, Max                   float64
	MinExclusive, MaxExclusive bool
	Rev                        bool
	Offset, Count              int
}

func (Type) Op() Op          { return OpType }
func (Scan) Op() Op          { return OpScan }
func (HSet) Op() Op          { return OpHSet }
func (HGet) Op() Op          { return OpHGet }
func (HDel) Op() Op          { return OpHDel }
func (HLen) Op() Op          { return OpHLen }
func (HGetAll) Op() Op       { return OpHGetAll }
func (HIncrBy) Op() Op       { return OpHIncrBy }
func (LLen) Op() Op          { return OpLLen }
func (LRange) Op() Op        { return OpLRange }
func (LTrim) Op() Op         { return OpLTrim }
func (SAdd) Op() Op          { return OpSAdd }
func (SRem) Op() Op          { return OpSRem }
func (SIsMember) Op() Op     { return OpSIsMember }
func (SCard) Op() Op         { return OpSCard }
func (SMembers) Op() Op      { return OpSMembers }
func (ZAdd) Op() Op          { return OpZAdd }
func (ZRem) Op() Op          { return OpZRem }
func (ZScore) Op() Op        { return OpZScore }
func (ZIncrBy) Op() Op       { return OpZIncrBy }
func (ZCard) Op() Op         { return OpZCard }
func (ZRank) Op() Op         { return OpZRank }
func (ZRange) Op() Op        { return OpZRange }
func (ZRangeByScore) Op() Op { return OpZRangeByScore }

func (r Push) Op() Op {
	if r.Head {
		return OpLPush
	}

	return OpRPush
}

func (r Pop) Op() Op {
	if r.Head {
		return OpLPop
	}

	return OpRPop
}

func (r Type) encode(e *Encoder) {
	e.PutString(r.Key)
}

func (r Scan) encode(e *Encoder) {
	e.PutUint(r.Cursor)
	e.PutInt(int64(r.Count))
	e.PutString(r.Match)
	e.PutString(r.Kind)
}

func (r HSet) encode(e *Encoder) {
	size := len(r.Key) + binary.MaxVarintLen64

	for _, f := range r.Fields {
		size += len(f.Field) + len(f.Value) + 2*binary.MaxVarintLen64
	}

	e.Grow(size)
	e.PutString(r.Key)

	for _, f := range r.Fields {
		e.PutString(f.Field)
		e.PutBytes(f.Value)
	}
}

func (r HGet) encode(e *Encoder) {
	e.PutString(r.Key)
	e.PutString(r.Field)
}

func (r HDel) encode(e *Encoder) {
	e.PutString(r.Key)
	putKeys(e, r.Fields)
}

func (r HLen) encode(e *Encoder) {
	e.PutString(r.Key)
}

func (r HGetAll) encode(e *Encoder) {
	e.PutString(r.Key)
}

func (r HIncrBy) encode(e *Encoder) {
	e.PutString(r.Key)
	e.PutString(r.Field)
	e.PutInt(r.Delta)
}

func (r Push) encode(e *Encoder) {
	e.Grow(len(r.Key) + argsSize(r.Values) + binary.MaxVarintLen64)
	e.PutString(r.Key)

	for _, v := range r.Values {
		e.PutBytes(v)
	}
}

func (r Pop) encode(e *Encoder) {
	e.PutString(r.Key)
	e.PutInt(int64(r.Count))
}

func (r LLen) encode(e *Encoder) {
	e.PutString(r.Key)
}

func (r LRange) encode(e *Encoder) {
	e.PutString(r.Key)
	e.PutInt(r.Start)
	e.PutInt(r.Stop)
}

func (r LTrim) encode(e *Encoder) {
	e.PutString(r.Key)
	e.PutInt(r.Start)
	e.PutInt(r.Stop)
}

func (r SAdd) encode(e *Encoder) {
	e.PutString(r.Key)
	putKeys(e, r.Members)
}

func (r SRem) encode(e *Encoder) {
	e.PutString(r.Key)
	putKeys(e, r.Members)
}

func (r SIsMember) encode(e *Encoder) {
	e.PutString(r.Key)
	e.PutString(r.Member)
}

func (r SCard) encode(e *Encoder) {
	e.PutString(r.Key)
}

func (r SMembers) encode(e *Encoder) {
	e.PutString(r.Key)
}

func (r ZAdd) encode(e *Encoder) {
	e.PutString(r.Key)

	for _, m := range r.Members {
		e.PutString(m.Member)
		e.PutFloat(m.Score)
	}
}

func (r ZRem) encode(e *Encoder) {
	e.PutString(r.Key)
	putKeys(e, r.Members)
}

func (r ZScore) encode(e *Encoder) {
	e.PutString(r.Key)
	e.PutString(r.Member)
}

func (r ZIncrBy) encode(e *Encoder) {
	e.PutString(r.Key)
	e.PutString(r.Member)
	e.PutFloat(r.Delta)
}

func (r ZCard) encode(e *Encoder) {
	e.PutString(r.Key)
}

func (r ZRank) encode(e *Encoder) {
	e.PutString(r.Key)
	e.PutString(r.Member)
	e.PutUint(flag(r.Rev, flagRev))
}

func (r ZRange) encode(e *Encoder) {
	e.PutString(r.Key)
	e.PutInt(r.Start)
	e.PutInt(r.Stop)
	e.PutUint(flag(r.Rev, flagRev))
}

func (r ZRangeByScore) encode(e *Encoder) {
	e.PutString(r.Key)
	e.PutFloat(r.Min)
	e.PutFloat(r.Max)
	e.PutUint(flag(r.Rev, flagRev) | flag(r.MinExclusive, flagMinExcl) | flag(r.MaxExclusive, flagMaxExcl))
	e.PutInt(int64(r.Offset))
	e.PutInt(int64(r.Count))
}

func (r Type) validate() error {
	return checkKey(r.Key)
}

func (r Scan) validate() error {
	if r.Count < 0 || r.Count > MaxScanCount {
		return newError(StatusBadRequest, "count must be from 0 to %d", MaxScanCount)
	}

	if len(r.Match) > MaxKey {
		return newError(StatusBadRequest, "pattern must be at most %d bytes long", MaxKey)
	}

	if r.Kind != "" && !slices.Contains(kinds, r.Kind) {
		return newError(StatusBadRequest, "unknown type %q", r.Kind)
	}

	return nil
}

func (r HSet) validate() error {
	size := 0

	for _, f := range r.Fields {
		if err := checkElement(f.Field); err != nil {
			return err
		}

		size += len(f.Field) + len(f.Value)
	}

	return checkElements(r.Key, len(r.Fields), 1+2*len(r.Fields), size)
}

func (r HGet) validate() error {
	return checkKeyElement(r.Key, r.Field)
}

func (r HDel) validate() error {
	return checkMembers(r.Key, r.Fields)
}

func (r HLen) validate() error {
	return checkKey(r.Key)
}

func (r HGetAll) validate() error {
	return checkKey(r.Key)
}

func (r HIncrBy) validate() error {
	return checkKeyElement(r.Key, r.Field)
}

func (r Push) validate() error {
	size := 0

	for _, v := range r.Values {
		size += len(v)
	}

	return checkElements(r.Key, len(r.Values), 1+len(r.Values), size)
}

func (r Pop) validate() error {
	if r.Count < 1 {
		return newError(StatusBadRequest, "count must be at least 1")
	}

	return checkKey(r.Key)
}

func (r LLen) validate() error {
	return checkKey(r.Key)
}

func (r LRange) validate() error {
	return checkKey(r.Key)
}

func (r LTrim) validate() error {
	return checkKey(r.Key)
}

func (r SAdd) validate() error {
	return checkMembers(r.Key, r.Members)
}

func (r SRem) validate() error {
	return checkMembers(r.Key, r.Members)
}

func (r SIsMember) validate() error {
	return checkKeyElement(r.Key, r.Member)
}

func (r SCard) validate() error {
	return checkKey(r.Key)
}

func (r SMembers) validate() error {
	return checkKey(r.Key)
}

func (r ZAdd) validate() error {
	size := 0

	for _, m := range r.Members {
		if err := checkElement(m.Member); err != nil {
			return err
		}

		if err := checkScore(m.Score); err != nil {
			return err
		}

		size += len(m.Member)
	}

	return checkElements(r.Key, len(r.Members), 1+2*len(r.Members), size)
}

func (r ZRem) validate() error {
	return checkMembers(r.Key, r.Members)
}

func (r ZScore) validate() error {
	return checkKeyElement(r.Key, r.Member)
}

func (r ZIncrBy) validate() error {
	if err := checkScore(r.Delta); err != nil {
		return err
	}

	return checkKeyElement(r.Key, r.Member)
}

func (r ZCard) validate() error {
	return checkKey(r.Key)
}

func (r ZRank) validate() error {
	return checkKeyElement(r.Key, r.Member)
}

func (r ZRange) validate() error {
	return checkKey(r.Key)
}

func (r ZRangeByScore) validate() error {
	if err := checkScore(r.Min); err != nil {
		return err
	}

	if err := checkScore(r.Max); err != nil {
		return err
	}

	if r.Offset < 0 || r.Count < 0 {
		return newError(StatusBadRequest, "offset and count must not be negative")
	}

	return checkKey(r.Key)
}

/*
@decodeScan reads a SCAN request, the only one here without a key.
*/
func decodeScan(d *Decoder) Request {
	r := Scan{Cursor: d.NextUint()}
	r.Count = int(d.NextInt())
	r.Match = d.NextString()
	r.Kind = d.NextString()

	return r
}

/*
@decodeCollection reads a request on a collection, which starts with the key.
*/
func decodeCollection(op Op, d *Decoder) (Request, error) {
	key := d.NextString()

	switch op {
	case OpType:
		return Type{Key: key}, nil

	case OpHSet:
		r := HSet{Key: key}

		for d.More() {
			field := d.NextString()
			r.Fields = append(r.Fields, FieldValue{Field: field, Value: d.NextBytes()})
		}

		return r, nil

	case OpHGet:
		return HGet{Key: key, Field: d.NextString()}, nil

	case OpHDel:
		return HDel{Key: key, Fields: nextKeys(d)}, nil

	case OpHLen:
		return HLen{Key: key}, nil

	case OpHGetAll:
		return HGetAll{Key: key}, nil

	case OpHIncrBy:
		field := d.NextString()

		return HIncrBy{Key: key, Field: field, Delta: d.NextInt()}, nil

	case OpLPush, OpRPush:
		r := Push{Key: key, Head: op == OpLPush}

		for d.More() {
			r.Values = append(r.Values, d.NextBytes())
		}

		return r, nil

	case OpLPop, OpRPop:
		return Pop{Key: key, Count: int(d.NextInt()), Head: op == OpLPop}, nil

	case OpLLen:
		return LLen{Key: key}, nil

	case OpLRange:
		start := d.NextInt()

		return LRange{Key: key, Start: start, Stop: d.NextInt()}, nil

	case OpLTrim:
		start := d.NextInt()

		return LTrim{Key: key, Start: start, Stop: d.NextInt()}, nil

	case OpSAdd:
		return SAdd{Key: key, Members: nextKeys(d)}, nil

	case OpSRem:
		return SRem{Key: key, Members: nextKeys(d)}, nil

	case OpSIsMember:
		return SIsMember{Key: key, Member: d.NextString()}, nil

	case OpSCard:
		return SCard{Key: key}, nil

	case OpSMembers:
		return SMembers{Key: key}, nil

	case OpZAdd:
		r := ZAdd{Key: key}

		for d.More() {
			member := d.NextString()
			r.Members = append(r.Members, ScoredMember{Member: member, Score: d.NextFloat()})
		}

		return r, nil

	case OpZRem:
		return ZRem{Key: key, Members: nextKeys(d)}, nil

	case OpZScore:
		return ZScore{Key: key, Member: d.NextString()}, nil

	case OpZIncrBy:
		member := d.NextString()

		return ZIncrBy{Key: key, Member: member, Delta: d.NextFloat()}, nil

	case OpZCard:
		return ZCard{Key: key}, nil

	case OpZRank:
		member := d.NextString()
		flags, err := nextFlags(d, op, flagRev)

		return ZRank{Key: key, Member: member, Rev: flags&flagRev != 0}, err

	case OpZRange:
		start := d.NextInt()
		stop := d.NextInt()
		flags, err := nextFlags(d, op, flagRev)

		return ZRange{Key: key, Start: start, Stop: stop, Rev: flags&flagRev != 0}, err

	case OpZRangeByScore:
		r := ZRangeByScore{Key: key, Min: d.NextFloat()}
		r.Max = d.NextFloat()
		flags, err := nextFlags(d, op, flagRev|flagMinExcl|flagMaxExcl)
		r.Rev = flags&flagRev != 0
		r.MinExclusive = flags&flagMinExcl != 0
		r.MaxExclusive = flags&flagMaxExcl != 0
		r.Offset = int(d.NextInt())
		r.Count = int(d.NextInt())

		return r, err

	default:
		return nil, newError(StatusUnknownCommand, "unknown command %d", uint8(op))
	}
}

/*
@nextFlags reads flags and rejects unknown ones: silently ignoring a future
option is worse.
*/
func nextFlags(d *Decoder, op Op, known uint64) (uint64, error) {
	flags := d.NextUint()

	if unknown := flags &^ known; unknown != 0 {
		return 0, newError(StatusBadRequest, "%s: unknown flags %#x", op, unknown)
	}

	return flags, nil
}

/*
@flag returns bit if b is true and 0 if not.
*/
func flag(b bool, bit uint64) uint64 {
	if b {
		return bit
	}

	return 0
}

/*
@argsSize is the most bytes the items take as arguments.
*/
func argsSize[T ~string | ~[]byte](items []T) int {
	size := 0

	for _, item := range items {
		size += len(item) + binary.MaxVarintLen64
	}

	return size
}

/*
@checkElements checks a request with n elements, size bytes long in all,
that takes args arguments with the key. The size limit keeps every valid
request inside MaxFrame.
*/
func checkElements(key string, n, args, size int) error {
	if err := checkKey(key); err != nil {
		return err
	}

	if n == 0 {
		return newError(StatusBadRequest, "at least one element is required")
	}

	if args > MaxArgs {
		return newError(StatusBadRequest, "at most %d arguments are allowed", MaxArgs)
	}

	if size > MaxValue {
		return newError(StatusBadRequest, "the elements must be at most %d bytes long in all", MaxValue)
	}

	return nil
}

func checkMembers(key string, members []string) error {
	size := 0

	for _, m := range members {
		if err := checkElement(m); err != nil {
			return err
		}

		size += len(m)
	}

	return checkElements(key, len(members), 1+len(members), size)
}

func checkKeyElement(key, element string) error {
	if err := checkKey(key); err != nil {
		return err
	}

	return checkElement(element)
}

/*
@checkElement checks a field or a member. Unlike a key, it may be empty.
*/
func checkElement(element string) error {
	if len(element) > MaxKey {
		return newError(StatusBadRequest, "a field or member must be at most %d bytes long", MaxKey)
	}

	return nil
}

func checkScore(score float64) error {
	if math.IsNaN(score) {
		return newError(StatusBadRequest, "a score must be a number, not NaN")
	}

	return nil
}
