package engine

import (
	"fmt"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sparewheel/glovebox/internal/storage"
)

const benchValue = 100 // bytes in a value

/*
@benchSizes returns the keyspace sizes to measure; -short keeps to a small one.
*/
func benchSizes() []int {
	if testing.Short() {
		return []int{10_000}
	}

	return []int{100_000, 1_000_000}
}

func benchStore(n int) *Store {
	s := NewStore()

	for i := range n {
		s.Set("key:"+strconv.Itoa(i), make([]byte, benchValue), 0)
	}

	return s
}

/*
@waitSnapshot waits until the snapshot that Compact has started is written.
*/
func waitSnapshot(st *storage.Storage) {
	for st.Stats().Compacting {
		time.Sleep(time.Millisecond)
	}
}

/*
BenchmarkEngineSet measures writes from many goroutines without the network,
so mostly the loop and the journal.
*/
func BenchmarkEngineSet(b *testing.B) {
	for _, fsync := range []string{"memory", "everysec", "always"} {
		b.Run("fsync="+fsync, func(b *testing.B) {
			var e *Engine

			if fsync == "memory" {
				e = New(NewStore())
			} else {
				mode, err := storage.ParseSyncMode(fsync)

				if err != nil {
					b.Fatal(err)
				}

				e, err = Open(b.TempDir(), storage.Options{Sync: mode})

				if err != nil {
					b.Fatal(err)
				}
			}

			b.Cleanup(e.Close)

			var next atomic.Int64

			ctx := b.Context()
			value := make([]byte, benchValue)

			b.SetParallelism(16)
			b.ResetTimer()

			b.RunParallel(func(pb *testing.PB) {
				for pb.Next() {
					key := "key:" + strconv.FormatInt(next.Add(1)%100_000, 10)

					if _, err := e.Set(ctx, key, value, SetOptions{}); err != nil {
						b.Error(err)

						return
					}
				}
			})
		})
	}
}

/*
BenchmarkCompactionPause measures how long the loop answers nobody when a
snapshot starts: it copies the maps of the keyspace and changes journals. The
snapshot itself is written in the background and is not counted.
*/
func BenchmarkCompactionPause(b *testing.B) {
	for _, n := range benchSizes() {
		b.Run(fmt.Sprintf("keys=%d", n), func(b *testing.B) {
			store := benchStore(n)
			st, err := storage.Open(b.TempDir(), storage.Options{}, store.Apply)

			if err != nil {
				b.Fatal(err)
			}

			b.Cleanup(func() { st.Close() })

			var longest time.Duration

			for b.Loop() {
				start := time.Now()

				if err := st.Compact(store.Snapshot(start.UnixMilli())); err != nil {
					b.Fatal(err)
				}

				longest = max(longest, time.Since(start))

				b.StopTimer()
				waitSnapshot(st)
				b.StartTimer()
			}

			b.ReportMetric(float64(longest.Microseconds())/1000, "max-ms")
		})
	}
}

/*
BenchmarkWriteAfterSnapshot measures the first change of a large hash after a
snapshot has started: the whole hash is copied, and the loop waits for it.
*/
func BenchmarkWriteAfterSnapshot(b *testing.B) {
	for _, n := range benchSizes() {
		b.Run(fmt.Sprintf("fields=%d", n), func(b *testing.B) {
			s := NewStore()
			now := time.Now().UnixMilli()
			value := make([]byte, benchValue)

			for i := range n {
				if _, err := s.HSet("hash", strconv.Itoa(i), value, now); err != nil {
					b.Fatal(err)
				}
			}

			for b.Loop() {
				b.StopTimer()
				s.Snapshot(now)
				b.StartTimer()

				if _, err := s.HSet("hash", "0", value, now); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

/*
BenchmarkOpen measures how long a start takes, with the data in a journal and
in a snapshot.
*/
func BenchmarkOpen(b *testing.B) {
	for _, n := range benchSizes() {
		for _, from := range []string{"journal", "snapshot"} {
			b.Run(fmt.Sprintf("keys=%d/from=%s", n, from), func(b *testing.B) {
				dir := b.TempDir()

				b.SetBytes(writeBenchData(b, dir, n, from == "snapshot"))

				for b.Loop() {
					e, err := Open(dir, storage.Options{Sync: storage.SyncNo})

					if err != nil {
						b.Fatal(err)
					}

					b.StopTimer()
					e.Close()
					b.StartTimer()
				}
			})
		}
	}
}

/*
@writeBenchData fills dir with n keys and returns the size of the file that
holds them.
*/
func writeBenchData(b *testing.B, dir string, n int, snapshot bool) int64 {
	b.Helper()

	st, err := storage.Open(dir, storage.Options{Sync: storage.SyncNo}, NewStore().Apply)

	if err != nil {
		b.Fatal(err)
	}

	recs := benchStore(n).Snapshot(time.Now().UnixMilli())

	var size int64

	if snapshot {
		if err := st.Compact(recs); err != nil {
			b.Fatal(err)
		}

		waitSnapshot(st)
		size = st.Stats().SnapshotSize
	} else {
		for rec := range recs {
			if err := st.Append(rec); err != nil {
				b.Fatal(err)
			}
		}

		if err := st.Commit(); err != nil {
			b.Fatal(err)
		}

		size = st.Stats().JournalSize
	}

	if err := st.Close(); err != nil {
		b.Fatal(err)
	}

	if size == 0 {
		b.Fatal("no data was written")
	}

	return size
}
