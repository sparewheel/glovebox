/*
Package client is a Go client for glovebox.
*/
package client

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"time"

	"github.com/sparewheel/glovebox/protocol"
)

/*
Client is one connection to a server. It is safe for concurrent use; requests are sent one at a time.
After a network error or a cancelled request the connection is closed, and a new Client is needed.
*/
type Client struct {
	nc      net.Conn
	addr    string                           // as given to Dial
	offline func(req Request) (Reply, error) // see Offline
	sem     chan struct{}                    // guards the fields below

	br  *bufio.Reader
	bw  *bufio.Writer
	id  uint32
	err error // why the connection is unusable
}

func Dial(ctx context.Context, addr string) (*Client, error) {
	var d net.Dialer

	nc, err := d.DialContext(ctx, "tcp", addr)

	if err != nil {
		return nil, err
	}

	c := &Client{
		nc:   nc,
		addr: addr,
		sem:  make(chan struct{}, 1),
		br:   bufio.NewReader(nc),
		bw:   bufio.NewWriter(nc),
	}

	if err := c.withContext(ctx, c.handshake); err != nil {
		nc.Close()

		return nil, fmt.Errorf("handshake: %w", err)
	}

	return c, nil
}

func (c *Client) Close() error {
	if c.nc == nil {
		return nil // an Offline client
	}

	return c.nc.Close()
}

/*
@Addr returns the address c was dialed with.
*/
func (c *Client) Addr() string {
	return c.addr
}

/*
@do sends req and waits for the reply. A reply with an error status is not an
error here: the typed methods decode it.
*/
func (c *Client) do(ctx context.Context, req protocol.Request) (protocol.Reply, error) {
	// An invalid request is rejected before it touches the connection.
	payload, err := protocol.EncodeRequest(req)

	if err != nil {
		return protocol.Reply{}, err
	}

	if c.offline != nil {
		return c.offline(req)
	}

	select {
	case c.sem <- struct{}{}:
		defer func() { <-c.sem }()
	case <-ctx.Done():
		return protocol.Reply{}, ctx.Err()
	}

	if c.err != nil {
		return protocol.Reply{}, c.err
	}

	if err := ctx.Err(); err != nil {
		return protocol.Reply{}, err
	}

	var reply protocol.Reply

	err = c.withContext(ctx, func() (err error) {
		reply, err = c.roundTrip(req.Op(), payload)

		return err
	})

	if err != nil {
		// The stream may be in the middle of a frame, so it cannot be reused.
		c.err = fmt.Errorf("connection is broken: %w", err)
		c.nc.Close()

		return protocol.Reply{}, err
	}

	return reply, nil
}

func (c *Client) roundTrip(op protocol.Op, payload []byte) (protocol.Reply, error) {
	c.id++

	if c.id == 0 { // reserved for push messages
		c.id = 1
	}

	err := protocol.WriteFrame(c.bw, protocol.Frame{ID: c.id, Code: uint8(op), Payload: payload})

	if err != nil {
		return protocol.Reply{}, err
	}

	if err := c.bw.Flush(); err != nil {
		return protocol.Reply{}, err
	}

	for {
		f, err := protocol.ReadFrame(c.br)

		if err != nil {
			return protocol.Reply{}, err
		}

		if f.ID == 0 { // push messages are not supported yet
			continue
		}

		if f.ID != c.id {
			return protocol.Reply{}, fmt.Errorf("reply id %d, want %d", f.ID, c.id)
		}

		return protocol.Reply{Status: protocol.Status(f.Code), Payload: f.Payload}, nil
	}
}

func (c *Client) handshake() error {
	if err := protocol.WriteHandshake(c.nc); err != nil {
		return err
	}

	version, err := protocol.ReadHandshake(c.br)

	if err != nil {
		return err
	}

	if version != protocol.Version {
		return fmt.Errorf("server uses protocol version %d, want %d", version, protocol.Version)
	}

	return nil
}

/*
@withContext runs fn and interrupts its network calls when ctx ends.
*/
func (c *Client) withContext(ctx context.Context, fn func() error) error {
	if err := c.nc.SetDeadline(time.Time{}); err != nil {
		return err
	}

	interrupted := make(chan struct{})

	stop := context.AfterFunc(ctx, func() {
		c.nc.SetDeadline(time.Unix(1, 0))
		close(interrupted)
	})

	err := fn()

	// If the interrupt has started, wait for it, so its deadline cannot hit the next request.
	if !stop() {
		<-interrupted
	}

	if err != nil && ctx.Err() != nil {
		return ctx.Err()
	}

	return err
}
