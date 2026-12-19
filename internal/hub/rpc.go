package hub

import (
	"bufio"
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/avalokhq/avalok/internal/agentproto"
	"github.com/avalokhq/avalok/internal/broker"
	"github.com/avalokhq/avalok/internal/connector/agentconn"
	"github.com/avalokhq/avalok/internal/store"
)

// Internal RPC between api pods and hubs runs on the internal port (9090) and is
// authenticated with a token derived from the KEK (header X-Avalok-Internal).
const internalHeader = "X-Avalok-Internal"

// RPCHandler serves the hub's internal endpoints.
func (h *Hub) RPCHandler(token string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /internal/v1/streams/attach", func(w http.ResponseWriter, r *http.Request) {
		var req AttachRequest
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil || req.Source == nil {
			writeJSONError(w, http.StatusBadRequest, "bad_request", "invalid attach request")
			return
		}
		res, err := h.AttachRemote(req)
		if err != nil {
			status := http.StatusServiceUnavailable
			writeJSONError(w, status, "unavailable", err.Error())
			return
		}
		writeJSON(w, res)
	})
	mux.HandleFunc("POST /internal/v1/streams/lease", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Keys []string `json:"keys"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&req); err != nil {
			writeJSONError(w, http.StatusBadRequest, "bad_request", "invalid lease request")
			return
		}
		writeJSON(w, map[string]any{"missing": h.Lease(req.Keys)})
	})
	mux.HandleFunc("POST /internal/v1/sources/{id}/stop", func(w http.ResponseWriter, r *http.Request) {
		h.StopSource(r.PathValue("id"), r.URL.Query().Get("reason"))
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /internal/v1/agents/{id}/call", func(w http.ResponseWriter, r *http.Request) {
		h.serveAgentCall(w, r)
	})
	mux.HandleFunc("POST /internal/v1/agents/{id}/disconnect", func(w http.ResponseWriter, r *http.Request) {
		h.Gateway.Disconnect(r.PathValue("id"), "revoked")
		w.WriteHeader(http.StatusNoContent)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get(internalHeader)), []byte(token)) != 1 {
			writeJSONError(w, http.StatusUnauthorized, "unauthorized", "internal endpoint")
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// serveAgentCall proxies one agent request and streams frames back as NDJSON.
func (h *Hub) serveAgentCall(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Op     string          `json:"op"`
		Params json.RawMessage `json:"params"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "bad_request", "invalid call")
		return
	}
	st, err := h.Gateway.Call(r.Context(), r.PathValue("id"), req.Op, req.Params)
	if err != nil {
		code := http.StatusBadGateway
		if errors.Is(err, agentconn.ErrOffline) {
			code = http.StatusServiceUnavailable
		}
		writeJSONError(w, code, "agent_unavailable", err.Error())
		return
	}
	defer st.Close()
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	enc := json.NewEncoder(w)
	for {
		f, err := st.Recv(r.Context())
		if err == io.EOF {
			_ = enc.Encode(agentproto.Frame{Type: agentproto.TypeEnd})
			return
		}
		if err != nil {
			fe := agentproto.Frame{Type: agentproto.TypeError, Code: agentproto.CodeInternal, Message: err.Error()}
			var ae *agentconn.Error
			if errors.As(err, &ae) {
				fe.Code, fe.Message = ae.Code, ae.Message
			}
			_ = enc.Encode(fe)
			return
		}
		if err := enc.Encode(f); err != nil {
			return
		}
		if flusher != nil {
			flusher.Flush()
		}
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// ---- client side (api pods, other hubs) ----

// Remote routes stream attaches and agent calls to the owning hub.
type Remote struct {
	store  *store.Store
	broker broker.Broker
	token  string
	log    *slog.Logger
	http   *http.Client
	// Self is set when this process also runs a hub; calls owned by it stay in-process.
	Self *Hub

	mu      sync.Mutex
	hubs    []store.HubMember
	hubsAt  time.Time
	leaseMu sync.Mutex
	leases  map[string]map[string]int // hub addr -> key -> refcount
	stop    chan struct{}
}

// NewRemote creates the client. Call Run to start lease renewal.
func NewRemote(st *store.Store, br broker.Broker, token string, log *slog.Logger) *Remote {
	return &Remote{
		store: st, broker: br, token: token, log: log.With("component", "hub-client"),
		http:   &http.Client{Timeout: 0, Transport: &http.Transport{MaxIdleConnsPerHost: 64, IdleConnTimeout: 90 * time.Second}},
		leases: map[string]map[string]int{},
		stop:   make(chan struct{}),
	}
}

// Run renews leases until ctx is done.
func (rm *Remote) Run(ctx context.Context) {
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			rm.renew(ctx)
		}
	}
}

