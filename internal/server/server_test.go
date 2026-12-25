package server

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"testing"
	"time"

	"github.com/sparewheel/glovebox/protocol"
)

/*
handlerFunc turns a function into a Handler, so transport tests run without
the engine.
*/
type handlerFunc func(ctx context.Context, req protocol.Request) protocol.Reply

func (f handlerFunc) Handle(ctx context.Context, req protocol.Request) protocol.Reply {
	return f(ctx, req)
}

/*
echoHandler answers Get with the key as the value, and anything else with OK.
*/
var echoHandler = handlerFunc(func(_ context.Context, req protocol.Request) protocol.Reply {
	if get, ok := req.(protocol.Get); ok {
		return protocol.ValueReply([]byte(get.Key))
	}

	return protocol.OKReply()
})

func TestBrokenInputClosesConnection(t *testing.T) {
	_, addr := startServer(t, echoHandler, Config{})

	const hello = "GLBX\x01"

	tests := []struct{ name, input string }{
		{"wrong protocol", "GET / HTTP/1.1\r\n\r\n"},
		{"zero length", hello + "\x00\x00\x00\x00"},
		{"length over the limit", hello + "\xff\xff\xff\xff"},
		{"cut frame", hello + "\x00\x00\x00\x10\x00\x00"},
		{"reserved id 0", hello + "\x00\x00\x00\x05\x00\x00\x00\x00\x01"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			nc := dial(t, addr)

			if _, err := io.WriteString(nc, tt.input); err != nil {
				t.Fatal(err)
			}

			nc.(*net.TCPConn).CloseWrite()
			waitClosed(t, nc)

			// The server must survive and keep serving others.
			ping(t, addr)
		})
	}
}

func TestVersionMismatch(t *testing.T) {
	_, addr := startServer(t, echoHandler, Config{})
	nc := dial(t, addr)

	if _, err := io.WriteString(nc, protocol.Magic+"\x63"); err != nil {
		t.Fatal(err)
	}

	// The server tells which version it speaks, then hangs up.
	version, err := protocol.ReadHandshake(nc)

	if err != nil || version != protocol.Version {
		t.Fatalf("got version %d, %v; want %d", version, err, protocol.Version)
	}

	waitClosed(t, nc)
}

func TestBadRequestKeepsConnection(t *testing.T) {
	_, addr := startServer(t, echoHandler, Config{})
	nc := dialHandshake(t, addr)

	tests := []struct {
		name    string
		op      protocol.Op
		payload []byte
		want    protocol.Status
	}{
		{"broken argument", protocol.OpGet, []byte{5, 'a'}, protocol.StatusBadRequest},
		{"unknown command", protocol.Op(0xee), nil, protocol.StatusUnknownCommand},
		{"ping after errors", protocol.OpPing, nil, protocol.StatusOK},
	}

	for i, tt := range tests {
		id := uint32(i + 1)

		send(t, nc, id, tt.op, tt.payload)
		f := receive(t, nc)

		if f.ID != id || protocol.Status(f.Code) != tt.want {
			t.Fatalf("%s: got id %d, status %s; want id %d, status %s",
				tt.name, f.ID, protocol.Status(f.Code), id, tt.want)
		}
	}
}

func TestPipelinedRepliesKeepOrder(t *testing.T) {
	_, addr := startServer(t, echoHandler, Config{})
	nc := dialHandshake(t, addr)

	const count = 500

	bw := bufio.NewWriter(nc)

	for id := uint32(1); id <= count; id++ {
		payload, err := protocol.EncodeRequest(protocol.Get{Key: fmt.Sprint(id)})

		if err != nil {
			t.Fatal(err)
		}

		err = protocol.WriteFrame(bw, protocol.Frame{ID: id, Code: uint8(protocol.OpGet), Payload: payload})

		if err != nil {
			t.Fatal(err)
		}
	}

	if err := bw.Flush(); err != nil {
		t.Fatal(err)
	}

	br := bufio.NewReader(nc)

	for id := uint32(1); id <= count; id++ {
		f, err := protocol.ReadFrame(br)

		if err != nil {
			t.Fatal(err)
		}

		value, err := protocol.Reply{Status: protocol.Status(f.Code), Payload: f.Payload}.Value()

		if err != nil || f.ID != id || string(value) != fmt.Sprint(id) {
			t.Fatalf("got id %d, value %q, %v; want id %d", f.ID, value, err, id)
		}
	}
}

func TestShutdownClosesIdleConnections(t *testing.T) {
	srv, addr := startServer(t, echoHandler, Config{})
	nc := dialHandshake(t, addr)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	if err := srv.Shutdown(ctx); err != nil {
		t.Fatalf("an idle connection held up shutdown: %v", err)
	}

	waitClosed(t, nc)
}

func TestShutdownAnswersRequestInProgress(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})

	h := handlerFunc(func(context.Context, protocol.Request) protocol.Reply {
		close(started)
		<-release

		return protocol.OKReply()
	})

	srv, addr := startServer(t, h, Config{})
	nc := dialHandshake(t, addr)

	send(t, nc, 1, protocol.OpPing, nil)
	<-started

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	stopped := make(chan error, 1)

	go func() { stopped <- srv.Shutdown(ctx) }()

	select {
	case err := <-stopped:
		t.Fatalf("Shutdown returned while a request was running: %v", err)
	default:
	}

	close(release)

	if f := receive(t, nc); f.ID != 1 || protocol.Status(f.Code) != protocol.StatusOK {
		t.Fatalf("got id %d, status %s", f.ID, protocol.Status(f.Code))
	}

	if err := <-stopped; err != nil {
		t.Fatalf("Shutdown: %v", err)
	}

	waitClosed(t, nc)
}

