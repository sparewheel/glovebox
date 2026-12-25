package server

import (
	"context"
	"fmt"

	"github.com/sparewheel/glovebox/internal/engine"
	"github.com/sparewheel/glovebox/protocol"
)

/*
@collection runs TYPE, SCAN and the commands on collections.
*/
func (h engineHandler) collection(ctx context.Context, req protocol.Request) protocol.Reply {
	switch req := req.(type) {
	case protocol.Type:
		kind, found, err := h.engine.Type(ctx, req.Key)

		if err != nil {
			return errorReply(err)
		}

		if !found {
			return protocol.ErrorReply(protocol.ErrNotFound)
		}

		return protocol.KindReply(kind.String())

	case protocol.Scan:
		count := req.Count

		if count == 0 {
			count = protocol.DefaultScanCount
		}

		f := engine.ScanFilter{Match: req.Match, Kind: kindByName(req.Kind)}
		keys, next, err := h.engine.Scan(ctx, req.Cursor, count, f)

		if err != nil {
			return errorReply(err)
		}

		return protocol.ScanReply(next, keys)

	case protocol.HSet:
		// ReadFrame allocates every frame separately, so the engine may keep the values without copying them.
		return countReply(h.engine.HSet(ctx, req.Key, mapSlice(req.Fields, toEngineField)...))

	case protocol.HGet:
		value, found, err := h.engine.HGet(ctx, req.Key, req.Field)

		if err != nil {
			return errorReply(err)
		}

		if !found {
			return protocol.ErrorReply(protocol.ErrNotFound)
		}

		return protocol.ValueReply(value)

	case protocol.HDel:
		return countReply(h.engine.HDel(ctx, req.Key, req.Fields...))

	case protocol.HLen:
		return countReply(h.engine.HLen(ctx, req.Key))

	case protocol.HGetAll:
		pairs, err := h.engine.HGetAll(ctx, req.Key)

		if err != nil {
			return errorReply(err)
		}

		return protocol.PairsReply(mapSlice(pairs, toWireField))

	case protocol.HIncrBy:
		n, err := h.engine.HIncrBy(ctx, req.Key, req.Field, req.Delta)

		if err != nil {
			return errorReply(err)
		}

		return protocol.IntReply(n)

	case protocol.Push:
		return countReply(h.engine.Push(ctx, req.Key, req.Head, req.Values...))

	case protocol.Pop:
		return valuesReply(h.engine.Pop(ctx, req.Key, req.Head, req.Count))

	case protocol.LLen:
		return countReply(h.engine.LLen(ctx, req.Key))

	case protocol.LRange:
		return valuesReply(h.engine.LRange(ctx, req.Key, req.Start, req.Stop))

	case protocol.LTrim:
		if err := h.engine.LTrim(ctx, req.Key, req.Start, req.Stop); err != nil {
			return errorReply(err)
		}

		return protocol.OKReply()

	case protocol.SAdd:
		return countReply(h.engine.SAdd(ctx, req.Key, req.Members...))

	case protocol.SRem:
		return countReply(h.engine.SRem(ctx, req.Key, req.Members...))

	case protocol.SIsMember:
		found, err := h.engine.SIsMember(ctx, req.Key, req.Member)

		if err != nil {
			return errorReply(err)
		}

		return boolReply(found)

	case protocol.SCard:
		return countReply(h.engine.SCard(ctx, req.Key))

	case protocol.SMembers:
		members, err := h.engine.SMembers(ctx, req.Key)

		if err != nil {
			return errorReply(err)
		}

		return protocol.StringsReply(members)

	case protocol.ZAdd:
		return countReply(h.engine.ZAdd(ctx, req.Key, mapSlice(req.Members, toEngineMember)...))

	case protocol.ZRem:
		return countReply(h.engine.ZRem(ctx, req.Key, req.Members...))

	case protocol.ZScore:
		score, found, err := h.engine.ZScore(ctx, req.Key, req.Member)

		if err != nil {
			return errorReply(err)
		}

		if !found {
			return protocol.ErrorReply(protocol.ErrNotFound)
		}

		return protocol.FloatReply(score)

	case protocol.ZIncrBy:
		score, err := h.engine.ZIncrBy(ctx, req.Key, req.Member, req.Delta)

		if err != nil {
			return errorReply(err)
		}

		return protocol.FloatReply(score)

	case protocol.ZCard:
		return countReply(h.engine.ZCard(ctx, req.Key))

	case protocol.ZRank:
		rank, found, err := h.engine.ZRank(ctx, req.Key, req.Member, req.Rev)

		if err != nil {
			return errorReply(err)
		}

		if !found {
			return protocol.ErrorReply(protocol.ErrNotFound)
		}

		return protocol.CountReply(uint64(rank))

	case protocol.ZRange:
		return scoredReply(h.engine.ZRange(ctx, req.Key, req.Start, req.Stop, req.Rev))

	case protocol.ZRangeByScore:
		r := engine.ScoreRange{Min: req.Min, Max: req.Max, MinExclusive: req.MinExclusive, MaxExclusive: req.MaxExclusive}

		return scoredReply(h.engine.ZRangeByScore(ctx, req.Key, r, req.Rev, req.Offset, req.Count))

	default:
		return protocol.ErrorReply(&protocol.Error{
			Status:  protocol.StatusUnknownCommand,
			Message: fmt.Sprintf("%s is not supported", req.Op()),
		})
	}
}

/*
@kindByName turns a kind name from the protocol into engine.Kind; "" stands
for any kind.
*/
func kindByName(name string) engine.Kind {
	for k := engine.KindString; k <= engine.KindZSet; k++ {
		if k.String() == name {
			return k
		}
	}

	return 0
}

func countReply(n int, err error) protocol.Reply {
	if err != nil {
		return errorReply(err)
	}

	return protocol.CountReply(uint64(n))
}

func valuesReply(values [][]byte, err error) protocol.Reply {
	if err != nil {
		return errorReply(err)
	}

	return protocol.ValuesReply(values)
}

func scoredReply(members []engine.ScoredMember, err error) protocol.Reply {
	if err != nil {
		return errorReply(err)
	}

	return protocol.ScoredReply(mapSlice(members, toWireMember))
}

/*
@mapSlice returns f of every item. The protocol and the engine have their own
types for fields and members, so that neither depends on the other.
*/
func mapSlice[From, To any](items []From, f func(From) To) []To {
	out := make([]To, len(items))

	for i, item := range items {
		out[i] = f(item)
	}

	return out
}

func toEngineField(f protocol.FieldValue) engine.FieldValue {
	return engine.FieldValue(f)
}

func toWireField(f engine.FieldValue) protocol.FieldValue {
	return protocol.FieldValue(f)
}

func toEngineMember(m protocol.ScoredMember) engine.ScoredMember {
	return engine.ScoredMember(m)
}

func toWireMember(m engine.ScoredMember) protocol.ScoredMember {
	return protocol.ScoredMember(m)
}
