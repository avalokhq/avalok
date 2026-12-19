package agent

import (
	"context"
	"testing"
	"time"

	"github.com/avalokhq/avalok/internal/agentproto"
	"github.com/avalokhq/avalok/internal/connector"
)

// A full queue makes the tail wait instead of dropping lines, and lets it go once drained.
func TestOutQueueWaitsInsteadOfDropping(t *testing.T) {
	q := newOutQueue()
	ctx := context.Background()
	full := make([]connector.Line, maxQueuedLines)
	q.pushLines(ctx, agentproto.Frame{ID: "a", Type: agentproto.TypeLines, Lines: full})

	pushed := make(chan struct{})
	go func() {
		q.pushLines(ctx, agentproto.Frame{ID: "a", Type: agentproto.TypeLines, Lines: make([]connector.Line, 3)})
		close(pushed)
	}()
	select {
	case <-pushed:
		t.Fatal("pushLines did not wait for room")
	case <-time.After(50 * time.Millisecond):
	}
	q.push(agentproto.Frame{Type: agentproto.TypePong}) // control frames never wait

	f, _ := q.pop(ctx)
	if len(f.Lines) != maxQueuedLines {
		t.Fatalf("first frame has %d lines", len(f.Lines))
	}
	select {
	case <-pushed:
	case <-time.After(2 * time.Second):
		t.Fatal("pushLines still blocked after the queue drained")
	}
	if f, _ := q.pop(ctx); f.Type != agentproto.TypePong {
		t.Fatalf("got %s, want pong", f.Type)
	}
	if f, _ := q.pop(ctx); len(f.Lines) != 3 {
		t.Fatalf("got %d lines, want 3", len(f.Lines))
	}
}

// A cancelled tail stops waiting.
func TestOutQueueCancelledTailStopsWaiting(t *testing.T) {
	q := newOutQueue()
	q.pushLines(context.Background(), agentproto.Frame{Type: agentproto.TypeLines, Lines: make([]connector.Line, maxQueuedLines)})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		q.pushLines(ctx, agentproto.Frame{Type: agentproto.TypeLines, Lines: make([]connector.Line, 1)})
		close(done)
	}()
	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("pushLines ignored cancellation")
	}
}
