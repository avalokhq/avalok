package api

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/avalokhq/avalok/internal/connector"
	"github.com/avalokhq/avalok/internal/hub"
	"github.com/avalokhq/avalok/internal/model"
	"github.com/avalokhq/avalok/internal/store"
	"github.com/avalokhq/avalok/internal/telemetry"
)

// Live-tail WebSocket. Protocol: docs/design/v2-api.md ("Live tail WebSocket").

const (
	wsPingEvery    = 20 * time.Second
	wsIdleTimeout  = 60 * time.Second
	wsRecheckEvery = 30 * time.Second
	wsWriteTimeout = 10 * time.Second
	wsOutBuffer    = 1024
	wsMaxHistory   = 5000
)

// ---- registry ----

// streamRegistry tracks this replica's sockets for limits, access re-checks and draining.
type streamRegistry struct {
	mu       sync.Mutex
	conns    map[*wsConn]struct{}
	perUser  map[string]int
	subsUser map[string]int
	draining bool
}

func newStreamRegistry() *streamRegistry {
	return &streamRegistry{conns: map[*wsConn]struct{}{}, perUser: map[string]int{}, subsUser: map[string]int{}}
}

func (g *streamRegistry) add(c *wsConn, limit int) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.draining {
		return newErr(http.StatusServiceUnavailable, "unavailable", "This replica is shutting down; reconnect in a moment.")
	}
	if limit > 0 && g.perUser[c.userID] >= limit {
		return newErr(http.StatusTooManyRequests, "rate_limited", "You have too many live-tail tabs open.").
			withHint("Close some Avalok tabs, or ask an administrator to raise limits.websockets_per_user.")
	}
	g.conns[c] = struct{}{}
	g.perUser[c.userID]++
	telemetry.WSClients.Inc()
	return nil
}

func (g *streamRegistry) remove(c *wsConn) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.conns[c]; !ok {
		return
	}
	delete(g.conns, c)
	if g.perUser[c.userID]--; g.perUser[c.userID] <= 0 {
		delete(g.perUser, c.userID)
	}
	telemetry.WSClients.Dec()
}

// takeSub reserves one subscription slot for user.
func (g *streamRegistry) takeSub(user string, limit int) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if limit > 0 && g.subsUser[user] >= limit {
		return false
	}
	g.subsUser[user]++
	telemetry.WSSubscriptions.Inc()
	return true
}

func (g *streamRegistry) releaseSub(user string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.subsUser[user]--; g.subsUser[user] <= 0 {
		delete(g.subsUser, user)
	}
	telemetry.WSSubscriptions.Dec()
}

func (g *streamRegistry) snapshot() []*wsConn {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := make([]*wsConn, 0, len(g.conns))
	for c := range g.conns {
		out = append(out, c)
	}
	return out
}

func (g *streamRegistry) count() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.conns)
}

// recheckAll asks every socket to re-verify access (policies or users changed).
func (g *streamRegistry) recheckAll() {
	for _, c := range g.snapshot() {
		select {
		case c.recheck <- struct{}{}:
		default:
		}
	}
}

// drain tells every client to reconnect (to another replica) after a random delay, spreading
// the reconnect storm, then closes the sockets.
func (g *streamRegistry) drain() {
	g.mu.Lock()
	g.draining = true
	g.mu.Unlock()
	conns := g.snapshot()
	for _, c := range conns {
		c.sendFrame(frame{Type: "reconnect", AfterMS: 500 + rand.IntN(4500)}, true)
	}
	if len(conns) == 0 {
		return
	}
	time.Sleep(time.Second) // let the writers flush the reconnect frames
	for _, c := range conns {
		c.close(websocket.StatusGoingAway, "server restarting")
	}
}

// ---- frames ----

type frame struct {
	Type    string           `json:"type"`
	Sub     string           `json:"sub,omitempty"`
	Source  *frameSource     `json:"source,omitempty"`
	Seq     uint64           `json:"seq,omitempty"`
	Lines   []connector.Line `json:"lines,omitempty"`
	State   string           `json:"state,omitempty"`
	Message string           `json:"message,omitempty"`
	Count   uint64           `json:"count,omitempty"`
	Reason  string           `json:"reason,omitempty"`
	Code    string           `json:"code,omitempty"`
	AfterMS int              `json:"after_ms,omitempty"`
}

