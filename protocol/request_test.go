package protocol

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRequestRoundTrip(t *testing.T) {
	requests := []Request{
		Ping{},
		Get{Key: "k"},
		Set{Key: "k", Value: []byte("v")},
		Set{Key: strings.Repeat("k", MaxKey), Value: []byte{}},
		Del{Keys: []string{"a", "b", "a"}},
		Exists{Keys: []string{"a"}},
		Set{Key: "k", Value: []byte("v"), TTL: 1500 * time.Millisecond},
		Set{Key: "k", Value: []byte("v"), NX: true},
		Set{Key: "k", Value: []byte("v"), TTL: MaxTTL, NX: true},
		Expire{Key: "k", TTL: 10 * time.Second},
		Expire{Key: "k"},
		TTL{Key: "k"},
		Persist{Key: "k"},
		Incr{Key: "k", Delta: 1},
		Incr{Key: "k", Delta: -1 << 63},
	}

	requests = append(requests, collectionRequests...)
	requests = append(requests, pubsubRequests...)
	requests = append(requests, execRequests...)

	for _, req := range requests {
		payload, err := EncodeRequest(req)

		if err != nil {
			t.Fatalf("%s: %v", req.Op(), err)
		}

		got, err := DecodeRequest(req.Op(), payload)

		if err != nil {
			t.Fatalf("%s: %v", req.Op(), err)
		}

		if !reflect.DeepEqual(got, req) {
			t.Errorf("%s: got %#v, want %#v", req.Op(), got, req)
		}
	}
}

/*
Both sides must reject the same requests: the client before sending, the
server after reading.
*/
func TestInvalidRequests(t *testing.T) {
	tests := []struct {
		name string
		req  Request
	}{
		{"empty key", Get{}},
		{"key too long", Get{Key: strings.Repeat("k", MaxKey+1)}},
		{"value too large", Set{Key: "k", Value: make([]byte, MaxValue+1)}},
		{"no keys", Del{}},
		{"empty key in a list", Exists{Keys: []string{"a", ""}}},
		{"too many keys", Exists{Keys: make([]string, MaxArgs+1)}},
		{"negative ttl", Set{Key: "k", TTL: -time.Second}},
		{"ttl over the limit", Expire{Key: "k", TTL: MaxTTL + time.Millisecond}},
		{"expire without a key", Expire{TTL: time.Second}},
		{"ttl without a key", TTL{}},
		{"persist without a key", Persist{}},
		{"incr without a key", Incr{Delta: 1}},
	}

	tests = append(tests, invalidCollectionRequests...)
	tests = append(tests, invalidPubSubRequests...)
	tests = append(tests, invalidExecRequests...)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := EncodeRequest(tt.req)
			wantStatus(t, err, StatusBadRequest)

			// Encode without the checks, as a broken client would.
			var e Encoder
			tt.req.encode(&e)

			_, err = DecodeRequest(tt.req.Op(), e.Payload())
			wantStatus(t, err, StatusBadRequest)
		})
	}
}

func TestDecodeRequestErrors(t *testing.T) {
	tests := []struct {
		name    string
		op      Op
		payload []byte
		want    Status
	}{
		{"unknown command", Op(0xee), nil, StatusUnknownCommand},
		{"ping with an argument", OpPing, args("x"), StatusBadRequest},
		{"get without a key", OpGet, nil, StatusBadRequest},
		{"get with two keys", OpGet, args("a", "b"), StatusBadRequest},
		{"set without a value", OpSet, args("k"), StatusBadRequest},
		{"broken argument", OpGet, []byte{5, 'a'}, StatusBadRequest},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := DecodeRequest(tt.op, tt.payload)
			wantStatus(t, err, tt.want)
		})
	}
}

