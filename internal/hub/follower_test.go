package hub

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/avalokhq/avalok/internal/config"
	"github.com/avalokhq/avalok/internal/connector"
	"github.com/avalokhq/avalok/internal/model"
)

func testUpstream(bufferLines int) *upstream {
	h := &Hub{cfg: config.HubConfig{BufferLines: bufferLines}}
	return &upstream{h: h, key: "k", src: &model.Source{ID: "s"}, ring: newRing(bufferLines, 0, 1000), subs: map[*follower]struct{}{}}
}

func mkLines(from, n int) []connector.Line {
	out := make([]connector.Line, n)
	for i := range out {
		out[i] = connector.Line{Text: fmt.Sprint(from + i)}
	}
	return out
}

// collector records events; block, when set, stalls delivery until it is closed.
type collector struct {
	mu     sync.Mutex
	events []Event
	block  chan struct{}
}

func (c *collector) fn(ev Event) {
	if c.block != nil {
		<-c.block
	}
	c.mu.Lock()
	c.events = append(c.events, ev)
	c.mu.Unlock()
}

func (c *collector) wait(t *testing.T, ok func([]Event) bool) []Event {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		evs := append([]Event(nil), c.events...)
		c.mu.Unlock()
		if ok(evs) {
			return evs
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("timed out waiting for events")
	return nil
}

func lineTexts(evs []Event) []string {
	var out []string
	for _, ev := range evs {
		for _, l := range ev.Lines {
			out = append(out, l.Text)
		}
	}
	return out
}

func TestRingBetween(t *testing.T) {
	r := newRing(5, 0, 100)
	r.append(mkLines(0, 8)) // seqs 100..107, ring keeps 103..107
	lines, first, gap := r.between(101, ^uint64(0), 2)
	if gap != 2 || first != 103 || len(lines) != 2 || lines[0].Text != "3" {
		t.Fatalf("got first=%d gap=%d lines=%v", first, gap, lines)
	}
	lines, first, gap = r.between(104, 106, 0)
	if gap != 0 || first != 104 || len(lines) != 2 || lines[1].Text != "5" {
		t.Fatalf("got first=%d gap=%d lines=%v", first, gap, lines)
	}
	if lines, first, _ = r.between(108, ^uint64(0), 0); len(lines) != 0 || first != 108 {
		t.Fatalf("caught up: got first=%d lines=%v", first, lines)
	}
}

// A slow viewer within the ring gets every line, in order, nothing skipped.
func TestFollowerSlowViewerLosesNothing(t *testing.T) {
	u := testUpstream(10000)
	c := &collector{block: make(chan struct{})}
	_, f := u.attach(AttachRequest{Live: true}, c.fn)
	defer f.close()
	for i := 0; i < 3000; i += 10 { // far more events than any per-viewer queue would hold
		u.Lines(mkLines(i, 10))
	}
	close(c.block)
	evs := c.wait(t, func(evs []Event) bool { return len(lineTexts(evs)) >= 3000 })
	for i, txt := range lineTexts(evs) {
		if txt != fmt.Sprint(i) {
			t.Fatalf("line %d = %q", i, txt)
		}
	}
	for _, ev := range evs {
		if ev.Type == EvSkipped {
			t.Fatalf("unexpected skip: %+v", ev)
		}
	}
}

// A viewer that falls further behind than the ring gets one exact skip, then the rest.
func TestFollowerTooFarBehindReportsExactGap(t *testing.T) {
	u := testUpstream(100)
	c := &collector{block: make(chan struct{})}
	_, f := u.attach(AttachRequest{Live: true}, c.fn)
	defer f.close()
	u.Lines(mkLines(0, 1)) // the follower takes this and blocks delivering it
	time.Sleep(20 * time.Millisecond)
	u.Lines(mkLines(1, 249)) // lines 1..249; the ring keeps 150..249
	close(c.block)
	evs := c.wait(t, func(evs []Event) bool { return len(lineTexts(evs)) >= 101 })
	var skipped uint64
	for _, ev := range evs {
		if ev.Type == EvSkipped {
			skipped += ev.Count
			if ev.Reason != ReasonTooFarBehind {
				t.Fatalf("reason %q", ev.Reason)
			}
		}
	}
	txt := lineTexts(evs)
	if skipped != 149 || txt[0] != "0" || txt[1] != "150" || txt[len(txt)-1] != "249" {
		t.Fatalf("skipped=%d first=%v last=%v", skipped, txt[:2], txt[len(txt)-1])
	}
}

// Control events arrive after the lines that preceded them, even when the viewer lags.
func TestFollowerControlOrdering(t *testing.T) {
	u := testUpstream(1000)
	c := &collector{block: make(chan struct{})}
	_, f := u.attach(AttachRequest{Live: true}, c.fn)
	defer f.close()
	u.Lines(mkLines(0, 5))
	u.Status(StateReconnecting, "x")
	u.Lines(mkLines(5, 5))
	close(c.block)
	evs := c.wait(t, func(evs []Event) bool { return len(lineTexts(evs)) >= 10 && len(evs) >= 3 })
	var seen int
	for _, ev := range evs {
		switch ev.Type {
		case EvLines:
			seen += len(ev.Lines)
		case EvStatus:
			if seen != 5 {
				t.Fatalf("status delivered after %d lines, want 5", seen)
			}
		}
	}
}
