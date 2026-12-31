package storage

import (
	"errors"
	"fmt"
	"io"
	"iter"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

var ErrLocked = errors.New("storage: the directory is in use by another process")

const defaultCompactSize = 64 << 20

type Options struct {
	Sync SyncMode

	// CompactSize is the journal size in bytes past which ShouldCompact asks
	// for a snapshot. 0 means 64 MiB.
	CompactSize int64
}

/*
Storage is a data directory:

	LOCK                        held while the directory is open
	snapshot-0000000042.snap    the keyspace as journal 42 started
	journal-0000000042.log      the changes since that snapshot
	journal-0000000043.log      the changes after those
	journal-*.log.torn-*        torn ends cut off journals, never read again

Generations only grow. Open loads the newest snapshot and replays the journals
from its generation on. Files older than the snapshot are left over from a
cleanup that a crash interrupted, and are removed.

Storage belongs to one goroutine, the engine loop; only the snapshot that
Compact starts is written in a goroutine of its own.
*/
type Storage struct {
	dir     string
	opts    Options
	lock    *os.File
	gen     uint64 // generation of the current journal
	journal *Journal

	snapshotSize int64              // bytes in the newest snapshot, 0 if none
	compaction   chan compactResult // not nil while a snapshot is being written
}

type compactResult struct {
	size int64
	err  error
}

/*
@Open locks dir, creating it if needed, and loads the data: apply is called for
every record of the snapshot and the journals, in order. The torn end of the
last journal is saved to a file of its own and cut off with a warning. Any
other damage fails Open, since going on would silently lose the records after
it.
*/
func Open(dir string, opts Options, apply func(Record) error) (*Storage, error) {
	if opts.CompactSize <= 0 {
		opts.CompactSize = defaultCompactSize
	}

	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("storage: %w", err)
	}

	lock, err := lockDir(dir)

	if err != nil {
		return nil, err
	}

	s := &Storage{
		dir:  dir,
		opts: opts,
		lock: lock,
	}

	if err := s.load(apply); err != nil {
		lock.Close()

		return nil, err
	}

	return s, nil
}

func (s *Storage) load(apply func(Record) error) error {
	snapshots, journals, err := s.list()

	if err != nil {
		return err
	}

	var base uint64 // generation of the newest snapshot, 0 if there is none

	if len(snapshots) > 0 {
		base = snapshots[len(snapshots)-1]
		size, err := readSnapshot(s.path(snapshotName(base)), apply)

		if err != nil {
			return err
		}

		s.snapshotSize = size
	}

	journals = slices.DeleteFunc(journals, func(gen uint64) bool {
		return gen < base
	})

	if base > 0 && len(journals) == 0 {
		return fmt.Errorf("storage: %s is missing", s.path(journalName(base)))
	}

	first := max(base, 1) // the journal the replay starts with

	var valid int64 // intact bytes of the last journal

	for i, gen := range journals {
		if want := first + uint64(i); gen != want {
			return fmt.Errorf("storage: %s is missing", s.path(journalName(want)))
		}

		path := s.path(journalName(gen))
		n, err := replayJournal(path, apply)

		var ce *CorruptError

		if err != nil && i == len(journals)-1 && errors.As(err, &ce) && ce.Torn {
			saved, saveErr := s.saveTail(path, ce.Offset)

			if saveErr != nil {
				return fmt.Errorf("storage: save the torn end of %s: %w", path, saveErr)
			}

			slog.Warn("cutting off the torn end of the journal", "file", path, "offset", ce.Offset, "reason", ce.Reason, "saved", saved)

			err = nil
		}

		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}

		valid = n
	}

	s.gen = first

	if n := len(journals); n > 0 {
		s.gen = journals[n-1]
	}

	j, err := openJournal(s.path(journalName(s.gen)), valid, s.opts.Sync)

	if err != nil {
		return err
	}

	s.journal = j

	return s.removeBefore(base)
}

