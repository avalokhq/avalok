package hub

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/avalokhq/avalok/internal/agentproto"
	"github.com/avalokhq/avalok/internal/connector/agentconn"
	"github.com/avalokhq/avalok/internal/model"
	"github.com/avalokhq/avalok/internal/netutil"
	"github.com/avalokhq/avalok/internal/secrets"
	"github.com/avalokhq/avalok/internal/store"
)

// Gateway terminates agent WebSockets and multiplexes requests over them. It implements
// agentconn.Transport for agents connected to this hub.
type Gateway struct {
	hubID string
	store *store.Store
	log   *slog.Logger
	// Audit records security events (enroll, connect refused). May be nil.
	Audit func(ctx context.Context, e model.AuditEvent)

	mu    sync.RWMutex
	conns map[string]*agentConn

	enrollLimiter *ipLimiter
	proxies       netutil.Proxies
}

// NewGateway creates a gateway.
func NewGateway(hubID string, st *store.Store, log *slog.Logger) *Gateway {
	return &Gateway{hubID: hubID, store: st, log: log.With("component", "agent-gateway"), conns: map[string]*agentConn{}, enrollLimiter: newIPLimiter(20, time.Minute)}
}

// Connected reports whether agentID is connected to this hub.
func (g *Gateway) Connected(agentID string) bool {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.conns[agentID] != nil
}

// Count returns the number of connected agents.
func (g *Gateway) Count() int {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return len(g.conns)
}

// Disconnect closes an agent's socket (revocation).
func (g *Gateway) Disconnect(agentID, reason string) {
	g.mu.RLock()
	c := g.conns[agentID]
	g.mu.RUnlock()
	if c != nil {
		c.ws.Close(websocket.StatusPolicyViolation, reason)
	}
}

// CloseAll closes every agent connection (shutdown). Agents reconnect to another hub.
func (g *Gateway) CloseAll() {
	g.mu.RLock()
	conns := make([]*agentConn, 0, len(g.conns))
	for _, c := range g.conns {
		conns = append(conns, c)
	}
	g.mu.RUnlock()
	for _, c := range conns {
		c.ws.Close(websocket.StatusServiceRestart, "hub shutting down")
	}
}

// ---- enrollment ----

// ServeEnroll handles POST /agent/v1/enroll.
func (g *Gateway) ServeEnroll(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	ip := g.proxies.ClientIP(r)
	if !g.enrollLimiter.allow(ip) {
		writeJSONError(w, http.StatusTooManyRequests, "rate_limited", "too many enrollment attempts; wait a minute and retry")
		return
	}
	var req agentproto.EnrollRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "bad_request", "invalid enrollment request: "+err.Error())
		return
	}
	if req.Token == "" {
		writeJSONError(w, http.StatusBadRequest, "bad_request", "enrollment token is missing (set AVALOK_AGENT_TOKEN)")
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = req.Hostname
	}
	if name == "" {
		name = "agent"
	}
	mode := req.Mode
	if mode != "cluster" {
		mode = "vm"
	}
	a := &model.Agent{Name: name, Mode: mode, Hostname: req.Hostname, OS: req.OS, Arch: req.Arch, Version: req.Version, Labels: model.Labels(req.Labels).WithoutReserved(), Facts: req.Facts}
	secret := secrets.RandomToken("", 32)
	err := g.store.EnrollAgent(r.Context(), secrets.HashToken(req.Token), a, secrets.HashToken(secret))
	if errors.Is(err, store.ErrNotFound) {
		g.audit(r.Context(), model.AuditEvent{Action: model.AuditAgentEnroll, TargetName: name, IP: ip, Outcome: "denied",
			Details: map[string]any{"reason": "invalid, expired or used-up token"}})
		writeJSONError(w, http.StatusUnauthorized, "invalid_token", "the enrollment token is invalid, expired or has no uses left; create a new one under Fleet → Agents → Enroll agents")
		return
	}
	if errors.Is(err, store.ErrAgentRevoked) {
		g.audit(r.Context(), model.AuditEvent{Action: model.AuditAgentEnroll, TargetName: name, IP: ip, Outcome: "denied",
			Details: map[string]any{"reason": "the agent on this machine was revoked", "hostname": req.Hostname}})
		writeJSONError(w, http.StatusForbidden, "revoked", "the agent on this machine was revoked in Avalok; delete the revoked agent under Fleet → Agents, or use a new enrollment token, to enroll it again")
		return
	}
	if err != nil {
		g.log.Error("enroll failed", "error", err)
		writeJSONError(w, http.StatusInternalServerError, "internal", "enrollment failed; see the server logs")
		return
	}
	g.audit(r.Context(), model.AuditEvent{Action: model.AuditAgentEnroll, TargetType: "agent", TargetID: a.ID, TargetName: a.Name, IP: ip, Outcome: "success"})
	g.log.Info("agent enrolled", "agent", a.Name, "id", a.ID, "mode", a.Mode)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(agentproto.EnrollResponse{AgentID: a.ID, Secret: secret})
}

