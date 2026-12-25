package engine

import (
	"context"

	"github.com/sparewheel/glovebox/internal/storage"
)

/*
Stats is the state of an engine. The counters start at 0 with the engine.
*/
type Stats struct {
	Keys      int // counting expired keys not deleted yet
	Expiring  int // keys with a TTL
	Used      int // about how many bytes the data takes
	MaxMemory int // the limit for Used, 0 if there is none
	Eviction  Eviction
	Expired   uint64 // keys deleted because their time was up
	Evicted   uint64 // keys deleted to make room

	Persistent bool          // the data is kept on the disk
	Storage    storage.Stats // zero unless Persistent
}

/*
@Stats returns the state of the engine. Unlike the commands, it works after
the journal has failed: Storage.Err then tells why.
*/
func (e *Engine) Stats(ctx context.Context) (Stats, error) {
	reply := make(chan Stats, 1)

	select {
	case e.stats <- reply:
		return <-reply, nil
	case <-ctx.Done():
		return Stats{}, ctx.Err()
	case <-e.quit:
		return Stats{}, ErrClosed
	}
}

func (l *loop) stats() Stats {
	s := l.store

	st := Stats{
		Keys:      s.Len(),
		Expiring:  len(s.expiring),
		Used:      s.used,
		MaxMemory: s.maxMemory,
		Expired:   s.expired,
		Evicted:   s.evicted,
	}

	if s.lru {
		st.Eviction = EvictLRU
	}

	if l.journal != nil {
		st.Persistent = true
		st.Storage = l.journal.Stats()
	}

	if l.failed != nil {
		st.Storage.Err = l.failed
	}

	return st
}
