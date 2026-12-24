package storage

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"iter"
	"os"
	"path/filepath"
)

/*
A snapshot holds the records that build the keyspace from nothing: a Set
record for each string, and for each collection one record per element (HSet,
RPush in list order, SAdd, ZAdd) followed by an ExpireAt record if it has a
TTL. An End record that counts them closes it. A snapshot gets its name only
once it is complete, so unlike a journal it is never torn: a snapshot without
its End record is damaged.
*/

/*
@inSnapshot reports whether op may appear in a snapshot before its End record:
ops that create a key or give it a TTL, never ones that remove something.
*/
func (op Op) inSnapshot() bool {
	switch op {
	case OpSet, OpExpireAt, OpHSet, OpRPush, OpSAdd, OpZAdd:
		return true
	}

	return false
}

/*
@writeSnapshot writes recs to path as a snapshot and returns its size.
It writes path.tmp, syncs and renames it, then syncs the directory: whenever a
crash happens, path holds either nothing or the whole snapshot.
*/
func writeSnapshot(path string, recs iter.Seq[Record]) (int64, error) {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)

	if err != nil {
		return 0, fmt.Errorf("storage: write snapshot: %w", err)
	}

	size, err := fillSnapshot(f, recs)

	if cerr := f.Close(); err == nil {
		err = cerr
	}

	if err == nil {
		err = os.Rename(tmp, path)
	}

	if err == nil {
		err = syncDir(filepath.Dir(path))
	}

	if err != nil {
		os.Remove(tmp)

		return 0, fmt.Errorf("storage: write snapshot: %w", err)
	}

	return size, nil
}

func fillSnapshot(f *os.File, recs iter.Seq[Record]) (int64, error) {
	w := bufio.NewWriterSize(f, 256<<10)

	if _, err := w.WriteString(snapshotMagic); err != nil {
		return 0, err
	}

	size := int64(magicSize)
	count := uint64(0)

	var buf []byte

	write := func(rec Record) error {
		var err error

		buf, err = appendRecord(buf[:0], rec)

		if err != nil {
			return err
		}

		size += int64(len(buf))
		_, err = w.Write(buf)

		return err
	}

	for rec := range recs {
		if !rec.Op.inSnapshot() {
			return 0, fmt.Errorf("a snapshot cannot hold a %s record", rec.Op)
		}

		if err := write(rec); err != nil {
			return 0, err
		}

		count++
	}

	if err := write(Record{Op: OpEnd, Count: count}); err != nil {
		return 0, err
	}

	if err := w.Flush(); err != nil {
		return 0, err
	}

	return size, f.Sync()
}

/*
@readSnapshot calls apply for every record of the snapshot at path and
returns the size of the file.
*/
func readSnapshot(path string, apply func(Record) error) (int64, error) {
	f, err := os.Open(path)

	if err != nil {
		return 0, fmt.Errorf("storage: %w", err)
	}

	defer f.Close()

	info, err := f.Stat()

	if err != nil {
		return 0, fmt.Errorf("storage: %w", err)
	}

	if err := readSnapshotRecords(f, info.Size(), apply); err != nil {
		return 0, fmt.Errorf("%s: %w", path, err)
	}

	return info.Size(), nil
}

func readSnapshotRecords(r io.Reader, size int64, apply func(Record) error) error {
	rd, err := newReader(r, size, snapshotMagic)

	if err != nil {
		return err
	}

	count := uint64(0)

	for {
		rec, err := rd.next()

		switch {
		case err == io.EOF:
			return errors.New("storage: snapshot has no end record")
		case err != nil:
			return err
		case rec.Op == OpEnd:
			if rec.Count != count {
				return fmt.Errorf("storage: snapshot has %d records, its end record counts %d", count, rec.Count)
			}

			if _, err := rd.next(); err != io.EOF {
				return errors.New("storage: data after the end of the snapshot")
			}

			return nil
		case !rec.Op.inSnapshot():
			return fmt.Errorf("storage: %s record in a snapshot", rec.Op)
		}

		count++

		if err := apply(rec); err != nil {
			return err
		}
	}
}
