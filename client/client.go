package client

import (
	"context"
	"time"

	"github.com/sparewheel/glovebox/protocol"
)

/*
Error is a failed request, reported by the server or rejected before sending.
The connection stays usable after it.
*/
type Error = protocol.Error

/*
ErrNotFound is returned when the key, the field or the member does not exist.
*/
var ErrNotFound = protocol.ErrNotFound

/*
NoTTL is returned by TTL for a key that does not expire.
*/
const NoTTL = protocol.NoTTL

/*
SetOption changes how Set and SetNX store a value.
*/
type SetOption func(r *protocol.Set)

/*
@WithTTL makes the key expire after ttl, rounded up to a whole millisecond.
*/
func WithTTL(ttl time.Duration) SetOption {
	return func(r *protocol.Set) {
		r.TTL = ttl
	}
}

func (c *Client) Ping(ctx context.Context) error {
	reply, err := c.do(ctx, protocol.Ping{})

	if err != nil {
		return err
	}

	return reply.Err()
}

/*
@Get returns the value of key, or ErrNotFound.
*/
func (c *Client) Get(ctx context.Context, key string) ([]byte, error) {
	reply, err := c.do(ctx, protocol.Get{Key: key})

	if err != nil {
		return nil, err
	}

	return reply.Value()
}

/*
@Set stores value under key, replacing the value and any TTL the key had.
*/
func (c *Client) Set(ctx context.Context, key string, value []byte, opts ...SetOption) error {
	_, err := c.set(ctx, protocol.Set{Key: key, Value: value}, opts)

	return err
}

/*
@SetNX stores value only if key does not exist, and reports whether it did.
*/
func (c *Client) SetNX(ctx context.Context, key string, value []byte, opts ...SetOption) (bool, error) {
	return c.set(ctx, protocol.Set{Key: key, Value: value, NX: true}, opts)
}

/*
@Del removes keys and returns how many of them existed.
*/
func (c *Client) Del(ctx context.Context, keys ...string) (int, error) {
	return c.count(ctx, protocol.Del{Keys: keys})
}

/*
@Exists returns how many of keys exist, counting a repeated key each time.
*/
func (c *Client) Exists(ctx context.Context, keys ...string) (int, error) {
	return c.count(ctx, protocol.Exists{Keys: keys})
}

/*
@Expire sets the key's time to live and reports whether the key exists.
A ttl of 0 deletes the key at once.
*/
func (c *Client) Expire(ctx context.Context, key string, ttl time.Duration) (bool, error) {
	return c.flag(ctx, protocol.Expire{Key: key, TTL: ttl})
}

/*
@TTL returns the key's remaining time to live, NoTTL if it does not expire,
or ErrNotFound.
*/
func (c *Client) TTL(ctx context.Context, key string) (time.Duration, error) {
	reply, err := c.do(ctx, protocol.TTL{Key: key})

	if err != nil {
		return 0, err
	}

	return reply.TTL()
}

/*
@Persist removes the key's TTL and reports whether it had one.
*/
func (c *Client) Persist(ctx context.Context, key string) (bool, error) {
	return c.flag(ctx, protocol.Persist{Key: key})
}

/*
@Incr adds 1 to the integer stored at key and returns the new value.
A missing key counts as 0.
*/
func (c *Client) Incr(ctx context.Context, key string) (int64, error) {
	return c.IncrBy(ctx, key, 1)
}

/*
@Decr subtracts 1 from the integer stored at key and returns the new value.
*/
func (c *Client) Decr(ctx context.Context, key string) (int64, error) {
	return c.IncrBy(ctx, key, -1)
}

/*
@IncrBy adds delta to the integer stored at key and returns the new value.
A value that is not an integer, or an overflow, gives an *Error.
*/
func (c *Client) IncrBy(ctx context.Context, key string, delta int64) (int64, error) {
	reply, err := c.do(ctx, protocol.Incr{Key: key, Delta: delta})

	if err != nil {
		return 0, err
	}

	return reply.Int()
}

func (c *Client) set(ctx context.Context, req protocol.Set, opts []SetOption) (bool, error) {
	for _, opt := range opts {
		opt(&req)
	}

	reply, err := c.do(ctx, req)

	if err != nil {
		return false, err
	}

	if err := reply.Err(); err != nil {
		return false, err
	}

	// A v0.0.1 server answers SET with a plain OK.
	if len(reply.Payload) == 0 {
		return true, nil
	}

	n, err := reply.Count()

	return n == 1, err
}

/*
@flag runs a request whose reply is a count of 1 or 0.
*/
func (c *Client) flag(ctx context.Context, req protocol.Request) (bool, error) {
	n, err := c.count(ctx, req)

	return n == 1, err
}

func (c *Client) count(ctx context.Context, req protocol.Request) (int, error) {
	reply, err := c.do(ctx, req)

	if err != nil {
		return 0, err
	}

	n, err := reply.Count()

	return int(n), err
}
