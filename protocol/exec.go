package protocol

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

/*
OpExec runs requests as one atomic batch, see Exec.
*/
const OpExec Op = 70

/*
MaxExec is the most requests one Exec may hold. Each takes two arguments of
the payload, which MaxArgs limits.
*/
const MaxExec = MaxArgs / 2

/*
Exec runs Requests as one atomic batch: no other command runs between them,
and after a crash the server has the changes of all of them or of none.
There is no rollback: a request that fails, say with StatusWrongType, leaves
the changes of the others in place. The reply holds a reply per request, see
Reply.Replies.

A batch with an invalid request is refused whole, before anything runs. EXEC,
SUBSCRIBE, UNSUBSCRIBE and PUBLISH cannot be part of it.

On the wire each request is its op as a number followed by its payload.
*/
type Exec struct {
	Requests []Request
}

func (Exec) Op() Op { return OpExec }

func (r Exec) encode(e *Encoder) {
	for _, req := range r.Requests {
		var sub Encoder

		req.encode(&sub)
		e.PutUint(uint64(req.Op()))
		e.PutBytes(sub.Payload())
	}
}

func (r Exec) validate() error {
	if len(r.Requests) == 0 || len(r.Requests) > MaxExec {
		return newError(StatusBadRequest, "EXEC must hold 1 to %d requests", MaxExec)
	}

	for i, req := range r.Requests {
		if req == nil {
			return newError(StatusBadRequest, "EXEC request %d is nil", i+1)
		}

		if err := checkInExec(req.Op()); err != nil {
			return inExec(i, err)
		}

		if err := req.validate(); err != nil {
			return inExec(i, err)
		}
	}

	return nil
}

func decodeExec(d *Decoder) (Request, error) {
	var reqs []Request

	for i := 0; d.More(); i++ {
		code := d.NextUint()
		payload := d.NextBytes()

		if d.err != nil {
			break // End reports it
		}

		if code > math.MaxUint8 {
			return nil, inExec(i, newError(StatusUnknownCommand, "unknown command %d", code))
		}

		// Checked before decoding, so that EXEC nested on purpose cannot recurse deep.
		if err := checkInExec(Op(code)); err != nil {
			return nil, inExec(i, err)
		}

		// A copy, so that a value the engine keeps holds on to its own
		// request, not to the whole batch.
		req, err := DecodeRequest(Op(code), bytes.Clone(payload))

		if err != nil {
			return nil, inExec(i, err)
		}

		reqs = append(reqs, req)
	}

	return Exec{Requests: reqs}, nil
}

func checkInExec(op Op) error {
	switch op {
	case OpExec, OpSubscribe, OpUnsubscribe, OpPublish, OpAuth, OpInfo:
		return newError(StatusBadRequest, "%s cannot be part of EXEC", op)
	}

	return nil
}

/*
@inExec says which request of an EXEC err is about, keeping its status.
*/
func inExec(i int, err error) error {
	var pe *Error

	if !errors.As(err, &pe) {
		return err
	}

	return &Error{Status: pe.Status, Message: fmt.Sprintf("EXEC request %d: %s", i+1, pe.Message)}
}

/*
@ExecReply answers Exec with the replies of its requests, in order.
*/
func ExecReply(replies []Reply) Reply {
	var e Encoder

	size := 0

	for _, r := range replies {
		size += len(r.Payload) + 2*binary.MaxVarintLen64 + 8
	}

	e.Grow(size)

	for _, r := range replies {
		e.PutUint(uint64(r.Status))
		e.PutBytes(r.Payload)
	}

	return Reply{Status: StatusOK, Payload: e.Payload()}
}

/*
@Replies decodes the reply to Exec: a reply per request, in order. They share
memory with the payload.
*/
func (r Reply) Replies() ([]Reply, error) {
	d, err := r.elements()

	if err != nil {
		return nil, err
	}

	var replies []Reply

	for d.More() {
		status := d.NextUint()
		payload := d.NextBytes()

		if d.err == nil && status > math.MaxUint8 {
			d.err = ErrMalformed
		}

		if d.err != nil {
			break
		}

		replies = append(replies, Reply{Status: Status(status), Payload: payload})
	}

	if err := d.End(); err != nil {
		return nil, err
	}

	return replies, nil
}
