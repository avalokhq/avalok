// Package hub runs upstream tails. Each active source has exactly one upstream per hub: a
// connector tail feeding a ring buffer, fanned out to local subscribers and (in distributed
// mode) to the broker for api replicas.
package hub

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/avalokhq/avalok/internal/broker"
	"github.com/avalokhq/avalok/internal/config"
	"github.com/avalokhq/avalok/internal/connector"
	"github.com/avalokhq/avalok/internal/connector/agentconn"
	"github.com/avalokhq/avalok/internal/model"
	"github.com/avalokhq/avalok/internal/store"
	"github.com/avalokhq/avalok/internal/telemetry"
)

// ErrLimit means the hub refuses new upstreams (max_upstreams reached).
var ErrLimit = errors.New("this hub is at its upstream limit (hub.max_upstreams); add hub replicas or raise the limit")

// leaseTTL is how long a remote attach/lease keeps an upstream alive without renewal.
const leaseTTL = 45 * time.Second

// upstreamHistory is how many lines an upstream asks the connector for on start, to warm the
// ring so the first viewer sees recent history.
const upstreamHistory = 1000

// Hub owns upstreams.
type Hub struct {
	ID      string
	cfg     config.HubConfig
	store   *store.Store
	broker  broker.Broker
	publish bool // publish events to the broker (distributed mode)
	log     *slog.Logger
	Gateway *Gateway
	// Remote reaches agents connected to other hubs. Nil in single-process mode.
	Remote agentconn.Transport

	mu      sync.Mutex
	ups     map[string]*upstream
	stopped bool

	maxPayload int
	metrics    Metrics
}

// Metrics are hub counters (read by telemetry).
type Metrics struct {
	LinesIn      atomic.Uint64
	BytesIn      atomic.Uint64
	Upstreams    atomic.Int64
	Subscribers  atomic.Int64
	Dropped      atomic.Uint64
	TailRestarts atomic.Uint64
}

// New creates a hub. publish=true when api replicas run in other processes.
func New(cfg config.HubConfig, st *store.Store, br broker.Broker, publish bool, log *slog.Logger) *Hub {
	h := &Hub{ID: cfg.ID, cfg: cfg, store: st, broker: br, publish: publish, log: log.With("component", "hub"), ups: map[string]*upstream{}}
	h.Gateway = NewGateway(cfg.ID, st, log)
	h.maxPayload = broker.MaxPayload(br)
	return h
}

// Metrics returns live counters.
func (h *Hub) Metrics() *Metrics { return &h.metrics }

// Transport returns the agent transport: local gateway first, then remote hubs.
func (h *Hub) Transport() agentconn.Transport { return &routedTransport{h: h} }

type routedTransport struct{ h *Hub }

func (t *routedTransport) Call(ctx context.Context, agentID, op string, params any) (agentconn.Stream, error) {
	if t.h.Gateway.Connected(agentID) || t.h.Remote == nil {
		return t.h.Gateway.Call(ctx, agentID, op, params)
	}
	return t.h.Remote.Call(ctx, agentID, op, params)
}

// ConnectorFor builds the connector for a source.
func ConnectorFor(ctx context.Context, st *store.Store, t agentconn.Transport, src *model.Source) (connector.Connector, error) {
	if src.AgentID != "" {
		return agentconn.New(t, src), nil
	}
	conn, err := st.GetConnection(ctx, src.ConnectionID, true)
	if err != nil {
		return nil, fmt.Errorf("load connection: %w", err)
	}
	f, err := connector.Get(conn.Kind)
	if err != nil {
		return nil, err
	}
	return f.New(connector.Source{Connection: conn, Source: src})
}

// Run starts background loops (reaper, membership heartbeat) until ctx is done.
func (h *Hub) Run(ctx context.Context, advertise string) {
	reap := time.NewTicker(10 * time.Second)
	defer reap.Stop()
	beat := time.NewTicker(5 * time.Second)
	defer beat.Stop()
	h.heartbeat(ctx, advertise)
	for {
		select {
		case <-ctx.Done():
			return
		case <-reap.C:
			h.reap()
		case <-beat.C:
			h.heartbeat(ctx, advertise)
		}
	}
}

