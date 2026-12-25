package protocol

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"
)

/*
A payload is a sequence of arguments.
Each argument is its length as a uvarint followed by that many bytes.
A number is an 8-byte big-endian argument.
*/
var (
	ErrTooManyArgs = errors.New("too many arguments")

	errMissingArg = fmt.Errorf("%w: missing argument", ErrMalformed)
	errExtraArgs  = fmt.Errorf("%w: unexpected extra arguments", ErrMalformed)
	errBadNumber  = fmt.Errorf("%w: a number must be 8 bytes long", ErrMalformed)
)

/*
Encoder builds a payload. The zero value is ready to use.
*/
type Encoder struct {
	buf []byte
}

/*
@Grow reserves room for n more bytes.
*/
func (e *Encoder) Grow(n int) {
	e.buf = slices.Grow(e.buf, n)
}

func (e *Encoder) PutBytes(b []byte) {
	e.buf = binary.AppendUvarint(e.buf, uint64(len(b)))
	e.buf = append(e.buf, b...)
}

func (e *Encoder) PutString(s string) {
	e.buf = binary.AppendUvarint(e.buf, uint64(len(s)))
	e.buf = append(e.buf, s...)
}

func (e *Encoder) PutUint(n uint64) {
	e.buf = binary.AppendUvarint(e.buf, 8)
	e.buf = binary.BigEndian.AppendUint64(e.buf, n)
}

/*
@PutInt writes a signed number as its two's complement u64.
*/
func (e *Encoder) PutInt(n int64) {
	e.PutUint(uint64(n))
}

/*
@PutFloat writes a float as its IEEE 754 bits, an 8-byte argument like a number.
*/
func (e *Encoder) PutFloat(f float64) {
	e.PutUint(math.Float64bits(f))
}

func (e *Encoder) Payload() []byte {
	return e.buf
}

/*
Decoder reads a payload argument by argument. It keeps the first error:
after it, every call returns a zero value, and End reports the error.
*/
type Decoder struct {
	buf   []byte
	count int
	limit int // the most arguments to read, 0 for no limit
	err   error
}

/*
@NewDecoder reads a request payload, of at most MaxArgs arguments.
*/
func NewDecoder(payload []byte) *Decoder {
	return &Decoder{buf: payload, limit: MaxArgs}
}

/*
@newReplyDecoder reads a reply payload, which may hold any number of
arguments: only MaxFrame limits it.
*/
func newReplyDecoder(payload []byte) *Decoder {
	return &Decoder{buf: payload}
}

/*
@More reports whether arguments remain and no error has occurred.
*/
func (d *Decoder) More() bool {
	return d.err == nil && len(d.buf) > 0
}

/*
@NextBytes returns the next argument. It shares memory with the payload.
*/
func (d *Decoder) NextBytes() []byte {
	if d.err != nil {
		return nil
	}

	if len(d.buf) == 0 {
		d.err = errMissingArg

		return nil
	}

	if d.limit > 0 && d.count == d.limit {
		d.err = ErrTooManyArgs

		return nil
	}

	n, w := binary.Uvarint(d.buf)

	if w <= 0 || n > uint64(len(d.buf)-w) {
		d.err = ErrMalformed

		return nil
	}

	end := w + int(n)
	arg := d.buf[w:end:end]

	d.buf = d.buf[end:]
	d.count++

	return arg
}

func (d *Decoder) NextString() string {
	return string(d.NextBytes())
}

func (d *Decoder) NextUint() uint64 {
	arg := d.NextBytes()

	if d.err != nil {
		return 0
	}

	if len(arg) != 8 {
		d.err = errBadNumber

		return 0
	}

	return binary.BigEndian.Uint64(arg)
}

func (d *Decoder) NextInt() int64 {
	return int64(d.NextUint())
}

func (d *Decoder) NextFloat() float64 {
	return math.Float64frombits(d.NextUint())
}

/*
End returns the first error, or an error if arguments remain unread.
*/
func (d *Decoder) End() error {
	if d.err == nil && len(d.buf) > 0 {
		d.err = errExtraArgs
	}

	return d.err
}
