package hub

import "sync/atomic"

// subscriberQueue bounds how many broker events wait for a slow api-side consumer. When full,
// line events are discarded here and the consumer then gets one evResync, on which it fetches
// the missing range again from the owner hub's ring (see attachment.catchUp). Viewers only see
// lines as lost if they are also gone from the ring.
const subscriberQueue = 512

// evResync is internal, never sent to viewers: "lines were discarded, fetch from your cursor".
const evResync = "resync"

type subscriber struct {
	ch      chan Event
	done    chan struct{}
	dropped atomic.Uint64
	closed  atomic.Bool
}

func newSubscriber(fn func(Event)) *subscriber {
	s := &subscriber{ch: make(chan Event, subscriberQueue), done: make(chan struct{})}
	go s.run(fn)
	return s
}

func (s *subscriber) run(fn func(Event)) {
	for {
		select {
		case <-s.done:
			return
		case ev := <-s.ch:
			if s.dropped.Swap(0) > 0 {
				fn(Event{Type: evResync, Key: ev.Key})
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