/*
@saveTail copies the journal at path from offset on to a new file next to it
and makes the copy durable. It returns the path of the copy, or "" if there is
nothing to save.
*/
func (s *Storage) saveTail(path string, offset int64) (string, error) {
	in, err := os.Open(path)

	if err != nil {
		return "", err
	}

	defer in.Close()

	info, err := in.Stat()

	if err != nil {
		return "", err
	}

	if info.Size() <= offset {
		return "", nil
	}

	out, err := os.CreateTemp(s.dir, filepath.Base(path)+".torn-*")

	if err != nil {
		return "", err
	}

	_, err = io.Copy(out, io.NewSectionReader(in, offset, info.Size()-offset))

	if err == nil {
		err = out.Sync()
	}

	if cerr := out.Close(); err == nil {
		err = cerr
	}

	if err == nil {
		err = syncDir(s.dir)
	}

	if err != nil {
		os.Remove(out.Name())

		return "", err
	}

	return out.Name(), nil
}

/*
@replayJournal calls apply for every record of the journal at path. It returns
how many bytes at the start of the file are intact; after a *CorruptError that
is the error's Offset.
*/
func replayJournal(path string, apply func(Record) error) (int64, error) {
	f, err := os.Open(path)

	if err != nil {
		return 0, fmt.Errorf("storage: %w", err)
	}

	defer f.Close()

	info, err := f.Stat()

	if err != nil {
		return 0, fmt.Errorf("storage: %w", err)
	}

	rd, err := newReader(f, info.Size(), journalMagic)

	if err != nil {
		return 0, err
	}

	for {
		rec, err := rd.next()

		if err == io.EOF {
			return rd.offset, nil
		}

		if err != nil {
			return rd.offset, err
		}

		if rec.Op == OpEnd {
			return rd.offset, errors.New("storage: end record in a journal")
		}

		if err := replay(rec, apply); err != nil {
			return rd.offset, err
		}
	}
}

/*
@replay applies rec, or each record of a batch. A batch is one record on the
disk, so it is read whole or cut off whole.
*/
func replay(rec Record, apply func(Record) error) error {
	if rec.Op != OpBatch {
		return apply(rec)
	}

	for _, r := range rec.Batch {
		if err := apply(r); err != nil {
			return err
		}
	}

	return nil
}

/*
@Append adds rec to the current batch of the journal.
*/
func (s *Storage) Append(rec Record) error {
	return s.journal.Append(rec)
}

/*
@Commit writes the batch; see Journal.Commit.
*/
func (s *Storage) Commit() error {
	return s.journal.Commit()
}

/*
@ShouldCompact reports whether the journal is worth replacing with a snapshot:
it is past Options.CompactSize and twice the size of the newest snapshot, and
no snapshot is being written.
*/
func (s *Storage) ShouldCompact() bool {
	s.collect(false)

	return s.compaction == nil && s.journal.Size() > max(s.opts.CompactSize, 2*s.snapshotSize)
}

/*
@Compact starts a new journal and writes a snapshot in the background; once
the snapshot is on the disk, the files it replaces are removed.

snapshot must yield a Set record for every key as the keyspace is now, between
batches, and must stay valid while another goroutine reads it. The error is
about the journal. A failed snapshot is only logged: the journals stay, and a
later Compact tries again.
*/
func (s *Storage) Compact(snapshot iter.Seq[Record]) error {
	s.collect(true)

	if err := s.journal.Sync(); err != nil {
		return err
	}

	next, err := openJournal(s.path(journalName(s.gen+1)), 0, s.opts.Sync)

	if err != nil {
		return err
	}

	old := s.journal
	s.journal = next
	s.gen++

	if err := old.Close(); err != nil {
		return err
	}

	gen := s.gen
	done := make(chan compactResult, 1)
	s.compaction = done

	go func() {
		size, err := writeSnapshot(s.path(snapshotName(gen)), snapshot)

		if err == nil {
			err = s.removeBefore(gen)
		}

		done <- compactResult{
			size: size,
			err:  err,
		}
	}()

	return nil
}