func (rm *Remote) renew(ctx context.Context) {
	rm.leaseMu.Lock()
	byHub := map[string][]string{}
	for addr, keys := range rm.leases {
		for k := range keys {
			byHub[addr] = append(byHub[addr], k)
		}
	}
	rm.leaseMu.Unlock()
	for addr, keys := range byHub {
		var res struct {
			Missing []string `json:"missing"`
		}
		if err := rm.post(ctx, addr, "/internal/v1/streams/lease", map[string]any{"keys": keys}, &res); err != nil {
			rm.log.Debug("lease renewal failed", "hub", addr, "error", err)
		}
		// Missing upstreams are restarted by the per-attachment watchdog (see attachment.watch).
	}
}

func (rm *Remote) addLease(addr, key string) {
	rm.leaseMu.Lock()
	defer rm.leaseMu.Unlock()
	if rm.leases[addr] == nil {
		rm.leases[addr] = map[string]int{}
	}
	rm.leases[addr][key]++
}

func (rm *Remote) dropLease(addr, key string) {
	rm.leaseMu.Lock()
	defer rm.leaseMu.Unlock()
	if m := rm.leases[addr]; m != nil {
		if m[key]--; m[key] <= 0 {
			delete(m, key)
		}
		if len(m) == 0 {
			delete(rm.leases, addr)
		}
	}
}

// liveHubs returns fresh hub members (cached briefly).
func (rm *Remote) liveHubs(ctx context.Context) ([]store.HubMember, error) {
	rm.mu.Lock()
	defer rm.mu.Unlock()
	if time.Since(rm.hubsAt) < 3*time.Second && len(rm.hubs) > 0 {
		return rm.hubs, nil
	}
	hubs, err := rm.store.LiveHubs(ctx, 20*time.Second)
	if err != nil {
		return nil, err
	}
	rm.hubs, rm.hubsAt = hubs, time.Now()
	return hubs, nil
}

// ownerOf picks the hub for an upstream: the agent's hub for agent sources, otherwise the
// rendezvous-hash winner over live hubs.
func (rm *Remote) ownerOf(ctx context.Context, key, agentID string) (store.HubMember, error) {
	hubs, err := rm.liveHubs(ctx)
	if err != nil {
		return store.HubMember{}, err
	}
	if len(hubs) == 0 {
		return store.HubMember{}, errors.New("no hub replicas are running (check the hub deployment)")
	}
	if agentID != "" {
		a, err := rm.store.GetAgent(ctx, agentID)
		if err != nil {
			return store.HubMember{}, err
		}
		if !a.Connected || a.HubID == "" {
			return store.HubMember{}, agentconn.ErrOffline
		}
		for _, h := range hubs {
			if h.ID == a.HubID {
				return h, nil
			}
		}
		return store.HubMember{}, agentconn.ErrOffline
	}
	var best store.HubMember
	var bestScore uint64
	for _, h := range hubs {
		f := fnv.New64a()
		f.Write([]byte(key))
		f.Write([]byte{0})
		f.Write([]byte(h.ID))
		if s := f.Sum64(); s >= bestScore {
			best, bestScore = h, s
		}
	}
	return best, nil
}

