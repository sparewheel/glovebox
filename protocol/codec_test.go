package protocol

import (
	"bytes"
	"errors"
	"testing"
)

func TestCodecRoundTrip(t *testing.T) {
	long := bytes.Repeat([]byte{1}, 300) // needs a two-byte uvarint length

	var e Encoder

	e.PutString("key")
	e.PutBytes([]byte{})
	e.PutBytes(long)
	e.PutUint(1<<64 - 1)

	d := NewDecoder(e.Payload())

	if s := d.NextString(); s != "key" {
		t.Fatalf("string: got %q", s)
	}

	if b := d.NextBytes(); len(b) != 0 {
		t.Fatalf("empty argument: got %d bytes", len(b))
	}

	if b := d.NextBytes(); !bytes.Equal(b, long) {
		t.Fatalf("long argument: got %d bytes", len(b))
	}

	if n := d.NextUint(); n != 1<<64-1 {
		t.Fatalf("number: got %d", n)
	}

	if d.More() {
		t.Fatal("More reports arguments after the last one")
	}

	if err := d.End(); err != nil {
		t.Fatal(err)
	}
}

func TestDecoderErrors(t *testing.T) {
	readOne := func(d *Decoder) { d.NextBytes() }
	readAll := func(d *Decoder) {
		for d.More() {
			d.NextBytes()
		}
	}

	tests := []struct {
		name    string
		payload []byte
		read    func(d *Decoder)
		want    error
	}{
		{"missing argument", nil, readOne, errMissingArg},
		{"length past the end", []byte{5, 'a'}, readOne, ErrMalformed},
		{"unfinished uvarint", []byte{0x80}, readOne, ErrMalformed},
		{"uvarint overflow", bytes.Repeat([]byte{0xff}, 11), readOne, ErrMalformed},
		{"short number", []byte{3, 1, 2, 3}, func(d *Decoder) { d.NextUint() }, errBadNumber},
		{"extra argument", []byte{1, 'a', 1, 'b'}, readOne, errExtraArgs},
		{"too many arguments", make([]byte, MaxArgs+1), readAll, ErrTooManyArgs},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := NewDecoder(tt.payload)
			tt.read(d)

			if err := d.End(); !errors.Is(err, tt.want) {
				t.Fatalf("got %v, want %v", err, tt.want)
			}
		})
	}
}

func TestDecoderKeepsFirstError(t *testing.T) {
	d := NewDecoder([]byte{5, 'a'})

	if b := d.NextBytes(); b != nil {
		t.Fatalf("broken argument: got %q", b)
	}

	if s := d.NextString(); s != "" {
		t.Fatalf("after an error: got %q", s)
	}

	if d.More() {
		t.Fatal("More reports arguments after an error")
	}

	// The first error wins, not "missing argument" from the later calls.
	if err := d.End(); err != ErrMalformed {
		t.Fatalf("got %v, want %v", err, ErrMalformed)
	}
}
