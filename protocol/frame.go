package protocol

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
)

const (
	// MaxFrame is the largest allowed value of a frame's length field. Every valid request and reply fits into it.
	MaxFrame = MaxValue + 1<<20

	lengthSize = 4
	headerSize = 5 // id u32 + code u8
	readChunk  = 64 << 10
)

var (
	ErrMalformed     = errors.New("malformed frame")
	ErrFrameTooLarge = errors.New("frame too large")
)

/*
Frame is one message on the wire. Code holds an Op in a request, a Status in a
reply, and a PushKind in a push frame, whose ID is 0.
*/
type Frame struct {
	ID      uint32
	Code    uint8
	Payload []byte
}

/*
@ReadFrame reads one frame into newly allocated memory, so its payload may be kept after the next call.
It returns io.EOF only if the stream ends exactly between frames.
*/
func ReadFrame(r io.Reader) (Frame, error) {
	return ReadFrameMax(r, MaxFrame)
}

/*
@ReadFrameMax is ReadFrame with a lower limit on the frame's length field.
*/
func ReadFrameMax(r io.Reader, limit uint32) (Frame, error) {
	var length [lengthSize]byte

	if _, err := io.ReadFull(r, length[:]); err != nil {
		return Frame{}, err
	}

	n := binary.BigEndian.Uint32(length[:])

	if n < headerSize {
		return Frame{}, ErrMalformed
	}

	if n > min(limit, MaxFrame) {
		return Frame{}, ErrFrameTooLarge
	}

	buf, err := readN(r, int(n))

	if err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}

		return Frame{}, err
	}

	return Frame{
		ID:      binary.BigEndian.Uint32(buf),
		Code:    buf[4],
		Payload: buf[headerSize:],
	}, nil
}

/*
@WriteFrame writes one frame in two writes, so w should be buffered.
An oversized frame is rejected before anything is written.
*/
func WriteFrame(w io.Writer, f Frame) error {
	if len(f.Payload) > MaxFrame-headerSize {
		return ErrFrameTooLarge
	}

	var head [lengthSize + headerSize]byte

	binary.BigEndian.PutUint32(head[0:], uint32(headerSize+len(f.Payload)))
	binary.BigEndian.PutUint32(head[4:], f.ID)

	head[8] = f.Code

	if _, err := w.Write(head[:]); err != nil {
		return err
	}

	_, err := w.Write(f.Payload)

	return err
}

/*
@readN grows the buffer as data arrives, so a peer cannot make us allocate a large buffer just by announcing a large frame.
*/
func readN(r io.Reader, n int) ([]byte, error) {
	buf := make([]byte, min(n, readChunk))
	read := 0

	for {
		m, err := io.ReadFull(r, buf[read:])
		read += m

		if err != nil {
			return nil, err
		}

		if read == n {
			return buf, nil
		}

		next := make([]byte, min(n, 2*len(buf)))
		copy(next, buf)
		buf = next
	}
}

/*
@FrameBuffered reports whether br already holds a whole frame, so the next
ReadFrame will not block.
*/
func FrameBuffered(br *bufio.Reader) bool {
	n := br.Buffered()

	if n < lengthSize {
		return false
	}

	length, err := br.Peek(lengthSize)

	if err != nil {
		return false
	}

	return uint64(n-lengthSize) >= uint64(binary.BigEndian.Uint32(length))
}
