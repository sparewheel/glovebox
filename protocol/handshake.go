package protocol

import (
	"errors"
	"io"
)

const (
	Magic         = "GLBX"
	Version uint8 = 1
)

var ErrBadMagic = errors.New("not a glovebox connection")

func WriteHandshake(w io.Writer) error {
	_, err := w.Write(append([]byte(Magic), Version))

	return err
}

// @ReadHandshake returns the protocol version announced by the peer.
func ReadHandshake(r io.Reader) (uint8, error) {
	var buf [len(Magic) + 1]byte

	if _, err := io.ReadFull(r, buf[:]); err != nil {
		return 0, err
	}

	if string(buf[:len(Magic)]) != Magic {
		return 0, ErrBadMagic
	}

	return buf[len(Magic)], nil
}
