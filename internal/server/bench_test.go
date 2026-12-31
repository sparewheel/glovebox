package server

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sparewheel/glovebox/client"
	"github.com/sparewheel/glovebox/internal/engine"
	"github.com/sparewheel/glovebox/internal/storage"
)

const benchKeys = 10_000

func benchKey(i int) string {
	return "key:" + strconv.Itoa(i%benchKeys)
}

/*
BenchmarkRequests measures whole requests over loopback TCP: the client, the
protocol, the server and the engine. Each client is a connection that sends
its next request after the reply to the last one.
*/
func BenchmarkRequests(b *testing.B) {
	value := make([]byte, 100)

	for _, fsync := range []string{"memory", "everysec", "always"} {
		b.Run("fsync="+fsync, func(b *testing.B) {
			addr := startBenchServer(b, fsync, value)

			for _, n := range []int{1, 50} {
				b.Run(fmt.Sprintf("clients=%d", n), func(b *testing.B) {
					clients := make([]*client.Client, n)

					for i := range clients {
						c, err := client.Dial(b.Context(), addr)

						if err != nil {
							b.Fatal(err)
						}

						b.Cleanup(func() { c.Close() })

						clients[i] = c
					}

					b.Run("GET", func(b *testing.B) {
						benchRequests(b, clients, func(ctx context.Context, c *client.Client, i int) error {
							_, err := c.Get(ctx, benchKey(i))

							return err
						})
					})

					b.Run("SET", func(b *testing.B) {
						benchRequests(b, clients, func(ctx context.Context, c *client.Client, i int) error {
							return c.Set(ctx, benchKey(i), value)
						})
					})
				})
			}
		})
	}
}

/*
@benchRequests sends b.N requests, shared out between clients, and reports the
throughput and the latency percentiles.
*/
func benchRequests(b *testing.B, clients []*client.Client, send func(ctx context.Context, c *client.Client, i int) error) {
	var (
		next atomic.Int64
		wg   sync.WaitGroup
	)

	ctx := b.Context()
	latencies := make([][]time.Duration, len(clients))

	b.ResetTimer()

	for w, c := range clients {
		wg.Go(func() {
			for {
				i := int(next.Add(1)) - 1

				if i >= b.N {
					return
				}

				start := time.Now()

				if err := send(ctx, c, i); err != nil {
					b.Error(err)

					return
				}

				latencies[w] = append(latencies[w], time.Since(start))
			}
		})
	}

	wg.Wait()
	b.StopTimer()

	all := slices.Concat(latencies...)

	if len(all) == 0 {
		return
	}

	slices.Sort(all)

	percentile := func(perMille int) float64 {
		return float64(all[(len(all)-1)*perMille/1000].Nanoseconds()) / 1000
	}

	b.ReportMetric(float64(len(all))/b.Elapsed().Seconds(), "req/s")
	b.ReportMetric(percentile(500), "p50-us")
	b.ReportMetric(percentile(990), "p99-us")
	b.ReportMetric(percentile(999), "p99.9-us")
}

/*
@startBenchServer starts a server that holds benchKeys keys and returns its
address.
*/
func startBenchServer(b *testing.B, fsync string, value []byte) string {
	b.Helper()

	var eng *engine.Engine

	if fsync == "memory" {
		eng = engine.New(engine.NewStore())
	} else {
		mode, err := storage.ParseSyncMode(fsync)

		if err != nil {
			b.Fatal(err)
		}

		eng, err = engine.Open(b.TempDir(), storage.Options{Sync: mode})

		if err != nil {
			b.Fatal(err)
		}
	}

	b.Cleanup(eng.Close)

	var setErr error

	err := eng.Atomic(b.Context(), func(tx *engine.Tx) {
		for i := range benchKeys {
			if _, err := tx.Set(b.Context(), benchKey(i), value, engine.SetOptions{}); err != nil {
				setErr = err
			}
		}
	})

	if err != nil || setErr != nil {
		b.Fatal(err, setErr)
	}

	ln, err := Listen("127.0.0.1:0")

	if err != nil {
		b.Fatal(err)
	}

	srv := New(NewEngineHandler(eng), Config{})
	served := make(chan struct{})

	go func() {
		srv.Serve(ln)
		close(served)
	}()

	b.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		srv.Shutdown(ctx)
		<-served
	})

	return ln.Addr().String()
}