/*
@collect takes the result of a finished snapshot. With wait it waits for one
that is still being written.
*/
func (s *Storage) collect(wait bool) {
	if s.compaction == nil {
		return
	}

	var res compactResult

	if wait {
		res = <-s.compaction
	} else {
		select {
		case res = <-s.compaction:
		default:
			return
		}
	}

	s.compaction = nil

	if res.size > 0 {
		s.snapshotSize = res.size
	}

	if res.err != nil {
		slog.Error("snapshot failed, the journals are kept", "err", res.err)
	}
}

/*
@Close waits for a snapshot being written, closes the journal and unlocks the
directory.
*/
func (s *Storage) Close() error {
	s.collect(true)

	err := s.journal.Close()

	s.lock.Close()

	return err
}

/*
@removeBefore removes the snapshots and journals older than gen: the snapshot
of generation gen holds everything they do.
*/
func (s *Storage) removeBefore(gen uint64) error {
	snapshots, journals, err := s.list()

	if err != nil {
		return err
	}

	var names []string

	for _, g := range snapshots {
		if g < gen {
			names = append(names, snapshotName(g))
		}
	}

	for _, g := range journals {
		if g < gen {
			names = append(names, journalName(g))
		}
	}

	if len(names) == 0 {
		return nil
	}

	for _, name := range names {
		if err := os.Remove(s.path(name)); err != nil {
			return fmt.Errorf("storage: %w", err)
		}
	}

	return syncDir(s.dir)
}

/*
@list returns the generations of the snapshots and of the journals in the
directory, oldest first. It removes the temporary file of a snapshot that a
crash left half-written.
*/
func (s *Storage) list() (snapshots, journals []uint64, err error) {
	entries, err := os.ReadDir(s.dir)

	if err != nil {
		return nil, nil, fmt.Errorf("storage: %w", err)
	}

	for _, e := range entries {
		name := e.Name()

		if gen, ok := parseGen(name, "snapshot-", ".snap"); ok {
			snapshots = append(snapshots, gen)
		} else if gen, ok := parseGen(name, "journal-", ".log"); ok {
			journals = append(journals, gen)
		} else if strings.HasSuffix(name, ".snap.tmp") {
			if err := os.Remove(s.path(name)); err != nil {
				return nil, nil, fmt.Errorf("storage: %w", err)
			}
		}
	}

	slices.Sort(snapshots)
	slices.Sort(journals)

	return snapshots, journals, nil
}

func (s *Storage) path(name string) string {
	return filepath.Join(s.dir, name)
}

func snapshotName(gen uint64) string {
	return fmt.Sprintf("snapshot-%010d.snap", gen)
}

func journalName(gen uint64) string {
	return fmt.Sprintf("journal-%010d.log", gen)
}

func parseGen(name, prefix, suffix string) (uint64, bool) {
	s, ok := strings.CutPrefix(name, prefix)

	if !ok {
		return 0, false
	}

	s, ok = strings.CutSuffix(s, suffix)

	if !ok {
		return 0, false
	}

	gen, err := strconv.ParseUint(s, 10, 64)

	return gen, err == nil && gen > 0
}

/*
@lockDir takes an exclusive flock on dir/LOCK. The OS drops the lock when the
process dies, even by kill -9, so a crash never leaves the directory locked.
*/
func lockDir(dir string) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(dir, "LOCK"), os.O_RDWR|os.O_CREATE, 0o600)

	if err != nil {
		return nil, fmt.Errorf("storage: %w", err)
	}

	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()

		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("%w: %s", ErrLocked, dir)
		}

		return nil, fmt.Errorf("storage: lock %s: %w", dir, err)
	}

	return f, nil
}
