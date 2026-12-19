package hub

import (
	"sync"
	"sync/atomic"
)

// followBatch caps the lines handed to a viewer per call, so a viewer catching up gets
// reasonably sized frames.
const followBatch = 1000

// ReasonTooFarBehind is the EvSkipped reason when a viewer fell further behind than the ring
// holds. It is the only way a connected viewer can miss lines.
const ReasonTooFarBehind = "too_far_behind"

// follower delivers one upstream to one local viewer by reading the ring from its own cursor.
// Nothing is queued per viewer, so a slow viewer is never dropped from: it just lags, and fn
// may block (that only holds up this viewer). Lines are lost only if the viewer falls further
// behind than the ring holds; it then gets one EvSkipped with exactly how many it missed.
//
// Control events (status, history end, closed) are queued with the ring position they
// happened at, so they reach the viewer in order with the lines around them.
type follower struct {
	u      *upstream
	fn     func(Event)
	wake   chan struct{}
	done   chan struct{}
	closed atomic.Bool

	mu   sync.Mutex
	ctrl []ctrlEvent

	cursor uint64 // next seq to deliver; run goroutine only
}

type ctrlEvent struct {
	at uint64 // ring.nextSeq when the event happened
	ev Event
}

func newFollower(u *upstream, fn func(Event), from uint64) *follower {
	f := &follower{u: u, fn: fn, wake: make(chan struct{}, 1), done: make(chan struct{}), cursor: from}
	go f.run()
	return f
}

// poke wakes the follower (new lines or a control event).
func (f *follower) poke() {
	select {
	case f.wake <- struct{}{}:
	default:
	}
}

func (f *follower) control(at uint64, ev Event) {
	f.mu.Lock()
	f.ctrl = append(f.ctrl, ctrlEvent{at: at, ev: ev})
	f.mu.Unlock()
	f.poke()
}

func (f *follower) close() {
	if f.closed.CompareAndSwap(false, true) {
		close(f.done)
	}
}

func (f *follower) run() {
	for {
		select {
		case <-f.done:
			return
		case <-f.wake:
		}
		for f.step() {
		}
	}
}

// step delivers the next batch of lines or the next due control event. It returns false when
// the follower has caught up (or was closed).
func (f *follower) step() bool {
	if f.closed.Load() {
		return false
	}
	f.mu.Lock()
	var next *ctrlEvent
	if len(f.ctrl) > 0 {
		c := f.ctrl[0]
		next = &c
	}
	f.mu.Unlock()

	limit := ^uint64(0)
	if next != nil {
		limit = next.at
	}
	f.u.mu.Lock()
	lines, first, gap := f.u.ring.between(f.cursor, limit, followBatch)
	f.u.mu.Unlock()
	f.cursor = first + uint64(len(lines))

	if gap > 0 {
		f.u.h.metrics.Dropped.Add(gap)
		f.fn(Event{Type: EvSkipped, Key: f.u.key, Count: gap, Reason: ReasonTooFarBehind})
	}
	if len(lines) > 0 {
		f.fn(Event{Type: EvLines, Key: f.u.key, Seq: first, Lines: lines})
		return true
	}
	if gap > 0 {
		return true
	}
	if next != nil && f.cursor >= next.at {
		f.mu.Lock()
		f.ctrl = f.ctrl[1:]
		f.mu.Unlock()
		f.fn(next.ev)
		return true
	}
	return false
}
