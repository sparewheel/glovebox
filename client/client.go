package client

import (
	"context"

	"github.com/sparewheel/glovebox/protocol"
)

/*
Error is a failed request, reported by the server or rejected before sending.
The connection stays usable after it.
*/
type Error = protocol.Error

/*
ErrNotFound is returned by Get when the key does not exist.
*/
var ErrNotFound = protocol.ErrNotFound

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

func (c *Client) Set(ctx context.Context, key string, value []byte) error {
	reply, err := c.do(ctx, protocol.Set{Key: key, Value: value})

	if err != nil {
		return err
	}

	return reply.Err()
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

func (c *Client) count(ctx context.Context, req protocol.Request) (int, error) {
	reply, err := c.do(ctx, req)

	if err != nil {
		return 0, err
	}

	n, err := reply.Count()

	return int(n), err
}
