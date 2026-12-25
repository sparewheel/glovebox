package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/sparewheel/glovebox/client"
	"github.com/sparewheel/glovebox/internal/server"
)

/*
@serveMetrics serves the metrics of srv in the background until the result is
closed.
*/
func serveMetrics(srv *server.Server, addr string, public bool) (*http.Server, error) {
	ln, err := server.ListenMetrics(addr, public)

	if err != nil {
		return nil, err
	}

	hs := &http.Server{
		Handler:           srv.MetricsHandler(),
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}

	go func() {
		if err := hs.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
			slog.Error("serving metrics", "err", err)
		}
	}()

	slog.Info("serving metrics", "url", "http://"+ln.Addr().String()+"/metrics")

	return hs, nil
}

func runInfo(ctx context.Context, c *client.Client, args []string) error {
	if len(args) != 0 {
		return errUsage
	}

	items, err := c.Info(ctx)

	if err != nil {
		return err
	}

	for _, item := range items {
		fmt.Fprintf(stdout, "%s\t%s\n", item.Name, item.Value)
	}

	return nil
}
