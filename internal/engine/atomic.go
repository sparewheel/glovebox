package engine

import (
	"context"
	"slices"

	"github.com/sparewheel/glovebox/internal/storage"
)

/*
Tx runs the commands of Atomic. It has the methods of Engine, but runs each
at once, inside the loop; the context is ignored, since nothing waits. A Tx
is valid only in the function given to Atomic, and only in its goroutine.
*/
type Tx struct {
	Commands
	store *Store
	now   int64
	spent int // bytes of MaxReply that the replies so far have taken
}

/*
budgeted is a command that changes the store and also returns elements, like
Pop: it has to check the size of its reply before it changes anything, so a
Tx tells it how much of the budget the earlier replies have spent.
*/
type budgeted interface {
	command
	withSpent(n int) command
}

type atomicCmd struct {
	fn func(tx *Tx)
}

/*
@Atomic runs fn in the loop: no other command runs between the commands that
fn calls on tx, and their changes reach the journal as one record, so after a
crash either all of them are there or none.

There is no rollback: a command that fails, say with ErrWrongType, leaves the
changes of the others in place. The replies of all the commands together may
hold MaxReply bytes, counted as budget does; a read past that fails with
ErrReplyTooLarge.

If Atomic returns an error, fn may not have run, or its changes may not have
been kept: what it has read must be dropped. fn must not call the Engine,
which is busy running it, and must not keep tx.
*/
func (e *Engine) Atomic(ctx context.Context, fn func(tx *Tx)) error {
	_, err := e.send(ctx, atomicCmd{fn: fn})

	return err
}

func (c atomicCmd) apply(s *Store, now int64) result {
	first := len(s.changes)
	tx := &Tx{store: s, now: now}
	tx.Commands = Commands{exec: tx.run}

	c.fn(tx)

	tx.store = nil // a Tx kept past fn fails at once
	s.groupChanges(first)

	return result{}
}

/*
@run runs cmd at once and counts its reply against the budget of the batch.
*/
func (tx *Tx) run(_ context.Context, cmd command) (result, error) {
	if c, ok := cmd.(budgeted); ok {
		cmd = c.withSpent(tx.spent)
	}

	r := cmd.apply(tx.store, tx.now)
	size := replySize(r)

	// Only a read gets here past the budget: a budgeted command checks itself.
	if tx.spent+size > MaxReply {
		return result{err: ErrReplyTooLarge}, nil
	}

	tx.spent += size

	return r, nil
}

/*
@replySize counts the elements of a reply as budget does, and a value by its
bytes. Counts, numbers and flags are left out: they are small, and a frame has
room for them beside MaxReply.
*/
func replySize(r result) int {
	n := len(r.value)

	for _, v := range r.values {
		n += len(v) + replyOverhead
	}

	for _, k := range r.keys {
		n += len(k) + replyOverhead
	}

	for _, p := range r.pairs {
		n += len(p.Field) + len(p.Value) + 2*replyOverhead
	}

	for _, m := range r.members {
		n += len(m.Member) + replyOverhead
	}

	return n
}

/*
@groupChanges turns the changes recorded since the first-th into one Batch
record, which the journal replays all or none. A single change needs no
batch.
*/
func (s *Store) groupChanges(first int) {
	if len(s.changes)-first < 2 {
		return
	}

	batch := slices.Clone(s.changes[first:])
	clear(s.changes[first:])
	s.changes = append(s.changes[:first], storage.Record{Op: storage.OpBatch, Batch: batch})
}
