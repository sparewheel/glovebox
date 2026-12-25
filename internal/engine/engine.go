package engine

import (
	"context"
	"errors"
	"iter"
	"log/slog"
	"math"
	"sync"
	"time"

	"github.com/sparewheel/glovebox/internal/storage"
)

var ErrClosed = errors.New("engine is closed")

const (
	sweepInterval = 100 * time.Millisecond
	sweepSample   = 20
	sweepRounds   = 16

	// maxBatch is how many waiting commands the loop takes at once.
	maxBatch = 256
)

/*
journal is where the engine writes changes: a *storage.Storage, or a fake in
tests.
*/
type journal interface {
	Append(rec storage.Record) error
	Commit() error
	ShouldCompact() bool
	Compact(snapshot iter.Seq[storage.Record]) error
	Close() error
	Stats() storage.Stats
}

/*
Commands are the commands on the keyspace. An Engine has them and sends each
to its loop; inside Atomic a Tx has them and runs each at once. The zero value
is not usable.
*/
type Commands struct {
	exec func(ctx context.Context, cmd command) (result, error)
}

/*
Engine runs commands on a Store in a single goroutine, one at a time.
Its methods are safe for concurrent use.
*/
type Engine struct {
	Commands // exec is send

	jobs    chan job
	stats   chan chan Stats
	quit    chan struct{}
	stopped chan struct{}
	once    sync.Once
}

type job struct {
	cmd  command
	done chan result
}

/*
SetOptions are the conditions of Set.
*/
type SetOptions struct {
	TTL time.Duration // 0: the key does not expire
	NX  bool          // store only if the key does not exist
}

/*
@New starts an engine that owns store and keeps the data in memory only.
Call Close to stop it.
*/
func New(store *Store, options ...Option) *Engine {
	for _, option := range options {
		option(store)
	}

	return start(store, nil)
}

/*
@Open loads the data in dir into a new store and starts an engine that writes
every change to the journal there before answering. Call Close to stop it.
*/
func Open(dir string, opts storage.Options, options ...Option) (*Engine, error) {
	store := NewStore()
	st, err := storage.Open(dir, opts, store.Apply)

	if err != nil {
		return nil, err
	}

	// The replay ignores time, see Store.Apply: drop what has expired meanwhile.
	store.SweepExpired(time.Now().UnixMilli(), math.MaxInt)

	for _, option := range options {
		option(store)
	}

	return start(store, st), nil
}

func start(store *Store, j journal) *Engine {
	e := &Engine{
		jobs:    make(chan job),
		stats:   make(chan chan Stats),
		quit:    make(chan struct{}),
		stopped: make(chan struct{}),
	}

	e.Commands = Commands{exec: e.send}

	store.logging = j != nil

	go e.run(&loop{
		store:   store,
		journal: j,
	})

	return e
}

func (e *Engine) run(l *loop) {
	defer close(e.stopped)
	defer l.close()

	ticker := time.NewTicker(sweepInterval)
	defer ticker.Stop()

	for {
		select {
		case j := <-e.jobs:
			l.runBatch(j, e.jobs)
		case reply := <-e.stats:
			reply <- l.stats()
		case <-ticker.C:
			l.sweep(time.Now().UnixMilli())
		case <-e.quit:
			return
		}
	}
}

/*
loop is the state of the goroutine that owns the store.
*/
type loop struct {
	store   *Store
	journal journal // nil: the data lives in memory only
	failed  error   // the first journal error; after it every command fails
	batch   []job
	results []result
}

/*
@runBatch runs first and the commands already waiting behind it, writes all
their changes to the journal at once and only then answers them: a client never
hears of a change that a crash could take back, and one fsync serves the whole
batch. Reads wait too, since a read may see a write of its own batch.
*/
func (l *loop) runBatch(first job, jobs <-chan job) {
	l.batch = append(l.batch[:0], first)

collect:
	for len(l.batch) < maxBatch {
		select {
		case j := <-jobs:
			l.batch = append(l.batch, j)
		default:
			break collect
		}
	}

	l.results = l.results[:0]

	for _, j := range l.batch {
		l.results = append(l.results, l.apply(j.cmd))
	}

	if err := l.commit(); err != nil {
		for i := range l.results {
			l.results[i] = result{fail: err}
		}
	}

	for i, j := range l.batch {
		j.done <- l.results[i]
	}

	clear(l.batch)
	clear(l.results)

	l.compact()
}

func (l *loop) apply(cmd command) result {
	if l.failed != nil {
		return result{fail: l.failed}
	}

	return l.store.run(cmd, time.Now().UnixMilli())
}

/*
@commit writes the changes of the batch to the journal.
*/
func (l *loop) commit() error {
	if l.failed != nil {
		return l.failed
	}

	if l.journal == nil {
		return nil
	}

	err := l.store.flushChanges(l.appendRecord)

	if err == nil {
		err = l.journal.Commit()
	}

	if err != nil {
		l.fail(err)
	}

	return err
}

/*
@appendRecord adds rec to the journal. A batch too large for one record goes
in as its records one by one: other clients still saw it whole, but a crash
in the middle of writing it could keep a part of it.
*/
func (l *loop) appendRecord(rec storage.Record) error {
	err := l.journal.Append(rec)

	if rec.Op != storage.OpBatch || !errors.Is(err, storage.ErrRecordTooLarge) {
		return err
	}

	for _, r := range rec.Batch {
		if err := l.journal.Append(r); err != nil {
			return err
		}
	}

	return nil
}

