package server

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"github.com/sparewheel/glovebox/internal/pubsub"
	"github.com/sparewheel/glovebox/protocol"
)

const bufferSize = 32 << 10

var errReservedID = errors.New("request with reserved id 0")

/*
conn serves one client connection. It knows the wire format and the
connection's subscriptions, but not the commands: those go to the server's
Handler.
*/
type conn struct {
	srv *Server
	nc  net.Conn
	br  *bufio.Reader

	wmu sync.Mutex // guards bw: replies and pushes are written by different goroutines
	bw  *bufio.Writer

	sub    *pubsub.Subscriber // nil until the first SUBSCRIBE
	pushed chan struct{}      // closed when the goroutine sending messages returns
}

func newConn(srv *Server, nc net.Conn) *conn {
	return &conn{
		srv: srv,
		nc:  nc,
		br:  bufio.NewReaderSize(nc, bufferSize),
		bw:  bufio.NewWriterSize(deadlineWriter{nc, srv.cfg.WriteTimeout}, bufferSize),
	}
}

/*
@serve runs until the client leaves, breaks the protocol or the server stops.
The caller closes the connection.
*/
func (c *conn) serve(ctx context.Context) {
	err := c.loop(ctx)

	// Stop the pushes, so that from here on only this goroutine writes.
	if c.sub != nil {
		if slow := c.sub.Err(); slow != nil {
			err = slow
		}

		c.sub.Close()
		<-c.pushed
	}

	// Send replies to requests that were read before the loop ended.
	if flushErr := c.bw.Flush(); err == nil {
		err = flushErr
	}

	if err != nil && !errors.Is(err, io.EOF) && !c.srv.closing.Load() {
		c.srv.cfg.Logger.Warn("connection closed", "remote", c.nc.RemoteAddr(), "err", err)
	}
}

func (c *conn) loop(ctx context.Context) error {
	if err := c.handshake(); err != nil {
		return err
	}

	if c.srv.cfg.Password != "" {
		if err := c.authenticate(ctx); err != nil {
			return err
		}
	}

	// The handshake deadline covers the password too.
	if !c.setReadDeadline(time.Time{}) {
		return io.EOF
	}

	for {
		f, err := protocol.ReadFrame(c.br)

		if err != nil {
			return err
		}

		if f.ID == 0 {
			return errReservedID
		}

		if err := c.send(f.ID, c.answer(ctx, f)); err != nil {
			return err
		}
	}
}

func (c *conn) handshake() error {
	deadline := time.Now().Add(c.srv.cfg.HandshakeTimeout)

	// With TLS the first read runs the TLS handshake, which also writes.
	if err := c.nc.SetWriteDeadline(deadline); err != nil {
		return err
	}

	if !c.setReadDeadline(deadline) {
		return io.EOF
	}

	version, err := protocol.ReadHandshake(c.br)

	if err != nil {
		return err
	}

	// Answer even on a version mismatch, so the client can tell what we speak.
	if err := protocol.WriteHandshake(c.bw); err != nil {
		return err
	}

	if version != protocol.Version {
		return fmt.Errorf("unsupported protocol version %d", version)
	}

	return c.bw.Flush()
}

/*
@send writes the reply, and flushes unless more requests are already waiting:
pipelined requests get their replies together.
*/
func (c *conn) send(id uint32, reply protocol.Reply) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()

	if err := c.writeReply(id, reply); err != nil {
		return err
	}

	if protocol.FrameBuffered(c.br) {
		return nil
	}

	return c.bw.Flush()
}

/*
@answer runs a request and counts it if it fails.
*/
func (c *conn) answer(ctx context.Context, f protocol.Frame) protocol.Reply {
	reply := c.dispatch(ctx, f)

	if reply.Status != protocol.StatusOK && reply.Status != protocol.StatusNotFound {
		c.srv.counters.errors.Add(1)
	}

	return reply
}

