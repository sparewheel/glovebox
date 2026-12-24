package server

import (
	"context"
	"errors"
	"fmt"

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
	switch req := req.(type) {
	case protocol.Ping:
		return protocol.OKReply()

	case protocol.Get:
		value, found, err := h.engine.Get(ctx, req.Key)

		if err != nil {
			return errorReply(err)
		}

		if !found {
			return protocol.ErrorReply(protocol.ErrNotFound)
		}

		return protocol.ValueReply(value)

	case protocol.Set:
		// ReadFrame allocates every frame separately, so the engine may keep the value without copying it.
		stored, err := h.engine.Set(ctx, req.Key, req.Value, engine.SetOptions{TTL: req.TTL, NX: req.NX})

		if err != nil {
			return errorReply(err)
		}

		return boolReply(stored)

	case protocol.Del:
		n, err := h.engine.Del(ctx, req.Keys...)

		if err != nil {
			return errorReply(err)
		}

		return protocol.CountReply(uint64(n))

	case protocol.Exists:
		n, err := h.engine.Exists(ctx, req.Keys...)

		if err != nil {
			return errorReply(err)
		}

		return protocol.CountReply(uint64(n))

	case protocol.Expire:
		found, err := h.engine.Expire(ctx, req.Key, req.TTL)

		if err != nil {
			return errorReply(err)
		}

		return boolReply(found)

	case protocol.TTL:
		ttl, found, err := h.engine.TTL(ctx, req.Key)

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
		removed, err := h.engine.Persist(ctx, req.Key)

		if err != nil {
			return errorReply(err)
		}

		return boolReply(removed)

	case protocol.Incr:
		n, err := h.engine.Incr(ctx, req.Key, req.Delta)

		if err != nil {
			return errorReply(err)
		}

		return protocol.IntReply(n)

	default:
		return protocol.ErrorReply(&protocol.Error{
			Status:  protocol.StatusUnknownCommand,
			Message: fmt.Sprintf("%s is not supported", req.Op()),
		})
	}
}

/*
@errorReply turns an engine error into a reply.
A value that is not a number is the client's mistake;
any other error means the server could not run the command.
*/
func errorReply(err error) protocol.Reply {
	if errors.Is(err, engine.ErrNotInteger) || errors.Is(err, engine.ErrOverflow) {
		return protocol.ErrorReply(&protocol.Error{
			Status:  protocol.StatusBadRequest,
			Message: err.Error(),
		})
	}

	return protocol.ErrorReply(err)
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