/*
@compact replaces the journal with a snapshot once it has grown enough. It
runs after the batch is answered, so copying the keyspace does not delay the
answers.
*/
func (l *loop) compact() {
	if l.journal == nil || l.failed != nil || !l.journal.ShouldCompact() {
		return
	}

	if err := l.journal.Compact(l.store.Snapshot(time.Now().UnixMilli())); err != nil {
		l.fail(err)
	}
}

/*
@sweep deletes expired keys that nobody reads and writes the deletions to the
journal.
*/
func (l *loop) sweep(now int64) {
	if l.failed != nil {
		return
	}

	sweep(l.store, now)

	if len(l.store.changes) > 0 {
		l.commit()
	}
}

/*
@fail keeps the first journal error. From then on the memory holds changes the
disk may not have, so every command fails until a restart recovers the data
from the disk.
*/
func (l *loop) fail(err error) {
	if l.failed != nil {
		return
	}

	l.failed = err
	slog.Error("the journal failed, every command is refused until a restart", "err", err)
}

func (l *loop) close() {
	if l.journal == nil {
		return
	}

	if err := l.journal.Close(); err != nil && l.failed == nil {
		slog.Error("closing the journal", "err", err)
	}
}

/*
@sweep deletes expired keys that nobody reads.
It checks a random sample of keys with a TTL and repeats while more than a quarter of the sample had expired,
at most sweepRounds times, so one tick never holds the loop for long.
*/
func sweep(s *Store, now int64) {
	for range sweepRounds {
		checked, removed := s.SweepExpired(now, sweepSample)

		if removed*4 <= checked {
			return
		}
	}
}

/*
@send hands cmd to the loop and waits for the result.
ctx can cancel the wait for the loop, but once the loop has taken a command, it runs to the end, and exec returns its result.
*/
func (e *Engine) send(ctx context.Context, cmd command) (result, error) {
	j := job{cmd: cmd, done: make(chan result, 1)}

	select {
	case e.jobs <- j:
	case <-ctx.Done():
		return result{}, ctx.Err()
	case <-e.quit:
		return result{}, ErrClosed
	}

	r := <-j.done

	if r.fail != nil {
		return result{}, r.fail
	}

	return r, nil
}

/*
@Close stops the loop, closes the journal and waits for both. Commands sent
after it fail with ErrClosed. It is safe to call more than once.
*/
func (e *Engine) Close() {
	e.once.Do(func() {
		close(e.quit)
	})

	<-e.stopped
}

/*
@Get returns the value of key. The caller must not modify it.
A key that holds a collection gives ErrWrongType.
*/
func (e Commands) Get(ctx context.Context, key string) ([]byte, bool, error) {
	r, err := e.exec(ctx, getCmd{key: key})

	if err != nil {
		return nil, false, err
	}

	return r.value, r.found, r.err
}

/*
@Set stores value without copying it and reports whether it was stored:
with NX it is not stored if the key exists. It replaces any TTL the key had.
The caller must not modify value afterwards.
Without room for the value it fails with ErrOutOfMemory.
*/
func (e Commands) Set(ctx context.Context, key string, value []byte, opts SetOptions) (bool, error) {
	r, err := e.exec(ctx, setCmd{key: key, value: value, ttl: opts.TTL, nx: opts.NX})

	if err != nil {
		return false, err
	}

	return r.count == 1, r.err
}

/*
@Del removes keys and returns how many of them existed.
*/
func (e Commands) Del(ctx context.Context, keys ...string) (int, error) {
	r, err := e.exec(ctx, delCmd{keys: keys})

	return r.count, err
}

/*
@Exists returns how many of keys exist, counting a repeated key each time.
*/
func (e Commands) Exists(ctx context.Context, keys ...string) (int, error) {
	r, err := e.exec(ctx, existsCmd{keys: keys})

	return r.count, err
}

/*
@Expire sets the key's time to live and reports whether the key exists.
A ttl of 0 or less deletes the key at once.
*/
func (e Commands) Expire(ctx context.Context, key string, ttl time.Duration) (bool, error) {
	r, err := e.exec(ctx, expireCmd{key: key, ttl: ttl})

	return r.count == 1, err
}

/*
@TTL returns the key's remaining time to live, or NoTTL if it does not expire.
found is false if the key does not exist.
*/
func (e Commands) TTL(ctx context.Context, key string) (ttl time.Duration, found bool, err error) {
	r, err := e.exec(ctx, ttlCmd{key: key})

	return r.ttl, r.found, err
}

/*
@Persist removes the key's TTL and reports whether it had one.
*/
func (e Commands) Persist(ctx context.Context, key string) (bool, error) {
	r, err := e.exec(ctx, persistCmd{key: key})

	return r.count == 1, err
}

/*
@Incr adds delta to the integer stored at key and returns the new value. A
missing key counts as 0, and the key keeps its TTL. It fails with
ErrNotInteger or ErrOverflow.
*/
func (e Commands) Incr(ctx context.Context, key string, delta int64) (int64, error) {
	r, err := e.exec(ctx, incrCmd{key: key, delta: delta})

	if err != nil {
		return 0, err
	}

	return r.number, r.err
}