type frameSource struct {
	ID   string           `json:"id"`
	Name string           `json:"name"`
	Kind model.SourceKind `json:"kind"`
}

type clientMsg struct {
	Op         string `json:"op"`
	Sub        string `json:"sub"`
	SourceID   string `json:"source_id"`
	Mode       string `json:"mode"`
	History    *int   `json:"history"`
	Path       string `json:"path"`
	ResumeFrom uint64 `json:"resume_from"`
}

// ---- connection ----

type wsConn struct {
	s      *Server
	ws     *websocket.Conn
	r      *http.Request
	userID string
	ctx    context.Context
	cancel context.CancelFunc

	out     chan []byte
	recheck chan struct{}

	mu       sync.Mutex
	rc       *reqCtx
	subs     map[string]*wsSub
	lastSeen atomic.Int64
	closed   atomic.Bool
}

// wsSub is one subscription. Its hub attachment delivers events on a goroutine of its own, so
// a slow browser is handled by waiting (backpressure) rather than dropping lines: the hub keeps
// this viewer's place in its ring buffer and only reports a gap if the viewer falls further
// behind than the ring holds.
type wsSub struct {
	id       string
	source   *model.Source
	path     string
	ctx      context.Context
	cancel   context.CancelFunc
	detach   func()
	released atomic.Bool
	// ready is closed once the snapshot is sent; live events wait for it.
	ready chan struct{}

	mu      sync.Mutex
	nextSeq uint64 // next expected seq; 0 = accept whatever comes next
	sentEnd bool
}

func (s *Server) stream(w http.ResponseWriter, r *http.Request, rc *reqCtx) error {
	opts := &websocket.AcceptOptions{CompressionMode: websocket.CompressionNoContextTakeover}
	if pub := s.Auth.PublicURL(); pub != nil {
		opts.OriginPatterns = []string{pub.Host}
	}
	if fh := r.Header.Get("X-Forwarded-Host"); fh != "" && s.isTrusted(remoteIP(r)) {
		opts.OriginPatterns = append(opts.OriginPatterns, fh)
	}
	c := &wsConn{s: s, r: r, rc: rc, userID: rc.P.User.ID, out: make(chan []byte, wsOutBuffer),
		recheck: make(chan struct{}, 1), subs: map[string]*wsSub{}}
	// The request context ends when the handler returns; the socket lives on its own.
	c.ctx, c.cancel = context.WithCancel(context.WithoutCancel(r.Context()))
	if err := s.streams.add(c, s.cfg.Limits.WebSocketsPerUser); err != nil {
		return err
	}
	ws, err := websocket.Accept(w, r, opts)
	if err != nil {
		s.streams.remove(c)
		c.cancel()
		// Accept has already written the HTTP error (e.g. bad Origin).
		s.Log.Debug("websocket upgrade failed", "error", err, "ip", rc.IP)
		return nil
	}
	ws.SetReadLimit(64 << 10)
	c.ws = ws
	c.lastSeen.Store(time.Now().UnixNano())
	defer s.streams.remove(c)
	go c.writeLoop()
	go c.keepalive()
	c.readLoop()
	return nil
}

func (c *wsConn) close(code websocket.StatusCode, reason string) {
	if c.closed.Swap(true) {
		return
	}
	c.cancel()
	if c.ws != nil {
		_ = c.ws.Close(code, reason)
	}
}

// sendWait queues a frame, waiting as long as it takes for room (the writer closes the socket
// if the browser stops reading, which ends ctx). Used for everything a subscription delivers.
func (c *wsConn) sendWait(ctx context.Context, f frame) bool {
	b, err := json.Marshal(f)
	if err != nil || c.closed.Load() {
		return false
	}
	select {
	case c.out <- b:
		return true
	case <-ctx.Done():
		return false
	}
}

// sendFrame queues a frame. Control frames (force) wait briefly instead of being dropped.
func (c *wsConn) sendFrame(f frame, force bool) bool {
	b, err := json.Marshal(f)
	if err != nil {
		return false
	}
	return c.send(b, force)
}

func (c *wsConn) send(b []byte, force bool) bool {
	if c.closed.Load() {
		return false
	}
	select {
	case c.out <- b:
		return true
	default:
	}
	if !force {
		return false
	}
	t := time.NewTimer(2 * time.Second)
	defer t.Stop()
	select {
	case c.out <- b:
		return true
	case <-t.C:
		return false
	case <-c.ctx.Done():
		return false
	}
}

