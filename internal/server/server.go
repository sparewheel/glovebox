/*
Package server accepts client connections and passes their requests to a Handler.
*/
package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sparewheel/glovebox/internal/pubsub"
)

var ErrServerClosed = errors.New("server closed")

/*
Config holds server settings. Zero values mean defaults.
*/
type Config struct {
	MaxConns         int           // default 1024
	HandshakeTimeout time.Duration // default 5s
	WriteTimeout     time.Duration // default 30s
	MaxPushBuffer    int           // default 8 MiB: messages that may wait for one subscriber
	Logger           *slog.Logger  // default slog.Default()
}

func (c Config) withDefaults() Config {
	if c.MaxConns <= 0 {
		c.MaxConns = 1024
	}

	if c.HandshakeTimeout <= 0 {
		c.HandshakeTimeout = 5 * time.Second
	}

	if c.WriteTimeout <= 0 {
		c.WriteTimeout = 30 * time.Second
	}

	if c.MaxPushBuffer <= 0 {
		c.MaxPushBuffer = pubsub.DefaultLimit
	}

	if c.Logger == nil {
		c.Logger = slog.Default()
	}

	return c
}

type Server struct {
	handler Handler
	cfg     Config
	broker  *pubsub.Broker

	// ctx is passed to the handler and cancelled when Shutdown stops waiting.
	ctx     context.Context
	cancel  context.CancelFunc
	closing atomic.Bool // set under mu, read anywhere
	wg      sync.WaitGroup

	mu    sync.Mutex
	ln    net.Listener
	conns map[net.Conn]struct{}
}

func New(h Handler, cfg Config) *Server {
	ctx, cancel := context.WithCancel(context.Background())
	cfg = cfg.withDefaults()

	return &Server{
		handler: h,
		cfg:     cfg,
		broker:  pubsub.NewBroker(cfg.MaxPushBuffer),
		ctx:     ctx,
		cancel:  cancel,
		conns:   make(map[net.Conn]struct{}),
	}
}

/*
@Listen opens a TCP listener. There is no authentication yet, so only loopback addresses are accepted.
*/
func Listen(addr string) (net.Listener, error) {
	tcpAddr, err := net.ResolveTCPAddr("tcp", addr)

	if err != nil {
		return nil, err
	}

	if !tcpAddr.IP.IsLoopback() {
		return nil, fmt.Errorf("refusing to listen on %q: only loopback addresses are allowed", addr)
	}

	return net.ListenTCP("tcp", tcpAddr)
}

/*
@Serve accepts connections on ln until Shutdown, then returns ErrServerClosed.
*/
func (s *Server) Serve(ln net.Listener) error {
	s.mu.Lock()

	if s.closing.Load() {
		s.mu.Unlock()
		ln.Close()

		return ErrServerClosed
	}

	s.ln = ln
	s.mu.Unlock()

	for {
		nc, err := ln.Accept()

		if err != nil {
			if s.closing.Load() {
				return ErrServerClosed
			}

			if errors.Is(err, net.ErrClosed) {
				return err
			}

			// Most likely out of file descriptors: wait and retry.
			s.cfg.Logger.Error("accept failed", "err", err)
			time.Sleep(100 * time.Millisecond)

			continue
		}

		if !s.track(nc) {
			s.cfg.Logger.Warn("connection rejected", "remote", nc.RemoteAddr())
			nc.Close()

			continue
		}

		go s.serveConn(nc)
	}
}

/*
@Shutdown stops accepting connections, answers the requests already read and waits for every connection to close.
When ctx ends first, the remaining connections are cut off and ctx.Err() is returned.
*/
func (s *Server) Shutdown(ctx context.Context) error {
	s.mu.Lock()
	s.closing.Store(true)

	if s.ln != nil {
		s.ln.Close()
	}

	for nc := range s.conns {
		nc.SetReadDeadline(time.Unix(1, 0)) // wake up blocked reads
	}

	s.mu.Unlock()

	done := make(chan struct{})

	go func() {
		s.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		s.cancel()

		return nil
	case <-ctx.Done():
	}

	s.cancel()
	s.mu.Lock()

	for nc := range s.conns {
		nc.Close()
	}

	s.mu.Unlock()
	<-done

	return ctx.Err()
}

func (s *Server) serveConn(nc net.Conn) {
	defer s.untrack(nc)

	newConn(s, nc).serve(s.ctx)
}

func (s *Server) track(nc net.Conn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closing.Load() || len(s.conns) >= s.cfg.MaxConns {
		return false
	}

	s.conns[nc] = struct{}{}
	s.wg.Add(1)

	return true
}

func (s *Server) untrack(nc net.Conn) {
	nc.Close()

	s.mu.Lock()
	delete(s.conns, nc)
	s.mu.Unlock()

	s.wg.Done()
}
