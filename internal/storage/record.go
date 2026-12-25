/*
Package storage keeps the keyspace on disk: a journal of changes and snapshots
of the whole keyspace. It knows nothing about the engine or the wire protocol.
*/
package storage

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"math"
)

/*
Op is the kind of a record.
*/
type Op uint8

const (
	OpSet      Op = 1  // Key, Value, ExpireAt: a string
	OpDel      Op = 2  // Key: a key of any type
	OpExpireAt Op = 3  // Key, ExpireAt; 0 removes the TTL
	OpEnd      Op = 4  // Count: the last record of a snapshot
	OpHSet     Op = 5  // Key, Field, Value
	OpHDel     Op = 6  // Key, Field
	OpLPush    Op = 7  // Key, Value: at the head of a list
	OpRPush    Op = 8  // Key, Value: at the tail of a list
	OpLPop     Op = 9  // Key, Count: from the head of a list
	OpRPop     Op = 10 // Key, Count: from the tail of a list
	OpSAdd     Op = 11 // Key, Field: a member of a set
	OpSRem     Op = 12 // Key, Field
	OpZAdd     Op = 13 // Key, Field, Score: a member of a sorted set
	OpZRem     Op = 14 // Key, Field
	OpBatch    Op = 15 // Batch: changes that are replayed all or none
)

/*
Record is one change to the keyspace, or the end of a snapshot. Each op uses
only some of the fields, see the Op constants.
ExpireAt is absolute, in unix milliseconds, and 0 if the key does not expire,
so replaying a record gives the same result whenever it happens.
*/
type Record struct {
	Op       Op
	Key      string
	Field    string // a hash field or a member of a set or sorted set
	Value    []byte
	ExpireAt int64
	Count    uint64
	Score    float64
	Batch    []Record // the records of an OpBatch, none of them a Batch or an End
}

/*
On disk a record is

	length u32 | crc32c u32 | op u8 | body

length and the checksum cover the op and the body. The body holds the fields
of the op in the order of its layout: Key, Field and Value are a uvarint length
followed by the bytes; ExpireAt, Count and Score are 8 bytes big-endian, Score
as its IEEE 754 bits. An OpBatch body holds the records of the batch, each in this same form.
*/
const (
	recordHeader = 8
	maxRecord    = 1 << 30
)

var (
	ErrRecordTooLarge = errors.New("storage: record too large")

	errMalformed = errors.New("malformed record")

	castagnoli = crc32.MakeTable(crc32.Castagnoli)
)

type part uint8

const (
	partKey part = iota
	partField
	partValue
	partExpireAt
	partCount
	partScore
	partBatch
)

/*
layouts lists the fields of each op in their on-disk order.
*/
var layouts = [...][]part{
	OpSet:      {partKey, partValue, partExpireAt},
	OpDel:      {partKey},
	OpExpireAt: {partKey, partExpireAt},
	OpEnd:      {partCount},
	OpHSet:     {partKey, partField, partValue},
	OpHDel:     {partKey, partField},
	OpLPush:    {partKey, partValue},
	OpRPush:    {partKey, partValue},
	OpLPop:     {partKey, partCount},
	OpRPop:     {partKey, partCount},
	OpSAdd:     {partKey, partField},
	OpSRem:     {partKey, partField},
	OpZAdd:     {partKey, partField, partScore},
	OpZRem:     {partKey, partField},
	OpBatch:    {partBatch},
}

var opNames = [...]string{
	OpSet:      "Set",
	OpDel:      "Del",
	OpExpireAt: "ExpireAt",
	OpEnd:      "End",
	OpHSet:     "HSet",
	OpHDel:     "HDel",
	OpLPush:    "LPush",
	OpRPush:    "RPush",
	OpLPop:     "LPop",
	OpRPop:     "RPop",
	OpSAdd:     "SAdd",
	OpSRem:     "SRem",
	OpZAdd:     "ZAdd",
	OpZRem:     "ZRem",
	OpBatch:    "Batch",
}

func (op Op) String() string {
	if int(op) < len(opNames) && opNames[op] != "" {
		return opNames[op]
	}

	return fmt.Sprintf("Op(%d)", uint8(op))
}

func layout(op Op) ([]part, bool) {
	if int(op) >= len(layouts) || layouts[op] == nil {
		return nil, false
	}

	return layouts[op], true
}

