package server

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"

	"github.com/sparewheel/glovebox/protocol"
)

/*
maxAuthFrame limits the frames of a client that has not sent the password yet,
so that a stranger cannot make the server hold large requests.
*/
const maxAuthFrame = 4 << 10

var errAuthFailed = errors.New("authentication failed")

var (
	authRequired = protocol.ErrorReply(&protocol.Error{
		Status:  protocol.StatusUnauthorized,
		Message: "authentication required",
	})

	wrongPassword = protocol.ErrorReply(&protocol.Error{
		Status:  protocol.StatusUnauthorized,
		Message: "wrong password",
	})
)

/*
@authenticate refuses every command until AUTH. A failed AUTH ends the
connection, so each guess costs a new one.
*/
func (c *conn) authenticate(ctx context.Context) error {
	for {
		f, err := protocol.ReadFrameMax(c.br, maxAuthFrame)

		if err != nil {
			return err
		}

		if f.ID == 0 {
			return errReservedID
		}

		if protocol.Op(f.Code) != protocol.OpAuth {
			if err := c.send(f.ID, authRequired); err != nil {
				return err
			}

			continue
		}

		reply := c.dispatch(ctx, f)

		if err := c.send(f.ID, reply); err != nil {
			return err
		}

		if reply.Status != protocol.StatusOK {
			c.srv.counters.authFailures.Add(1)

			return errAuthFailed
		}

		return nil
	}
}

/*
@checkPassword answers AUTH. Comparing hashes in constant time gives away
neither the password nor its length.
*/
func (s *Server) checkPassword(password string) protocol.Reply {
	if s.cfg.Password == "" {
		return protocol.OKReply()
	}

	got := sha256.Sum256([]byte(password))
	want := sha256.Sum256([]byte(s.cfg.Password))

	if subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
		return wrongPassword
	}

	return protocol.OKReply()
}
