package engine

import (
	"errors"
	"testing"
	"time"
)

func TestStats(t *testing.T) {
	e := newEngine(t)
	ctx := t.Context()

	e.Set(ctx, "a", []byte("1"), SetOptions{})
	e.Set(ctx, "b", []byte("2"), SetOptions{TTL: time.Hour})

	st, err := e.Stats(ctx)

	if err != nil || st.Keys != 2 || st.Expiring != 1 || st.Used == 0 || st.Persistent {
		t.Fatalf("got %+v, %v", st, err)
	}

	e.Close()

	if _, err := e.Stats(ctx); !errors.Is(err, ErrClosed) {
		t.Fatalf("after Close: got %v", err)
	}
}

/*
The state matters most when nothing else works.
*/
func TestStatsAfterJournalFailure(t *testing.T) {
	broken := errors.New("disk on fire")
	e := start(NewStore(), &fakeJournal{err: broken})
	t.Cleanup(e.Close)

	if _, err := e.Set(t.Context(), "a", []byte("1"), SetOptions{}); !errors.Is(err, broken) {
		t.Fatalf("set: got %v", err)
	}

	st, err := e.Stats(t.Context())

	if err != nil || !st.Persistent || !errors.Is(st.Storage.Err, broken) {
		t.Fatalf("got %+v, %v", st, err)
	}
}