func (h *Hub) heartbeat(ctx context.Context, advertise string) {
	stats := map[string]any{
		"upstreams":   h.metrics.Upstreams.Load(),
		"subscribers": h.metrics.Subscribers.Load(),
		"agents":      h.Gateway.Count(),
	}
	if err := h.store.HeartbeatHub(ctx, h.ID, advertise, stats); err != nil && ctx.Err() == nil {
		h.log.Warn("hub heartbeat failed", "error", err)
	}
}

// Shutdown stops all upstreams and leaves membership.
func (h *Hub) Shutdown(ctx context.Context) {
	h.mu.Lock()
	h.stopped = true
	ups := make([]*upstream, 0, len(h.ups))
	for _, u := range h.ups {
		ups = append(ups, u)
	}
	h.mu.Unlock()
	for _, u := range ups {
		u.stop("hub shutting down")
	}
	h.Gateway.CloseAll()
	_ = h.store.LeaveHub(ctx, h.ID)
}

// Attach implements Streams for in-process use.
func (h *Hub) Attach(ctx context.Context, req AttachRequest, fn func(Event)) (*AttachResult, func(), error) {
	u, err := h.upstreamFor(req.Source, req.Path)
	if err != nil {
		return nil, nil, err
	}
	res, f := u.attach(req, fn)
	h.metrics.Subscribers.Add(1)
	var once sync.Once
	return res, func() {
		once.Do(func() {
			u.detach(f)
			f.close()
			h.metrics.Subscribers.Add(-1)
		})
	}, nil
}

// AttachRemote returns a snapshot for a remote subscriber and extends the upstream's lease.
func (h *Hub) AttachRemote(req AttachRequest) (*AttachResult, error) {
	u, err := h.upstreamFor(req.Source, req.Path)
	if err != nil {
		return nil, err
	}
	u.mu.Lock()
	u.leaseUntil = time.Now().Add(leaseTTL)
	u.mu.Unlock()
	res, _ := u.attach(req, nil)
	return res, nil
}

// Lease extends leases; returns keys that are not running here (caller must re-attach).
func (h *Hub) Lease(keys []string) []string {
	var missing []string
	until := time.Now().Add(leaseTTL)
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, k := range keys {
		u := h.ups[k]
		if u == nil {
			missing = append(missing, k)
			continue
		}
		u.mu.Lock()
		u.leaseUntil = until
		u.mu.Unlock()
	}
	return missing
}

// StopSource stops upstreams of a deleted/changed source; viewers get a closed event.
func (h *Hub) StopSource(sourceID, reason string) {
	h.mu.Lock()
	var ups []*upstream
	for _, u := range h.ups {
		if u.src.ID == sourceID {
			ups = append(ups, u)
		}
	}
	h.mu.Unlock()
	for _, u := range ups {
		u.stop(reason)
	}
}

func (h *Hub) upstreamFor(src *model.Source, path string) (*upstream, error) {
	key := UpstreamKey(src.ID, path)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stopped {
		return nil, errors.New("hub is shutting down")
	}
	if u := h.ups[key]; u != nil {
		return u, nil
	}
	if h.cfg.MaxUpstreams > 0 && len(h.ups) >= h.cfg.MaxUpstreams {
		return nil, ErrLimit
	}
	u := &upstream{
		h: h, key: key, subject: subjectFor(key), src: src, path: path,
		ring:  newRing(h.cfg.BufferLines, h.cfg.BufferBytes, startSeq()),
		subs:  map[*follower]struct{}{},
		state: StateConnecting, idleSince: time.Now(),
		done: make(chan struct{}),
	}
	ctx, cancel := context.WithCancel(context.Background())
	u.cancel = cancel
	h.ups[key] = u
	h.metrics.Upstreams.Add(1)
	go u.run(ctx)
	return u, nil
}

