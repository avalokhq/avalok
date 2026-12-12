package objstore

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
)

// Read limits. They bound memory and upstream bytes per request, not file sizes.
const (
	// MaxLineBytes truncates single lines longer than this.
	MaxLineBytes = 1 << 20
	// maxPageBytes stops a forward page after roughly this many raw bytes (at a line boundary).
	maxPageBytes = 16 << 20
	// maxTailBackBytes caps how far back "last N lines" reads in an uncompressed object.
	maxTailBackBytes = 32 << 20
	firstChunk       = 64 << 10
	maxChunk         = 4 << 20
)

// rangeReader reads [off, end) of an object as a stream of ranged GETs of growing size, so a
// reader that stops early never pulls much more than it uses.
type rangeReader struct {
	ctx   context.Context
	s     Store
	key   string
	off   int64
	end   int64
	chunk int64
	cur   io.ReadCloser
	got   int64 // bytes received from cur
}

func newRangeReader(ctx context.Context, s Store, key string, off, end int64) *rangeReader {
	return &rangeReader{ctx: ctx, s: s, key: key, off: off, end: end, chunk: firstChunk}
}

func (r *rangeReader) Read(p []byte) (int, error) {
	for {
		if r.cur == nil {
			if r.off >= r.end {
				return 0, io.EOF
			}
			n := min(r.chunk, r.end-r.off)
			rc, err := r.s.ReadRange(r.ctx, r.key, r.off, n)
			if err != nil {
				return 0, err
			}
			r.cur, r.got = rc, 0
			r.chunk = min(r.chunk*2, maxChunk)
		}
		if int64(len(p)) > r.end-r.off {
			p = p[:r.end-r.off]
		}
		k, err := r.cur.Read(p)
		r.off += int64(k)
		r.got += int64(k)
		if err == io.EOF {
			_ = r.cur.Close()
			empty := r.got == 0
			r.cur = nil
			if k > 0 {
				return k, nil
			}
			if empty {
				// The store returned nothing for a non-empty range: the object shrank.
				return 0, io.EOF
			}
			continue
		}
		return k, err
	}
}

func (r *rangeReader) Close() error {
	if r.cur != nil {
		err := r.cur.Close()
		r.cur = nil
		return err
	}
	return nil
}

