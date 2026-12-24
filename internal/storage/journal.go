package storage

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

/*
SyncMode says when the journal asks the OS to put written data on the disk.
In every mode a batch is written to the file before the engine answers it, so
a crash of the process loses nothing. The modes differ in what a crash of the
machine or a power cut can lose.
*/
type SyncMode int

const (
	SyncEverySec SyncMode = iota // fsync once a second: up to a second is lost
	SyncAlways                   // fsync before answering: nothing answered is lost
	SyncNo                       // no fsync: the OS decides when data reaches the disk
)

const (
	syncInterval = time.Second

	// A batch buffer larger than this is dropped after a commit instead of
	// being kept for the next batch, so one huge value does not pin memory.
	maxKeptBuffer = 1 << 20
)

var syncModes = [...]string{
	SyncEverySec: "everysec",
	SyncAlways:   "always",
	SyncNo:       "no",
}

func (m SyncMode) String() string {
	if m < 0 || int(m) >= len(syncModes) {
		return fmt.Sprintf("SyncMode(%d)", int(m))
	}

	return syncModes[m]
}

func ParseSyncMode(s string) (SyncMode, error) {
	for m, name := range syncModes {
		if s == name {
			return SyncMode(m), nil
		}
	}

	return 0, fmt.Errorf("unknown fsync mode %q: want always, everysec or no", s)
}

/*
@Set parses s, which makes a *SyncMode usable as a command-line flag.
*/
func (m *SyncMode) Set(s string) error {
	mode, err := ParseSyncMode(s)

	if err != nil {
		return err
	}

	*m = mode

	return nil
}

/*
Journal appends records to a file. Append, Commit, Sync and Close belong to one
goroutine, the engine loop. In SyncEverySec mode the journal runs a goroutine
of its own that calls fsync.

The first write or fsync error is final. After a failed write the file may end
in the middle of a record, and after a failed fsync the OS may have dropped the
data without saying so. Every later call returns that error; a restart then
recovers the data from the disk.
*/
type Journal struct {
	f     *os.File
	mode  SyncMode
	buf   []byte       // the records of the batch being built
	size  int64        // bytes in the file, header included
	fsync func() error // f.Sync; tests replace it

	mu    sync.Mutex
	dirty bool // written since the last fsync
	err   error

	quit chan struct{}
	done chan struct{}
}

/*
@openJournal opens the journal at path for appending and creates it if needed.
valid is how many bytes at the start of the file are intact, as reading it
found: the rest is cut off. A file without a whole header gets a new one.
*/
func openJournal(path string, valid int64, mode SyncMode) (*Journal, error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)

	if err != nil {
		return nil, err
	}

	j := &Journal{
		f:     f,
		mode:  mode,
		fsync: f.Sync,
		quit:  make(chan struct{}),
		done:  make(chan struct{}),
	}

	if err := j.prepare(valid); err != nil {
		f.Close()

		return nil, fmt.Errorf("storage: open journal: %w", err)
	}

	if mode == SyncEverySec {
		go j.syncLoop()
	} else {
		close(j.done)
	}

	return j, nil
}

/*
@prepare cuts the file to its valid bytes and makes that durable, together
with the file's entry in its directory.
*/
func (j *Journal) prepare(valid int64) error {
	if valid < magicSize {
		valid = 0
	}

	if err := j.f.Truncate(valid); err != nil {
		return err
	}

	j.size = valid

	if valid == 0 {
		if _, err := j.f.WriteString(journalMagic); err != nil {
			return err
		}

		j.size = magicSize
	}

	if err := j.f.Sync(); err != nil {
		return err
	}

	return syncDir(filepath.Dir(j.f.Name()))
}

/*
@Append adds rec to the batch. Nothing reaches the file before Commit.
*/
func (j *Journal) Append(rec Record) error {
	buf, err := appendRecord(j.buf, rec)

	if err != nil {
		return err
	}

	j.buf = buf

	return nil
}

/*
@Commit writes the batch to the file in one call and, in SyncAlways mode,
waits for fsync. Once it returns nil, the batch survives a crash of the
process, and in SyncAlways mode a crash of the machine too.
*/
func (j *Journal) Commit() error {
	if err := j.failed(); err != nil {
		return err
	}

	if len(j.buf) == 0 {
		return nil
	}

	n, err := j.f.Write(j.buf)
	j.size += int64(n)

	if cap(j.buf) > maxKeptBuffer {
		j.buf = nil
	} else {
		j.buf = j.buf[:0]
	}

	if err != nil {
		return j.fail(err)
	}

	switch j.mode {
	case SyncAlways:
		if err := j.fsync(); err != nil {
			return j.fail(err)
		}
	case SyncEverySec:
		j.mu.Lock()
		j.dirty = true
		j.mu.Unlock()
	}

	return nil
}

/*
@Sync commits the batch and waits for fsync in any mode.
It is used before the journal is replaced by a new one, and on Close.
*/
func (j *Journal) Sync() error {
	if err := j.Commit(); err != nil {
		return err
	}

	if j.mode == SyncAlways {
		return nil // Commit has synced everything written
	}

	j.mu.Lock()
	j.dirty = false
	j.mu.Unlock()

	if err := j.fsync(); err != nil {
		return j.fail(err)
	}

	return nil
}

/*
@Size returns how many bytes the file holds, header included.
*/
func (j *Journal) Size() int64 {
	return j.size
}

/*
@Close syncs what is left and closes the file. It returns the first error the
journal has had. It must be called once.
*/
func (j *Journal) Close() error {
	close(j.quit)
	<-j.done

	err := j.Sync()

	if cerr := j.f.Close(); err == nil && cerr != nil {
		err = fmt.Errorf("storage: close journal: %w", cerr)
	}

	return err
}

func (j *Journal) syncLoop() {
	defer close(j.done)

	ticker := time.NewTicker(syncInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			j.syncDirty()
		case <-j.quit:
			return
		}
	}
}

/*
@syncDirty calls fsync if anything was written since the last one.
Commit sets dirty only after its write returns, so the fsync covers that write.
*/
func (j *Journal) syncDirty() {
	j.mu.Lock()
	dirty := j.dirty && j.err == nil
	j.dirty = false
	j.mu.Unlock()

	if !dirty {
		return
	}

	if err := j.fsync(); err != nil {
		j.fail(err)
	}
}

/*
@fail keeps the first error and returns it.
*/
func (j *Journal) fail(err error) error {
	j.mu.Lock()
	defer j.mu.Unlock()

	if j.err == nil {
		j.err = fmt.Errorf("storage: journal %s: %w", j.f.Name(), err)
	}

	return j.err
}

func (j *Journal) failed() error {
	j.mu.Lock()
	defer j.mu.Unlock()

	return j.err
}

/*
@syncDir makes the entries of dir durable: a created, renamed or removed file
is only safe on the disk once its directory has been synced too.
*/
func syncDir(dir string) error {
	d, err := os.Open(dir)

	if err != nil {
		return err
	}

	defer d.Close()

	return d.Sync()
}
