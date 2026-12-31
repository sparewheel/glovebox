package storage

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"io"
)

/*
Every file starts with an 8-byte magic: the kind of file and the format version.
*/
const (
	journalMagic  = "GLBXJRN\x01"
	snapshotMagic = "GLBXSNP\x01"
	magicSize     = 8
)

/*
CorruptError reports a damaged file. Offset is where the damaged record starts;
everything before it is intact.

Torn means the damage looks like a write cut short by a crash: the record runs
past the end of the file, it is the last one, or only zero bytes follow it. A
record that is whole and only has a wrong length is not torn, see damagedLength.
Such a file can be truncated at Offset. Otherwise the damage is in the middle
of the file, and cutting there would throw away records that are intact.
*/
type CorruptError struct {
	Offset int64
	Torn   bool
	Reason string
}

func (e *CorruptError) Error() string {
	kind := "corrupt"

	if e.Torn {
		kind = "torn"
	}

	return fmt.Sprintf("storage: %s record at offset %d: %s", kind, e.Offset, e.Reason)
}

/*
reader reads the records of one file in order. It knows the file size and
checks every length against it before allocating, so a damaged length never
allocates more than the file holds. After an error, next keeps returning it.
*/
type reader struct {
	r      *bufio.Reader
	size   int64
	offset int64 // where the next record starts
	err    error
}

/*
@newReader checks the file header and returns a reader at the first record.
*/
func newReader(r io.Reader, size int64, magic string) (*reader, error) {
	rd := &reader{
		r:    bufio.NewReaderSize(r, 64<<10),
		size: size,
	}

	if size < magicSize {
		return nil, rd.torn("incomplete file header")
	}

	var head [magicSize]byte

	if _, err := io.ReadFull(rd.r, head[:]); err != nil {
		return nil, err
	}

	if string(head[:]) != magic {
		return nil, rd.corrupt("unknown file header")
	}

	rd.offset = magicSize

	return rd, nil
}

/*
@next returns the next record, io.EOF after the last one, or a *CorruptError.
*/
func (rd *reader) next() (Record, error) {
	if rd.err != nil {
		return Record{}, rd.err
	}

	rec, err := rd.read()

	if err != nil {
		rd.err = err
	}

	return rec, err
}

func (rd *reader) read() (Record, error) {
	left := rd.size - rd.offset

	if left == 0 {
		return Record{}, io.EOF
	}

	if left < recordHeader {
		return Record{}, rd.torn("incomplete record header")
	}

	var head [recordHeader]byte

	if _, err := io.ReadFull(rd.r, head[:]); err != nil {
		return Record{}, err
	}

	length := int64(binary.BigEndian.Uint32(head[:4]))
	sum := binary.BigEndian.Uint32(head[4:])
	left -= recordHeader

	switch {
	case length > left:
		// Enough for the largest record and the one after it.
		rest := make([]byte, min(left, 2*maxRecord+recordHeader))

		if _, err := io.ReadFull(rd.r, rest); err != nil {
			return Record{}, err
		}

		if damagedLength(rest, sum) {
			return Record{}, rd.corrupt("damaged record length")
		}

		return Record{}, rd.torn("record runs past the end of the file")
	case length == 0:
		return Record{}, rd.zeroTail(sum, left)
	case length > maxRecord:
		return Record{}, rd.corrupt("record too large")
	}

	body := make([]byte, length)

	if _, err := io.ReadFull(rd.r, body); err != nil {
		return Record{}, err
	}

	if crc32.Checksum(body, castagnoli) != sum {
		if length == left && !damagedLength(body, sum) {
			return Record{}, rd.torn("checksum mismatch in the last record")
		}

		return Record{}, rd.corrupt("checksum mismatch")
	}

	rec, err := decodeBody(body)

	if err != nil {
		return Record{}, rd.corrupt(err.Error())
	}

	rd.offset += recordHeader + length

	return rec, nil
}

/*
@damagedLength reports whether the record whose op and body start rest is whole
and only its length is wrong. The checksum does not cover the length, so it
still matches the bytes up to the real end of the record. There the file must
end or the next record begin, which rules out a match by chance.

Looking for any intact record in rest would not do: a batch cut short by a
crash holds intact records too.
*/
func damagedLength(rest []byte, sum uint32) bool {
	crc := ^uint32(0)

	for i, b := range rest {
		crc = castagnoli[byte(crc)^b] ^ (crc >> 8)

		if ^crc == sum && (i+1 == len(rest) || startsWithRecord(rest[i+1:])) {
			return true
		}
	}

	return false
}

func startsWithRecord(data []byte) bool {
	if len(data) < recordHeader {
		return false
	}

	length := binary.BigEndian.Uint32(data)
	sum := binary.BigEndian.Uint32(data[4:])
	body := data[recordHeader:]

	if length == 0 || uint64(length) > uint64(len(body)) {
		return false
	}

	return crc32.Checksum(body[:length], castagnoli) == sum
}

/*
@zeroTail decides about a record of length 0, which the writer never makes.
If only zero bytes follow, the file was extended but never written to, which a
crash can leave behind.
*/
func (rd *reader) zeroTail(sum uint32, left int64) error {
	if sum != 0 {
		return rd.corrupt("zero record length")
	}

	zero, err := onlyZeros(io.LimitReader(rd.r, left))

	if err != nil {
		return err
	}

	if !zero {
		return rd.corrupt("zero record length")
	}

	return rd.torn("only zero bytes up to the end of the file")
}

func (rd *reader) torn(reason string) error {
	return &CorruptError{
		Offset: rd.offset,
		Torn:   true,
		Reason: reason,
	}
}

func (rd *reader) corrupt(reason string) error {
	return &CorruptError{
		Offset: rd.offset,
		Reason: reason,
	}
}

func onlyZeros(r io.Reader) (bool, error) {
	buf := make([]byte, 32<<10)

	for {
		n, err := r.Read(buf)

		for _, b := range buf[:n] {
			if b != 0 {
				return false, nil
			}
		}

		if err == io.EOF {
			return true, nil
		}

		if err != nil {
			return false, err
		}
	}
}
