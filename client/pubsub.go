package client

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"sync"

	"github.com/sparewheel/glovebox/protocol"
)

/*
@Publish sends message to the subscribers of channel and returns how many
connections it was queued for. Nothing is stored: a message that nobody is
subscribed to is lost.
*/
func (c *Client) Publish(ctx context.Context, channel string, message []byte) (int, error) {
	return c.count(ctx, protocol.Publish{Channel: channel, Message: message})
}

/*
Message is a message published to a channel the Subscriber is subscribed to.
*/
type Message struct {
	Channel string
	Payload []byte
}

var (
	// ErrSlow ends a Subscriber whose messages were not taken from Messages fast enough.
	ErrSlow = errors.New("messages came faster than they were read")

	// ErrClosed is returned by the methods of a closed Subscriber.
	ErrClosed = errors.New("subscriber is closed")
)

/*
maxPending is how many bytes of messages a Subscriber keeps for the reader of
Messages before it gives up with ErrSlow. The server has a limit of its own.
*/
const maxPending = 8 << 20

/*
Subscriber is a connection that receives the messages of its channels. It is
safe for concurrent use. As with a Client, a network error or a request cut
short by its context ends it.

The connection is read all the time, apart from the reader of Messages, so
Subscribe and Unsubscribe may be called from the goroutine that reads
Messages. Call Close when done: it also stops the goroutines.
*/
type Subscriber struct {
	nc       net.Conn
	replies  chan protocol.Frame // the reader hands over the reply to the request
	messages chan Message
	ready    chan struct{} // signals that pending is not empty

	sem chan struct{} // one request at a time; guards bw and id
	bw  *bufio.Writer
	id  uint32

	mu      sync.Mutex // guards pending and size
	pending []Message
	size    int

	stopOnce  sync.Once
	err       error         // why it stopped; set once, before done is closed
	done      chan struct{} // closed when the reader of the connection returns
	closeOnce sync.Once
	closed    chan struct{} // closed by Close
}

/*
@DialSubscriber connects to the server and subscribes to channels, if any
are given.
*/
func (d Dialer) DialSubscriber(ctx context.Context, addr string, channels ...string) (*Subscriber, error) {
	c, err := d.Dial(ctx, addr)

	if err != nil {
		return nil, err
	}

	s := &Subscriber{
		nc:       c.nc,
		replies:  make(chan protocol.Frame, 1),
		messages: make(chan Message),
		ready:    make(chan struct{}, 1),
		sem:      make(chan struct{}, 1),
		bw:       c.bw,
		done:     make(chan struct{}),
		closed:   make(chan struct{}),
	}

	go s.read(c.br)
	go s.deliver()

	if len(channels) > 0 {
		if _, err := s.Subscribe(ctx, channels...); err != nil {
			s.Close()

			return nil, err
		}
	}

	return s, nil
}

/*
@Messages returns the incoming messages, in the order they were published to
each channel. It is closed when the Subscriber stops; Err tells why.
*/
func (s *Subscriber) Messages() <-chan Message {
	return s.messages
}

/*
@Subscribe adds channels and returns how many the Subscriber is subscribed to
now. Messages of a new channel may come before Subscribe returns.
*/
func (s *Subscriber) Subscribe(ctx context.Context, channels ...string) (int, error) {
	return s.count(ctx, protocol.Subscribe{Channels: channels})
}

/*
@Unsubscribe removes channels, or all of them if none are given, and returns
how many are left. Messages already on the way still come.
*/
func (s *Subscriber) Unsubscribe(ctx context.Context, channels ...string) (int, error) {
	return s.count(ctx, protocol.Unsubscribe{Channels: channels})
}

/*
@Err returns why the Subscriber stopped: nil while it runs and after Close;
ErrSlow; or the error that broke the connection, for instance when the server
dropped it for reading too slowly.
*/
func (s *Subscriber) Err() error {
	select {
	case <-s.done:
		return s.err
	default:
		return nil
	}
}

/*
@Close ends the subscriptions and the connection. Messages that were not
taken from Messages yet are dropped.
*/
func (s *Subscriber) Close() error {
	s.closeOnce.Do(func() { close(s.closed) })
	s.stop(nil)
	<-s.done

	return nil
}

func (s *Subscriber) count(ctx context.Context, req protocol.Request) (int, error) {
	reply, err := s.do(ctx, req)

	if err != nil {
		return 0, err
	}

	n, err := reply.Count()

	return int(n), err
}

