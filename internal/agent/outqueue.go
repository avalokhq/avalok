package agent

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/avalokhq/avalok/internal/agentproto"
	"github.com/avalokhq/avalok/internal/connector"
)

// maxQueuedLines bounds the log lines waiting for the single writer. When the hub connection
// is slower than the sources, the OLDEST queued lines are dropped and the affected stream gets
// a "dropped" status frame, so a slow link never blocks sources or grows memory unbounded.
// Control frames (results, errors, end, chunks, pongs) are never dropped; they are small and
// bounded by request concurrency and the download window.
const maxQueuedLines = 20000

type outItem struct {
	f     agentproto.Frame
	lines int
	dead  bool // dropped lines frame
}

type outQueue struct {
	mu      sync.Mutex
	items   []outItem
	head    int
	lines   int
	dropped map[string]int
	notify  chan struct{}
	closed  bool
}

func newOutQueue() *outQueue {
	return &outQueue{dropped: map[string]int{}, notify: make(chan struct{}, 1)}
}

func (q *outQueue) signal() {
	select {
	case q.notify <- struct{}{}:
	default:
	}
}

// push enqueues a frame. It never blocks.
func (q *outQueue) push(f agentproto.Frame) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return
	}
	it := outItem{f: f}
	if f.Type == agentproto.TypeLines {
		it.lines = len(f.Lines)
		q.lines += it.lines
	}
	q.items = append(q.items, it)
	for q.lines > maxQueuedLines && q.dropOldest() {
	}
	q.signal()
}

// dropOldest removes the oldest queued lines frame. Caller holds mu.
func (q *outQueue) dropOldest() bool {
	for i := q.head; i < len(q.items); i++ {
		it := &q.items[i]
		if it.dead || it.f.Type != agentproto.TypeLines {
			continue
		}
		it.dead = true
		q.lines -= it.lines
		q.dropped[it.f.ID] += it.lines
		it.f.Lines = nil
		return true
	}
	return false
}

// pop returns the next frame, waiting until one is available or ctx ends.
func (q *outQueue) pop(ctx context.Context) (agentproto.Frame, bool) {
	for {
		q.mu.Lock()
		for q.head < len(q.items) && q.items[q.head].dead {
			q.items[q.head] = outItem{}
			q.head++
		}
		if q.head < len(q.items) {
			it := q.items[q.head]
			// Tell the hub about dropped lines before the stream's next frame.
			if n := q.dropped[it.f.ID]; n > 0 && it.f.ID != "" {
				delete(q.dropped, it.f.ID)
				q.mu.Unlock()
				return agentproto.Frame{
					ID: it.f.ID, Type: agentproto.TypeStatus, State: "dropped",
					Message: fmt.Sprintf("agent dropped %d lines: the connection to Avalok is too slow", n),
				}, true
			}
			q.items[q.head] = outItem{}
			q.head++
			q.lines -= it.lines
			if q.head > 1024 && q.head*2 > len(q.items) {
				q.items = append([]outItem(nil), q.items[q.head:]...)
				q.head = 0
			}
			q.mu.Unlock()
			return it.f, true
		}
		q.mu.Unlock()
		select {
		case <-ctx.Done():
			return agentproto.Frame{}, false
		case <-q.notify:
		}
	}
}

func (q *outQueue) close() {
	q.mu.Lock()
	q.closed = true
	q.items, q.head, q.lines = nil, 0, 0
	q.mu.Unlock()
}

// lineEmitter implements connector.Emitter for one tail request. It batches lines into
// TypeLines frames of at most LinesBatchMax lines (and ~1 MiB) and flushes at least every
// LinesFlush.
type lineEmitter struct {
	q  *outQueue
	id string

	mu     sync.Mutex
	buf    []connector.Line
	bytes  int
	timer  *time.Timer
	closed bool
}

const batchMaxBytes = 1 << 20

func newLineEmitter(q *outQueue, id string) *lineEmitter {
	return &lineEmitter{q: q, id: id}
}

func (e *lineEmitter) Lines(lines []connector.Line) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}
	for _, l := range lines {
		e.buf = append(e.buf, l)
		e.bytes += len(l.Text) + len(l.Instance) + 48
		if len(e.buf) >= agentproto.LinesBatchMax || e.bytes >= batchMaxBytes {
			e.flushLocked()
		}
	}
	if len(e.buf) > 0 && e.timer == nil {
		e.timer = time.AfterFunc(agentproto.LinesFlush, e.flush)
	}
}

func (e *lineEmitter) flush() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.timer = nil
	e.flushLocked()
}

func (e *lineEmitter) flushLocked() {
	if len(e.buf) == 0 {
		return
	}
	e.q.push(agentproto.Frame{ID: e.id, Type: agentproto.TypeLines, Lines: e.buf})
	e.buf, e.bytes = nil, 0
}

func (e *lineEmitter) HistoryEnd() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}
	e.flushLocked()
	e.q.push(agentproto.Frame{ID: e.id, Type: agentproto.TypeHistoryEnd})
}

func (e *lineEmitter) Status(state, message string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}
	e.flushLocked()
	e.q.push(agentproto.Frame{ID: e.id, Type: agentproto.TypeStatus, State: state, Message: message})
}

// close flushes and stops accepting lines (late emits from source goroutines are ignored).
func (e *lineEmitter) close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.timer != nil {
		e.timer.Stop()
		e.timer = nil
	}
	e.flushLocked()
	e.closed = true
}
