package server

import (
	"context"
	"errors"
	"slices"

	"github.com/sparewheel/glovebox/internal/engine"
	"github.com/sparewheel/glovebox/protocol"
)

/*
Handler answers one request. It must be safe for concurrent use.
*/
type Handler interface {
	Handle(ctx context.Context, req protocol.Request) protocol.Reply
}

/*
@NewEngineHandler returns a Handler that runs requests on e.
*/
func NewEngineHandler(e *engine.Engine) Handler {
	return engineHandler{engine: e}
}

type engineHandler struct {
	engine *engine.Engine
}

func (h engineHandler) Handle(ctx context.Context, req protocol.Request) protocol.Reply {
	if req, ok := req.(protocol.Exec); ok {
		return h.exec(ctx, req)
	}

	return run(ctx, h.engine.Commands, req)
}

/*
@run runs a request with kv: the Engine's commands, or inside EXEC those of a
Tx.
*/
func run(ctx context.Context, kv engine.Commands, req protocol.Request) protocol.Reply {
	switch req := req.(type) {
	case protocol.Ping:
		return protocol.OKReply()

	case protocol.Get:
		value, found, err := kv.Get(ctx, req.Key)

		if err != nil {
			return errorReply(err)
		}

		if !found {
			return protocol.ErrorReply(protocol.ErrNotFound)
		}

		return protocol.ValueReply(value)

	case protocol.Set:
		// ReadFrame allocates every frame separately, so the engine may keep the value without copying it.
		stored, err := kv.Set(ctx, req.Key, req.Value, engine.SetOptions{TTL: req.TTL, NX: req.NX})

		if err != nil {
			return errorReply(err)
		}

		return boolReply(stored)

	case protocol.Del:
		n, err := kv.Del(ctx, req.Keys...)

		if err != nil {
			return errorReply(err)
		}

		return protocol.CountReply(uint64(n))

	case protocol.Exists:
		n, err := kv.Exists(ctx, req.Keys...)

		if err != nil {
			return errorReply(err)
		}

		return protocol.CountReply(uint64(n))

	case protocol.Expire:
		found, err := kv.Expire(ctx, req.Key, req.TTL)

		if err != nil {
			return errorReply(err)
		}

		return boolReply(found)

	case protocol.TTL:
		ttl, found, err := kv.TTL(ctx, req.Key)

		if err != nil {
			return errorReply(err)
		}

		if !found {
			return protocol.ErrorReply(protocol.ErrNotFound)
		}

		if ttl == engine.NoTTL {
			return protocol.TTLReply(protocol.NoTTL)
		}

		return protocol.TTLReply(ttl)

	case protocol.Persist:
		removed, err := kv.Persist(ctx, req.Key)

		if err != nil {
			return errorReply(err)
		}

		return boolReply(removed)

	case protocol.Incr:
		n, err := kv.Incr(ctx, req.Key, req.Delta)

		if err != nil {
			return errorReply(err)
		}

		return protocol.IntReply(n)

	default:
		return collection(ctx, kv, req)
	}
}

/*
@exec runs the requests of an EXEC in one Atomic. Each gets the reply it would
get on its own.
*/
func (h engineHandler) exec(ctx context.Context, req protocol.Exec) protocol.Reply {
	replies := make([]protocol.Reply, len(req.Requests))

	err := h.engine.Atomic(ctx, func(tx *engine.Tx) {
		for i, r := range req.Requests {
			replies[i] = run(ctx, tx.Commands, r)
		}
	})

	if err != nil {
		return errorReply(err)
	}

	return protocol.ExecReply(replies)
}

/*
badRequests are the engine errors that are the client's mistake: arguments
the command cannot work with.
*/
var badRequests = []error{
	engine.ErrNotInteger,
	engine.ErrOverflow,
	engine.ErrNaN,
	engine.ErrBadPattern,
	engine.ErrReplyTooLarge,
}

/*
@errorReply turns an engine error into a reply. A command on the wrong kind of
value or with bad arguments is the client's mistake; any other error means
the server could not run the command.
*/
func errorReply(err error) protocol.Reply {
	switch {
	case errors.Is(err, engine.ErrWrongType):
		return protocol.ErrorReply(&protocol.Error{Status: protocol.StatusWrongType, Message: err.Error()})

	case errors.Is(err, engine.ErrOutOfMemory):
		return protocol.ErrorReply(&protocol.Error{Status: protocol.StatusOutOfMemory, Message: err.Error()})

	case slices.ContainsFunc(badRequests, func(bad error) bool { return errors.Is(err, bad) }):
		return protocol.ErrorReply(&protocol.Error{Status: protocol.StatusBadRequest, Message: err.Error()})

	default:
		return protocol.ErrorReply(err)
	}
}

/*
@boolReply answers with a count of 1 or 0.
*/
func boolReply(ok bool) protocol.Reply {
	if ok {
		return protocol.CountReply(1)
	}

	return protocol.CountReply(0)
}
