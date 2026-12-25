package client

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"net"

	"github.com/sparewheel/glovebox/protocol"
)

/*
Dialer connects with a password, TLS or both. The zero value connects as Dial
does.
*/
type Dialer struct {
	Password string      // empty: none is sent
	TLS      *tls.Config // nil: plain TCP; ServerName defaults to the host of the address
}

/*
@Dial connects to a server without a password and TLS; see Dialer for those.
*/
func Dial(ctx context.Context, addr string) (*Client, error) {
	return Dialer{}.Dial(ctx, addr)
}

/*
@DialSubscriber connects to a server without a password and TLS and subscribes
to channels, if any are given.
*/
func DialSubscriber(ctx context.Context, addr string, channels ...string) (*Subscriber, error) {
	return Dialer{}.DialSubscriber(ctx, addr, channels...)
}

/*
@Dial connects to the server and sends the password, if there is one. A wrong
one gives an *Error with StatusUnauthorized.
*/
func (d Dialer) Dial(ctx context.Context, addr string) (*Client, error) {
	nc, err := d.connect(ctx, addr)

	if err != nil {
		return nil, err
	}

	c := &Client{
		nc:     nc,
		addr:   addr,
		dialer: d,
		sem:    make(chan struct{}, 1),
		br:     bufio.NewReader(nc),
		bw:     bufio.NewWriter(nc),
	}

	if err := c.withContext(ctx, c.handshake); err != nil {
		nc.Close()

		return nil, fmt.Errorf("handshake: %w", err)
	}

	if d.Password != "" {
		if err := c.auth(ctx, d.Password); err != nil {
			nc.Close()

			return nil, fmt.Errorf("auth: %w", err)
		}
	}

	return c, nil
}

/*
@NewSubscriber opens a Subscriber to the same server, with the same password
and TLS settings as c. It is a connection of its own.
*/
func (c *Client) NewSubscriber(ctx context.Context, channels ...string) (*Subscriber, error) {
	return c.dialer.DialSubscriber(ctx, c.addr, channels...)
}

func (d Dialer) connect(ctx context.Context, addr string) (net.Conn, error) {
	if d.TLS != nil {
		td := tls.Dialer{Config: d.TLS}

		return td.DialContext(ctx, "tcp", addr)
	}

	var nd net.Dialer

	return nd.DialContext(ctx, "tcp", addr)
}

func (c *Client) auth(ctx context.Context, password string) error {
	reply, err := c.do(ctx, protocol.Auth{Password: password})

	if err != nil {
		return err
	}

	return reply.Err()
}
