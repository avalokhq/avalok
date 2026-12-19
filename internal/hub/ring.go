package hub

import "github.com/avalokhq/avalok/internal/connector"

// ring keeps the most recent lines of an upstream, bounded by count and bytes. Every line has
// a sequence number; sequences are consecutive within a session.
type ring struct {
	lines    []connector.Line
	start    int    // index of the oldest line
	n        int    // number of lines held
	firstSeq uint64 // seq of the oldest line held
	nextSeq  uint64 // seq the next appended line gets
	bytes    int
	maxBytes int
}

func newRing(maxLines, maxBytes int, startSeq uint64) *ring {
	if maxLines < 1 {
		maxLines = 1
	}
	return &ring{lines: make([]connector.Line, maxLines), maxBytes: maxBytes, firstSeq: startSeq, nextSeq: startSeq}
}

func lineSize(l connector.Line) int { return len(l.Text) + len(l.Instance) + 48 }

// append adds lines and returns the seq of the first one.
func (r *ring) append(lines []connector.Line) uint64 {
	first := r.nextSeq
	for _, l := range lines {
		if r.n == len(r.lines) {
			r.evict()
		}
		r.lines[(r.start+r.n)%len(r.lines)] = l
		r.n++
		r.bytes += lineSize(l)
		r.nextSeq++
		for r.maxBytes > 0 && r.bytes > r.maxBytes && r.n > 1 {
			r.evict()
		}
	}
	return first
}

func (r *ring) evict() {
	r.bytes -= lineSize(r.lines[r.start])
	r.lines[r.start] = connector.Line{}
	r.start = (r.start + 1) % len(r.lines)
	r.n--
	r.firstSeq++
}

// since returns up to max lines with seq >= from (the newest ones when more are available),
// the seq of the first returned line, and how many requested lines were already evicted.
func (r *ring) since(from uint64, max int) (out []connector.Line, firstSeq uint64, gap uint64) {
	if from < r.firstSeq {
		gap = r.firstSeq - from
		from = r.firstSeq
	}
	if from >= r.nextSeq {
		return nil, r.nextSeq, gap
	}
	count := int(r.nextSeq - from)
	if max > 0 && count > max {
		from = r.nextSeq - uint64(max)
		count = max
	}
	out = make([]connector.Line, count)
	off := int(from - r.firstSeq)
	for i := 0; i < count; i++ {
		out[i] = r.lines[(r.start+off+i)%len(r.lines)]
	}
	return out, from, gap
}

// between returns up to max of the OLDEST lines with from <= seq < to, the seq of the first
// one (where reading continues when nothing is returned), and how many lines from `from` on
// were already evicted.
func (r *ring) between(from, to uint64, max int) (out []connector.Line, first uint64, gap uint64) {
	if from < r.firstSeq {
		gap = r.firstSeq - from
		from = r.firstSeq
	}
	end := min(to, r.nextSeq)
	if from >= end {
		return nil, from, gap
	}
	count := int(end - from)
	if max > 0 && count > max {
		count = max
	}
	out = make([]connector.Line, count)
	off := int(from - r.firstSeq)
	for i := 0; i < count; i++ {
		out[i] = r.lines[(r.start+off+i)%len(r.lines)]
	}
	return out, from, gap
}

// last returns the newest max lines.
func (r *ring) last(max int) ([]connector.Line, uint64) {
	lines, first, _ := r.since(r.firstSeq, max)
	return lines, first
}
