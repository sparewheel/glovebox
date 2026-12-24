package protocol

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"runtime"
	"strings"
	"testing"
)

func TestFrameRoundTrip(t *testing.T) {
	frames := []Frame{
		{ID: 1, Code: uint8(OpPing), Payload: []byte{}},
		{ID: 42, Code: uint8(OpSet), Payload: []byte("payload")},
		{ID: 1<<32 - 1, Code: 0xff, Payload: bytes.Repeat([]byte{0xab}, 3*readChunk+7)},
	}

	var buf bytes.Buffer

	for _, f := range frames {
		if err := WriteFrame(&buf, f); err != nil {
			t.Fatal(err)
		}
	}

	for _, want := range frames {
		got, err := ReadFrame(&buf)

		if err != nil {
			t.Fatal(err)
		}

		if got.ID != want.ID || got.Code != want.Code || !bytes.Equal(got.Payload, want.Payload) {
			t.Fatalf("got id %d, code %d, %d bytes; want id %d, code %d, %d bytes",
				got.ID, got.Code, len(got.Payload), want.ID, want.Code, len(want.Payload))
		}
	}

	if _, err := ReadFrame(&buf); err != io.EOF {
		t.Fatalf("after the last frame: got %v, want io.EOF", err)
	}
}

func TestReadFrameErrors(t *testing.T) {
	tests := []struct {
		name string
		in   []byte
		want error
	}{
		{"empty stream", nil, io.EOF},
		{"cut in length", []byte{0, 0}, io.ErrUnexpectedEOF},
		{"no header", lengthField(headerSize), io.ErrUnexpectedEOF},
		{"cut in header", append(lengthField(headerSize), 0, 0), io.ErrUnexpectedEOF},
		{"zero length", lengthField(0), ErrMalformed},
		{"shorter than header", append(lengthField(headerSize-1), 0, 0, 0, 0), ErrMalformed},
		{"one over the limit", lengthField(MaxFrame + 1), ErrFrameTooLarge},
		{"largest length field", lengthField(1<<32 - 1), ErrFrameTooLarge},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ReadFrame(bytes.NewReader(tt.in))

			if !errors.Is(err, tt.want) {
				t.Fatalf("got %v, want %v", err, tt.want)
			}
		})
	}
}

/*
A peer announces the largest frame and sends almost nothing. The reader must
not allocate the announced size up front.
*/
func TestReadFrameAllocatesAsDataArrives(t *testing.T) {
	in := append(lengthField(MaxFrame), make([]byte, 100)...)

	var before, after runtime.MemStats

	runtime.ReadMemStats(&before)
	_, err := ReadFrame(bytes.NewReader(in))
	runtime.ReadMemStats(&after)

	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("got %v, want io.ErrUnexpectedEOF", err)
	}

	if n := after.TotalAlloc - before.TotalAlloc; n > 1<<20 {
		t.Fatalf("allocated %d bytes for 100 bytes of data", n)
	}
}

func TestWriteFrameTooLarge(t *testing.T) {
	var buf bytes.Buffer

	err := WriteFrame(&buf, Frame{ID: 1, Payload: make([]byte, MaxFrame-headerSize+1)})

	if !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("got %v, want %v", err, ErrFrameTooLarge)
	}

	if buf.Len() != 0 {
		t.Fatalf("%d bytes of an oversized frame were written", buf.Len())
	}
}

func TestHandshake(t *testing.T) {
	var buf bytes.Buffer

	if err := WriteHandshake(&buf); err != nil {
		t.Fatal(err)
	}

	if version, err := ReadHandshake(&buf); err != nil || version != Version {
		t.Fatalf("got version %d, err %v", version, err)
	}

	if _, err := ReadHandshake(strings.NewReader("HTTP/")); !errors.Is(err, ErrBadMagic) {
		t.Fatalf("wrong magic: got %v, want %v", err, ErrBadMagic)
	}

	if _, err := ReadHandshake(strings.NewReader("GLB")); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("cut handshake: got %v, want io.ErrUnexpectedEOF", err)
	}
}

func TestFrameBuffered(t *testing.T) {
	var buf bytes.Buffer

	if err := WriteFrame(&buf, Frame{ID: 1, Code: 1, Payload: []byte("abc")}); err != nil {
		t.Fatal(err)
	}

	whole := buf.Bytes()

	for n := 0; n <= len(whole); n++ {
		br := bufio.NewReader(bytes.NewReader(whole[:n]))
		br.Peek(n) // fill the buffer

		if got, want := FrameBuffered(br), n == len(whole); got != want {
			t.Errorf("%d of %d bytes buffered: got %v, want %v", n, len(whole), got, want)
		}
	}
}

func FuzzReadFrame(f *testing.F) {
	f.Add([]byte("\x00\x00\x00\x05\x00\x00\x00\x01\x01"))
	f.Add([]byte("\x00\x00\x00\x07\x00\x00\x00\x01\x02\x01a"))
	f.Add([]byte("\x00\x00\x00\x07\x00\x00\x00\x01\x02\x05a"))
	f.Add([]byte("\x00\x00\x00\x04"))
	f.Add([]byte("\xff\xff\xff\xff"))

	f.Fuzz(func(t *testing.T, data []byte) {
		frame, err := ReadFrame(bytes.NewReader(data))

		if err != nil {
			return
		}

		// The frame format has no alternative encodings, so writing the frame
		// back must reproduce the bytes it was read from.
		var buf bytes.Buffer

		if err := WriteFrame(&buf, frame); err != nil {
			t.Fatalf("cannot write a frame that was read: %v", err)
		}

		if !bytes.HasPrefix(data, buf.Bytes()) {
			t.Fatalf("frame changed after a round trip")
		}
	})
}

func lengthField(n uint32) []byte {
	return binary.BigEndian.AppendUint32(nil, n)
}
