// Package broker is the fan-out bus between hubs and api replicas.
//
// Only fire-and-forget publish/subscribe is used: hubs publish stream events on
// "avalok.src.<sourceId>" and api replicas subscribe for the sources their viewers watch.
// Control messages (policy changes, agent revocations) use "avalok.events.*". Requests that
// need answers or large payloads go over the hub's internal HTTP API instead.
//
// Mode "memory" runs in-process for the single-process (role=all) install; mode "nats" uses a
// core NATS server (no JetStream) for distributed deployments.
package broker

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/nats-io/nats.go"
)

// Subjects.
const (
	EventPolicyChanged = "avalok.events.policy"
	EventAgentRevoked  = "avalok.events.agent_revoked"
	EventUserChanged   = "avalok.events.user"
)

// SourceSubject is where a hub publishes events for a source.
func SourceSubject(sourceID string) string { return "avalok.src." + sourceID }

// Broker publishes and subscribes to subjects.
type Broker interface {
	Publish(subject string, data []byte) error
	// Subscribe calls fn for each message; fn must not block for long.
	Subscribe(subject string, fn func(data []byte)) (Subscription, error)
	// Ping checks connectivity (readiness).
	Ping(ctx context.Context) error
	Close()
}

// Subscription is an active subscription.
type Subscription interface{ Unsubscribe() }

// Open creates a broker for mode.
func Open(mode, url string, log *slog.Logger) (Broker, error) {
	switch mode {
	case "", "memory":
		return NewMemory(), nil
	case "nats":
		return openNATS(url, log)
	}
	return nil, fmt.Errorf("unknown broker mode %q", mode)
}

// ---- memory ----

// Memory is an in-process broker.
type Memory struct {
	mu   sync.RWMutex
	subs map[string]map[*memSub]struct{}
}

type memSub struct {
	m       *Memory
	subject string
	fn      func([]byte)
}

// NewMemory returns an in-process broker.
func NewMemory() *Memory { return &Memory{subs: map[string]map[*memSub]struct{}{}} }

func (m *Memory) Publish(subject string, data []byte) error {
	m.mu.RLock()
	subs := make([]*memSub, 0, len(m.subs[subject]))
	for s := range m.subs[subject] {
		subs = append(subs, s)
	}
	m.mu.RUnlock()
	for _, s := range subs {
		s.fn(data)
	}
	return nil
}

func (m *Memory) Subscribe(subject string, fn func([]byte)) (Subscription, error) {
	s := &memSub{m: m, subject: subject, fn: fn}
	m.mu.Lock()
	if m.subs[subject] == nil {
		m.subs[subject] = map[*memSub]struct{}{}
	}
	m.subs[subject][s] = struct{}{}
	m.mu.Unlock()
	return s, nil
}

func (s *memSub) Unsubscribe() {
	s.m.mu.Lock()
	delete(s.m.subs[s.subject], s)
	if len(s.m.subs[s.subject]) == 0 {
		delete(s.m.subs, s.subject)
	}
	s.m.mu.Unlock()
}

func (m *Memory) Ping(context.Context) error { return nil }
func (m *Memory) Close()                     {}

// ---- NATS ----

type natsBroker struct{ nc *nats.Conn }

func openNATS(url string, log *slog.Logger) (Broker, error) {
	nc, err := nats.Connect(url,
		nats.Name("avalok"),
		nats.MaxReconnects(-1),
		nats.ReconnectWait(time.Second),
		nats.RetryOnFailedConnect(true),
		// Large lines batches: default max payload on the server is 1 MB; hubs split batches.
		nats.ReconnectBufSize(16<<20),
		nats.DisconnectErrHandler(func(_ *nats.Conn, err error) {
			if err != nil {
				log.Warn("broker disconnected", "error", err)
			}
		}),
		nats.ReconnectHandler(func(c *nats.Conn) { log.Info("broker reconnected", "url", c.ConnectedUrl()) }),
		nats.ErrorHandler(func(_ *nats.Conn, s *nats.Subscription, err error) {
			subj := ""
			if s != nil {
				subj = s.Subject
			}
			log.Warn("broker error", "subject", subj, "error", err)
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("connect to NATS at %s: %w%s", url, err, natsHint(url, err))
	}
	return &natsBroker{nc: nc}, nil
}

func natsHint(url string, err error) string {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "no such host"):
		return " (hint: the NATS host name does not resolve; with Helm use the release service name, e.g. nats://<release>-nats:4222)"
	case strings.Contains(msg, "connection refused"):
		return " (hint: nothing is listening at " + url + "; check that the NATS pods are running)"
	}
	return ""
}

func (b *natsBroker) Publish(subject string, data []byte) error { return b.nc.Publish(subject, data) }

func (b *natsBroker) Subscribe(subject string, fn func([]byte)) (Subscription, error) {
	sub, err := b.nc.Subscribe(subject, func(m *nats.Msg) { fn(m.Data) })
	if err != nil {
		return nil, err
	}
	// Viewers are bounded downstream; let NATS buffer generously before marking slow consumer.
	_ = sub.SetPendingLimits(100_000, 256<<20)
	return natsSub{sub}, nil
}

type natsSub struct{ s *nats.Subscription }

func (n natsSub) Unsubscribe() { _ = n.s.Unsubscribe() }

func (b *natsBroker) Ping(ctx context.Context) error {
	if !b.nc.IsConnected() {
		return fmt.Errorf("not connected to NATS (status %s)", b.nc.Status())
	}
	deadline, ok := ctx.Deadline()
	timeout := 2 * time.Second
	if ok {
		timeout = time.Until(deadline)
	}
	return b.nc.FlushTimeout(timeout)
}

func (b *natsBroker) Close() { b.nc.Close() }

// MaxPayload returns a safe payload limit for publishers.
func MaxPayload(b Broker) int {
	if nb, ok := b.(*natsBroker); ok {
		if mp := nb.nc.MaxPayload(); mp > 0 {
			return int(mp) - 4096
		}
	}
	return 8 << 20
}