func TestReplies(t *testing.T) {
	if value, err := ValueReply([]byte("v")).Value(); err != nil || string(value) != "v" {
		t.Fatalf("value: got %q, %v", value, err)
	}

	if n, err := CountReply(7).Count(); err != nil || n != 7 {
		t.Fatalf("count: got %d, %v", n, err)
	}

	if err := OKReply().Err(); err != nil {
		t.Fatalf("ok: got %v", err)
	}
}

func TestErrorReplies(t *testing.T) {
	notFound := ErrorReply(fmt.Errorf("lookup: %w", ErrNotFound))

	if notFound.Status != StatusNotFound || len(notFound.Payload) != 0 {
		t.Fatalf("not found: got status %s, %d bytes", notFound.Status, len(notFound.Payload))
	}

	if _, err := notFound.Value(); !errors.Is(err, ErrNotFound) {
		t.Fatalf("not found: got %v, want %v", err, ErrNotFound)
	}

	tests := []struct {
		name    string
		err     error
		status  Status
		message string
	}{
		{"protocol error", newError(StatusBadRequest, "bad key"), StatusBadRequest, "bad key"},
		{"any other error", errors.New("engine is closed"), StatusUnavailable, "engine is closed"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ErrorReply(tt.err).Err()
			wantStatus(t, err, tt.status)

			if err.Error() != tt.message {
				t.Fatalf("got message %q, want %q", err.Error(), tt.message)
			}
		})
	}
}

func TestBrokenErrorReply(t *testing.T) {
	err := Reply{Status: StatusBadRequest, Payload: []byte{5}}.Err()
	wantStatus(t, err, StatusBadRequest)

	if err.Error() != "BAD_REQUEST" {
		t.Fatalf("got %q, want the status name", err.Error())
	}
}

func FuzzDecodeRequest(f *testing.F) {
	seeds := []Request{
		Ping{},
		Get{Key: "k"},
		Set{Key: "k", Value: []byte("v")},
		Del{Keys: []string{"a", "b"}},
		Exists{Keys: []string{"a"}},
		Set{Key: "k", Value: []byte("v"), TTL: time.Second, NX: true},
		Expire{Key: "k", TTL: time.Second},
		TTL{Key: "k"},
		Persist{Key: "k"},
		Incr{Key: "k", Delta: -3},
	}

	for _, req := range slices.Concat(seeds, collectionRequests, pubsubRequests, execRequests) {
		payload, err := EncodeRequest(req)

		if err != nil {
			f.Fatal(err)
		}

		f.Add(uint8(req.Op()), payload)
	}

	f.Add(uint8(0xee), []byte{})
	f.Add(uint8(OpGet), []byte{5, 'a'})

	f.Fuzz(func(t *testing.T, op uint8, payload []byte) {
		req, err := DecodeRequest(Op(op), payload)

		if err != nil {
			var pe *Error

			if !errors.As(err, &pe) || (pe.Status != StatusBadRequest && pe.Status != StatusUnknownCommand) {
				t.Fatalf("unexpected error %v", err)
			}

			return
		}

		// Anything the server accepts, the client must be able to send.
		encoded, err := EncodeRequest(req)

		if err != nil {
			t.Fatalf("cannot encode an accepted request: %v", err)
		}

		if len(encoded) > MaxFrame-headerSize {
			t.Fatalf("an accepted request does not fit into a frame")
		}

		again, err := DecodeRequest(req.Op(), encoded)

		if err != nil {
			t.Fatalf("cannot decode an encoded request: %v", err)
		}

		if !reflect.DeepEqual(again, req) {
			t.Fatalf("request changed after a round trip: %#v, then %#v", req, again)
		}
	})
}

func wantStatus(t *testing.T, err error, status Status) {
	t.Helper()

	var pe *Error

	if !errors.As(err, &pe) || pe.Status != status {
		t.Fatalf("got %v, want an *Error with status %s", err, status)
	}
}

func args(values ...string) []byte {
	var e Encoder

	for _, v := range values {
		e.PutString(v)
	}

	return e.Payload()
}
