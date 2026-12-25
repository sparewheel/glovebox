package protocol

import (
	"encoding/binary"
	"math"
)

/*
Replies to commands on collections. A list of elements takes one argument per
element, and a score is an 8-byte IEEE 754 number. Such a reply may hold any
number of arguments: only MaxFrame limits it.
*/

/*
@KindReply answers Type with the name of the kind, such as KindHash.
*/
func KindReply(kind string) Reply {
	return ValueReply([]byte(kind))
}

/*
@Kind decodes the reply to Type: the kind's name, or ErrNotFound for a missing key.
*/
func (r Reply) Kind() (string, error) {
	value, err := r.Value()

	return string(value), err
}

/*
@FloatReply answers ZScore and ZIncrBy.
*/
func FloatReply(f float64) Reply {
	var e Encoder
	e.PutFloat(f)

	return Reply{Status: StatusOK, Payload: e.Payload()}
}

/*
@Float decodes the reply to ZScore and ZIncrBy.
*/
func (r Reply) Float() (float64, error) {
	bits, err := r.Count()

	return math.Float64frombits(bits), err
}

/*
@ValuesReply answers LRange and Pop.
*/
func ValuesReply(values [][]byte) Reply {
	var e Encoder
	e.Grow(argsSize(values))

	for _, v := range values {
		e.PutBytes(v)
	}

	return Reply{Status: StatusOK, Payload: e.Payload()}
}

/*
@Values decodes the reply to LRange and Pop. The values share memory with the payload.
*/
func (r Reply) Values() ([][]byte, error) {
	d, err := r.elements()

	if err != nil {
		return nil, err
	}

	var values [][]byte

	for d.More() {
		values = append(values, d.NextBytes())
	}

	if err := d.End(); err != nil {
		return nil, err
	}

	return values, nil
}

/*
@StringsReply answers SMembers.
*/
func StringsReply(items []string) Reply {
	var e Encoder
	e.Grow(argsSize(items))
	putKeys(&e, items)

	return Reply{Status: StatusOK, Payload: e.Payload()}
}

/*
@Strings decodes the reply to SMembers.
*/
func (r Reply) Strings() ([]string, error) {
	d, err := r.elements()

	if err != nil {
		return nil, err
	}

	items := nextKeys(d)

	if err := d.End(); err != nil {
		return nil, err
	}

	return items, nil
}

/*
@PairsReply answers HGetAll: each field followed by its value.
*/
func PairsReply(pairs []FieldValue) Reply {
	size := 0

	for _, p := range pairs {
		size += len(p.Field) + len(p.Value) + 2*binary.MaxVarintLen64
	}

	var e Encoder
	e.Grow(size)

	for _, p := range pairs {
		e.PutString(p.Field)
		e.PutBytes(p.Value)
	}

	return Reply{Status: StatusOK, Payload: e.Payload()}
}

/*
@Pairs decodes the reply to HGetAll. The values share memory with the payload.
*/
func (r Reply) Pairs() ([]FieldValue, error) {
	d, err := r.elements()

	if err != nil {
		return nil, err
	}

	var pairs []FieldValue

	for d.More() {
		field := d.NextString()
		pairs = append(pairs, FieldValue{Field: field, Value: d.NextBytes()})
	}

	if err := d.End(); err != nil {
		return nil, err
	}

	return pairs, nil
}

/*
@ScoredReply answers ZRange and ZRangeByScore: each member followed by its score.
*/
func ScoredReply(members []ScoredMember) Reply {
	size := 0

	for _, m := range members {
		size += len(m.Member) + 2*binary.MaxVarintLen64
	}

	var e Encoder
	e.Grow(size)

	for _, m := range members {
		e.PutString(m.Member)
		e.PutFloat(m.Score)
	}

	return Reply{Status: StatusOK, Payload: e.Payload()}
}

/*
@Scored decodes the reply to ZRange and ZRangeByScore.
*/
func (r Reply) Scored() ([]ScoredMember, error) {
	d, err := r.elements()

	if err != nil {
		return nil, err
	}

	var members []ScoredMember

	for d.More() {
		member := d.NextString()
		members = append(members, ScoredMember{Member: member, Score: d.NextFloat()})
	}

	if err := d.End(); err != nil {
		return nil, err
	}

	return members, nil
}

/*
@ScanReply answers Scan: the cursor for the next call, then the keys.
*/
func ScanReply(cursor uint64, keys []string) Reply {
	var e Encoder
	e.Grow(argsSize(keys) + 2*binary.MaxVarintLen64)
	e.PutUint(cursor)
	putKeys(&e, keys)

	return Reply{Status: StatusOK, Payload: e.Payload()}
}

/*
@Scan decodes the reply to Scan.
*/
func (r Reply) Scan() (cursor uint64, keys []string, err error) {
	d, err := r.elements()

	if err != nil {
		return 0, nil, err
	}

	cursor = d.NextUint()
	keys = nextKeys(d)

	if err := d.End(); err != nil {
		return 0, nil, err
	}

	return cursor, keys, nil
}

/*
@elements checks the status and returns a decoder of the payload with no
limit on the number of arguments.
*/
func (r Reply) elements() (*Decoder, error) {
	if err := r.Err(); err != nil {
		return nil, err
	}

	return newReplyDecoder(r.Payload), nil
}
