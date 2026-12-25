package server

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"github.com/sparewheel/glovebox/protocol"
)

const bufferSize = 32 << 10

var errReservedID = errors.New("request with reserved id 0")

/*
conn serves one client connection.
It knows the wire format but not the commands: requests go to the server's Handler.
*/
type conn struct {
	srv *Server
	nc  net.Conn
	br  *bufio.Reader
	bw  *bufio.Writer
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

	for {
		f, err := protocol.ReadFrame(c.br)

		if err != nil {
			return err
		}

		if f.ID == 0 {
			return errReservedID
		}

		if err := c.writeReply(f.ID, c.dispatch(ctx, f)); err != nil {
			return err
		}

		// With pipelined requests, send the replies together.
		if protocol.FrameBuffered(c.br) {
			continue
		}

		if err := c.bw.Flush(); err != nil {
			return err
		}
	}
}

func (c *conn) handshake() error {
	if !c.setReadDeadline(time.Now().Add(c.srv.cfg.HandshakeTimeout)) {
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

	if err := c.bw.Flush(); err != nil {
		return err
	}

	if !c.setReadDeadline(time.Time{}) {
		return io.EOF
	}

	return nil
}

func (c *conn) dispatch(ctx context.Context, f protocol.Frame) protocol.Reply {
	req, err := protocol.DecodeRequest(protocol.Op(f.Code), f.Payload)

	if err != nil {
		return protocol.ErrorReply(err)
	}

	return c.srv.handler.Handle(ctx, req)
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

	return w.nc.Write(p)
}
