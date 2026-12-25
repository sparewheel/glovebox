package protocol

import (
	"encoding/binary"
	"io"
)

/*
Commands of publish/subscribe. Nothing is stored: a message reaches the
connections subscribed to its channel at the moment it is published.
*/
const (
	OpSubscribe   Op = 60
	OpUnsubscribe Op = 61
	OpPublish     Op = 62
)

/*
PushKind is the code of a push frame: a frame with id 0 that the server sends
on its own, not in reply to a request.
*/
type PushKind uint8

/*
PushMessage carries a published message: the channel, then the message.
*/
const PushMessage PushKind = 0

/*
Subscribe adds channels to the connection's subscriptions. The reply is a
count: how many channels the connection is subscribed to now. Messages come
in push frames, see DecodeMessage; one may arrive before the reply.
*/
type Subscribe struct {
	Channels []string
}

/*
Unsubscribe removes channels, or all of them if there are none. The reply is
a count of the channels left.
*/
type Unsubscribe struct {
	Channels []string
}

/*
Publish sends a message to every connection subscribed to the channel. The
reply is a count of the connections it was queued for.
*/
type Publish struct {
	Channel string
	Message []byte
}

func (Subscribe) Op() Op   { return OpSubscribe }
func (Unsubscribe) Op() Op { return OpUnsubscribe }
func (Publish) Op() Op     { return OpPublish }

func (r Subscribe) encode(e *Encoder) {
	putKeys(e, r.Channels)
}

func (r Unsubscribe) encode(e *Encoder) {
	putKeys(e, r.Channels)
}

func (r Publish) encode(e *Encoder) {
	e.Grow(len(r.Channel) + len(r.Message) + 2*binary.MaxVarintLen64)
	e.PutString(r.Channel)
	e.PutBytes(r.Message)
}

func (r Subscribe) validate() error {
	if len(r.Channels) == 0 {
		return newError(StatusBadRequest, "at least one channel is required")
	}

	return checkChannels(r.Channels)
}

func (r Unsubscribe) validate() error {
	return checkChannels(r.Channels)
}

func (r Publish) validate() error {
	if err := checkChannel(r.Channel); err != nil {
		return err
	}

	if len(r.Message) > MaxValue {
		return newError(StatusBadRequest, "message must be at most %d bytes long", MaxValue)
	}

	return nil
}

func decodePubSub(op Op, d *Decoder) Request {
	switch op {
	case OpSubscribe:
		return Subscribe{Channels: nextKeys(d)}
	case OpUnsubscribe:
		return Unsubscribe{Channels: nextKeys(d)}
	default:
		channel := d.NextString()

		return Publish{Channel: channel, Message: d.NextBytes()}
	}
}

func checkChannels(channels []string) error {
	if len(channels) > MaxArgs {
		return newError(StatusBadRequest, "at most %d channels are allowed", MaxArgs)
	}

	for _, channel := range channels {
		if err := checkChannel(channel); err != nil {
			return err
		}
	}

	return nil
}

func checkChannel(channel string) error {
	if len(channel) == 0 || len(channel) > MaxKey {
		return newError(StatusBadRequest, "channel must be 1 to %d bytes long", MaxKey)
	}

	return nil
}

/*
@WriteMessage writes a push frame with a published message. The message goes
out as it is, without being copied into a payload first: one message may go
to many subscribers.
*/
func WriteMessage(w io.Writer, channel string, message []byte) error {
	var e Encoder

	e.Grow(len(channel) + 2*binary.MaxVarintLen64)
	e.PutString(channel)
	e.buf = binary.AppendUvarint(e.buf, uint64(len(message)))

	n := len(e.buf) + len(message)

	if n > MaxFrame-headerSize {
		return ErrFrameTooLarge
	}

	var head [lengthSize + headerSize]byte

	binary.BigEndian.PutUint32(head[0:], uint32(headerSize+n))
	head[8] = uint8(PushMessage) // the id stays 0

	for _, part := range [][]byte{head[:], e.buf, message} {
		if _, err := w.Write(part); err != nil {
			return err
		}
	}

	return nil
}

/*
@DecodeMessage reads the payload of a PushMessage frame. The message shares
memory with the payload.
*/
func DecodeMessage(payload []byte) (channel string, message []byte, err error) {
	d := NewDecoder(payload)
	channel = d.NextString()
	message = d.NextBytes()

	if err := d.End(); err != nil {
		return "", nil, err
	}

	return channel, message, nil
}