func TestShutdownTimeoutCancelsRequests(t *testing.T) {
	started := make(chan struct{})

	h := handlerFunc(func(ctx context.Context, _ protocol.Request) protocol.Reply {
		close(started)
		<-ctx.Done()

		return protocol.ErrorReply(ctx.Err())
	})

	srv, addr := startServer(t, h, Config{})
	nc := dialHandshake(t, addr)

	send(t, nc, 1, protocol.OpPing, nil)
	<-started

	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()

	// If the handler's context were not cancelled, Shutdown would never return.
	if err := srv.Shutdown(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v, want %v", err, context.DeadlineExceeded)
	}

	waitClosed(t, nc)
}

func TestMaxConns(t *testing.T) {
	_, addr := startServer(t, echoHandler, Config{MaxConns: 1})

	dialHandshake(t, addr) // takes the only slot
	waitClosed(t, dial(t, addr))
}

func TestHandshakeTimeout(t *testing.T) {
	_, addr := startServer(t, echoHandler, Config{HandshakeTimeout: 50 * time.Millisecond})

	waitClosed(t, dial(t, addr))
}

/*
A client that sends requests but never reads the replies is cut off after
WriteTimeout instead of holding its connection forever.
*/
func TestSlowReaderIsDisconnected(t *testing.T) {
	big := make([]byte, 1<<20)

	h := handlerFunc(func(context.Context, protocol.Request) protocol.Reply {
		return protocol.ValueReply(big)
	})

	_, addr := startServer(t, h, Config{WriteTimeout: 50 * time.Millisecond})
	nc := dialHandshake(t, addr)

	// Ask for 64 MiB of replies: far more than the socket buffers hold.
	bw := bufio.NewWriter(nc)

	for id := uint32(1); id <= 64; id++ {
		if err := protocol.WriteFrame(bw, protocol.Frame{ID: id, Code: uint8(protocol.OpPing)}); err != nil {
			t.Fatal(err)
		}
	}

	if err := bw.Flush(); err != nil {
		t.Fatal(err)
	}

	time.Sleep(500 * time.Millisecond) // let the server's writes time out
	waitClosed(t, nc)
}

func TestListenLoopbackOnly(t *testing.T) {
	for _, addr := range []string{":0", "0.0.0.0:0", "[::]:0"} {
		if ln, err := Listen(addr); err == nil {
			ln.Close()
			t.Errorf("Listen(%q) succeeded", addr)
		}
	}
}

func startServer(t *testing.T, h Handler, cfg Config) (*Server, string) {
	t.Helper()

	ln, err := cfg.Listen("127.0.0.1:0")

	if err != nil {
		t.Fatal(err)
	}

	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.DiscardHandler)
	}

	srv := New(h, cfg)
	served := make(chan error, 1)

	go func() { served <- srv.Serve(ln) }()

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		if err := srv.Shutdown(ctx); err != nil {
			t.Errorf("Shutdown: %v", err)
		}

		if err := <-served; !errors.Is(err, ErrServerClosed) {
			t.Errorf("Serve: %v", err)
		}
	})

	return srv, ln.Addr().String()
}

func dial(t *testing.T, addr string) net.Conn {
	t.Helper()

	nc, err := net.Dial("tcp", addr)

	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { nc.Close() })
	nc.SetDeadline(time.Now().Add(5 * time.Second))

	return nc
}

func dialHandshake(t *testing.T, addr string) net.Conn {
	t.Helper()

	nc := dial(t, addr)

	if err := protocol.WriteHandshake(nc); err != nil {
		t.Fatal(err)
	}

	if version, err := protocol.ReadHandshake(nc); err != nil || version != protocol.Version {
		t.Fatalf("handshake: got version %d, %v", version, err)
	}

	return nc
}

func send(t *testing.T, nc net.Conn, id uint32, op protocol.Op, payload []byte) {
	t.Helper()

	if err := protocol.WriteFrame(nc, protocol.Frame{ID: id, Code: uint8(op), Payload: payload}); err != nil {
		t.Fatal(err)
	}
}

func receive(t *testing.T, nc net.Conn) protocol.Frame {
	t.Helper()

	f, err := protocol.ReadFrame(nc)

	if err != nil {
		t.Fatal(err)
	}

	return f
}

/*
ping checks that the server still accepts and serves a new connection.
*/
func ping(t *testing.T, addr string) {
	t.Helper()

	nc := dialHandshake(t, addr)
	send(t, nc, 1, protocol.OpPing, nil)

	if f := receive(t, nc); f.ID != 1 || protocol.Status(f.Code) != protocol.StatusOK {
		t.Fatalf("ping: got id %d, status %s", f.ID, protocol.Status(f.Code))
	}
}

/*
waitClosed reads until the server closes the connection. A reset counts as
closed; only a timeout means the server kept the connection open.
*/
func waitClosed(t *testing.T, nc net.Conn) {
	t.Helper()

	nc.SetReadDeadline(time.Now().Add(5 * time.Second))

	if _, err := io.Copy(io.Discard, nc); errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal("server did not close the connection")
	}
}