// ---- connect ----

// ServeConnect handles GET /agent/v1/connect (WebSocket upgrade).
func (g *Gateway) ServeConnect(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, secret, ok := parseAgentAuth(r.Header.Get("Authorization"))
	if !ok {
		writeJSONError(w, http.StatusUnauthorized, "unauthorized", "missing agent credentials")
		return
	}
	a, hash, err := g.store.AgentAuth(ctx, id)
	if err != nil || subtle.ConstantTimeCompare([]byte(hash), []byte(secrets.HashToken(secret))) != 1 {
		writeJSONError(w, http.StatusUnauthorized, "unauthorized", "unknown agent or wrong secret; re-enroll the agent with a new token")
		return
	}
	if a.Revoked {
		// 403, not 401: the agent must not try to enroll itself again.
		writeJSONError(w, http.StatusForbidden, "revoked", "this agent was revoked in Avalok; delete it under Fleet → Agents, then enroll again with a new token to reconnect")
		return
	}
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionContextTakeover})
	if err != nil {
		return
	}
	ws.SetReadLimit(agentproto.MaxFrameBytes)
	c := &agentConn{g: g, id: a.ID, name: a.Name, ws: ws, pending: map[string]*agentStream{}}
	c.serve(ctx, a)
}

func parseAgentAuth(h string) (id, secret string, ok bool) {
	tok, found := strings.CutPrefix(h, "Bearer ")
	if !found {
		return "", "", false
	}
	return strings.Cut(strings.TrimSpace(tok), ".")
}

// agentConn is one connected agent.
type agentConn struct {
	g    *Gateway
	id   string
	name string
	ws   *websocket.Conn

	mu      sync.Mutex
	pending map[string]*agentStream
	nextID  atomic.Uint64
	closed  bool
}

func (c *agentConn) serve(ctx context.Context, a *model.Agent) {
	log := c.g.log.With("agent", a.Name, "id", a.ID)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	// Hello must come first.
	helloCtx, hcancel := context.WithTimeout(ctx, 15*time.Second)
	var first agentproto.Frame
	err := c.read(helloCtx, &first)
	hcancel()
	if err != nil || first.Type != agentproto.TypeHello {
		c.ws.Close(websocket.StatusPolicyViolation, "expected hello")
		return
	}
	var hello agentproto.Hello
	if err := json.Unmarshal(first.Data, &hello); err != nil {
		c.ws.Close(websocket.StatusPolicyViolation, "invalid hello")
		return
	}
	if hello.Protocol != agentproto.Version {
		msg := fmt.Sprintf("agent protocol %d is not supported by this server (protocol %d); upgrade the agent", hello.Protocol, agentproto.Version)
		_ = c.g.store.SetAgentStatus(ctx, a.ID, model.Status{Health: model.HealthDown, Message: msg})
		c.ws.Close(websocket.StatusPolicyViolation, "protocol version mismatch")
		return
	}
	a.Hostname, a.OS, a.Arch, a.Version, a.Facts, a.Allowed, a.Mode = hello.Hostname, hello.OS, hello.Arch, hello.Version, hello.Facts, hello.Allowed, hello.Mode
	if a.Mode != "cluster" {
		a.Mode = "vm"
	}
	if err := c.g.store.AgentHello(ctx, a, c.g.hubID); err != nil {
		log.Error("record agent hello", "error", err)
	}
	c.g.register(c)
	defer func() {
		c.g.unregister(c)
		c.failAll(agentconn.ErrOffline)
		dctx, dcancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = c.g.store.AgentDisconnected(dctx, a.ID, c.g.hubID)
		dcancel()
		log.Info("agent disconnected")
	}()
	log.Info("agent connected", "version", hello.Version, "mode", a.Mode, "hostname", hello.Hostname)
	c.syncSources(ctx, log, hello.Sources)

	// Source lists from the agent are applied at most every sourceSyncInterval, newest wins,
	// so a misbehaving agent can't keep the database busy.
	syncs := make(chan []agentproto.DeclaredSource, 1)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case srcs := <-syncs:
				c.syncSources(ctx, log, srcs)
				if !sleepCtx(ctx, sourceSyncInterval) {
					return
				}
			}
		}
	}()

	go c.pingLoop(ctx, log)
	for {
		var f agentproto.Frame
		if err := c.read(ctx, &f); err != nil {
			return
		}
		switch f.Type {
		case agentproto.TypePong:
			_ = c.g.store.AgentSeen(ctx, c.id)
		case agentproto.TypeSources:
			var srcs []agentproto.DeclaredSource
			if json.Unmarshal(f.Data, &srcs) == nil {
				select { // drop a list not applied yet; this one replaces it
				case <-syncs:
				default:
				}
				syncs <- srcs
			}
		default:
			c.dispatch(ctx, &f)
		}
	}
}

