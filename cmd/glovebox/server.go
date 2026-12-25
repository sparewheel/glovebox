package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/sparewheel/glovebox/internal/engine"
	"github.com/sparewheel/glovebox/internal/pubsub"
	"github.com/sparewheel/glovebox/internal/server"
	"github.com/sparewheel/glovebox/internal/storage"
)

const shutdownTimeout = 10 * time.Second

func runServer(args []string) error {
	fs := flag.NewFlagSet("server", flag.ExitOnError)
	addr := fs.String("addr", defaultAddr, "address to listen on; other than loopback needs a password and TLS")
	passwordFile := fs.String("password-file", "", "file with the password; without it $"+passwordEnv+" is used, if set")
	tlsCert := fs.String("tls-cert", "", "PEM file with the TLS certificate chain")
	tlsKey := fs.String("tls-key", "", "PEM file with the TLS private key")
	allowPlaintext := fs.Bool("allow-plaintext", false, "allow other than loopback addresses without TLS")
	dir := fs.String("dir", "", "directory for the data; without it the data lives in memory only")
	pushBuffer := fs.Int("push-buffer", pubsub.DefaultLimit>>20, "MiB of messages that may wait for one subscriber before it is disconnected")

	var mode storage.SyncMode

	maxMemory := fs.Int("max-memory", 0, "MiB of memory for the data; 0 for no limit")
	metricsAddr := fs.String("metrics-addr", "", "address to serve Prometheus metrics on at /metrics; without it there are none")
	metricsPublic := fs.Bool("metrics-public", false, "allow other than loopback addresses for -metrics-addr; the metrics have no password")

	var eviction engine.Eviction

	fs.Var(&eviction, "eviction", "what to do at -max-memory: none refuses new data, lru deletes keys not used for long")

	fs.Var(&mode, "fsync", "when the journal is synced to the disk: always, everysec or no")
	fs.Parse(args)

	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}

	if *pushBuffer < 1 || *pushBuffer > 1024 {
		return fmt.Errorf("-push-buffer must be 1 to 1024 MiB, got %d", *pushBuffer)
	}

	if *maxMemory < 0 || *maxMemory > 1<<30 {
		return fmt.Errorf("-max-memory must be 0 to %d MiB, got %d", 1<<30, *maxMemory)
	}

	if eviction != engine.EvictNone && *maxMemory == 0 {
		return fmt.Errorf("-eviction %s needs -max-memory", eviction)
	}

	password, err := loadPassword(*passwordFile)

	if err != nil {
		return err
	}

	tlsConfig, err := serverTLS(*tlsCert, *tlsKey)

	if err != nil {
		return err
	}

	cfg := server.Config{
		MaxPushBuffer:  *pushBuffer << 20,
		Password:       password,
		TLS:            tlsConfig,
		AllowPlaintext: *allowPlaintext,
		Version:        version,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)

	defer stop()

	// The data is loaded before listening, so no client sees a half-loaded
	// store. The engine is closed after the server has stopped, so the last
	// requests still run and reach the journal.
	eng, err := openEngine(*dir, mode, engine.WithMaxMemory(*maxMemory<<20, eviction))

	if err != nil {
		return err
	}

	defer eng.Close()

	ln, err := cfg.Listen(*addr)

	if err != nil {
		return err
	}

	data := "memory only"

	if *dir != "" {
		data = *dir + " (fsync " + mode.String() + ")"
	}

	security := "no password"

	if password != "" {
		security = "password"
	}

	if tlsConfig != nil {
		security += ", TLS"
	}

	memory := "no limit"

	if *maxMemory > 0 {
		memory = fmt.Sprintf("%d MiB (eviction %s)", *maxMemory, eviction)
	}

	rows := []bannerRow{
		{"Address", ln.Addr().String()},
		{"Data", data},
		{"Memory", memory},
		{"Security", security},
		{"PID", fmt.Sprint(os.Getpid())},
	}

	printBanner(os.Stderr, append(rows, versionRows()...)...)

	srv := server.New(server.NewEngineHandler(eng), cfg)

	if *metricsAddr != "" {
		hs, err := serveMetrics(srv, *metricsAddr, *metricsPublic)

		if err != nil {
			return err
		}

		defer hs.Close()
	}

	served := make(chan error, 1)

	go func() { served <- srv.Serve(ln) }()

	slog.Info("listening", "addr", ln.Addr().String(), "version", version)

	select {
	case err := <-served:
		return err
	case <-ctx.Done():
	}

	stop() // a second Ctrl+C kills the process at once
	slog.Info("shutting down")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}

	return nil
}

/*
@openEngine loads the data from dir, or starts with an empty store in memory
if dir is empty.
*/
func openEngine(dir string, mode storage.SyncMode, options ...engine.Option) (*engine.Engine, error) {
	if dir == "" {
		slog.Warn("no -dir given: the data lives in memory only and is lost on exit")

		return engine.New(engine.NewStore(), options...), nil
	}

	start := time.Now()
	eng, err := engine.Open(dir, storage.Options{Sync: mode}, options...)

	if err != nil {
		return nil, err
	}

	slog.Info("data loaded", "dir", dir, "fsync", mode.String(), "took", time.Since(start).Round(time.Millisecond))

	return eng, nil
}