func (h *Hub) remove(u *upstream) {
	h.mu.Lock()
	if h.ups[u.key] == u {
		delete(h.ups, u.key)
		h.metrics.Upstreams.Add(-1)
	}
	h.mu.Unlock()
}

func (h *Hub) reap() {
	now := time.Now()
	h.mu.Lock()
	var idle []*upstream
	for _, u := range h.ups {
		u.mu.Lock()
		if len(u.subs) == 0 && now.After(u.leaseUntil) && now.Sub(u.idleSince) > h.cfg.IdleTimeout {
			idle = append(idle, u)
		}
		u.mu.Unlock()
	}
	h.mu.Unlock()
	for _, u := range idle {
		h.log.Debug("stopping idle upstream", "key", u.key)
		u.stop("")
	}
}

// startSeq gives each upstream session a starting sequence above any earlier session's
// (millisecond clock × 1000), so resume_from across hub restarts is detected as a gap.
func startSeq() uint64 { return uint64(time.Now().UnixMilli()) * 1000 }

func subjectFor(key string) string {
	sum := sha1.Sum([]byte(key))
	return broker.SourceSubject(hex.EncodeToString(sum[:10]))
}

// SubjectFor exposes the broker subject for an upstream key.
func SubjectFor(key string) string { return subjectFor(key) }

// ---- upstream ----

type upstream struct {
	h       *Hub
	key     string
	subject string
	src     *model.Source
	path    string
	cancel  context.CancelFunc
	done    chan struct{}

	mu         sync.Mutex
	ring       *ring
	warm       bool
	state      string
	message    string
	subs       map[*follower]struct{}
	leaseUntil time.Time
	idleSince  time.Time
	stopped    bool
}

// attach returns the snapshot and, when fn is set, starts a follower right after it, so the
// viewer gets every later line exactly once.
func (u *upstream) attach(req AttachRequest, fn func(Event)) (*AttachResult, *follower) {
	u.mu.Lock()
	defer u.mu.Unlock()
	res := &AttachResult{Key: u.key, NextSeq: u.ring.nextSeq, Warm: u.warm, State: u.state, Message: u.message}
	switch {
	case req.ResumeFrom > 0:
		max := req.History
		if max <= 0 || max > u.h.cfg.BufferLines {
			max = u.h.cfg.BufferLines
		}
		var gap uint64
		res.Lines, res.Seq, gap = u.ring.since(req.ResumeFrom, 0)
		if len(res.Lines) > max {
			gap += uint64(len(res.Lines) - max)
			res.Seq += uint64(len(res.Lines) - max)
			res.Lines = res.Lines[len(res.Lines)-max:]
		}
		res.Gap = gap
	case !req.Live && req.History > 0:
		res.Lines, res.Seq = u.ring.last(req.History)
	default:
		res.Seq = u.ring.nextSeq
	}
	var f *follower
	if fn != nil {
		f = newFollower(u, fn, u.ring.nextSeq)
		u.subs[f] = struct{}{}
	}
	return res, f
}

func (u *upstream) detach(f *follower) {
	u.mu.Lock()
	delete(u.subs, f)
	if len(u.subs) == 0 {
		u.idleSince = time.Now()
	}
	u.mu.Unlock()
}

func (u *upstream) stop(reason string) {
	u.mu.Lock()
	if u.stopped {
		u.mu.Unlock()
		return
	}
	u.stopped = true
	u.mu.Unlock()
	u.cancel()
	if reason != "" {
		u.fanout(Event{Type: EvClosed, Reason: reason})
	}
	u.h.remove(u)
}