func (c *wsConn) writeLoop() {
	for {
		select {
		case <-c.ctx.Done():
			return
		case b := <-c.out:
			ctx, cancel := context.WithTimeout(c.ctx, wsWriteTimeout)
			err := c.ws.Write(ctx, websocket.MessageText, b)
			cancel()
			if err != nil {
				c.close(websocket.StatusPolicyViolation, "write timeout")
				return
			}
		}
	}
}

func (c *wsConn) keepalive() {
	ping := time.NewTicker(wsPingEvery)
	check := time.NewTicker(wsRecheckEvery)
	defer ping.Stop()
	defer check.Stop()
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-ping.C:
			go func() {
				ctx, cancel := context.WithTimeout(c.ctx, wsPingEvery)
				defer cancel()
				if c.ws.Ping(ctx) == nil {
					c.lastSeen.Store(time.Now().UnixNano())
				}
			}()
			if time.Since(time.Unix(0, c.lastSeen.Load())) > wsIdleTimeout {
				c.close(websocket.StatusPolicyViolation, "idle timeout")
				return
			}
		case <-check.C:
			c.recheckAccess()
		case <-c.recheck:
			c.recheckAccess()
		}
	}
}

func (c *wsConn) readLoop() {
	defer func() {
		c.close(websocket.StatusNormalClosure, "")
		c.mu.Lock()
		subs := c.subs
		c.subs = map[string]*wsSub{}
		c.mu.Unlock()
		for _, sub := range subs {
			c.stopSub(sub)
		}
	}()
	for {
		_, data, err := c.ws.Read(c.ctx)
		if err != nil {
			return
		}
		c.lastSeen.Store(time.Now().UnixNano())
		var m clientMsg
		if err := json.Unmarshal(data, &m); err != nil {
			c.sendFrame(frame{Type: "error", Code: "bad_request", Message: "Messages must be JSON objects with an \"op\" field."}, true)
			continue
		}
		switch m.Op {
		case "ping":
			c.sendFrame(frame{Type: "pong"}, true)
		case "subscribe":
			c.subscribe(m)
		case "unsubscribe":
			c.mu.Lock()
			sub := c.subs[m.Sub]
			delete(c.subs, m.Sub)
			c.mu.Unlock()
			if sub != nil {
				c.stopSub(sub)
				c.sendFrame(frame{Type: "closed", Sub: m.Sub, Reason: "unsubscribed"}, true)
			}
		default:
			c.sendFrame(frame{Type: "error", Sub: m.Sub, Code: "bad_request", Message: "Unknown op \"" + m.Op + "\"."}, true)
		}
	}
}

func (c *wsConn) subError(sub, code, msg string) {
	c.sendFrame(frame{Type: "error", Sub: sub, Code: code, Message: msg}, true)
}