/*
@do sends req and waits for the reader to hand over the reply.
*/
func (s *Subscriber) do(ctx context.Context, req protocol.Request) (protocol.Reply, error) {
	payload, err := protocol.EncodeRequest(req)

	if err != nil {
		return protocol.Reply{}, err
	}

	select {
	case s.sem <- struct{}{}:
		defer func() { <-s.sem }()
	case <-ctx.Done():
		return protocol.Reply{}, ctx.Err()
	}

	select {
	case <-s.done:
		return protocol.Reply{}, s.stopped()
	default:
	}

	if err := ctx.Err(); err != nil {
		return protocol.Reply{}, err
	}

	// A request cut short leaves the stream in an unknown state.
	stop := context.AfterFunc(ctx, func() { s.stop(ctx.Err()) })
	defer stop()

	s.id++

	if s.id == 0 { // reserved for push messages
		s.id = 1
	}

	err = protocol.WriteFrame(s.bw, protocol.Frame{ID: s.id, Code: uint8(req.Op()), Payload: payload})

	if err == nil {
		err = s.bw.Flush()
	}

	if err != nil {
		s.stop(err)

		return protocol.Reply{}, s.stopped()
	}

	select {
	case f := <-s.replies:
		if f.ID != s.id {
			err := fmt.Errorf("reply id %d, want %d", f.ID, s.id)
			s.stop(err)

			return protocol.Reply{}, err
		}

		return protocol.Reply{Status: protocol.Status(f.Code), Payload: f.Payload}, nil

	case <-s.done:
		return protocol.Reply{}, s.stopped()
	}
}

/*
@stop records why s stops, unless it has stopped already, and closes the
connection, which ends the reader.
*/
func (s *Subscriber) stop(err error) {
	s.stopOnce.Do(func() {
		s.err = err
		s.nc.Close()
	})
}

/*
@stopped is the error of a request to a stopped Subscriber. It may be called
after stop or once done is closed.
*/
func (s *Subscriber) stopped() error {
	if s.err == nil {
		return ErrClosed
	}

	return s.err
}

/*
@read reads the connection until it breaks. Replies go to the waiting
request, messages to pending; it never waits for the reader of Messages.
*/
func (s *Subscriber) read(br *bufio.Reader) {
	defer close(s.done)

	for {
		f, err := protocol.ReadFrame(br)

		if err != nil {
			s.stop(fmt.Errorf("connection lost: %w", err))

			return
		}

		if f.ID != 0 {
			select {
			case s.replies <- f:
			default: // there is one request at a time
				s.stop(fmt.Errorf("unexpected reply id %d", f.ID))

				return
			}

			continue
		}

		if protocol.PushKind(f.Code) != protocol.PushMessage {
			continue // a push this client does not know yet
		}

		channel, payload, err := protocol.DecodeMessage(f.Payload)

		if err != nil {
			s.stop(err)

			return
		}

		if !s.push(Message{Channel: channel, Payload: payload}) {
			s.stop(ErrSlow)

			return
		}
	}
}

/*
@push queues m for Messages, or reports false if too much is waiting already.
One message always fits, however large.
*/
func (s *Subscriber) push(m Message) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(s.pending) > 0 && s.size+len(m.Payload) > maxPending {
		return false
	}

	s.pending = append(s.pending, m)
	s.size += len(m.Payload)

	select {
	case s.ready <- struct{}{}:
	default:
	}

	return true
}

func (s *Subscriber) next() (Message, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(s.pending) == 0 {
		return Message{}, false
	}

	m := s.pending[0]
	s.pending[0] = Message{} // let the payload go
	s.pending = s.pending[1:]
	s.size -= len(m.Payload)

	return m, true
}

/*
@deliver moves the pending messages to Messages. When the reader stops, it
delivers what is left and closes Messages; Close drops what is left.
*/
func (s *Subscriber) deliver() {
	defer close(s.messages)

	for {
		m, ok := s.next()

		if !ok {
			select {
			case <-s.ready:
				continue

			case <-s.done:
				// The reader may have queued more after the last look.
				if m, ok = s.next(); !ok {
					return
				}

			case <-s.closed:
				return
			}
		}

		select {
		case s.messages <- m:
		case <-s.closed:
			return
		}
	}
}
