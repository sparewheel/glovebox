package protocol

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

/*
pubsubRequests are valid requests of publish/subscribe, for the tests in
request_test.go.
*/
var pubsubRequests = []Request{
	Subscribe{Channels: []string{"news", "chat"}},
	Unsubscribe{},
	Unsubscribe{Channels: []string{"news"}},
	Publish{Channel: "news", Message: []byte("hello")},
	Publish{Channel: "news", Message: []byte{}},
}

var invalidPubSubRequests = []struct {
	name string
	req  Request
}{
	{"subscribe to nothing", Subscribe{}},
	{"empty channel", Subscribe{Channels: []string{"a", ""}}},
	{"too many channels", Unsubscribe{Channels: make([]string, MaxArgs+1)}},
	{"publish without a channel", Publish{Message: []byte("x")}},
	{"channel too long", Publish{Channel: strings.Repeat("c", MaxKey+1)}},
	{"message too large", Publish{Channel: "c", Message: make([]byte, MaxValue+1)}},
}

func TestPubSubOpNames(t *testing.T) {
	for _, req := range pubsubRequests {
		if name := req.Op().String(); strings.HasPrefix(name, "Op(") {
			t.Errorf("%T has no name: %s", req, name)
		}
	}
}

func TestMessageFrame(t *testing.T) {
	var buf bytes.Buffer

	message := bytes.Repeat([]byte("m"), 300)

	if err := WriteMessage(&buf, "news", message); err != nil {
		t.Fatal(err)
	}

	f, err := ReadFrame(&buf)

	if err != nil || f.ID != 0 || PushKind(f.Code) != PushMessage {
		t.Fatalf("got frame id %d, code %d, %v; want a push message", f.ID, f.Code, err)
	}

	channel, got, err := DecodeMessage(f.Payload)

	if err != nil || channel != "news" || !bytes.Equal(got, message) {
		t.Fatalf("got %q, %d bytes, %v", channel, len(got), err)
	}

	if buf.Len() != 0 {
		t.Fatalf("%d bytes left after the frame", buf.Len())
	}
}

func TestMessageFrameErrors(t *testing.T) {
	if err := WriteMessage(io.Discard, "c", make([]byte, MaxFrame)); !errors.Is(err, ErrFrameTooLarge) {
		t.Errorf("an oversized message: got %v", err)
	}

	for _, payload := range [][]byte{args("c"), args("c", "m", "x"), {5, 'a'}} {
		if _, _, err := DecodeMessage(payload); !errors.Is(err, ErrMalformed) {
			t.Errorf("DecodeMessage(%q): got %v", payload, err)
		}
	}
}
