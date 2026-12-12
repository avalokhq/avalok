package hub

import "sync/atomic"

// subscriberQueue bounds how many events wait for a slow consumer. When full, line events are
// dropped and the consumer later receives one EvSkipped with the number of lines lost.
const subscriberQueue = 512

type subscriber struct {
	ch      chan Event
	done    chan struct{}
	dropped atomic.Uint64
	closed  atomic.Bool
	m       *Metrics
}

func newSubscriber(fn func(Event), m *Metrics) *subscriber {
	s := &subscriber{ch: make(chan Event, subscriberQueue), done: make(chan struct{}), m: m}
	go s.run(fn)
	return s
}

func (s *subscriber) run(fn func(Event)) {
	for {
		select {
		case <-s.done:
			return
		case ev := <-s.ch:
			if d := s.dropped.Swap(0); d > 0 {
				fn(Event{Type: EvSkipped, Key: ev.Key, Count: d, Reason: "slow_client"})
			}
			fn(ev)
		}
	}
}

func (s *subscriber) offer(ev Event) {
	if s.closed.Load() {
		return
	}
	select {
	case s.ch <- ev:
		return
	default:
	}
	if ev.Type == EvLines {
		s.dropped.Add(uint64(len(ev.Lines)))
		if s.m != nil {
			s.m.Dropped.Add(uint64(len(ev.Lines)))
		}
		return
	}
	// Control events matter more than lines: make room by dropping the oldest queued event.
	select {
	case old := <-s.ch:
		if old.Type == EvLines {
			s.dropped.Add(uint64(len(old.Lines)))
		}
	default:
	}
	select {
	case s.ch <- ev:
	default:
	}
}

func (s *subscriber) close() {
	if s.closed.CompareAndSwap(false, true) {
		close(s.done)
	}
}
