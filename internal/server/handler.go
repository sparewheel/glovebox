package server

import (
	"context"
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
			return protocol.ErrorReply(err)
		}

		if !found {
			return protocol.ErrorReply(protocol.ErrNotFound)
		}

		return protocol.ValueReply(value)

	case protocol.Set:
		// ReadFrame allocates every frame separately, so the engine may keep the value without copying it.
		if err := h.engine.Set(ctx, req.Key, req.Value); err != nil {
			return protocol.ErrorReply(err)
		}

		return protocol.OKReply()

	case protocol.Del:
		n, err := h.engine.Del(ctx, req.Keys...)

		if err != nil {
			return protocol.ErrorReply(err)
		}

		return protocol.CountReply(uint64(n))

	case protocol.Exists:
		n, err := h.engine.Exists(ctx, req.Keys...)

		if err != nil {
			return protocol.ErrorReply(err)
		}

		return protocol.CountReply(uint64(n))

	default:
		return protocol.ErrorReply(&protocol.Error{
			Status:  protocol.StatusUnknownCommand,
			Message: fmt.Sprintf("%s is not supported", req.Op()),
		})
	}
}
