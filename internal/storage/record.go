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
)

/*
Op is the kind of a record.
*/
type Op uint8

const (
	OpSet      Op = 1 // Key, Value, ExpireAt
	OpDel      Op = 2 // Key
	OpExpireAt Op = 3 // Key, ExpireAt; 0 removes the TTL
	OpEnd      Op = 4 // Count: the last record of a snapshot
)

/*
Record is one change to the keyspace, or the end of a snapshot.
ExpireAt is absolute, in unix milliseconds, and 0 if the key does not expire,
so replaying a record gives the same result whenever it happens.
*/
type Record struct {
	Op       Op
	Key      string
	Value    []byte
	ExpireAt int64
	Count    uint64
}

/*
On disk a record is

	length u32 | crc32c u32 | op u8 | body

length and the checksum cover the op and the body. In the body Key and Value
are a uvarint length followed by the bytes, ExpireAt and Count are 8 bytes
big-endian.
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

/*
@appendRecord appends r in its on-disk form to buf.
On an error it returns buf without the record.
*/
func appendRecord(buf []byte, r Record) ([]byte, error) {
	start := len(buf)

	buf = append(buf, make([]byte, recordHeader)...)
	buf = append(buf, byte(r.Op))

	switch r.Op {
	case OpSet:
		buf = appendField(buf, r.Key)
		buf = appendField(buf, r.Value)
		buf = binary.BigEndian.AppendUint64(buf, uint64(r.ExpireAt))
	case OpDel:
		buf = appendField(buf, r.Key)
	case OpExpireAt:
		buf = appendField(buf, r.Key)
		buf = binary.BigEndian.AppendUint64(buf, uint64(r.ExpireAt))
	case OpEnd:
		buf = binary.BigEndian.AppendUint64(buf, r.Count)
	default:
		return buf[:start], fmt.Errorf("storage: unknown op %d", r.Op)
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
	f := fieldReader{buf: body[1:]}

	switch rec.Op {
	case OpSet:
		rec.Key = string(f.field())
		rec.Value = f.field()
		rec.ExpireAt = int64(f.number())
	case OpDel:
		rec.Key = string(f.field())
	case OpExpireAt:
		rec.Key = string(f.field())
		rec.ExpireAt = int64(f.number())
	case OpEnd:
		rec.Count = f.number()
	default:
		return Record{}, fmt.Errorf("%w: unknown op %d", errMalformed, rec.Op)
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
@end returns the first error, or an error if bytes are left over.
*/
func (f *fieldReader) end() error {
	if f.err == nil && len(f.buf) > 0 {
		f.err = errMalformed
	}

	return f.err
}
