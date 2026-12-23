package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/avalokhq/avalok/internal/agent/sources"
	"github.com/avalokhq/avalok/internal/agentproto"
	"github.com/avalokhq/avalok/internal/connector"
	"github.com/avalokhq/avalok/internal/model"
	"github.com/avalokhq/avalok/internal/version"
)

const (
	backoffMin     = time.Second
	backoffMax     = 60 * time.Second
	authRetry      = 5 * time.Minute
	handshakeLimit = 30 * time.Second
	// stableSession resets the reconnect backoff.
	stableSession = time.Minute
)

// Options configure an Agent.
type Options struct {
	ConfigPath string
	// Explicit is true when the user passed --config (a missing file is then an error).
	Explicit  bool
	Overrides Overrides
	Log       *slog.Logger
}

// Agent is a running avalok-agent.
type Agent struct {
	opts  Options
	log   *slog.Logger
	cfg   atomic.Pointer[Config]
	store StateStore
	facts map[string]string

	stateMu sync.Mutex
	state   *State

	sessMu sync.Mutex
	sess   *session
}

// New loads and validates the configuration.
func New(opts Options) (*Agent, error) {
	if opts.Log == nil {
		opts.Log = slog.Default()
	}
	cfg, err := LoadConfig(opts.ConfigPath, opts.Explicit, opts.Overrides)
	if err != nil {
		return nil, err
	}
	if err := cfg.Validate(true); err != nil {
		return nil, err
	}
	store, err := NewStateStore(cfg)
	if err != nil {
		return nil, err
	}
	a := &Agent{opts: opts, log: opts.Log, store: store}
	a.cfg.Store(cfg)
	return a, nil
}

// Config returns the current configuration.
func (a *Agent) Config() *Config { return a.cfg.Load() }