/*
@dispatch runs a request. Publish/subscribe belongs to the connection, and
AUTH and INFO to the server, so they are handled here; everything else goes to
the Handler.
*/
func (c *conn) dispatch(ctx context.Context, f protocol.Frame) protocol.Reply {
	req, err := protocol.DecodeRequest(protocol.Op(f.Code), f.Payload)

	if err != nil {
		return protocol.ErrorReply(err)
	}

	c.srv.counters.commands[f.Code].Add(1)

	switch req := req.(type) {
	case protocol.Auth:
		return c.srv.checkPassword(req.Password)

	case protocol.Info:
		return c.srv.info(ctx)

	case protocol.Subscribe:
		return protocol.CountReply(uint64(c.subscriber().Subscribe(req.Channels...)))

	case protocol.Unsubscribe:
		if c.sub == nil {
			return protocol.CountReply(0)
		}

		return protocol.CountReply(uint64(c.sub.Unsubscribe(req.Channels...)))

	case protocol.Publish:
		// ReadFrame allocates every frame separately, so the subscribers may share the message.
		return protocol.CountReply(uint64(c.srv.broker.Publish(req.Channel, req.Message)))
	}

	return c.srv.handler.Handle(ctx, req)
}

/*
@subscriber returns the connection's subscriber, and on the first call
creates it and starts sending its messages.
*/
func (c *conn) subscriber() *pubsub.Subscriber {
	if c.sub == nil {
		c.sub = c.srv.broker.NewSubscriber()
		c.pushed = make(chan struct{})

		go c.push(c.sub)
	}

	return c.sub
}

/*
@push sends the messages of sub until it is closed or dropped.
*/
func (c *conn) push(sub *pubsub.Subscriber) {
	defer close(c.pushed)

	// A dropped subscriber was too slow. Close its connection at once, even
	// while a write to it is blocked: that also ends the loop reading requests.
	go func() {
		<-sub.Done()

		if sub.Err() != nil {
			c.nc.Close()
		}
	}()

	for {
		select {
		case <-sub.Ready():
			if err := c.writeMessages(sub.Take()); err != nil {
				c.nc.Close()

				return
			}

		case <-sub.Done():
			return
		}
	}
}

func (c *conn) writeMessages(msgs []pubsub.Message) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()

	for _, m := range msgs {
		if err := protocol.WriteMessage(c.bw, m.Channel, m.Payload); err != nil {
			return err
		}
	}

	return c.bw.Flush()
}

/*
replyTooLarge replaces a reply that does not fit into a frame.
*/
var replyTooLarge = protocol.ErrorReply(&protocol.Error{
	Status:  protocol.StatusBadRequest,
	Message: "the reply does not fit into a frame",
})

/*
@writeReply sends the reply, or replyTooLarge if it does not fit into a frame:
WriteFrame checks the size before writing anything, so the connection stays
usable.
*/
func (c *conn) writeReply(id uint32, reply protocol.Reply) error {
	err := protocol.WriteFrame(c.bw, protocol.Frame{ID: id, Code: uint8(reply.Status), Payload: reply.Payload})

	if errors.Is(err, protocol.ErrFrameTooLarge) {
		return c.writeReply(id, replyTooLarge)
	}

	return err
}

/*
@setReadDeadline reports whether the server is still running.
The deadline is set before the check, so it can never override the one set by Shutdown without this function returning false.
*/
func (c *conn) setReadDeadline(t time.Time) bool {
	return c.nc.SetReadDeadline(t) == nil && !c.srv.closing.Load()
}

/*
deadlineWriter limits every write, so a client that stops reading cannot hold its connection forever.
*/
type deadlineWriter struct {
	nc      net.Conn
	timeout time.Duration
}

func (w deadlineWriter) Write(p []byte) (int, error) {
	if err := w.nc.SetWriteDeadline(time.Now().Add(w.timeout)); err != nil {
		return 0, err
	}

	n, err := w.nc.Write(p)

	// With TLS a read may write too, and must not meet an old deadline.
	w.nc.SetWriteDeadline(time.Time{})

	return n, err
}