func (c *wsConn) subscribe(m clientMsg) {
	if m.Sub == "" || len(m.Sub) > 64 {
		c.subError(m.Sub, "bad_request", "Each subscription needs a \"sub\" id of 1-64 characters.")
		return
	}
	c.mu.Lock()
	old := c.subs[m.Sub]
	delete(c.subs, m.Sub)
	rc := c.rc
	c.mu.Unlock()
	if old != nil {
		c.stopSub(old)
	}

	ctx, cancel := context.WithTimeout(c.ctx, 15*time.Second)
	src, err := c.s.sourceFor(ctx, rc, m.SourceID, model.RoleViewer)
	cancel()
	if err != nil {
		var ae *apiError
		if errors.As(err, &ae) && ae.Status == http.StatusNotFound {
			c.subError(m.Sub, "not_found", "That source does not exist or you do not have access to it.")
		} else if errors.As(err, &ae) && ae.Status == http.StatusForbidden {
			c.subError(m.Sub, "forbidden", ae.Detail)
		} else {
			c.subError(m.Sub, "upstream_error", "Could not load the source; try again.")
		}
		return
	}
	if !c.s.streams.takeSub(c.userID, c.s.cfg.Limits.StreamsPerUser) {
		c.subError(m.Sub, "limit", "You are watching too many streams at once. Close some tabs or panes and try again.")
		return
	}

	live := m.Mode == "live"
	history := 0
	if !live {
		history = c.s.loadSettings(c.ctx).DefaultTailLines
		if m.History != nil {
			history = *m.History
		}
		history = max(0, min(history, wsMaxHistory))
	}
	subCtx, subCancel := context.WithCancel(c.ctx)
	sub := &wsSub{id: m.Sub, source: src, path: strings.TrimSpace(m.Path), ctx: subCtx, cancel: subCancel, ready: make(chan struct{})}
	c.mu.Lock()
	c.subs[m.Sub] = sub
	c.mu.Unlock()

	c.sendFrame(frame{Type: "subscribed", Sub: m.Sub, Source: &frameSource{ID: src.ID, Name: src.Name, Kind: src.Kind}}, true)
	if c.s.Audit != nil {
		c.s.Audit.Record(model.AuditEvent{ActorID: c.userID, ActorEmail: rc.P.User.Email, Action: model.AuditStreamOpen,
			TargetType: "source", TargetID: src.ID, TargetName: src.Name, IP: rc.IP, Outcome: "success",
			Details: map[string]any{"mode": firstNonEmpty(m.Mode, "tail"), "path": sub.path}})
	}

	go func() {
		res, detach, err := c.s.Fabric.Attach(subCtx, hub.AttachRequest{Source: src, Path: sub.path, Live: live,
			History: history, ResumeFrom: m.ResumeFrom}, func(ev hub.Event) { c.onEvent(sub, ev) })
		if err != nil {
			c.mu.Lock()
			if c.subs[m.Sub] == sub {
				delete(c.subs, m.Sub)
			}
			c.mu.Unlock()
			c.stopSub(sub)
			if subCtx.Err() == nil {
				code := "upstream_error"
				if errors.Is(err, hub.ErrLimit) {
					code = "limit"
				}
				c.subError(m.Sub, code, err.Error())
			}
			return
		}
		sub.mu.Lock()
		sub.detach = detach
		stopped := subCtx.Err() != nil
		sub.mu.Unlock()
		if stopped {
			detach()
			return
		}
		c.deliverSnapshot(sub, res, live)
	}()
}

// deliverSnapshot sends the attach snapshot, then lets live events through.
func (c *wsConn) deliverSnapshot(sub *wsSub, res *hub.AttachResult, live bool) {
	ctx := sub.ctx
	if res.Gap > 0 {
		c.sendWait(ctx, frame{Type: "skipped", Sub: sub.id, Count: res.Gap, Reason: "resume_gap"})
	}
	if len(res.Lines) > 0 {
		c.sendWait(ctx, frame{Type: "lines", Sub: sub.id, Seq: res.Seq, Lines: res.Lines})
	}
	if res.State != "" {
		c.sendWait(ctx, frame{Type: "status", Sub: sub.id, State: res.State, Message: res.Message})
	}
	sub.mu.Lock()
	sub.nextSeq = res.NextSeq
	if live || res.Warm {
		sub.sentEnd = true
		c.sendWait(ctx, frame{Type: "history_end", Sub: sub.id})
	}
	sub.mu.Unlock()
	close(sub.ready)
}

// onEvent runs on the attachment's delivery goroutine. Blocking here only holds up this
// subscription; the hub keeps its place.
func (c *wsConn) onEvent(sub *wsSub, ev hub.Event) {
	select {
	case <-sub.ready:
	case <-sub.ctx.Done():
		return
	}
	sub.mu.Lock()
	defer sub.mu.Unlock()
	c.forward(sub, ev)
}