// readLine reads one line. It returns the line without "\n" or "\r\n", the raw bytes consumed
// and whether a newline terminated it. Lines longer than MaxLineBytes are truncated; the rest of
// the line is consumed and dropped.
func readLine(br *bufio.Reader) (line []byte, n int64, complete bool, err error) {
	var buf []byte
	for {
		frag, err := br.ReadSlice('\n')
		n += int64(len(frag))
		if room := MaxLineBytes - len(buf); room > 0 {
			buf = append(buf, frag[:min(len(frag), room)]...)
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if err != nil {
			return trimEOL(buf), n, false, err
		}
		return trimEOL(buf), n, true, nil
	}
}

func trimEOL(b []byte) []byte {
	b = bytes.TrimSuffix(b, []byte{'\n'})
	return bytes.TrimSuffix(b, []byte{'\r'})
}

// forwardResult is what reading lines forward produced.
type forwardResult struct {
	lines    []string
	consumed int64 // raw bytes consumed, up to and including the last returned line
	eof      bool
}

// readForward reads up to maxLines lines from r, stopping after about maxBytes bytes.
func readForward(r io.Reader, maxLines int, maxBytes int64) (forwardResult, error) {
	var res forwardResult
	br := bufio.NewReaderSize(r, 64<<10)
	for len(res.lines) < maxLines && res.consumed < maxBytes {
		line, n, complete, err := readLine(br)
		if n > 0 && (complete || err == io.EOF) {
			res.lines = append(res.lines, string(line))
			res.consumed += n
		}
		if err == io.EOF {
			res.eof = true
			return res, nil
		}
		if err != nil {
			return res, err
		}
	}
	// Peek to report EOF exactly when the page ends at the end of data.
	if _, err := br.Peek(1); err == io.EOF {
		res.eof = true
	}
	return res, nil
}

// readLastLines returns the last n lines of an uncompressed object of the given size and the
// byte offset where the first returned line starts. It reads backwards in growing chunks and
// gives up after maxTailBackBytes, returning the complete lines found so far.
func readLastLines(ctx context.Context, s Store, key string, size int64, n int) ([]string, int64, error) {
	if size <= 0 || n <= 0 {
		return nil, max(size, 0), nil
	}
	var buf []byte
	start := size
	chunk := int64(firstChunk)
	for start > 0 && int64(len(buf)) < maxTailBackBytes {
		from := max(0, start-chunk)
		rc, err := s.ReadRange(ctx, key, from, start-from)
		if err != nil {
			return nil, 0, err
		}
		data, err := io.ReadAll(io.LimitReader(rc, start-from))
		_ = rc.Close()
		if err != nil {
			return nil, 0, err
		}
		if int64(len(data)) < start-from {
			return nil, 0, fmt.Errorf("short read of %s: object changed while reading", key)
		}
		buf = append(data, buf...)
		start = from
		chunk = min(chunk*2, maxChunk)
		body := bytes.TrimSuffix(buf, []byte{'\n'})
		if bytes.Count(body, []byte{'\n'}) >= n {
			break
		}
	}
	body := bytes.TrimSuffix(buf, []byte{'\n'})
	if len(buf) == 0 {
		return nil, size, nil
	}
	// Walk back over n line starts. A line is only complete if it begins after a newline or at
	// the very start of the object.
	pos := len(body)
	first := -1
	for count := 0; count < n; count++ {
		j := bytes.LastIndexByte(body[:pos], '\n')
		if j < 0 {
			if start == 0 {
				first = 0
			}
			break
		}
		first = j + 1
		pos = j
	}
	if first < 0 {
		// Not even one complete line within the budget: return the tail as a truncated line.
		cut := max(0, len(body)-MaxLineBytes)
		return []string{string(trimEOL(body[cut:]))}, start + int64(cut), nil
	}
	raw := bytes.Split(body[first:], []byte{'\n'})
	lines := make([]string, len(raw))
	for i, l := range raw {
		l = bytes.TrimSuffix(l, []byte{'\r'})
		if len(l) > MaxLineBytes {
			l = l[:MaxLineBytes]
		}
		lines[i] = string(l)
	}
	return lines, start + int64(first), nil
}

// gzipStream opens key and returns a reader over its decompressed bytes. Concatenated gzip
// members are read as one stream.
func gzipStream(ctx context.Context, s Store, key string) (io.Reader, io.Closer, error) {
	rc, _, err := s.Open(ctx, key)
	if err != nil {
		return nil, nil, err
	}
	zr, err := gzip.NewReader(bufio.NewReaderSize(rc, 64<<10))
	if err != nil {
		_ = rc.Close()
		return nil, nil, fmt.Errorf("%s is not valid gzip: %w", key, err)
	}
	return zr, rc, nil
}

// countingReader counts bytes and stops with errScanLimit after limit bytes.
type countingReader struct {
	r     io.Reader
	n     int64
	limit int64
}

var errScanLimit = errors.New("scan limit reached")

func (c *countingReader) Read(p []byte) (int, error) {
	if c.n >= c.limit {
		return 0, errScanLimit
	}
	if int64(len(p)) > c.limit-c.n {
		p = p[:c.limit-c.n]
	}
	k, err := c.r.Read(p)
	c.n += int64(k)
	return k, err
}

// lastLinesRing keeps the last n lines seen and the decompressed offset of the oldest one.
type lastLinesRing struct {
	n      int
	lines  []string
	starts []int64
}

func (r *lastLinesRing) add(line string, start int64) {
	if len(r.lines) == r.n {
		copy(r.lines, r.lines[1:])
		copy(r.starts, r.starts[1:])
		r.lines = r.lines[:r.n-1]
		r.starts = r.starts[:r.n-1]
	}
	r.lines = append(r.lines, line)
	r.starts = append(r.starts, start)
}

// gzipLastLines decompresses key (up to limit decompressed bytes) and returns its last n lines,
// the decompressed offset of the first one, the decompressed bytes seen and whether the end of
// the data was reached (false when the limit stopped the scan).
func gzipLastLines(ctx context.Context, s Store, key string, n int, limit int64) (lines []string, first, total int64, eof bool, err error) {
	zr, closer, err := gzipStream(ctx, s, key)
	if err != nil {
		return nil, 0, 0, false, err
	}
	defer closer.Close()
	cr := &countingReader{r: zr, limit: limit}
	br := bufio.NewReaderSize(cr, 64<<10)
	ring := &lastLinesRing{n: n}
	var off int64
	for {
		line, k, complete, rerr := readLine(br)
		if k > 0 && (complete || rerr == io.EOF) {
			ring.add(string(line), off)
			off += k
		}
		if rerr == io.EOF {
			eof = true
			break
		}
		if errors.Is(rerr, errScanLimit) {
			break
		}
		if rerr != nil {
			return nil, 0, 0, false, rerr
		}
	}
	if len(ring.starts) > 0 {
		first = ring.starts[0]
	} else {
		first = off
	}
	return ring.lines, first, off, eof, nil
}