// Run enrolls when needed and keeps a session with the hub until ctx is cancelled.
func (a *Agent) Run(ctx context.Context) error {
	cfg := a.cfg.Load()
	if cfg.Path == "" {
		a.log.Info("no config file found, using environment and flags", "looked_at", orDefault(a.opts.ConfigPath, DefaultConfigPath()))
	}
	if strings.HasPrefix(cfg.Server, "http://") {
		a.log.Warn("server uses plain http://: the agent secret and logs travel unencrypted; use https:// outside of tests", "server", cfg.Server)
	}
	if cfg.TLS.InsecureSkipVerify {
		a.log.Warn("tls.insecure_skip_verify is set: the server certificate is not verified")
	}
	a.log.Info("avalok-agent starting", "version", version.Version, "mode", cfg.Mode, "server", cfg.Server,
		"state", a.store.Describe(), "allowed", strings.Join(cfg.AllowedSummary(), ", "))

	st, err := a.store.Load(ctx)
	if err != nil {
		return fmt.Errorf("reading agent state from %s: %w", a.store.Describe(), err)
	}
	a.facts = CollectFacts(ctx, cfg)
	if c := a.facts["cloud"]; c != "" {
		a.log.Info("cloud metadata detected", "cloud", c, "region", a.facts["region"], "instance", a.facts["instance_id"])
	}

	if st.Enrolled() && st.Server != "" && st.Server != cfg.Server {
		if cfg.Token != "" {
			a.log.Warn("server changed since enrollment, enrolling again with the configured token", "old", st.Server, "new", cfg.Server)
			st = nil
		} else {
			a.log.Warn("server changed since enrollment; reusing the existing identity", "old", st.Server, "new", cfg.Server)
		}
	}
	if !st.Enrolled() {
		st, err = a.enrollLoop(ctx)
		if err != nil {
			return err
		}
	}
	a.setState(ctx, func(s *State) { *s = *st })
	return a.connectLoop(ctx)
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// enrollLoop retries transient enrollment failures; a rejected token is fatal.
func (a *Agent) enrollLoop(ctx context.Context) (*State, error) {
	delay := backoffMin
	for {
		cfg := a.cfg.Load()
		a.log.Info("enrolling with the server", "server", cfg.Server, "name", cfg.Name)
		st, err := Enroll(ctx, cfg, a.facts)
		if err == nil {
			if err := a.store.Save(ctx, st); err != nil {
				return nil, fmt.Errorf("enrolled as %s but could not save the state to %s: %w", st.AgentID, a.store.Describe(), err)
			}
			a.log.Info("enrolled", "agent_id", st.AgentID, "state", a.store.Describe())
			return st, nil
		}
		var ee *EnrollError
		if errors.As(err, &ee) || cfg.Token == "" {
			return nil, err
		}
		a.log.Warn("enrollment failed, retrying", "err", err, "in", delay.String())
		if !sleepCtx(ctx, jitter(delay)) {
			return nil, ctx.Err()
		}
		delay = min(delay*2, backoffMax)
	}
}

// EnrollNow enrolls (or re-enrolls with force) and saves the state. Used by `avalok-agent enroll`.
func EnrollNow(ctx context.Context, cfg *Config, force bool) (*State, bool, error) {
	store, err := NewStateStore(cfg)
	if err != nil {
		return nil, false, err
	}
	st, err := store.Load(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("reading %s: %w", store.Describe(), err)
	}
	if st.Enrolled() && !force && (st.Server == "" || st.Server == cfg.Server) {
		return st, false, nil
	}
	st, err = Enroll(ctx, cfg, CollectFacts(ctx, cfg))
	if err != nil {
		return nil, false, err
	}
	if err := store.Save(ctx, st); err != nil {
		return nil, false, fmt.Errorf("saving %s: %w", store.Describe(), err)
	}
	return st, true, nil
}

// LoadState reads the stored state for `avalok-agent status`.
func LoadState(ctx context.Context, cfg *Config) (*State, string, error) {
	store, err := NewStateStore(cfg)
	if err != nil {
		return nil, "", err
	}
	st, err := store.Load(ctx)
	return st, store.Describe(), err
}

// authError means the hub rejected the agent's identity.
type authError struct{ status int }

func (e *authError) Error() string {
	return fmt.Sprintf("the server rejected this agent's credentials (HTTP %d)", e.status)
}

func (a *Agent) connectLoop(ctx context.Context) error {
	delay := backoffMin
	reenrolled := false
	for {
		start := time.Now()
		err := a.connectOnce(ctx)
		if ctx.Err() != nil {
			return nil
		}
		var ae *authError
		switch {
		case errors.As(err, &ae):
			a.recordError(ctx, err)
			cfg := a.cfg.Load()
			// 403 means revoked: enrolling again would undo an admin's decision.
			if cfg.Token != "" && !reenrolled && ae.status != http.StatusForbidden {
				reenrolled = true
				a.log.Warn("agent credentials rejected, trying to enroll again with the configured token")
				if st, eerr := Enroll(ctx, cfg, a.facts); eerr == nil {
					if serr := a.store.Save(ctx, st); serr != nil {
						a.log.Error("saving new state", "err", serr)
					}
					a.setState(ctx, func(s *State) { *s = *st })
					a.log.Info("enrolled again", "agent_id", st.AgentID)
					continue
				} else {
					a.log.Error("re-enrollment failed", "err", eerr)
				}
			}
			a.log.Error("the server rejected this agent: it was revoked or deleted in Avalok, or the state file belongs to another server. "+
				"Create a new token under Fleet > Agents and run `avalok-agent enroll --token <token> --force`, then restart the agent. Retrying in 5 minutes.",
				"status", ae.status, "state", a.store.Describe())
			if !sleepCtx(ctx, authRetry) {
				return nil
			}
			continue
		case err != nil:
			a.recordError(ctx, err)
			if time.Since(start) > stableSession {
				delay = backoffMin
			}
			d := jitter(delay)
			a.log.Warn("disconnected from the server", "err", err, "retry_in", d.Round(100*time.Millisecond).String())
			if !sleepCtx(ctx, d) {
				return nil
			}
			delay = min(delay*2, backoffMax)
		default:
			delay = backoffMin
		}
	}
}

func jitter(d time.Duration) time.Duration {
	// +/- 20%
	return time.Duration(float64(d) * (0.8 + 0.4*rand.Float64()))
}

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

func wsURL(server string) string {
	switch {
	case strings.HasPrefix(server, "https://"):
		return "wss://" + strings.TrimPrefix(server, "https://") + agentproto.ConnectPath
	case strings.HasPrefix(server, "http://"):
		return "ws://" + strings.TrimPrefix(server, "http://") + agentproto.ConnectPath
	}
	return server + agentproto.ConnectPath
}

// connectOnce dials, runs one session and returns why it ended.
func (a *Agent) connectOnce(ctx context.Context) error {
	cfg := a.cfg.Load()
	st := a.getState()
	tr, err := newTransport(cfg)
	if err != nil {
		return err
	}
	// The dial context must stay alive for the whole session (net/http ties the upgraded
	// connection to the request context), so the handshake limit is a timer, not a deadline.
	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	timer := time.AfterFunc(handshakeLimit, cancel)
	h := http.Header{}
	h.Set("Authorization", "Bearer "+st.AgentID+"."+st.Secret)
	h.Set("User-Agent", userAgent())
	conn, resp, err := websocket.Dial(sctx, wsURL(cfg.Server), &websocket.DialOptions{
		HTTPClient: &http.Client{Transport: tr},
		HTTPHeader: h,
	})
	handshakeOK := timer.Stop()
	if err != nil {
		if resp != nil {
			switch resp.StatusCode {
			case http.StatusUnauthorized, http.StatusForbidden:
				return &authError{status: resp.StatusCode}
			case http.StatusNotFound:
				return fmt.Errorf("%s answered 404: is this an Avalok server with the agent gateway enabled? (%w)", cfg.Server, err)
			case http.StatusUpgradeRequired, http.StatusConflict:
				return fmt.Errorf("the server refused this agent version %s (HTTP %d): upgrade avalok-agent", version.Version, resp.StatusCode)
			}
		}
		if !handshakeOK {
			return fmt.Errorf("connecting to %s timed out after %s", cfg.Server, handshakeLimit)
		}
		return explainNetErr(cfg, err)
	}
	a.log.Info("connected", "server", cfg.Server, "agent_id", st.AgentID)
	now := time.Now().UTC()
	a.setState(ctx, func(s *State) {
		s.LastConnectedAt = &now
		s.LastError, s.LastErrorAt = "", nil
	})

	s := newSession(sctx, a, conn)
	a.sessMu.Lock()
	a.sess = s
	a.sessMu.Unlock()
	defer func() {
		a.sessMu.Lock()
		if a.sess == s {
			a.sess = nil
		}
		a.sessMu.Unlock()
	}()
	return s.run(a.hello(cfg))
}

func (a *Agent) hello(cfg *Config) agentproto.Hello {
	return agentproto.Hello{
		Protocol: agentproto.Version,
		Version:  version.Version,
		Hostname: Hostname(),
		Mode:     cfg.Mode,
		OS:       runtime.GOOS,
		Arch:     runtime.GOARCH,
		Labels:   cfg.Labels,
		Facts:    a.facts,
		Allowed:  cfg.AllowedSummary(),
		Sources:  cfg.Declared(),
	}
}

func (a *Agent) getState() State {
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	if a.state == nil {
		return State{}
	}
	return *a.state
}

// setState updates and persists the state; persisting diagnostics is best effort.
func (a *Agent) setState(ctx context.Context, fn func(*State)) {
	a.stateMu.Lock()
	if a.state == nil {
		a.state = &State{}
	}
	before := *a.state
	fn(a.state)
	cp := *a.state
	a.stateMu.Unlock()
	if cp == before {
		return
	}
	if err := a.store.Save(context.WithoutCancel(ctx), &cp); err != nil {
		a.log.Debug("saving state", "err", err)
	}
}

// recordError stores the last connection error for `avalok-agent status` (only when it changes).
func (a *Agent) recordError(ctx context.Context, err error) {
	msg := err.Error()
	a.stateMu.Lock()
	same := a.state != nil && a.state.LastError == msg
	a.stateMu.Unlock()
	if same {
		return
	}
	now := time.Now().UTC()
	a.setState(ctx, func(s *State) { s.LastError, s.LastErrorAt = msg, &now })
}

// Reload re-reads the config file. Allow-list and declared sources take effect immediately;
// server, state and TLS changes need a restart.
func (a *Agent) Reload() error {
	old := a.cfg.Load()
	cfg, err := LoadConfig(a.opts.ConfigPath, a.opts.Explicit, a.opts.Overrides)
	if err != nil {
		return err
	}
	if err := cfg.Validate(true); err != nil {
		return err
	}
	if cfg.Server != old.Server || cfg.StateDir != old.StateDir || cfg.StateSecret != old.StateSecret ||
		cfg.Mode != old.Mode || cfg.TLS != old.TLS || cfg.Proxy != old.Proxy {
		a.log.Warn("server, mode, state, tls and proxy changes take effect after a restart")
		cfg.Server, cfg.StateDir, cfg.StateSecret, cfg.Mode, cfg.TLS, cfg.Proxy =
			old.Server, old.StateDir, old.StateSecret, old.Mode, old.TLS, old.Proxy
	}
	a.cfg.Store(cfg)
	a.log.Info("configuration reloaded", "allowed", strings.Join(cfg.AllowedSummary(), ", "), "sources", len(cfg.Sources))
	a.sessMu.Lock()
	s := a.sess
	a.sessMu.Unlock()
	if s != nil {
		s.sendSources(cfg.Declared())
	}
	return nil
}

// source builds the reader for a hub request. done releases it.
func (a *Agent) source(ref agentproto.SourceRef) (sources.Source, func(), error) {
	cfg := a.cfg.Load()
	if model.SourceKind(ref.Kind) == model.SourceK8sWorkload {
		return clusterSource(cfg, ref)
	}
	src, err := sources.New(ref.Kind, ref.Config, sources.Env{Allow: &cfg.Allow, Hostname: Hostname(), Log: a.log})
	if err != nil {
		return nil, nil, err
	}
	return src, func() {}, nil
}

// explore lets the UI browse what this agent may read: namespaces and workloads in cluster
// mode, files, journald units, containers, IIS sites and Event Log channels in VM mode.
func (a *Agent) explore(ctx context.Context, path string) ([]connector.ExploreItem, error) {
	cfg := a.cfg.Load()
	if cfg.ClusterMode() {
		return clusterExplore(ctx, cfg, path)
	}
	return sources.Explore(ctx, &cfg.Allow, path)
}