func (c *agentConn) read(ctx context.Context, f *agentproto.Frame) error {
	_, data, err := c.ws.Read(ctx)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, f)
}

func (c *agentConn) write(ctx context.Context, f *agentproto.Frame) error {
	data, err := json.Marshal(f)
	if err != nil {
		return err
	}
	wctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return c.ws.Write(wctx, websocket.MessageText, data)
}

func (c *agentConn) pingLoop(ctx context.Context, log *slog.Logger) {
	t := time.NewTicker(agentproto.PingInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := c.write(ctx, &agentproto.Frame{ID: "ping", Op: agentproto.OpPing}); err != nil {
				log.Debug("agent ping failed", "error", err)
				c.ws.Close(websocket.StatusGoingAway, "ping failed")
				return
			}
		}
	}
}

// sourceSyncInterval is the shortest time between two source lists applied for one agent.
const sourceSyncInterval = 5 * time.Second

// maxDeclaredSources caps the sources one agent may declare in its local config.
const maxDeclaredSources = 1000

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// syncSources registers sources declared in the agent's local config.
func (c *agentConn) syncSources(ctx context.Context, log *slog.Logger, decl []agentproto.DeclaredSource) {
	if len(decl) > maxDeclaredSources {
		log.Warn("agent declared too many sources; only the first ones are registered", "declared", len(decl), "max", maxDeclaredSources)
		decl = decl[:maxDeclaredSources]
	}
	items := make([]model.Source, 0, len(decl))
	for _, d := range decl {
		if d.Name == "" || d.Kind == "" {
			continue
		}
		src := model.Source{Name: d.Name, Kind: model.SourceKind(d.Kind), AgentID: c.id, Config: d.Config, Labels: model.Labels(d.Labels).WithoutReserved(),
			DiscoveryKey: "agent:" + d.Kind + ":" + d.Name}
		if d.Service != "" {
			sv, err := c.g.store.EnsureService(ctx, d.Service, nil, model.OriginDiscovered)
			switch {
			case err != nil:
				log.Warn("create service for declared source", "service", d.Service, "error", err)
			case sv.Origin != model.OriginDiscovered:
				// Agents may only join services created by discovery, never ones made by hand:
				// otherwise an agent could add its logs to them, or empty and remove them.
				log.Warn("declared source not added to service: the service was created by hand", "service", d.Service)
			default:
				src.ServiceID = sv.ID
			}
		}
		items = append(items, src)
	}
	res, err := c.g.store.ReconcileDiscovered(ctx, "agent_id", c.id, items)
	if err != nil {
		log.Warn("register declared sources", "error", err)
		return
	}
	if res.Created+res.Updated+res.Deleted > 0 {
		log.Info("agent sources synced", "created", res.Created, "updated", res.Updated, "deleted", res.Deleted)
	}
	if len(res.RemovedServices) > 0 {
		for _, sv := range res.RemovedServices {
			log.Info("removed automatically", "kind", sv.Kind, "name", sv.Name, "reason", sv.Reason(""))
		}
		if err := c.g.store.InsertAudit(ctx, store.RemovalEvents(res.RemovedServices, "")); err != nil {
			log.Warn("record automatic removals in the audit log", "error", err)
		}
	}
}

func (c *agentConn) dispatch(ctx context.Context, f *agentproto.Frame) {
	c.mu.Lock()
	s := c.pending[f.ID]
	c.mu.Unlock()
	if s == nil {
		return // late frame for a cancelled request
	}
	select {
	case s.ch <- f:
	case <-s.done:
	case <-ctx.Done():
	}
}

func (c *agentConn) failAll(err error) {
	c.mu.Lock()
	c.closed = true
	streams := make([]*agentStream, 0, len(c.pending))
	for _, s := range c.pending {
		streams = append(streams, s)
	}
	c.pending = map[string]*agentStream{}
	c.mu.Unlock()
	for _, s := range streams {
		s.fail(err)
	}
}

