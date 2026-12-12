// Package audit records security-relevant actions asynchronously, in batches, so request
// paths never wait on the database for an audit write.
package audit

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/avalokhq/avalok/internal/model"
	"github.com/avalokhq/avalok/internal/store"
)

const (
	queueSize     = 10000
	batchSize     = 500
	flushInterval = time.Second
)

// Log batches audit events into Postgres.
type Log struct {
	st      *store.Store
	log     *slog.Logger
	ch      chan model.AuditEvent
	done    chan struct{}
	mu      sync.RWMutex
	closed  bool
	Dropped atomic.Uint64
}

// New starts the writer. Call Close on shutdown to flush.
func New(st *store.Store, log *slog.Logger) *Log {
	l := &Log{st: st, log: log, ch: make(chan model.AuditEvent, queueSize), done: make(chan struct{})}
	go l.run()
	return l
}

// Record queues an event. If the queue is full (database down for a long time) the event is
// logged to stdout instead so it is never silently lost.
func (l *Log) Record(ev model.AuditEvent) {
	if ev.At.IsZero() {
		ev.At = time.Now().UTC()
	}
	if ev.Outcome == "" {
		ev.Outcome = "success"
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	if l.closed {
		l.log.Info("audit event after shutdown", "action", ev.Action, "actor", ev.ActorEmail, "target", ev.TargetID)
		return
	}
	select {
	case l.ch <- ev:
	default:
		l.Dropped.Add(1)
		l.log.Warn("audit queue full; event written to log only", "action", ev.Action, "actor", ev.ActorEmail,
			"target", ev.TargetID, "outcome", ev.Outcome)
	}
}

func (l *Log) run() {
	defer close(l.done)
	t := time.NewTicker(flushInterval)
	defer t.Stop()
	batch := make([]model.AuditEvent, 0, batchSize)
	flush := func() {
		if len(batch) == 0 {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := l.st.InsertAudit(ctx, batch); err != nil {
			l.log.Error("writing audit events failed", "count", len(batch), "error", err)
			for _, ev := range batch {
				l.log.Warn("audit event (unsaved)", "action", ev.Action, "actor", ev.ActorEmail, "target", ev.TargetID, "outcome", ev.Outcome)
			}
		}
		batch = batch[:0]
	}
	for {
		select {
		case ev, ok := <-l.ch:
			if !ok {
				flush()
				return
			}
			batch = append(batch, ev)
			if len(batch) >= batchSize {
				flush()
			}
		case <-t.C:
			flush()
		}
	}
}

// Close flushes pending events.
func (l *Log) Close() {
	l.mu.Lock()
	if !l.closed {
		l.closed = true
		close(l.ch)
	}
	l.mu.Unlock()
	<-l.done
}
