// Package hostcmd holds helpers shared by the agentless host connectors (SSH and WinRM):
// line scanning with a size cap, batched emission, reconnect backoff and a refcounted pool
// of per-connection clients.
package hostcmd

import (
	"bufio"
	"context"
	"errors"
	"io"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/avalokhq/avalok/internal/connector"
)

// MaxLineBytes caps a single log line (architecture §3.3).
const MaxLineBytes = 64 << 10

// TruncatedMarker is appended to lines cut at MaxLineBytes.
const TruncatedMarker = " …[truncated]"

// ScanLines reads r line by line (\n or \r\n), calling fn for each. Lines longer than max
// are cut and suffixed with TruncatedMarker. It returns nil at EOF.
func ScanLines(r io.Reader, max int, fn func(line string)) error {
	if max <= 0 {
		max = MaxLineBytes
	}
	br := bufio.NewReaderSize(r, 64<<10)
	var buf []byte
	over := false
	for {
		chunk, err := br.ReadSlice('\n')
		if len(chunk) > 0 {
			if !over {
				if room := max - len(buf); len(chunk) > room {
					buf = append(buf, chunk[:room]...)
					over = true
				} else {
					buf = append(buf, chunk...)
				}
			}
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		if len(buf) > 0 || err == nil {
			fn(finishLine(buf, over))
		}
		buf, over = buf[:0], false
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

func finishLine(b []byte, over bool) string {
	if !over {
		n := len(b)
		if n > 0 && b[n-1] == '\n' {
			n--
		}
		if n > 0 && b[n-1] == '\r' {
			n--
		}
		return string(b[:n])
	}
	return string(b) + TruncatedMarker
}

// Batcher groups lines and delivers them to an emitter at most every Interval or when
// Max lines are pending. Add is safe for concurrent use; call Close to flush and stop.
type Batcher struct {
	emit     connector.Emitter
	max      int
	mu       sync.Mutex
	pending  []connector.Line
	kick     chan struct{}
	stop     chan struct{}
	stopped  chan struct{}
	stopOnce sync.Once
}

// NewBatcher starts a batcher flushing every 100ms or 500 lines.
func NewBatcher(emit connector.Emitter) *Batcher {
	b := &Batcher{emit: emit, max: 500, kick: make(chan struct{}, 1), stop: make(chan struct{}), stopped: make(chan struct{})}
	go b.loop(100 * time.Millisecond)
	return b
}

func (b *Batcher) loop(every time.Duration) {
	defer close(b.stopped)
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			b.Flush()
		case <-b.kick:
			b.Flush()
		case <-b.stop:
			b.Flush()
			return
		}
	}
}

// Add queues a line.
func (b *Batcher) Add(l connector.Line) {
	b.mu.Lock()
	b.pending = append(b.pending, l)
	full := len(b.pending) >= b.max
	b.mu.Unlock()
	if full {
		select {
		case b.kick <- struct{}{}:
		default:
		}
	}
}

// Flush delivers pending lines now.
func (b *Batcher) Flush() {
	b.mu.Lock()
	lines := b.pending
	b.pending = nil
	b.mu.Unlock()
	if len(lines) > 0 {
		b.emit.Lines(lines)
	}
}

// Close flushes and stops the batcher.
func (b *Batcher) Close() {
	b.stopOnce.Do(func() { close(b.stop) })
	<-b.stopped
}

// Sleep waits d or until ctx ends; it reports whether the full duration elapsed.
func Sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// Backoff is exponential backoff with jitter (1s doubling up to 30s).
type Backoff struct {
	Min, Max time.Duration
	cur      time.Duration
}

// Next returns the next delay.
func (b *Backoff) Next() time.Duration {
	if b.Min == 0 {
		b.Min = time.Second
	}
	if b.Max == 0 {
		b.Max = 30 * time.Second
	}
	if b.cur == 0 {
		b.cur = b.Min
	} else {
		b.cur *= 2
		if b.cur > b.Max {
			b.cur = b.Max
		}
	}
	return b.cur/2 + rand.N(b.cur/2+1)
}

// Reset starts over from Min.
func (b *Backoff) Reset() { b.cur = 0 }

// Follow runs attempt until ctx ends, restarting it with backoff when it fails or ends.
// attempt receives the attempt number (0 for the first). Errors are reported through
// emit.Status("reconnecting", ...). Attempts that ran for over a minute reset the backoff.
// isFatal, when non-nil, stops the loop and returns the error (e.g. config errors).
func Follow(ctx context.Context, emit connector.Emitter, isFatal func(error) bool, attempt func(ctx context.Context, n int) error) error {
	var bo Backoff
	for n := 0; ; n++ {
		start := time.Now()
		err := attempt(ctx, n)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil && isFatal != nil && isFatal(err) {
			return err
		}
		if time.Since(start) > time.Minute {
			bo.Reset()
		}
		msg := "stream ended, restarting"
		if err != nil {
			msg = err.Error()
		}
		emit.Status("reconnecting", msg)
		if !Sleep(ctx, bo.Next()) {
			return ctx.Err()
		}
	}
}

// Pool shares one client per key (connection ID + updated-at) between connectors.
// Clients are closed when the last user releases them.
type Pool[T io.Closer] struct {
	mu    sync.Mutex
	items map[string]*poolItem[T]
}

type poolItem[T io.Closer] struct {
	v    T
	refs int
}

// Get returns the client for key, creating it with mk when absent, and a release func.
func (p *Pool[T]) Get(key string, mk func() (T, error)) (T, func(), error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.items == nil {
		p.items = map[string]*poolItem[T]{}
	}
	it, ok := p.items[key]
	if !ok {
		v, err := mk()
		if err != nil {
			var zero T
			return zero, nil, err
		}
		it = &poolItem[T]{v: v}
		p.items[key] = it
	}
	it.refs++
	var once sync.Once
	release := func() {
		once.Do(func() {
			p.mu.Lock()
			it.refs--
			last := it.refs == 0
			if last && p.items[key] == it {
				delete(p.items, key)
			}
			p.mu.Unlock()
			if last {
				it.v.Close()
			}
		})
	}
	return it.v, release, nil
}

// ConnKey builds a pool key that changes whenever the connection is edited.
func ConnKey(id string, updated time.Time) string {
	return id + "@" + updated.UTC().Format(time.RFC3339Nano)
}
