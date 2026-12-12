package objstore

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"strings"
	"time"

	"github.com/avalokhq/avalok/internal/connector"
)

// Tail limits.
const (
	// maxBacklog is how far behind the tail may fall (new object, burst of writes) before it
	// skips ahead to the last tailSkipWindow bytes instead of replaying everything.
	maxBacklog     = 64 << 20
	tailSkipWindow = 1 << 20
	// maxGzEmit caps the decompressed bytes emitted when the tail switches to a .gz object.
	maxGzEmit = 64 << 20
	// bigPrefixScan is the object count above which newest-object rescans slow to slowRescan.
	bigPrefixScan = 1000
	slowRescan    = 30 * time.Second
	// staleCarryPolls flushes an unterminated last line after this many polls without new data.
	staleCarryPolls = 3
	emitBatch       = 500
	maxBackoff      = time.Minute
)

// Tail states reported through Emitter.Status.
const (
	StateWaiting      = "waiting"
	StateReconnecting = "reconnecting"
	StateConnected    = "connected"
	StateRotated      = "rotated"
	StateTruncated    = "truncated"
	StateSkipped      = "skipped"
)

// Tail implements connector.Tailer by polling.
//
// The target is opts.Path (relative to the prefix), else the source's fixed path, else the
// newest object under the prefix. Every poll interval the tailer stats the target and fetches
// only new bytes with ranged reads; an unterminated last line is carried over until it
// completes (or flushed after a few idle polls). When a different object becomes the newest,
// the rest of the old one is drained, "following new object <key>" is reported and the new
// object is read from its beginning. Errors are retried with exponential backoff and reported
// as "reconnecting"; Tail only returns when ctx is cancelled.
func (c *Connector) Tail(ctx context.Context, opts connector.TailOptions, emit connector.Emitter) error {
	t := &tailer{c: c, emit: emit, poll: c.opts.Source.PollInterval}
	switch {
	case opts.Path != "":
		key, err := c.key(opts.Path)
		if err != nil {
			return err
		}
		t.fixed = key
	case c.opts.Source.Path != "":
		t.fixed = c.opts.Source.Path
	}
	t.scanEvery = t.poll

	obj, err := t.resolve(ctx)
	switch {
	case err == nil:
		t.target(obj, obj.Size)
		if opts.Mode != connector.TailLive && opts.HistoryLines > 0 {
			if herr := t.history(ctx, obj, opts.HistoryLines); herr != nil && ctx.Err() == nil {
				emit.Status(StateReconnecting, "could not read recent lines: "+describe(c.opts.Store, herr))
			}
		}
	case errors.Is(err, connector.ErrNotFound):
		emit.Status(StateWaiting, t.waitingMessage())
	case ctx.Err() != nil:
		emit.HistoryEnd()
		return ctx.Err()
	default:
		// Start at the end of whatever we find once access works again.
		t.resumeAtEnd = true
		t.fail(err)
	}
	emit.HistoryEnd()

	for {
		wait := t.poll
		if t.failing {
			wait = t.backoff
		}
		if !sleep(ctx, wait) {
			return ctx.Err()
		}
		if err := t.step(ctx); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			t.fail(err)
			continue
		}
		if t.failing {
			t.failing = false
			t.backoff = 0
			msg := "connected"
			if t.key != "" {
				msg = "following " + t.key
			}
			emit.Status(StateConnected, msg)
		}
	}
}

type tailer struct {
	c    *Connector
	emit connector.Emitter
	poll time.Duration

	fixed string // fixed object key, or "" to follow the newest object

	key      string
	offset   int64
	gz       bool
	gzDone   bool // the current .gz object was already emitted
	carry    []byte
	idle     int  // polls without new data while carry is non-empty
	skipPart bool // drop bytes up to the next newline (after skipping ahead)

	lastScan    time.Time
	scanEvery   time.Duration
	resumeAtEnd bool
	waiting     bool

	failing bool
	backoff time.Duration
}

func (t *tailer) waitingMessage() string {
	if t.fixed != "" {
		return "waiting for " + t.fixed + " to exist"
	}
	return "no objects under " + t.c.opts.Display + " yet; waiting for one to appear"
}

// resolve finds the current target object.
func (t *tailer) resolve(ctx context.Context) (*Object, error) {
	if t.fixed != "" {
		return t.c.opts.Store.Stat(ctx, t.fixed)
	}
	obj, scanned, err := Newest(ctx, t.c.opts.Store, t.c.opts.Source.Prefix, t.c.opts.Source.Match)
	t.lastScan = time.Now()
	t.scanEvery = t.poll
	if scanned > bigPrefixScan {
		t.scanEvery = max(t.poll, slowRescan)
	}
	return obj, err
}

