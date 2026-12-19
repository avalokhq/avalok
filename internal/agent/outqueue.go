package agent

import (
	"context"
	"sync"
	"time"

	"github.com/avalokhq/avalok/internal/agentproto"
	"github.com/avalokhq/avalok/internal/connector"
)

// maxQueuedLines bounds the log lines waiting for the single writer. When the hub connection
// is slower than the sources, tails wait for room (pushLines) instead of losing lines: the
// data stays in the file, journal or container log and is read a little later. Control frames
// (results, errors, end, chunks, pongs) never wait; they are small and bounded by request
// concurrency and the download window.
const maxQueuedLines = 20000

type outItem struct {
	f     agentproto.Frame
	lines int
}

type outQueue struct {
	mu     sync.Mutex
	space  *sync.Cond // signalled when queued lines drop below the limit, or on close
	items  []outItem
	head   int
	lines  int
	notify chan struct{}
	closed bool
}

func newOutQueue() *outQueue {
	q := &outQueue{notify: make(chan struct{}, 1)}
	q.space = sync.NewCond(&q.mu)
	return q
}

func (q *outQueue) signal() {
	select {
	case q.notify <- struct{}{}:
	default:
	}
}

// push enqueues a control frame. It never blocks.
func (q *outQueue) push(f agentproto.Frame) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return
	}
	q.items = append(q.items, outItem{f: f})
	q.signal()
}

// pushLines enqueues a lines frame, first waiting while the queue is full so a slow hub link
// slows the tail down rather than dropping lines. It gives up when ctx ends (the tail was
// cancelled) or the queue closes (session over); the hub then resumes from the source.
func (q *outQueue) pushLines(ctx context.Context, f agentproto.Frame) {
	stop := context.AfterFunc(ctx, func() {
		q.mu.Lock()
		q.space.Broadcast()
		q.mu.Unlock()
	})
	defer stop()
	q.mu.Lock()
	defer q.mu.Unlock()
	for q.lines >= maxQueuedLines && !q.closed && ctx.Err() == nil {
		q.space.Wait()
	}
	if q.closed || ctx.Err() != nil {
		return
	}
	q.items = append(q.items, outItem{f: f, lines: len(f.Lines)})
	q.lines += len(f.Lines)
	q.signal()
}

// pop returns the next frame, waiting until one is available or ctx ends.
func (q *outQueue) pop(ctx context.Context) (agentproto.Frame, bool) {
	for {
		q.mu.Lock()
		if q.head < len(q.items) {
			it := q.items[q.head]
			q.items[q.head] = outItem{}
			q.head++
			if it.lines > 0 {
				q.lines -= it.lines
				q.space.Broadcast()
			}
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
	q.space.Broadcast()
	q.mu.Unlock()
}

// lineEmitter implements connector.Emitter for one tail request. It batches lines into
// TypeLines frames of at most LinesBatchMax lines (and ~1 MiB) and flushes at least every
// LinesFlush.
type lineEmitter struct {
	ctx context.Context
	q   *outQueue
	id  string

	mu     sync.Mutex
	buf    []connector.Line
	bytes  int
	timer  *time.Timer
	closed bool
}

const batchMaxBytes = 1 << 20

func newLineEmitter(ctx context.Context, q *outQueue, id string) *lineEmitter {
	return &lineEmitter{ctx: ctx, q: q, id: id}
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
	e.q.pushLines(e.ctx, agentproto.Frame{ID: e.id, Type: agentproto.TypeLines, Lines: e.buf})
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