func (g *Gateway) register(c *agentConn) {
	g.mu.Lock()
	old := g.conns[c.id]
	g.conns[c.id] = c
	g.mu.Unlock()
	if old != nil {
		old.ws.Close(websocket.StatusPolicyViolation, "replaced by a newer connection")
	}
}

func (g *Gateway) unregister(c *agentConn) {
	g.mu.Lock()
	if g.conns[c.id] == c {
		delete(g.conns, c.id)
	}
	g.mu.Unlock()
}

// Call implements agentconn.Transport for agents connected here.
func (g *Gateway) Call(ctx context.Context, agentID, op string, params any) (agentconn.Stream, error) {
	g.mu.RLock()
	c := g.conns[agentID]
	g.mu.RUnlock()
	if c == nil {
		return nil, agentconn.ErrOffline
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	s := &agentStream{c: c, id: fmt.Sprintf("r%d", c.nextID.Add(1)), op: op, ch: make(chan *agentproto.Frame, 256), done: make(chan struct{})}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, agentconn.ErrOffline
	}
	c.pending[s.id] = s
	c.mu.Unlock()
	if err := c.write(ctx, &agentproto.Frame{ID: s.id, Op: op, Params: raw}); err != nil {
		s.Close()
		return nil, fmt.Errorf("send to agent: %w", err)
	}
	return s, nil
}

type agentStream struct {
	c    *agentConn
	id   string
	op   string
	ch   chan *agentproto.Frame
	done chan struct{}
	once sync.Once

	errMu sync.Mutex
	err   error
	ended bool
}

func (s *agentStream) fail(err error) {
	s.errMu.Lock()
	if s.err == nil {
		s.err = err
	}
	s.errMu.Unlock()
	s.once.Do(func() { close(s.done) })
}

func (s *agentStream) Recv(ctx context.Context) (*agentproto.Frame, error) {
	select {
	case f := <-s.ch:
		return s.handle(ctx, f)
	default:
	}
	select {
	case f := <-s.ch:
		return s.handle(ctx, f)
	case <-s.done:
		s.errMu.Lock()
		defer s.errMu.Unlock()
		if s.ended {
			return nil, io.EOF
		}
		if s.err != nil {
			return nil, s.err
		}
		return nil, io.EOF
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *agentStream) handle(ctx context.Context, f *agentproto.Frame) (*agentproto.Frame, error) {
	switch f.Type {
	case agentproto.TypeEnd:
		s.finish()
		return nil, io.EOF
	case agentproto.TypeError:
		s.finish()
		return nil, agentconn.FrameError(f)
	case agentproto.TypeChunk:
		_ = s.c.write(ctx, &agentproto.Frame{ID: s.id, Op: agentproto.OpAck, Seq: f.Seq})
	}
	return f, nil
}

func (s *agentStream) finish() {
	s.errMu.Lock()
	s.ended = true
	s.errMu.Unlock()
	s.c.mu.Lock()
	delete(s.c.pending, s.id)
	s.c.mu.Unlock()
	s.once.Do(func() { close(s.done) })
}

func (s *agentStream) Close() {
	s.errMu.Lock()
	ended := s.ended
	s.errMu.Unlock()
	s.c.mu.Lock()
	_, live := s.c.pending[s.id]
	delete(s.c.pending, s.id)
	s.c.mu.Unlock()
	if live && !ended {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = s.c.write(ctx, &agentproto.Frame{ID: s.id, Op: agentproto.OpCancel})
		cancel()
	}
	s.once.Do(func() { close(s.done) })
}

func (g *Gateway) audit(ctx context.Context, e model.AuditEvent) {
	if g.Audit != nil {
		g.Audit(ctx, e)
	}
}

// ---- helpers ----

func writeJSONError(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"status": status, "code": code, "title": http.StatusText(status), "detail": msg})
}

// SetTrustedProxies sets the reverse proxies whose X-Forwarded-For is believed for the
// per-IP enrolment limit. Without it the direct peer's address is used.
func (g *Gateway) SetTrustedProxies(p netutil.Proxies) { g.proxies = p }

// ipLimiter is a fixed-window per-IP counter.
type ipLimiter struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	reset  time.Time
	counts map[string]int
}

func newIPLimiter(max int, window time.Duration) *ipLimiter {
	return &ipLimiter{max: max, window: window, counts: map[string]int{}}
}

func (l *ipLimiter) allow(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now := time.Now(); now.After(l.reset) {
		l.counts = map[string]int{}
		l.reset = now.Add(l.window)
	}
	l.counts[ip]++
	return l.counts[ip] <= l.max
}
