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
	"github.com/sparewheel/glovebox/internal/server"
)

const shutdownTimeout = 10 * time.Second

func runServer(args []string) error {
	fs := flag.NewFlagSet("server", flag.ExitOnError)
	addr := fs.String("addr", defaultAddr, "loopback address to listen on")

	fs.Parse(args)

	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)

	defer stop()

	ln, err := server.Listen(*addr)

	if err != nil {
		return err
	}

	// Closed after the server has stopped, so the last requests still run.
	eng := engine.New(engine.NewStore())
	defer eng.Close()

	srv := server.New(server.NewEngineHandler(eng), server.Config{})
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
