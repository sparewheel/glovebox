/*
Package pubsub routes published messages to subscribers. It keeps nothing:
a message reaches whoever is subscribed to its channel when it is published.
*/
package pubsub

import (
	"errors"
	"sync"
)

/*
DefaultLimit is how many bytes of messages may wait for one subscriber when
NewBroker is given no limit.
*/
const DefaultLimit = 8 << 20

/*
ErrSlow is why a subscriber that did not keep up with its messages was dropped.
*/
var ErrSlow = errors.New("the subscriber did not keep up with its messages")

/*
Message is one published message. Its payload is shared by all subscribers
and must not be modified.
*/
type Message struct {
	Channel string
	Payload []byte
}

/*
Broker routes messages from publishers to subscribers. It is safe for
concurrent use.
*/
type Broker struct {
	limit int

	mu       sync.Mutex
	channels map[string]map[*Subscriber]struct{}

	published uint64
	dropped   uint64
}

/*
@NewBroker returns a broker that drops a subscriber once more than limit bytes
of messages wait for it, or DefaultLimit if limit is not positive.
*/
func NewBroker(limit int) *Broker {
	if limit <= 0 {
		limit = DefaultLimit
	}

	return &Broker{limit: limit, channels: make(map[string]map[*Subscriber]struct{})}
}

/*
Subscriber is the subscriptions of one client, with the messages waiting for
it. Messages wait until Take. A subscriber with too much waiting is dropped,
so a slow reader never holds up the publishers or the other subscribers.
*/
type Subscriber struct {
	broker *Broker
	ready  chan struct{}
	done   chan struct{}

	// Guarded by broker.mu.
	channels map[string]struct{}
	gone     bool
	err      error

	mu    sync.Mutex // guards the queue
	queue []Message
	size  int
}

func (b *Broker) NewSubscriber() *Subscriber {
	return &Subscriber{
		broker:   b,
		ready:    make(chan struct{}, 1),
		done:     make(chan struct{}),
		channels: make(map[string]struct{}),
	}
}

/*
@Publish queues the message for every subscriber of the channel and returns
how many got it. It never waits: a subscriber that has too much waiting
already is dropped instead.
*/
func (b *Broker) Publish(channel string, payload []byte) int {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.published++

	m := Message{Channel: channel, Payload: payload}
	n := 0

	for s := range b.channels[channel] {
		if s.push(m, b.limit) {
			n++
		} else {
			b.drop(s, ErrSlow)
			b.dropped++
		}
	}

	return n
}

/*
Stats is the state of a Broker. The counters start at 0 with the broker.
*/
type Stats struct {
	Channels  int    // with at least one subscriber
	Published uint64 // messages, whether anyone got them or not
	Dropped   uint64 // subscribers dropped with ErrSlow
}

func (b *Broker) Stats() Stats {
	b.mu.Lock()
	defer b.mu.Unlock()

	return Stats{
		Channels:  len(b.channels),
		Published: b.published,
		Dropped:   b.dropped,
	}
}

/*
@Subscribe adds channels and returns how many the subscriber has now.
A dropped or closed subscriber subscribes to nothing.
*/
func (s *Subscriber) Subscribe(channels ...string) int {
	b := s.broker

	b.mu.Lock()
	defer b.mu.Unlock()

	if s.gone {
		return 0
	}

	for _, channel := range channels {
		subs := b.channels[channel]

		if subs == nil {
			subs = make(map[*Subscriber]struct{})
			b.channels[channel] = subs
		}

		subs[s] = struct{}{}
		s.channels[channel] = struct{}{}
	}

	return len(s.channels)
}

/*
@Unsubscribe removes channels, or all of them if none are given, and returns
how many are left.
*/
func (s *Subscriber) Unsubscribe(channels ...string) int {
	b := s.broker

	b.mu.Lock()
	defer b.mu.Unlock()

	if len(channels) == 0 {
		for channel := range s.channels {
			b.leave(s, channel)
		}
	}

	for _, channel := range channels {
		b.leave(s, channel)
	}

	return len(s.channels)
}

/*
@Ready receives a value after messages have been queued. Several messages may
come with one value, so take them all with Take.
*/
func (s *Subscriber) Ready() <-chan struct{} {
	return s.ready
}

/*
@Take removes and returns the waiting messages, oldest first.
*/
func (s *Subscriber) Take() []Message {
	s.mu.Lock()
	defer s.mu.Unlock()

	msgs := s.queue
	s.queue = nil
	s.size = 0

	return msgs
}

/*
@Done is closed when the subscriber is dropped or closed.
*/
func (s *Subscriber) Done() <-chan struct{} {
	return s.done
}

/*
@Err returns ErrSlow if the broker dropped the subscriber, and nil otherwise.
*/
func (s *Subscriber) Err() error {
	s.broker.mu.Lock()
	defer s.broker.mu.Unlock()

	return s.err
}

/*
@Close removes all subscriptions and the waiting messages, and closes Done.
Closing again does nothing.
*/
func (s *Subscriber) Close() {
	s.broker.mu.Lock()
	defer s.broker.mu.Unlock()

	s.broker.drop(s, nil)
}

/*
@push queues m and reports whether it fit. A message always fits into an
empty queue, so one large message cannot get a subscriber dropped.
*/
func (s *Subscriber) push(m Message, limit int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	size := len(m.Channel) + len(m.Payload)

	if len(s.queue) > 0 && s.size+size > limit {
		return false
	}

	s.queue = append(s.queue, m)
	s.size += size

	select {
	case s.ready <- struct{}{}:
	default: // a value already waits
	}

	return true
}

/*
@leave removes the subscriber from a channel. The caller holds b.mu.
*/
func (b *Broker) leave(s *Subscriber, channel string) {
	delete(s.channels, channel)

	if subs := b.channels[channel]; subs != nil {
		delete(subs, s)

		if len(subs) == 0 {
			delete(b.channels, channel)
		}
	}
}

/*
@drop removes the subscriber from every channel for good. The caller holds b.mu.
*/
func (b *Broker) drop(s *Subscriber, err error) {
	if s.gone {
		return
	}

	for channel := range s.channels {
		b.leave(s, channel)
	}

	s.gone = true
	s.err = err

	s.mu.Lock()
	s.queue = nil
	s.size = 0
	s.mu.Unlock()

	close(s.done)
}
