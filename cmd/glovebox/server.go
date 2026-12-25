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
	addr := fs.String("addr", defaultAddr, "loopback address to listen on")
	dir := fs.String("dir", "", "directory for the data; without it the data lives in memory only")
	pushBuffer := fs.Int("push-buffer", pubsub.DefaultLimit>>20, "MiB of messages that may wait for one subscriber before it is disconnected")

	var mode storage.SyncMode

	fs.Var(&mode, "fsync", "when the journal is synced to the disk: always, everysec or no")
	fs.Parse(args)

	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}

	if *pushBuffer < 1 || *pushBuffer > 1024 {
		return fmt.Errorf("-push-buffer must be 1 to 1024 MiB, got %d", *pushBuffer)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)

	defer stop()

	// The data is loaded before listening, so no client sees a half-loaded
	// store. The engine is closed after the server has stopped, so the last
	// requests still run and reach the journal.
	eng, err := openEngine(*dir, mode)

	if err != nil {
		return err
	}

	defer eng.Close()

	ln, err := server.Listen(*addr)

	if err != nil {
		return err
	}

	data := "memory only"

	if *dir != "" {
		data = *dir + " (fsync " + mode.String() + ")"
	}

	rows := []bannerRow{
		{"Address", ln.Addr().String()},
		{"Data", data},
		{"PID", fmt.Sprint(os.Getpid())},
	}

	printBanner(os.Stderr, append(rows, versionRows()...)...)

	srv := server.New(server.NewEngineHandler(eng), server.Config{MaxPushBuffer: *pushBuffer << 20})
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
func openEngine(dir string, mode storage.SyncMode) (*engine.Engine, error) {
	if dir == "" {
		slog.Warn("no -dir given: the data lives in memory only and is lost on exit")

		return engine.New(engine.NewStore()), nil
	}

	start := time.Now()
	eng, err := engine.Open(dir, storage.Options{Sync: mode})

	if err != nil {
		return nil, err
	}

	slog.Info("data loaded", "dir", dir, "fsync", mode.String(), "took", time.Since(start).Round(time.Millisecond))

	return eng, nil
}
