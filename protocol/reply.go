package protocol

import (
	"encoding/binary"
	"errors"
	"fmt"
	"time"
)

type Status uint8

const (
	StatusOK             Status = 0
	StatusNotFound       Status = 1
	StatusBadRequest     Status = 2
	StatusUnknownCommand Status = 3
	StatusUnavailable    Status = 4
	StatusWrongType      Status = 5
	StatusUnauthorized   Status = 6
	StatusOutOfMemory    Status = 7
)

func (s Status) String() string {
	switch s {
	case StatusOK:
		return "OK"
	case StatusNotFound:
		return "NOT_FOUND"
	case StatusBadRequest:
		return "BAD_REQUEST"
	case StatusUnknownCommand:
		return "UNKNOWN_COMMAND"
	case StatusUnavailable:
		return "UNAVAILABLE"
	case StatusWrongType:
		return "WRONG_TYPE"
	case StatusUnauthorized:
		return "UNAUTHORIZED"
	case StatusOutOfMemory:
		return "OUT_OF_MEMORY"
	default:
		return fmt.Sprintf("Status(%d)", uint8(s))
	}
}

/*
Error is a failed request. The connection stays usable after it.
*/
type Error struct {
	Status  Status
	Message string
}

func (e *Error) Error() string {
	if e.Message == "" {
		return e.Status.String()
	}

	return e.Message
}

/*
ErrNotFound means the key does not exist.
*/
var ErrNotFound = &Error{Status: StatusNotFound, Message: "key not found"}

func newError(status Status, format string, args ...any) error {
	return &Error{Status: status, Message: fmt.Sprintf(format, args...)}
}

/*
Reply is the server's answer to a request.
*/
type Reply struct {
	Status  Status
	Payload []byte
}

func OKReply() Reply {
	return Reply{Status: StatusOK}
}

func ValueReply(value []byte) Reply {
	var e Encoder
	e.Grow(len(value) + binary.MaxVarintLen64)
	e.PutBytes(value)

	return Reply{Status: StatusOK, Payload: e.Payload()}
}

func CountReply(n uint64) Reply {
	var e Encoder
	e.PutUint(n)

	return Reply{Status: StatusOK, Payload: e.Payload()}
}

/*
@ErrorReply turns err into a reply.
An *Error keeps its status; any other error means the server could not run the command.
*/
func ErrorReply(err error) Reply {
	var pe *Error

	if !errors.As(err, &pe) {
		pe = &Error{Status: StatusUnavailable, Message: err.Error()}
	}

	if pe.Status == StatusNotFound {
		return Reply{Status: StatusNotFound}
	}

	var e Encoder

	e.PutString(pe.Message)

	return Reply{Status: pe.Status, Payload: e.Payload()}
}

/*
@Err returns nil for StatusOK, ErrNotFound for StatusNotFound and an *Error for any other status.
*/
func (r Reply) Err() error {
	switch r.Status {
	case StatusOK:
		return nil
	case StatusNotFound:
		return ErrNotFound
	}

	d := NewDecoder(r.Payload)
	message := d.NextString()

	if d.End() != nil {
		message = ""
	}

	return &Error{Status: r.Status, Message: message}
}

/*
@Value decodes the reply to Get. It shares memory with the payload.
*/
func (r Reply) Value() ([]byte, error) {
	if err := r.Err(); err != nil {
		return nil, err
	}

	d := NewDecoder(r.Payload)
	value := d.NextBytes()

	if err := d.End(); err != nil {
		return nil, err
	}

	return value, nil
}

/*
@Count decodes the reply to Del and Exists.
*/
func (r Reply) Count() (uint64, error) {
	if err := r.Err(); err != nil {
		return 0, err
	}

	d := NewDecoder(r.Payload)
	n := d.NextUint()

	if err := d.End(); err != nil {
		return 0, err
	}

	return n, nil
}

/*
@IntReply answers Incr.
*/
func IntReply(n int64) Reply {
	var e Encoder
	e.PutInt(n)

	return Reply{Status: StatusOK, Payload: e.Payload()}
}

/*
@TTLReply answers TTL: the remaining time, or NoTTL for a key that does not
expire, which is sent as an empty reply.
*/
func TTLReply(ttl time.Duration) Reply {
	if ttl < 0 {
		return OKReply()
	}

	return CountReply(toMillis(ttl))
}

/*
@Int decodes the reply to Incr.
*/
func (r Reply) Int() (int64, error) {
	n, err := r.Count()

	return int64(n), err
}

/*
@TTL decodes the reply to TTL: the remaining time rounded up to a millisecond,
NoTTL for a key that does not expire, or ErrNotFound for a missing key.
*/
func (r Reply) TTL() (time.Duration, error) {
	if err := r.Err(); err != nil {
		return 0, err
	}

	if len(r.Payload) == 0 {
		return NoTTL, nil
	}

	ms, err := r.Count()

	if err != nil {
		return 0, err
	}

	return fromMillis(ms), nil
}
