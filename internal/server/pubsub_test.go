package server

import (
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sparewheel/glovebox/internal/engine"
	"github.com/sparewheel/glovebox/protocol"
)

/*
@roundTrip sends req on a raw connection and returns the next frame, which
should be the reply.
*/
func roundTrip(t *testing.T, nc net.Conn, id uint32, req protocol.Request) protocol.Frame {
	t.Helper()

	payload, err := protocol.EncodeRequest(req)

	if err != nil {
		t.Fatal(err)
	}

	send(t, nc, id, req.Op(), payload)

	return receive(t, nc)
}

func frameCount(t *testing.T, f protocol.Frame) uint64 {
	t.Helper()

	n, err := protocol.Reply{Status: protocol.Status(f.Code), Payload: f.Payload}.Count()

	if err != nil {
		t.Fatalf("frame %d: %v", f.ID, err)
	}

	return n
}

func TestPubSub(t *testing.T) {
	_, addr := startEngineServer(t)
	sub := dialHandshake(t, addr)
	pub := dialHandshake(t, addr)

	if f := roundTrip(t, sub, 1, protocol.Subscribe{Channels: []string{"news", "chat"}}); f.ID != 1 || frameCount(t, f) != 2 {
		t.Fatalf("SUBSCRIBE: id %d, want 2 channels", f.ID)
	}

	if n := frameCount(t, roundTrip(t, pub, 1, protocol.Publish{Channel: "news", Message: []byte("hello")})); n != 1 {
		t.Fatalf("PUBLISH reached %d connections, want 1", n)
	}

	f := receive(t, sub)

	if f.ID != 0 || protocol.PushKind(f.Code) != protocol.PushMessage {
		t.Fatalf("got frame id %d, code %d; want a push message", f.ID, f.Code)
	}

	if channel, message, err := protocol.DecodeMessage(f.Payload); err != nil || channel != "news" || string(message) != "hello" {
		t.Fatalf("got %q, %q, %v", channel, message, err)
	}

	// A subscribed connection still runs other commands.
	if f := roundTrip(t, sub, 2, protocol.Ping{}); f.ID != 2 || protocol.Status(f.Code) != protocol.StatusOK {
		t.Fatalf("PING while subscribed: id %d, status %s", f.ID, protocol.Status(f.Code))
	}

	if n := frameCount(t, roundTrip(t, sub, 3, protocol.Unsubscribe{})); n != 0 {
		t.Fatalf("UNSUBSCRIBE of everything: %d left", n)
	}

	if n := frameCount(t, roundTrip(t, pub, 2, protocol.Publish{Channel: "news", Message: []byte("lost")})); n != 0 {
		t.Fatalf("PUBLISH after UNSUBSCRIBE reached %d", n)
	}

	if n := frameCount(t, roundTrip(t, pub, 3, protocol.Unsubscribe{Channels: []string{"news"}})); n != 0 {
		t.Fatalf("UNSUBSCRIBE without subscriptions: %d left", n)
	}
}

func TestSubscriptionsEndWithConnection(t *testing.T) {
	_, addr := startEngineServer(t)
	sub := dialHandshake(t, addr)
	pub := dialHandshake(t, addr)

	roundTrip(t, sub, 1, protocol.Subscribe{Channels: []string{"c"}})
	sub.Close()

	// The server notices the closed connection on its own time.
	for id := uint32(1); ; id++ {
		if frameCount(t, roundTrip(t, pub, id, protocol.Publish{Channel: "c"})) == 0 {
			return
		}

		if id == 500 {
			t.Fatal("the subscription outlived its connection")
		}

		time.Sleep(10 * time.Millisecond)
	}
}

/*
@TestSlowSubscriberIsDisconnected is the promise of stage 5: a subscriber that
stops reading is disconnected, while the publisher and a subscriber that keeps
up go on at full speed.
*/
func TestSlowSubscriberIsDisconnected(t *testing.T) {
	eng := engine.New(engine.NewStore())
	t.Cleanup(eng.Close)

	// A long write timeout, so that only the push limit can end the slow connection.
	_, addr := startServer(t, NewEngineHandler(eng), Config{MaxPushBuffer: 1 << 20, WriteTimeout: time.Minute})

	slow := dialHandshake(t, addr)
	fast := dialHandshake(t, addr)
	pub := dialHandshake(t, addr)

	for _, nc := range []net.Conn{slow, fast, pub} {
		nc.SetDeadline(time.Now().Add(30 * time.Second))

		if nc != pub && frameCount(t, roundTrip(t, nc, 1, protocol.Subscribe{Channels: []string{"c"}})) != 1 {
			t.Fatal("SUBSCRIBE failed")
		}
	}

	var received atomic.Int64

	go func() {
		for {
			f, err := protocol.ReadFrame(fast)

			if err != nil {
				return
			}

			if f.ID == 0 {
				received.Add(1)
			}
		}
	}()

	message := make([]byte, 16<<10)
	start := time.Now()
	published := 0

	for id := uint32(1); ; id++ {
		n := frameCount(t, roundTrip(t, pub, id, protocol.Publish{Channel: "c", Message: message}))
		published++

		if n == 1 {
			break // only the fast subscriber is left
		}

		if n != 2 {
			t.Fatalf("message %d reached %d subscribers", published, n)
		}

		if published == 20000 {
			t.Fatal("the slow subscriber was never dropped")
		}
	}

	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Fatalf("%d messages took %s: the publisher waited for the slow subscriber", published, elapsed)
	}

	waitClosed(t, slow)

	deadline := time.Now().Add(5 * time.Second)

	for received.Load() < int64(published) {
		if time.Now().After(deadline) {
			t.Fatalf("the fast subscriber got %d of %d messages", received.Load(), published)
		}

		time.Sleep(10 * time.Millisecond)
	}

	t.Logf("the slow subscriber was dropped after %d messages of %d KiB", published, len(message)>>10)
}
