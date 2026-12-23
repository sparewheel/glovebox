package protocol

import (
	"encoding/binary"
	"fmt"
)

const (
	MaxKey   = 64<<10 - 1
	MaxValue = 64 << 20
	MaxArgs  = 1024
)

/*
Op is a command code.
*/
type Op uint8

const (
	OpPing   Op = 1
	OpGet    Op = 2
	OpSet    Op = 3
	OpDel    Op = 4
	OpExists Op = 5
)

func (op Op) String() string {
	switch op {
	case OpPing:
		return "PING"
	case OpGet:
		return "GET"
	case OpSet:
		return "SET"
	case OpDel:
		return "DEL"
	case OpExists:
		return "EXISTS"
	default:
		return fmt.Sprintf("Op(%d)", uint8(op))
	}
}

/*
Request is a command sent by a client: Ping, Get, Set, Del or Exists.
The set is closed: only this package can define requests.
*/
type Request interface {
	Op() Op
	encode(e *Encoder)
	validate() error
}

type Ping struct{}

type Get struct {
	Key string
}

type Set struct {
	Key   string
	Value []byte
}

type Del struct {
	Keys []string
}

/*
Exists counts the keys that exist. A repeated key is counted each time.
*/
type Exists struct {
	Keys []string
}

func (Ping) Op() Op {
	return OpPing
}

func (Get) Op() Op {
	return OpGet
}

func (Set) Op() Op {
	return OpSet
}

func (Del) Op() Op {
	return OpDel
}

func (Exists) Op() Op {
	return OpExists
}

func (Ping) encode(*Encoder) {}

func (r Get) encode(e *Encoder) {
	e.PutString(r.Key)
}

func (r Set) encode(e *Encoder) {
	e.Grow(len(r.Key) + len(r.Value) + 2*binary.MaxVarintLen64)
	e.PutString(r.Key)
	e.PutBytes(r.Value)
}

func (r Del) encode(e *Encoder) {
	putKeys(e, r.Keys)
}

func (r Exists) encode(e *Encoder) {
	putKeys(e, r.Keys)
}

func (Ping) validate() error {
	return nil
}

func (r Get) validate() error {
	return checkKey(r.Key)
}

func (r Set) validate() error {
	if err := checkKey(r.Key); err != nil {
		return err
	}

	if len(r.Value) > MaxValue {
		return newError(StatusBadRequest, "value must be at most %d bytes long", MaxValue)
	}

	return nil
}

func (r Del) validate() error {
	return checkKeys(r.Keys)
}

func (r Exists) validate() error {
	return checkKeys(r.Keys)
}

/*
@EncodeRequest checks req and returns its payload.
Errors are *Error values, the same ones the server would reply with.
*/
func EncodeRequest(req Request) ([]byte, error) {
	if err := req.validate(); err != nil {
		return nil, err
	}

	var e Encoder
	req.encode(&e)

	return e.Payload(), nil
}

/*
@DecodeRequest parses and checks a request payload.
Errors are *Error values carrying the status to reply with.
Byte slices in the result share memory with payload.
*/
func DecodeRequest(op Op, payload []byte) (Request, error) {
	d := NewDecoder(payload)

	var req Request

	switch op {
	case OpPing:
		req = Ping{}
	case OpGet:
		req = Get{Key: d.NextString()}
	case OpSet:
		key := d.NextString()
		req = Set{Key: key, Value: d.NextBytes()}
	case OpDel:
		req = Del{Keys: nextKeys(d)}
	case OpExists:
		req = Exists{Keys: nextKeys(d)}
	default:
		return nil, newError(StatusUnknownCommand, "unknown command %d", uint8(op))
	}

	if err := d.End(); err != nil {
		return nil, newError(StatusBadRequest, "%s: %v", op, err)
	}

	if err := req.validate(); err != nil {
		return nil, err
	}

	return req, nil
}

func putKeys(e *Encoder, keys []string) {
	for _, key := range keys {
		e.PutString(key)
	}
}

func nextKeys(d *Decoder) []string {
	var keys []string

	for d.More() {
		keys = append(keys, d.NextString())
	}

	return keys
}

func checkKey(key string) error {
	if len(key) == 0 || len(key) > MaxKey {
		return newError(StatusBadRequest, "key must be 1 to %d bytes long", MaxKey)
	}

	return nil
}

func checkKeys(keys []string) error {
	if len(keys) == 0 {
		return newError(StatusBadRequest, "at least one key is required")
	}

	if len(keys) > MaxArgs {
		return newError(StatusBadRequest, "at most %d keys are allowed", MaxArgs)
	}

	for _, key := range keys {
		if err := checkKey(key); err != nil {
			return err
		}
	}

	return nil
}