// forward converts a hub event to frames. Called with sub.mu held.
func (c *wsConn) forward(sub *wsSub, ev hub.Event) {
	ctx := sub.ctx
	switch ev.Type {
	case hub.EvLines:
		lines, seq := ev.Lines, ev.Seq
		if seq < sub.nextSeq { // already covered by the snapshot
			skip := sub.nextSeq - seq
			if skip >= uint64(len(lines)) {
				return
			}
			lines, seq = lines[skip:], sub.nextSeq
		}
		if sub.nextSeq > 0 && seq > sub.nextSeq {
			// The hub reports gaps itself, so this should not happen; never hide one if it does.
			gap := seq - sub.nextSeq
			telemetry.WSDroppedLines.Add(float64(gap))
			c.sendWait(ctx, frame{Type: "skipped", Sub: sub.id, Count: gap, Reason: hub.ReasonTooFarBehind})
		}
		sub.nextSeq = seq + uint64(len(lines))
		c.sendWait(ctx, frame{Type: "lines", Sub: sub.id, Seq: seq, Lines: lines})
	case hub.EvHistoryEnd:
		if !sub.sentEnd {
			sub.sentEnd = true
			c.sendWait(ctx, frame{Type: "history_end", Sub: sub.id})
		}
	case hub.EvStatus:
		c.sendWait(ctx, frame{Type: "status", Sub: sub.id, State: ev.State, Message: ev.Message})
	case hub.EvSkipped:
		reason := firstNonEmpty(ev.Reason, hub.ReasonTooFarBehind)
		if reason == hub.ReasonTooFarBehind {
			telemetry.WSDroppedLines.Add(float64(ev.Count))
			sub.nextSeq += ev.Count // the next line follows the gap
		} else if sub.nextSeq > 0 {
			sub.nextSeq = 0 // resumed on another hub: lines are numbered afresh, take the next as is
		}
		c.sendWait(ctx, frame{Type: "skipped", Sub: sub.id, Count: ev.Count, Reason: reason})
	case hub.EvClosed:
		c.sendWait(ctx, frame{Type: "closed", Sub: sub.id, Reason: firstNonEmpty(ev.Reason, "source_deleted")})
		go c.dropSub(sub)
	}
}

// dropSub removes sub (if still current) and stops it.
func (c *wsConn) dropSub(sub *wsSub) {
	c.mu.Lock()
	if c.subs[sub.id] == sub {
		delete(c.subs, sub.id)
	}
	c.mu.Unlock()
	c.stopSub(sub)
}

func (c *wsConn) stopSub(sub *wsSub) {
	sub.cancel()
	sub.mu.Lock()
	detach := sub.detach
	sub.detach = nil
	sub.mu.Unlock()
	if detach != nil {
		detach()
	}
	if !sub.released.Swap(true) {
		c.s.streams.releaseSub(c.userID)
	}
}

// recheckAccess re-verifies the credential and every subscription's source access.
func (c *wsConn) recheckAccess() {
	ctx, cancel := context.WithTimeout(c.ctx, 15*time.Second)
	defer cancel()
	c.mu.Lock()
	rc := c.rc
	c.mu.Unlock()

	sessID, tokID := "", ""
	if rc.P.Session != nil {
		sessID = rc.P.Session.ID
	}
	if rc.P.Token != nil {
		tokID = rc.P.Token.ID
	}
	alive, err := c.s.Store.CredentialAlive(ctx, sessID, tokID)
	if err != nil {
		return // database hiccup: keep streaming, retry next tick
	}
	if !alive {
		c.revokeAll()
		c.close(websocket.StatusPolicyViolation, "signed out")
		return
	}
	user, err := c.s.Store.GetUser(ctx, c.userID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			c.revokeAll()
			c.close(websocket.StatusPolicyViolation, "signed out")
		}
		return
	}
	sub, err := c.s.subjectFor(ctx, user)
	if err != nil {
		return
	}
	nrc := &reqCtx{P: rc.P, Sub: sub, IP: rc.IP}
	c.mu.Lock()
	c.rc = nrc
	subs := make([]*wsSub, 0, len(c.subs))
	for _, s := range c.subs {
		subs = append(subs, s)
	}
	c.mu.Unlock()

	for _, s := range subs {
		src, err := c.s.Store.GetSource(ctx, s.source.ID)
		reason := ""
		switch {
		case errors.Is(err, store.ErrNotFound):
			reason = "source_deleted"
		case err != nil:
			continue
		case sub.RoleFor(src.EffectiveLabels) == "":
			reason = "access_revoked"
		}
		if reason != "" {
			c.sendFrame(frame{Type: "closed", Sub: s.id, Reason: reason}, true)
			c.dropSub(s)
		}
	}
}

func (c *wsConn) revokeAll() {
	c.mu.Lock()
	subs := c.subs
	c.subs = map[string]*wsSub{}
	c.mu.Unlock()
	for _, s := range subs {
		c.sendFrame(frame{Type: "closed", Sub: s.id, Reason: "access_revoked"}, true)
		c.stopSub(s)
	}
	time.Sleep(200 * time.Millisecond) // give the writer a chance to flush
}
