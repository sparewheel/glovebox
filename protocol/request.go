package protocol

import (
	"encoding/binary"
	"fmt"
	"time"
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
	OpPing    Op = 1
	OpGet     Op = 2
	OpSet     Op = 3
	OpDel     Op = 4
	OpExists  Op = 5
	OpExpire  Op = 6
	OpTTL     Op = 7
	OpPersist Op = 8
	OpIncr    Op = 9
)

/*
setNX is a SET flag: store the value only if the key does not exist.
*/
const setNX = 1 << 0

var opNames = [...]string{
	OpPing:          "PING",
	OpAuth:          "AUTH",
	OpGet:           "GET",
	OpSet:           "SET",
	OpDel:           "DEL",
	OpExists:        "EXISTS",
	OpExpire:        "EXPIRE",
	OpTTL:           "TTL",
	OpPersist:       "PERSIST",
	OpIncr:          "INCR",
	OpType:          "TYPE",
	OpScan:          "SCAN",
	OpHSet:          "HSET",
	OpHGet:          "HGET",
	OpHDel:          "HDEL",
	OpHLen:          "HLEN",
	OpHGetAll:       "HGETALL",
	OpHIncrBy:       "HINCRBY",
	OpLPush:         "LPUSH",
	OpRPush:         "RPUSH",
	OpLPop:          "LPOP",
	OpRPop:          "RPOP",
	OpLLen:          "LLEN",
	OpLRange:        "LRANGE",
	OpLTrim:         "LTRIM",
	OpSAdd:          "SADD",
	OpSRem:          "SREM",
	OpSIsMember:     "SISMEMBER",
	OpSCard:         "SCARD",
	OpSMembers:      "SMEMBERS",
	OpZAdd:          "ZADD",
	OpZRem:          "ZREM",
	OpZScore:        "ZSCORE",
	OpZIncrBy:       "ZINCRBY",
	OpZCard:         "ZCARD",
	OpZRank:         "ZRANK",
	OpZRange:        "ZRANGE",
	OpZRangeByScore: "ZRANGEBYSCORE",
	OpSubscribe:     "SUBSCRIBE",
	OpUnsubscribe:   "UNSUBSCRIBE",
	OpPublish:       "PUBLISH",
	OpExec:          "EXEC",
	OpInfo:          "INFO",
}

func (op Op) String() string {
	if int(op) < len(opNames) && opNames[op] != "" {
		return opNames[op]
	}

	return fmt.Sprintf("Op(%d)", uint8(op))
}

/*
Request is a command sent by a client. The set is closed: only this package
can define requests. Commands on strings and keys are here, commands on
collections are in collection_request.go.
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

/*
Set stores a value. TTL 0 means the key does not expire; NX stores the value only if the key does not exist.
The reply is a count: 1 if the value was stored, 0 if NX found the key.
*/
type Set struct {
	Key   string
	Value []byte
	TTL   time.Duration
	NX    bool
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

/*
Expire sets the key's time to live; TTL 0 deletes the key at once.
The reply is a count: 1 if the key exists, 0 if not.
*/
type Expire struct {
	Key string
	TTL time.Duration
}

/*
TTL asks for the key's remaining time to live, see Reply.TTL.
*/
type TTL struct {
	Key string
}

/*
Persist removes the key's time to live.
The reply is a count: 1 if a TTL was removed, 0 if not.
*/
type Persist struct {
	Key string
}

/*
Incr adds Delta to the integer stored at Key, starting from 0 if the key does not exist.
DECR is Incr with a negative Delta. The reply is the new value, see Reply.Int.
*/
type Incr struct {
	Key   string
	Delta int64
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

func (Expire) Op() Op {
	return OpExpire
}

func (TTL) Op() Op {
	return OpTTL
}

func (Persist) Op() Op {
	return OpPersist
}

func (Incr) Op() Op {
	return OpIncr
}

func (Ping) encode(*Encoder) {}

func (r Get) encode(e *Encoder) {
	e.PutString(r.Key)
}

func (r Set) encode(e *Encoder) {
	e.Grow(len(r.Key) + len(r.Value) + 4*binary.MaxVarintLen64 + 16)
	e.PutString(r.Key)
	e.PutBytes(r.Value)

	// Without options, keep the short form that v0.0.1 servers understand.
	if r.TTL == 0 && !r.NX {
		return
	}

	var flags uint64

	if r.NX {
		flags |= setNX
	}

	e.PutUint(toMillis(r.TTL))
	e.PutUint(flags)
}

func (r Del) encode(e *Encoder) {
	putKeys(e, r.Keys)
}

func (r Exists) encode(e *Encoder) {
	putKeys(e, r.Keys)
}

func (r Expire) encode(e *Encoder) {
	e.PutString(r.Key)
	e.PutUint(toMillis(r.TTL))
}

func (r TTL) encode(e *Encoder) {
	e.PutString(r.Key)
}

func (r Persist) encode(e *Encoder) {
	e.PutString(r.Key)
}

func (r Incr) encode(e *Encoder) {
	e.PutString(r.Key)
	e.PutInt(r.Delta)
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

	return checkTTL(r.TTL)
}

func (r Del) validate() error {
	return checkKeys(r.Keys)
}

func (r Exists) validate() error {
	return checkKeys(r.Keys)
}

func (r Expire) validate() error {
	if err := checkKey(r.Key); err != nil {
		return err
	}

	return checkTTL(r.TTL)
}

func (r TTL) validate() error {
	return checkKey(r.Key)
}

func (r Persist) validate() error {
	return checkKey(r.Key)
}

func (r Incr) validate() error {
	return checkKey(r.Key)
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

	var (
		req Request
		err error
	)

	switch op {
	case OpPing:
		req = Ping{}
	case OpGet:
		req = Get{Key: d.NextString()}
	case OpSet:
		req, err = decodeSet(d)
	case OpDel:
		req = Del{Keys: nextKeys(d)}
	case OpExists:
		req = Exists{Keys: nextKeys(d)}
	case OpExpire:
		key := d.NextString()
		req = Expire{Key: key, TTL: fromMillis(d.NextUint())}
	case OpTTL:
		req = TTL{Key: d.NextString()}
	case OpPersist:
		req = Persist{Key: d.NextString()}
	case OpIncr:
		key := d.NextString()
		req = Incr{Key: key, Delta: d.NextInt()}
	case OpSubscribe, OpUnsubscribe, OpPublish:
		req = decodePubSub(op, d)
	case OpExec:
		req, err = decodeExec(d)
	case OpAuth:
		req = Auth{Password: d.NextString()}
	case OpInfo:
		req = Info{}
	case OpScan:
		req = decodeScan(d)
	default:
		req, err = decodeCollection(op, d)
	}

	if err != nil {
		return nil, err
	}

	if err := d.End(); err != nil {
		return nil, newError(StatusBadRequest, "%s: %v", op, err)
	}

	if err := req.validate(); err != nil {
		return nil, err
	}

	return req, nil
}

/*
@decodeSet reads the key, the value and the optional TTL and flags.
Without options it is the short form sent by v0.0.1 clients.
*/
func decodeSet(d *Decoder) (Request, error) {
	key := d.NextString()
	r := Set{Key: key, Value: d.NextBytes()}

	if !d.More() {
		return r, nil
	}

	r.TTL = fromMillis(d.NextUint())
	flags := d.NextUint()

	// Reject unknown flags: silently ignoring a future option is worse.
	if unknown := flags &^ setNX; unknown != 0 {
		return nil, newError(StatusBadRequest, "SET: unknown flags %#x", unknown)
	}

	r.NX = flags&setNX != 0

	return r, nil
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
