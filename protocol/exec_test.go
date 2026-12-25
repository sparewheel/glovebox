package protocol

import (
	"errors"
	"strings"
	"testing"
)

/*
execRequests are valid batches, for the tests in request_test.go.
*/
var execRequests = []Request{
	Exec{Requests: []Request{
		Set{Key: "a", Value: []byte("1")},
		Incr{Key: "n", Delta: 5},
		HSet{Key: "h", Fields: []FieldValue{{"f", []byte("v")}}},
		Ping{},
		Get{Key: "a"},
	}},
	Exec{Requests: pings(MaxExec)},
}

var invalidExecRequests = []struct {
	name string
	req  Request
}{
	{"empty EXEC", Exec{}},
	{"too many requests in EXEC", Exec{Requests: pings(MaxExec + 1)}},
	{"EXEC inside EXEC", Exec{Requests: []Request{Exec{Requests: pings(1)}}}},
	{"SUBSCRIBE inside EXEC", Exec{Requests: []Request{Subscribe{Channels: []string{"c"}}}}},
	{"PUBLISH inside EXEC", Exec{Requests: []Request{Ping{}, Publish{Channel: "c"}}}},
	{"invalid request inside EXEC", Exec{Requests: []Request{Ping{}, Get{}}}},
}

func pings(n int) []Request {
	reqs := make([]Request, n)

	for i := range reqs {
		reqs[i] = Ping{}
	}

	return reqs
}

func TestExecValidate(t *testing.T) {
	_, err := EncodeRequest(Exec{Requests: []Request{Ping{}, nil}})
	wantStatus(t, err, StatusBadRequest)

	_, err = EncodeRequest(Exec{Requests: []Request{Ping{}, Get{}}})

	if err == nil || !strings.Contains(err.Error(), "EXEC request 2") {
		t.Fatalf("got %v, want an error about request 2", err)
	}

	if name := OpExec.String(); name != "EXEC" {
		t.Fatalf("OpExec is named %s", name)
	}
}

func TestDecodeExecErrors(t *testing.T) {
	var unknown, past, cut Encoder

	unknown.PutUint(uint64(OpPing))
	unknown.PutBytes(nil)
	unknown.PutUint(0xee)
	unknown.PutBytes(nil)

	past.PutUint(300)
	past.PutBytes(nil)

	cut.PutUint(uint64(OpPing)) // and no payload

	tests := []struct {
		name    string
		payload []byte
		want    Status
	}{
		{"unknown command", unknown.Payload(), StatusUnknownCommand},
		{"op past 255", past.Payload(), StatusUnknownCommand},
		{"op without a payload", cut.Payload(), StatusBadRequest},
		{"op that is not a number", args("x", ""), StatusBadRequest},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := DecodeRequest(OpExec, tt.payload)
			wantStatus(t, err, tt.want)
		})
	}
}

func TestExecReply(t *testing.T) {
	reply := ExecReply([]Reply{
		CountReply(2),
		ErrorReply(&Error{Status: StatusWrongType, Message: "wrong type"}),
		ValueReply([]byte("v")),
		ErrorReply(ErrNotFound),
	})

	replies, err := reply.Replies()

	if err != nil || len(replies) != 4 {
		t.Fatalf("got %d replies, %v", len(replies), err)
	}

	if n, err := replies[0].Count(); err != nil || n != 2 {
		t.Errorf("count: got %d, %v", n, err)
	}

	wantStatus(t, replies[1].Err(), StatusWrongType)

	if value, err := replies[2].Value(); err != nil || string(value) != "v" {
		t.Errorf("value: got %q, %v", value, err)
	}

	if err := replies[3].Err(); !errors.Is(err, ErrNotFound) {
		t.Errorf("not found: got %v", err)
	}

	var past Encoder

	past.PutUint(300)
	past.PutBytes(nil)

	for _, payload := range [][]byte{args("x"), past.Payload(), CountReply(1).Payload} {
		if _, err := (Reply{Payload: payload}).Replies(); !errors.Is(err, ErrMalformed) {
			t.Errorf("Replies of %q: got %v, want ErrMalformed", payload, err)
		}
	}

	if _, err := ErrorReply(ErrNotFound).Replies(); !errors.Is(err, ErrNotFound) {
		t.Errorf("an error reply: got %v", err)
	}
}
