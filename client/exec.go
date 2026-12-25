package client

import (
	"context"
	"fmt"

	"github.com/sparewheel/glovebox/protocol"
)

/*
Request is a command for Exec, such as protocol.Set. Reply is its answer;
decode it with its method for that command, such as Reply.Count, which also
returns the command's own error.
*/
type (
	Request = protocol.Request
	Reply   = protocol.Reply
)

/*
@Exec runs reqs as one atomic batch: no other command runs between them, and
after a crash the server has the changes of all of them or of none. There is
no rollback: a request that fails leaves the changes of the others in place.
The result holds a reply per request, in order.

An *Error with StatusBadRequest or StatusUnknownCommand means the batch was
refused whole and nothing ran. After StatusUnavailable or a network error it
is unknown whether the batch ran.
*/
func (c *Client) Exec(ctx context.Context, reqs ...Request) ([]Reply, error) {
	reply, err := c.do(ctx, protocol.Exec{Requests: reqs})

	if err != nil {
		return nil, err
	}

	replies, err := reply.Replies()

	if err != nil {
		return nil, err
	}

	if len(replies) != len(reqs) {
		return nil, fmt.Errorf("EXEC: got %d replies to %d requests", len(replies), len(reqs))
	}

	return replies, nil
}