func (rm *Remote) post(ctx context.Context, addr, path string, body, out any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, hubURL(addr)+path, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(internalHeader, rm.token)
	resp, err := rm.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return decodeRemoteError(resp)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func hubURL(addr string) string {
	if strings.HasPrefix(addr, "http://") || strings.HasPrefix(addr, "https://") {
		return strings.TrimRight(addr, "/")
	}
	return "http://" + addr
}

func decodeRemoteError(resp *http.Response) error {
	var p struct {
		Code   string `json:"code"`
		Detail string `json:"detail"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&p)
	if p.Code == "agent_unavailable" && resp.StatusCode == http.StatusServiceUnavailable {
		return agentconn.ErrOffline
	}
	if p.Detail == "" {
		p.Detail = resp.Status
	}
	return fmt.Errorf("hub: %s", p.Detail)
}

// StopSource asks every live hub to stop upstreams of a source.
func (rm *Remote) StopSource(ctx context.Context, sourceID, reason string) {
	if rm.Self != nil {
		rm.Self.StopSource(sourceID, reason)
	}
	hubs, _ := rm.liveHubs(ctx)
	for _, h := range hubs {
		if rm.Self != nil && h.ID == rm.Self.ID {
			continue
		}
		_ = rm.post(ctx, h.Addr, "/internal/v1/sources/"+sourceID+"/stop?reason="+reason, struct{}{}, nil)
	}
}

// DisconnectAgent asks the agent's hub to close its socket.
func (rm *Remote) DisconnectAgent(ctx context.Context, agentID string) {
	if rm.Self != nil {
		rm.Self.Gateway.Disconnect(agentID, "revoked")
	}
	hubs, _ := rm.liveHubs(ctx)
	for _, h := range hubs {
		_ = rm.post(ctx, h.Addr, "/internal/v1/agents/"+agentID+"/disconnect", struct{}{}, nil)
	}
}

// ---- agent transport ----

// Call implements agentconn.Transport by proxying to the agent's hub.
func (rm *Remote) Call(ctx context.Context, agentID, op string, params any) (agentconn.Stream, error) {
	if rm.Self != nil && rm.Self.Gateway.Connected(agentID) {
		return rm.Self.Gateway.Call(ctx, agentID, op, params)
	}
	owner, err := rm.ownerOf(ctx, "", agentID)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	body, _ := json.Marshal(map[string]any{"op": op, "params": json.RawMessage(raw)})
	cctx, cancel := context.WithCancel(ctx)
	req, err := http.NewRequestWithContext(cctx, http.MethodPost, hubURL(owner.Addr)+"/internal/v1/agents/"+agentID+"/call", bytes.NewReader(body))
	if err != nil {
		cancel()
		return nil, err
	}
	req.Header.Set(internalHeader, rm.token)
	resp, err := rm.http.Do(req)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("reach hub %s: %w", owner.ID, err)
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		cancel()
		return nil, decodeRemoteError(resp)
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), agentproto.MaxFrameBytes*2)
	return &remoteStream{body: resp.Body, sc: sc, cancel: cancel}, nil
}

type remoteStream struct {
	body   io.ReadCloser
	sc     *bufio.Scanner
	cancel context.CancelFunc
	once   sync.Once
}

func (s *remoteStream) Recv(ctx context.Context) (*agentproto.Frame, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !s.sc.Scan() {
		if err := s.sc.Err(); err != nil {
			return nil, err
		}
		return nil, errors.New("hub closed the agent stream")
	}
	var f agentproto.Frame
	if err := json.Unmarshal(s.sc.Bytes(), &f); err != nil {
		return nil, err
	}
	switch f.Type {
	case agentproto.TypeEnd:
		return nil, io.EOF
	case agentproto.TypeError:
		return nil, agentconn.FrameError(&f)
	}
	return &f, nil
}

func (s *remoteStream) Close() {
	s.once.Do(func() {
		s.cancel()
		s.body.Close()
	})
}

// ---- streams ----

// Attach implements Streams for api pods: subscribe to the broker subject, fetch the snapshot
// from the owner hub, then deliver broker events after the snapshot. Lines the broker or the
// local queue lost are fetched again from the owner hub's ring (catchUp), and a watchdog
// re-attaches to a new owner when the hub disappears.
func (rm *Remote) Attach(ctx context.Context, req AttachRequest, fn func(Event)) (*AttachResult, func(), error) {
	key := UpstreamKey(req.Source.ID, req.Path)
	a := &attachment{rm: rm, key: key, req: req, fn: fn, stop: make(chan struct{})}
	a.sub = newSubscriber(a.deliver)
	bsub, err := rm.broker.Subscribe(subjectFor(key), func(data []byte) {
		var ev Event
		if json.Unmarshal(data, &ev) == nil {
			a.sub.offer(ev)
		}
	})
	if err != nil {
		a.sub.close()
		return nil, nil, err
	}
	a.bsub = bsub
	res, err := a.attach(ctx, req)
	if err != nil {
		bsub.Unsubscribe()
		a.sub.close()
		return nil, nil, err
	}
	go a.watch()
	return res, a.detach, nil
}

type attachment struct {
	rm   *Remote
	key  string
	req  AttachRequest
	fn   func(Event)
	sub  *subscriber
	bsub broker.Subscription
	stop chan struct{}
	once sync.Once

	mu      sync.Mutex
	owner   string // hub addr
	nextSeq uint64 // events below this were covered by the snapshot / already delivered
}

func (a *attachment) attach(ctx context.Context, req AttachRequest) (*AttachResult, error) {
	owner, err := a.rm.ownerOf(ctx, a.key, req.Source.AgentID)
	if err != nil {
		return nil, err
	}
	var res AttachResult
	if err := a.rm.post(ctx, owner.Addr, "/internal/v1/streams/attach", req, &res); err != nil {
		return nil, err
	}
	a.mu.Lock()
	if a.owner != owner.Addr {
		if a.owner != "" {
			a.rm.dropLease(a.owner, a.key)
		}
		a.rm.addLease(owner.Addr, a.key)
		a.owner = owner.Addr
	}
	a.nextSeq = res.NextSeq
	a.mu.Unlock()
	return &res, nil
}

// deliver runs on the subscriber goroutine only, so everything a viewer gets is in order.
func (a *attachment) deliver(ev Event) {
	switch ev.Type {
	case evResync:
		a.catchUp(ev.Reason == resyncMoved)
		return
	case EvLines:
		a.mu.Lock()
		next := a.nextSeq
		a.mu.Unlock()
		if ev.Seq > next {
			// Lines between next and ev.Seq never arrived (broker or queue overflow): fetch them.
			a.catchUp(false)
		}
		a.mu.Lock()
		next = a.nextSeq
		end := ev.Seq + uint64(len(ev.Lines))
		if end <= next {
			a.mu.Unlock()
			return // already delivered
		}
		if ev.Seq < next {
			ev.Lines = ev.Lines[next-ev.Seq:]
			ev.Seq = next
		}
		a.nextSeq = end
		a.mu.Unlock()
	}
	a.fn(ev)
}

// resyncMoved marks an evResync sent by the watchdog after the owner hub went away.
const resyncMoved = "moved"

// catchUp fetches every line from nextSeq on from the owner hub's ring and delivers it. Lines
// already evicted from the ring are reported as skipped; that is the only loss. On failure
// nothing is skipped: the next line event (or watchdog tick) tries again.
func (a *attachment) catchUp(moved bool) {
	a.mu.Lock()
	req := a.req
	req.ResumeFrom, req.History, req.Live = a.nextSeq, 0, false
	a.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	snap, err := a.attach(ctx, req)
	cancel()
	if err != nil {
		a.rm.log.Debug("catch-up failed", "key", a.key, "error", err)
		if moved {
			a.fn(Event{Type: EvStatus, Key: a.key, State: StateError, Message: err.Error()})
		}
		return
	}
	reason := ReasonTooFarBehind
	if moved {
		reason = "resume_gap"
	}
	if snap.Gap > 0 {
		count := snap.Gap
		if moved {
			count = 0 // the new hub numbers lines afresh, so how many were missed is unknown
		}
		a.fn(Event{Type: EvSkipped, Key: a.key, Count: count, Reason: reason})
	}
	for lines, seq := snap.Lines, snap.Seq; len(lines) > 0; {
		n := min(len(lines), followBatch)
		a.fn(Event{Type: EvLines, Key: a.key, Seq: seq, Lines: lines[:n]})
		lines, seq = lines[n:], seq+uint64(n)
	}
	if moved {
		state := snap.State
		if state == "" {
			state = StateLive
		}
		a.fn(Event{Type: EvStatus, Key: a.key, State: state, Message: snap.Message})
	}
}

// watch re-attaches when the owner hub stops serving this upstream. The re-attach itself runs
// on the delivery goroutine (evResync) so it can't interleave with broker events.
func (a *attachment) watch() {
	t := time.NewTicker(20 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-a.stop:
			return
		case <-t.C:
		}
		a.mu.Lock()
		owner := a.owner
		a.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		var res struct {
			Missing []string `json:"missing"`
		}
		err := a.rm.post(ctx, owner, "/internal/v1/streams/lease", map[string]any{"keys": []string{a.key}}, &res)
		cancel()
		if err == nil && len(res.Missing) == 0 {
			continue
		}
		a.sub.offer(Event{Type: EvStatus, Key: a.key, State: StateReconnecting, Message: "moving to another hub"})
		a.sub.offer(Event{Type: evResync, Key: a.key, Reason: resyncMoved})
	}
}

func (a *attachment) detach() {
	a.once.Do(func() {
		close(a.stop)
		a.bsub.Unsubscribe()
		a.sub.close()
		a.mu.Lock()
		if a.owner != "" {
			a.rm.dropLease(a.owner, a.key)
		}
		a.mu.Unlock()
	})
}