func (u *upstream) run(ctx context.Context) {
	defer close(u.done)
	log := u.h.log.With("source", u.src.Name, "key", u.key)
	mode := connector.TailRecent
	backoff := time.Second
	for {
		started := time.Now()
		c, err := ConnectorFor(ctx, u.h.store, u.h.Transport(), u.src)
		if err == nil {
			err = c.Tail(ctx, connector.TailOptions{Mode: mode, HistoryLines: upstreamHistory, Path: u.path}, u)
			_ = c.Close()
		}
		if ctx.Err() != nil {
			return
		}
		u.mu.Lock()
		warm := u.warm
		u.mu.Unlock()
		if !warm {
			u.HistoryEnd() // don't leave viewers waiting for history that will never come
		}
		msg := "the log stream ended; reconnecting"
		state := StateReconnecting
		if err != nil {
			msg = err.Error()
			if errors.Is(err, agentconn.ErrOffline) {
				msg = "the agent is offline; waiting for it to reconnect"
			}
			state = StateError
			log.Warn("tail failed", "error", err)
			telemetry.HubUpstreamErrors.WithLabelValues(string(u.src.Kind)).Inc()
		}
		u.Status(state, msg)
		u.h.metrics.TailRestarts.Add(1)
		mode = connector.TailLive // history is already in the ring
		if time.Since(started) > time.Minute {
			backoff = time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, 30*time.Second)
	}
}

// Lines implements connector.Emitter.
func (u *upstream) Lines(lines []connector.Line) {
	if len(lines) == 0 {
		return
	}
	var n uint64
	for _, l := range lines {
		n += uint64(len(l.Text))
	}
	u.h.metrics.LinesIn.Add(uint64(len(lines)))
	u.h.metrics.BytesIn.Add(n)
	u.mu.Lock()
	first := u.ring.append(lines)
	becameLive := u.warm && u.state != StateLive
	if becameLive {
		u.state, u.message = StateLive, ""
	}
	u.mu.Unlock()
	if becameLive {
		u.fanout(Event{Type: EvStatus, State: StateLive})
	}
	u.fanout(Event{Type: EvLines, Seq: first, Lines: lines})
}

// HistoryEnd implements connector.Emitter.
func (u *upstream) HistoryEnd() {
	u.mu.Lock()
	if u.warm {
		u.mu.Unlock()
		return
	}
	u.warm = true
	u.state, u.message = StateLive, ""
	u.mu.Unlock()
	u.fanout(Event{Type: EvHistoryEnd})
	u.fanout(Event{Type: EvStatus, State: StateLive})
}

// Status implements connector.Emitter.
func (u *upstream) Status(state, message string) {
	u.mu.Lock()
	u.state, u.message = state, message
	u.mu.Unlock()
	u.fanout(Event{Type: EvStatus, State: state, Message: message})
}

// fanout tells local followers about ev (lines: wake them to read the ring; others: queue at
// the current ring position) and publishes it for api replicas.
func (u *upstream) fanout(ev Event) {
	ev.Key = u.key
	u.mu.Lock()
	at := u.ring.nextSeq
	subs := make([]*follower, 0, len(u.subs))
	for f := range u.subs {
		subs = append(subs, f)
	}
	u.mu.Unlock()
	for _, f := range subs {
		if ev.Type == EvLines {
			f.poke()
		} else {
			f.control(at, ev)
		}
	}
	if u.h.publish {
		u.publish(ev)
	}
}

// publish sends ev to the broker, splitting line batches that exceed the payload limit.
func (u *upstream) publish(ev Event) {
	data, err := json.Marshal(ev)
	if err != nil {
		return
	}
	if len(data) > u.h.maxPayload && ev.Type == EvLines && len(ev.Lines) > 1 {
		half := len(ev.Lines) / 2
		u.publish(Event{Type: EvLines, Key: ev.Key, Seq: ev.Seq, Lines: ev.Lines[:half]})
		u.publish(Event{Type: EvLines, Key: ev.Key, Seq: ev.Seq + uint64(half), Lines: ev.Lines[half:]})
		return
	}
	if len(data) > u.h.maxPayload {
		// A single gigantic line: truncate the text.
		l := ev.Lines[0]
		l.Text = l.Text[:min(len(l.Text), u.h.maxPayload/2)] + " …[truncated]"
		ev.Lines = []connector.Line{l}
		data, _ = json.Marshal(ev)
	}
	if err := u.h.broker.Publish(u.subject, data); err != nil {
		u.h.log.Debug("publish failed", "error", err)
	}
}