// target switches to obj and positions the read offset.
func (t *tailer) target(obj *Object, offset int64) {
	t.key = obj.Key
	t.offset = offset
	t.gz = IsGzip(obj)
	t.gzDone = t.gz && offset > 0
	t.carry, t.idle, t.skipPart = nil, 0, false
}

func (t *tailer) history(ctx context.Context, obj *Object, n int) error {
	var lines []string
	var err error
	if t.gz {
		lines, _, _, _, err = gzipLastLines(ctx, t.c.opts.Store, obj.Key, n, t.c.opts.DecompressLimit)
		t.gzDone = true
	} else {
		lines, _, err = readLastLines(ctx, t.c.opts.Store, obj.Key, obj.Size, n)
	}
	if err != nil {
		return err
	}
	t.emitLines(lines)
	return nil
}

// step runs one poll.
func (t *tailer) step(ctx context.Context) error {
	if t.fixed == "" && (t.key == "" || time.Since(t.lastScan) >= t.scanEvery) {
		obj, err := t.resolve(ctx)
		switch {
		case errors.Is(err, connector.ErrNotFound):
			if t.key == "" && !t.waiting {
				t.waiting = true
				t.emit.Status(StateWaiting, t.waitingMessage())
			}
		case err != nil:
			return err
		case obj.Key != t.key:
			if t.key != "" {
				t.drain(ctx)
			}
			t.waiting = false
			if t.resumeAtEnd {
				t.resumeAtEnd = false
				t.target(obj, obj.Size)
			} else {
				t.target(obj, 0)
				t.emit.Status(StateRotated, "following new object "+obj.Key)
			}
		}
		t.resumeAtEnd = false
	}
	if t.key == "" {
		if t.fixed == "" {
			return nil
		}
		obj, err := t.c.opts.Store.Stat(ctx, t.fixed)
		if errors.Is(err, connector.ErrNotFound) {
			if !t.waiting {
				t.waiting = true
				t.emit.Status(StateWaiting, t.waitingMessage())
			}
			return nil
		}
		if err != nil {
			return err
		}
		t.waiting = false
		if t.resumeAtEnd {
			t.resumeAtEnd = false
			t.target(obj, obj.Size)
			return nil
		}
		t.target(obj, 0)
		t.emit.Status(StateRotated, "following "+obj.Key)
		return t.follow(ctx, obj)
	}
	obj, err := t.c.opts.Store.Stat(ctx, t.key)
	if errors.Is(err, connector.ErrNotFound) {
		// Deleted: flush what we have and look for a new target on the next poll.
		t.flushCarry()
		t.key = ""
		if t.fixed == "" {
			t.lastScan = time.Time{}
		}
		return nil
	}
	if err != nil {
		return err
	}
	return t.follow(ctx, obj)
}

// follow emits whatever obj gained since the last poll.
func (t *tailer) follow(ctx context.Context, obj *Object) error {
	if t.gz {
		if t.gzDone {
			return nil // compressed objects are not followed for appends
		}
		t.gzDone = true
		return t.emitGzip(ctx, obj.Key)
	}
	if obj.Size < t.offset {
		t.emit.Status(StateTruncated, obj.Key+" was replaced or truncated; reading it from the start")
		t.offset, t.carry, t.idle, t.skipPart = 0, nil, 0, false
	}
	if obj.Size == t.offset {
		if len(t.carry) > 0 {
			t.idle++
			if t.idle >= staleCarryPolls {
				t.flushCarry()
			}
		}
		return nil
	}
	if gap := obj.Size - t.offset; gap > maxBacklog {
		t.emit.Status(StateSkipped, fmt.Sprintf("skipped %d MB of %s to catch up; open the file browser to read it", (gap-tailSkipWindow)>>20, obj.Key))
		t.offset = obj.Size - tailSkipWindow
		t.carry, t.skipPart = nil, true
	}
	return t.readNew(ctx, obj.Key, obj.Size)
}

// readNew reads [offset, size) in bounded chunks and emits complete lines.
func (t *tailer) readNew(ctx context.Context, key string, size int64) error {
	for t.offset < size {
		end := min(size, t.offset+8<<20)
		rr := newRangeReader(ctx, t.c.opts.Store, key, t.offset, end)
		data, err := io.ReadAll(rr)
		_ = rr.Close()
		if len(data) > 0 {
			t.offset += int64(len(data))
			t.consume(data)
		}
		if err != nil {
			return err
		}
		if len(data) == 0 {
			return nil // the object shrank under us; the next poll notices
		}
	}
	return nil
}

