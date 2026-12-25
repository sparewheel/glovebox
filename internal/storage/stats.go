package storage

/*
Stats is the state of a data directory.
*/
type Stats struct {
	JournalSize  int64 // bytes in the current journal
	SnapshotSize int64 // bytes in the newest snapshot, 0 if there is none
	Compacting   bool  // a snapshot is being written
	Err          error // why the journal failed, nil if it works
}

func (s *Storage) Stats() Stats {
	s.collect(false)

	return Stats{
		JournalSize:  s.journal.Size(),
		SnapshotSize: s.snapshotSize,
		Compacting:   s.compaction != nil,
		Err:          s.journal.failed(),
	}
}
