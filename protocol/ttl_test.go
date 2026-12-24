package protocol

import (
	"bytes"
	"errors"
	"reflect"
	"testing"
	"time"
)

/*
Without options a SET looks exactly like in v0.0.1, so old clients and
servers keep understanding each other.
*/
func TestSetShortForm(t *testing.T) {
	payload, err := EncodeRequest(Set{Key: "k", Value: []byte("v")})

	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(payload, args("k", "v")) {
		t.Fatalf("SET without options grew extra arguments: %q", payload)
	}

	req, err := DecodeRequest(OpSet, args("k", "v"))

	if err != nil {
		t.Fatal(err)
	}

	if want := (Set{Key: "k", Value: []byte("v")}); !reflect.DeepEqual(req, want) {
		t.Fatalf("got %#v, want %#v", req, want)
	}
}

func TestTTLRoundsUpToMillisecond(t *testing.T) {
	payload, err := EncodeRequest(Expire{Key: "k", TTL: time.Microsecond})

	if err != nil {
		t.Fatal(err)
	}

	req, err := DecodeRequest(OpExpire, payload)

	if err != nil {
		t.Fatal(err)
	}

	if got := req.(Expire).TTL; got != time.Millisecond {
		t.Fatalf("got %s, want 1ms: a tiny TTL must not become 0", got)
	}
}

func TestSetOptionErrors(t *testing.T) {
	tests := []struct {
		name  string
		build func(e *Encoder)
	}{
		{"unknown flag", func(e *Encoder) {
			e.PutUint(0)
			e.PutUint(1 << 7)
		}},
		{"ttl without flags", func(e *Encoder) {
			e.PutUint(1000)
		}},
		{"ttl over the limit", func(e *Encoder) {
			e.PutUint(1<<64 - 1)
			e.PutUint(0)
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var e Encoder

			e.PutString("k")
			e.PutString("v")
			tt.build(&e)

			_, err := DecodeRequest(OpSet, e.Payload())
			wantStatus(t, err, StatusBadRequest)
		})
	}
}

func TestTTLReplies(t *testing.T) {
	tests := []struct {
		ttl  time.Duration
		want time.Duration
	}{
		{NoTTL, NoTTL},
		{0, 0},
		{time.Second, time.Second},
		{time.Microsecond, time.Millisecond},
		{MaxTTL, MaxTTL},
	}

	for _, tt := range tests {
		got, err := TTLReply(tt.ttl).TTL()

		if err != nil || got != tt.want {
			t.Errorf("TTLReply(%s): got %s, %v; want %s", tt.ttl, got, err, tt.want)
		}
	}

	if _, err := ErrorReply(ErrNotFound).TTL(); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing key: got %v, want %v", err, ErrNotFound)
	}
}

func TestIntReply(t *testing.T) {
	for _, n := range []int64{0, 5, -5, 1<<63 - 1, -1 << 63} {
		if got, err := IntReply(n).Int(); err != nil || got != n {
			t.Errorf("IntReply(%d): got %d, %v", n, got, err)
		}
	}
}