/*
@appendRecord appends r in its on-disk form to buf.
On an error it returns buf without the record.
*/
func appendRecord(buf []byte, r Record) ([]byte, error) {
	parts, ok := layout(r.Op)

	if !ok {
		return buf, fmt.Errorf("storage: unknown op %d", r.Op)
	}

	start := len(buf)

	buf = append(buf, make([]byte, recordHeader)...)
	buf = append(buf, byte(r.Op))

	for _, p := range parts {
		switch p {
		case partKey:
			buf = appendField(buf, r.Key)
		case partField:
			buf = appendField(buf, r.Field)
		case partValue:
			buf = appendField(buf, r.Value)
		case partExpireAt:
			buf = binary.BigEndian.AppendUint64(buf, uint64(r.ExpireAt))
		case partCount:
			buf = binary.BigEndian.AppendUint64(buf, r.Count)
		case partScore:
			buf = binary.BigEndian.AppendUint64(buf, math.Float64bits(r.Score))
		case partBatch:
			for _, inner := range r.Batch {
				if inner.Op == OpBatch || inner.Op == OpEnd {
					return buf[:start], fmt.Errorf("storage: a %s record inside a batch", inner.Op)
				}

				var err error

				if buf, err = appendRecord(buf, inner); err != nil {
					return buf[:start], err
				}
			}
		}
	}

	body := buf[start+recordHeader:]

	if len(body) > maxRecord {
		return buf[:start], ErrRecordTooLarge
	}

	binary.BigEndian.PutUint32(buf[start:], uint32(len(body)))
	binary.BigEndian.PutUint32(buf[start+4:], crc32.Checksum(body, castagnoli))

	return buf, nil
}

func appendField[T string | []byte](buf []byte, v T) []byte {
	buf = binary.AppendUvarint(buf, uint64(len(v)))

	return append(buf, v...)
}

/*
@decodeBody parses the op and body of a record whose checksum has been checked.
Value points into body, so the caller must not reuse body.
*/
func decodeBody(body []byte) (Record, error) {
	if len(body) == 0 {
		return Record{}, errMalformed
	}

	rec := Record{Op: Op(body[0])}
	parts, ok := layout(rec.Op)

	if !ok {
		return Record{}, fmt.Errorf("%w: unknown op %d", errMalformed, rec.Op)
	}

	f := fieldReader{buf: body[1:]}

	for _, p := range parts {
		switch p {
		case partKey:
			rec.Key = string(f.field())
		case partField:
			rec.Field = string(f.field())
		case partValue:
			rec.Value = f.field()
		case partExpireAt:
			rec.ExpireAt = int64(f.number())
		case partCount:
			rec.Count = f.number()
		case partScore:
			rec.Score = math.Float64frombits(f.number())
		case partBatch:
			rec.Batch = f.records()
		}
	}

	if err := f.end(); err != nil {
		return Record{}, err
	}

	return rec, nil
}

/*
fieldReader reads the fields of a body. It keeps the first error:
after it, every call returns a zero value, and end reports the error.
*/
type fieldReader struct {
	buf []byte
	err error
}

func (f *fieldReader) field() []byte {
	if f.err != nil {
		return nil
	}

	n, k := binary.Uvarint(f.buf)

	if k <= 0 || n > uint64(len(f.buf)-k) {
		f.err = errMalformed

		return nil
	}

	end := k + int(n)
	v := f.buf[k:end:end]
	f.buf = f.buf[end:]

	return v
}

func (f *fieldReader) number() uint64 {
	if f.err != nil {
		return 0
	}

	if len(f.buf) < 8 {
		f.err = errMalformed

		return 0
	}

	n := binary.BigEndian.Uint64(f.buf)
	f.buf = f.buf[8:]

	return n
}

/*
@records reads the rest of the body as records in their on-disk form, none of
them a Batch or an End.
*/
func (f *fieldReader) records() []Record {
	var recs []Record

	for len(f.buf) > 0 {
		if len(f.buf) < recordHeader {
			f.err = errMalformed

			return nil
		}

		length := binary.BigEndian.Uint32(f.buf)
		sum := binary.BigEndian.Uint32(f.buf[4:])
		rest := f.buf[recordHeader:]

		if length == 0 || uint64(length) > uint64(len(rest)) {
			f.err = errMalformed

			return nil
		}

		body := rest[:length:length]

		// Checked before decoding, so that batches nested on purpose cannot recurse deep.
		if op := Op(body[0]); op == OpBatch || op == OpEnd {
			f.err = fmt.Errorf("%w: a %s record inside a batch", errMalformed, op)

			return nil
		}

		if crc32.Checksum(body, castagnoli) != sum {
			f.err = fmt.Errorf("%w: checksum mismatch inside a batch", errMalformed)

			return nil
		}

		rec, err := decodeBody(body)

		if err != nil {
			f.err = err

			return nil
		}

		recs = append(recs, rec)
		f.buf = rest[length:]
	}

	return recs
}

/*
@end returns the first error, or an error if bytes are left over.
*/
func (f *fieldReader) end() error {
	if f.err == nil && len(f.buf) > 0 {
		f.err = errMalformed
	}

	return f.err
}