// consume splits data (prefixed by the carried partial line) into lines.
func (t *tailer) consume(data []byte) {
	t.idle = 0
	buf := data
	if len(t.carry) > 0 {
		buf = append(t.carry, data...)
		t.carry = nil
	}
	if t.skipPart {
		i := bytes.IndexByte(buf, '\n')
		if i < 0 {
			return
		}
		buf = buf[i+1:]
		t.skipPart = false
	}
	var lines []string
	for {
		i := bytes.IndexByte(buf, '\n')
		if i < 0 {
			break
		}
		lines = append(lines, lineString(buf[:i]))
		buf = buf[i+1:]
		if len(lines) >= emitBatch {
			t.emitLines(lines)
			lines = nil
		}
	}
	t.emitLines(lines)
	if len(buf) > MaxLineBytes {
		t.emitLines([]string{lineString(buf)})
		buf = nil
	}
	if len(buf) > 0 {
		t.carry = append([]byte(nil), buf...)
	}
}

func lineString(b []byte) string {
	b = bytes.TrimSuffix(b, []byte{'\r'})
	if len(b) > MaxLineBytes {
		b = b[:MaxLineBytes]
	}
	return string(b)
}

func (t *tailer) flushCarry() {
	if len(t.carry) > 0 {
		t.emitLines([]string{lineString(t.carry)})
	}
	t.carry, t.idle = nil, 0
}

// drain emits the rest of the current object before switching away from it. Errors are
// ignored: the old object may already be gone.
func (t *tailer) drain(ctx context.Context) {
	if !t.gz {
		if obj, err := t.c.opts.Store.Stat(ctx, t.key); err == nil && obj.Size > t.offset && obj.Size-t.offset <= maxBacklog {
			_ = t.readNew(ctx, t.key, obj.Size)
		}
	}
	t.flushCarry()
}

// emitGzip emits a whole compressed object (up to maxGzEmit decompressed bytes).
func (t *tailer) emitGzip(ctx context.Context, key string) error {
	zr, closer, err := gzipStream(ctx, t.c.opts.Store, key)
	if err != nil {
		return err
	}
	defer closer.Close()
	br := bufio.NewReaderSize(&countingReader{r: zr, limit: maxGzEmit}, 64<<10)
	var lines []string
	for {
		line, n, complete, err := readLine(br)
		if n > 0 && (complete || err == io.EOF) {
			lines = append(lines, string(line))
			if len(lines) >= emitBatch {
				t.emitLines(lines)
				lines = nil
			}
		}
		if err != nil {
			t.emitLines(lines)
			if err == io.EOF {
				return nil
			}
			if errors.Is(err, errScanLimit) {
				t.emit.Status(StateSkipped, fmt.Sprintf("only the first %d MB of %s were shown; open the file browser to read it", maxGzEmit>>20, key))
				return nil
			}
			return err
		}
	}
}

func (t *tailer) emitLines(lines []string) {
	if len(lines) == 0 {
		return
	}
	out := make([]connector.Line, len(lines))
	for i, l := range lines {
		out[i] = connector.Line{Time: leadingTime(l), Instance: t.key, Text: l}
	}
	t.emit.Lines(out)
}

func (t *tailer) fail(err error) {
	if t.backoff == 0 {
		t.backoff = 2 * time.Second
	} else {
		t.backoff = min(t.backoff*2, maxBackoff)
	}
	// +-20% jitter so many tails against one account don't retry in lockstep.
	t.backoff = time.Duration(float64(t.backoff) * (0.8 + 0.4*rand.Float64()))
	if !t.failing {
		t.failing = true
		t.emit.Status(StateReconnecting, describe(t.c.opts.Store, err))
	}
}

// leadingTime parses a leading RFC 3339 timestamp ("2026-01-02T15:04:05.123Z ...") and returns
// the zero time when the line does not start with one.
func leadingTime(s string) time.Time {
	if len(s) < 20 || s[0] < '0' || s[0] > '9' || s[4] != '-' || (s[10] != 'T' && s[10] != 't') {
		return time.Time{}
	}
	tok := s
	if i := strings.IndexAny(s, " \t"); i > 0 {
		tok = s[:i]
	}
	ts, err := time.Parse(time.RFC3339Nano, tok)
	if err != nil {
		return time.Time{}
	}
	return ts
}

func sleep(ctx context.Context, d time.Duration) bool {
	tm := time.NewTimer(d)
	defer tm.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-tm.C:
		return true
	}
}
