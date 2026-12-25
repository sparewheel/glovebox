package server

import (
	"context"
	"runtime"
	"runtime/metrics"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/sparewheel/glovebox/internal/engine"
	"github.com/sparewheel/glovebox/protocol"
)

/*
counters count since the server was made.
*/
type counters struct {
	commands     [256]atomic.Uint64 // by protocol.Op
	errors       atomic.Uint64
	accepted     atomic.Uint64
	rejected     atomic.Uint64
	authFailures atomic.Uint64
}

/*
statsHandler is a Handler that knows the state of its engine.
*/
type statsHandler interface {
	Stats(ctx context.Context) (engine.Stats, error)
}

func (h engineHandler) Stats(ctx context.Context) (engine.Stats, error) {
	return h.engine.Stats(ctx)
}

const (
	kindText    = "" // only in INFO
	kindGauge   = "gauge"
	kindCounter = "counter"
)

/*
stat is one line of INFO and, unless its kind is kindText, one metric.
*/
type stat struct {
	name, kind, help, value string
}

/*
@stats collects the state of the server, for both INFO and the metrics.
*/
func (s *Server) stats(ctx context.Context) ([]stat, error) {
	var list []stat

	text := func(name, value string) {
		list = append(list, stat{name: name, value: value})
	}

	gauge := func(name, help string, n int64) {
		list = append(list, stat{name, kindGauge, help, strconv.FormatInt(n, 10)})
	}

	counter := func(name, help string, n uint64) {
		list = append(list, stat{name, kindCounter, help, strconv.FormatUint(n, 10)})
	}

	text("version", s.cfg.Version)
	text("go_version", runtime.Version())
	gauge("uptime_seconds", "Time since the server started.", int64(time.Since(s.started)/time.Second))
	gauge("process_memory_bytes", "Memory the process has from the OS.", processMemory())

	s.mu.Lock()
	conns := len(s.conns)
	s.mu.Unlock()

	gauge("connections", "Open client connections.", int64(conns))
	gauge("connections_max", "The most client connections allowed.", int64(s.cfg.MaxConns))
	counter("connections_accepted_total", "Client connections accepted.", s.counters.accepted.Load())
	counter("connections_rejected_total", "Client connections refused at the limit.", s.counters.rejected.Load())
	counter("auth_failures_total", "Connections closed after a wrong password.", s.counters.authFailures.Load())

	var commands uint64

	for i := range s.counters.commands {
		commands += s.counters.commands[i].Load()
	}

	text("commands_total", strconv.FormatUint(commands, 10)) // the metric is by command
	counter("errors_total", "Requests answered with an error, not counting NOT_FOUND.", s.counters.errors.Load())

	ps := s.broker.Stats()

	gauge("pubsub_channels", "Channels with subscribers.", int64(ps.Channels))
	counter("pubsub_messages_total", "Messages published.", ps.Published)
	counter("pubsub_dropped_total", "Subscribers disconnected for reading too slowly.", ps.Dropped)

	h, ok := s.handler.(statsHandler)

	if !ok {
		return list, nil
	}

	es, err := h.Stats(ctx)

	if err != nil {
		return nil, err
	}

	gauge("keys", "Keys stored.", int64(es.Keys))
	gauge("keys_with_ttl", "Keys that expire.", int64(es.Expiring))
	counter("keys_expired_total", "Keys deleted because their time was up.", es.Expired)
	counter("keys_evicted_total", "Keys deleted to make room.", es.Evicted)
	gauge("memory_used_bytes", "Estimated size of the data.", int64(es.Used))
	gauge("memory_max_bytes", "Limit for the data, 0 if there is none.", int64(es.MaxMemory))
	text("eviction", es.Eviction.String())
	gauge("persistent", "1 if the data is kept on the disk.", boolToInt(es.Persistent))

	if !es.Persistent {
		return list, nil
	}

	gauge("journal_ok", "0 after the journal failed: every command is refused until a restart.", boolToInt(es.Storage.Err == nil))
	gauge("journal_bytes", "Size of the current journal.", es.Storage.JournalSize)
	gauge("snapshot_bytes", "Size of the newest snapshot, 0 if there is none.", es.Storage.SnapshotSize)
	gauge("snapshot_running", "1 while a snapshot is being written.", boolToInt(es.Storage.Compacting))

	if es.Storage.Err != nil {
		text("journal_error", es.Storage.Err.Error())
	}

	return list, nil
}

/*
@info answers INFO.
*/
func (s *Server) info(ctx context.Context) protocol.Reply {
	list, err := s.stats(ctx)

	if err != nil {
		return protocol.ErrorReply(err)
	}

	pairs := make([]protocol.FieldValue, len(list))

	for i, st := range list {
		pairs[i] = protocol.FieldValue{Field: st.name, Value: []byte(st.value)}
	}

	return protocol.PairsReply(pairs)
}

func processMemory() int64 {
	samples := []metrics.Sample{
		{Name: "/memory/classes/total:bytes"},
		{Name: "/memory/classes/heap/released:bytes"},
	}

	metrics.Read(samples)

	return int64(samples[0].Value.Uint64() - samples[1].Value.Uint64())
}

func boolToInt(b bool) int64 {
	if b {
		return 1
	}

	return 0
}
