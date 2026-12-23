// Package worker runs background jobs: Kubernetes discovery, source health checks, agent
// liveness and retention. Exactly one replica runs them at a time (Postgres advisory lock), so
// the worker can be scaled for availability without duplicating work.
package worker

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/avalokhq/avalok/internal/config"
	"github.com/avalokhq/avalok/internal/connector"
	"github.com/avalokhq/avalok/internal/connector/agentconn"
	"github.com/avalokhq/avalok/internal/hub"
	"github.com/avalokhq/avalok/internal/model"
	"github.com/avalokhq/avalok/internal/store"
)

// leaderKey is the advisory lock id for worker leadership ("avalokwk").
const leaderKey int64 = 0x6176616c6f6b776b

const (
	agentStaleAfter = 90 * time.Second
	checkTimeout    = 20 * time.Second
	pruneInterval   = time.Hour
)

// Worker runs leader-elected background jobs.
type Worker struct {
	cfg       config.WorkerConfig
	idle      time.Duration // session idle timeout, for pruning
	st        *store.Store
	transport agentconn.Transport
	log       *slog.Logger

	mu     sync.Mutex
	leader bool
	last   map[string]time.Time
}

// New creates a worker. transport reaches agents (through the hub holding their connection).
func New(cfg *config.Config, st *store.Store, transport agentconn.Transport, log *slog.Logger) *Worker {
	return &Worker{cfg: cfg.Worker, idle: cfg.Auth.IdleTimeout, st: st, transport: transport, log: log.With("component", "worker"),
		last: map[string]time.Time{}}
}

// IsLeader reports whether this replica currently runs the jobs.
func (w *Worker) IsLeader() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.leader
}

// LastRun returns when each job last completed (for diagnostics).
func (w *Worker) LastRun() map[string]time.Time {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make(map[string]time.Time, len(w.last))
	for k, v := range w.last {
		out[k] = v
	}
	return out
}

// Run campaigns for leadership and runs jobs while leader, until ctx is done.
func (w *Worker) Run(ctx context.Context) {
	for {
		l, err := w.st.TryLeader(ctx, leaderKey)
		if err != nil && ctx.Err() == nil {
			w.log.Warn("leader election failed; retrying", "error", err)
		}
		if l != nil {
			w.log.Info("this replica is now the worker leader")
			w.setLeader(true)
			w.lead(ctx, l)
			w.setLeader(false)
			l.Release()
			if ctx.Err() == nil {
				w.log.Warn("lost worker leadership; campaigning again")
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(10 * time.Second):
		}
	}
}

func (w *Worker) setLeader(v bool) {
	w.mu.Lock()
	w.leader = v
	w.mu.Unlock()
}

func (w *Worker) done(job string) {
	w.mu.Lock()
	w.last[job] = time.Now()
	w.mu.Unlock()
}

// lead runs the job loops until ctx ends or the lock connection dies.
func (w *Worker) lead(parent context.Context, l *store.Leader) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	var wg sync.WaitGroup
	every := func(name string, d time.Duration, fn func(context.Context)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				fn(ctx)
				w.done(name)
				select {
				case <-ctx.Done():
					return
				case <-time.After(d):
				}
			}
		}()
	}
	every("discovery", positive(w.cfg.DiscoveryInterval, time.Minute), w.discover)
	every("health", positive(w.cfg.HealthInterval, time.Minute), w.checkHealth)
	every("agents", 30*time.Second, w.agents)
	every("prune", pruneInterval, w.prune)
	every("expiry", time.Minute, w.expire)

	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			cancel()
			wg.Wait()
			return
		case <-t.C:
			pctx, pcancel := context.WithTimeout(ctx, 5*time.Second)
			alive := l.Alive(pctx)
			pcancel()
			if !alive {
				cancel()
				wg.Wait()
				return
			}
		}
	}
}

// discover reconciles sources for every connection kind that supports discovery.
func (w *Worker) discover(ctx context.Context) {
	conns, err := w.st.AllConnections(ctx)
	if err != nil {
		w.log.Warn("discovery: list connections", "error", err)
		return
	}
	for _, c := range conns {
		if ctx.Err() != nil {
			return
		}
		f, err := connector.Get(c.Kind)
		if err != nil {
			continue
		}
		d, ok := f.(connector.Discoverer)
		if !ok {
			continue
		}
		w.discoverOne(ctx, c, d)
	}
}

func (w *Worker) discoverOne(ctx context.Context, c *model.Connection, d connector.Discoverer) {
	log := w.log.With("connection", c.Name)
	dctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	found, err := d.Discover(dctx, c)
	now := time.Now()
	if err != nil {
		// Never reconcile on failure: an unreachable cluster must not delete its sources.
		log.Warn("discovery failed", "error", err)
		_ = w.st.SetConnectionStatus(ctx, c.ID, model.Status{Health: model.HealthDown, Message: "Discovery failed: " + err.Error(), CheckedAt: &now})
		return
	}
	items := make([]model.Source, 0, len(found))
	services := map[string]string{}
	for _, f := range found {
		src := f.Source
		src.ConnectionID = c.ID
		src.Origin = model.OriginDiscovered
		if f.ServiceName != "" {
			id, ok := services[f.ServiceName]
			if !ok {
				sv, err := w.st.EnsureService(ctx, f.ServiceName, f.ServiceLabels, model.OriginDiscovered)
				if err != nil {
					log.Warn("discovery: create service", "service", f.ServiceName, "error", err)
				} else {
					id = sv.ID
				}
				services[f.ServiceName] = id
			}
			src.ServiceID = id
		}
		items = append(items, src)
	}
	res, err := w.st.ReconcileDiscovered(ctx, "connection_id", c.ID, items)
	if err != nil {
		log.Warn("discovery: reconcile", "error", err)
		return
	}
	if res.Created+res.Updated+res.Deleted > 0 {
		log.Info("discovery synced", "found", len(items), "created", res.Created, "updated", res.Updated, "deleted", res.Deleted)
	}
	w.auditRemoved(ctx, res.RemovedServices, "")
	_ = w.st.SetConnectionStatus(ctx, c.ID, model.Status{Health: model.HealthOK, Message: plural(len(items), "workload") + " discovered", CheckedAt: &now})
}

// checkHealth runs Check on every source with bounded concurrency, then rolls health up to
// services.
func (w *Worker) checkHealth(ctx context.Context) {
	var srcs []*model.Source
	if err := w.st.AllSources(ctx, func(s *model.Source) error { srcs = append(srcs, s); return nil }); err != nil {
		w.log.Warn("health: list sources", "error", err)
		return
	}
	sem := make(chan struct{}, max(1, w.cfg.HealthConcurrency))
	var wg sync.WaitGroup
	for _, s := range srcs {
		if ctx.Err() != nil {
			break
		}
		sem <- struct{}{}
		wg.Add(1)
		go func(s *model.Source) {
			defer func() { <-sem; wg.Done() }()
			st := w.checkOne(ctx, s)
			if ctx.Err() == nil {
				_, _ = w.st.SetSourceStatus(ctx, s.ID, st)
			}
		}(s)
	}
	wg.Wait()
	if ctx.Err() == nil {
		w.removeMissing(ctx)
	}
	if err := w.st.RefreshServiceHealth(ctx); err != nil && ctx.Err() == nil {
		w.log.Warn("health: service rollup", "error", err)
	}
}

func (w *Worker) checkOne(ctx context.Context, s *model.Source) (st model.Status) {
	now := time.Now()
	defer func() {
		if r := recover(); r != nil {
			w.log.Error("health check panicked", "source", s.Name, "panic", r)
			st = model.Status{Health: model.HealthUnknown, Message: "health check crashed; see server logs"}
		}
		st.CheckedAt = &now
	}()
	cctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	c, err := hub.ConnectorFor(cctx, w.st, w.transport, s)
	if err != nil {
		return model.Status{Health: model.HealthDown, Message: err.Error()}
	}
	defer c.Close()
	st = c.Check(cctx)
	if cctx.Err() == context.DeadlineExceeded && st.Health == "" {
		st = model.Status{Health: model.HealthDown, Message: "health check timed out after " + checkTimeout.String()}
	}
	if st.Health == "" {
		st.Health = model.HealthUnknown
	}
	return st
}

func (w *Worker) agents(ctx context.Context) {
	n, err := w.st.MarkStaleAgentsOffline(ctx, agentStaleAfter)
	if err != nil {
		w.log.Warn("agents: mark stale offline", "error", err)
	} else if n > 0 {
		w.log.Info("agents marked offline (no heartbeat)", "count", n)
	}
}

func (w *Worker) prune(ctx context.Context) {
	if err := w.st.PruneExpired(ctx, positive(w.idle, 2*time.Hour)); err != nil {
		w.log.Warn("prune expired sessions", "error", err)
	}
	if w.cfg.AuditRetention > 0 {
		n, err := w.st.PruneAudit(ctx, w.cfg.AuditRetention)
		if err != nil {
			w.log.Warn("prune audit", "error", err)
		} else if n > 0 {
			w.log.Info("pruned old audit events", "count", n)
		}
	}
}

func positive(d, def time.Duration) time.Duration {
	if d <= 0 {
		return def
	}
	return d
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return strconv.Itoa(n) + " " + noun + "s"
}

// expire disables accounts and deletes access grants whose expiry date has passed. Access is
// already refused at the expiry time (sessions, tokens and grant resolution check it); this
// makes it permanent and records it in the audit log.
func (w *Worker) expire(ctx context.Context) {
	var events []model.AuditEvent
	now := time.Now().UTC()
	users, err := w.st.ExpireUsers(ctx)
	if err != nil {
		w.log.Warn("expire accounts", "error", err)
	}
	for _, u := range users {
		w.log.Info("account expired and was disabled", "user", u.Email)
		events = append(events, model.AuditEvent{At: now, ActorEmail: "system", Action: model.AuditUserExpire,
			TargetType: "user", TargetID: u.ID, TargetName: u.Email, Outcome: "success"})
	}
	grants, err := w.st.PruneExpiredGrants(ctx)
	if err != nil {
		w.log.Warn("prune expired access grants", "error", err)
	}
	for _, g := range grants {
		events = append(events, model.AuditEvent{At: now, ActorEmail: "system", Action: model.AuditGrantExpire,
			TargetType: "access_grant", TargetID: g.ID, Outcome: "success",
			Details: map[string]any{"level": g.Level, "scope": g.Scope, "teams": g.TeamIDs, "users": g.UserIDs}})
	}
	if len(events) > 0 {
		if err := w.st.InsertAudit(ctx, events); err != nil {
			w.log.Warn("record expiries in the audit log", "error", err)
		}
	}
}

// removeMissing deletes sources whose workload has been gone for longer than the grace period,
// and the services they leave empty.
func (w *Worker) removeMissing(ctx context.Context) {
	grace := positive(w.cfg.MissingGrace, 5*time.Minute)
	removed, err := w.st.RemoveMissingSources(ctx, time.Now().Add(-grace))
	if err != nil {
		w.log.Warn("remove missing sources", "error", err)
		return
	}
	w.auditRemoved(ctx, removed, "no longer exists (missing for "+strings.TrimSuffix(grace.String(), "0s")+")")
}

// auditRemoved logs and audits things removed automatically.
func (w *Worker) auditRemoved(ctx context.Context, removed []store.Removed, sourceReason string) {
	if len(removed) == 0 {
		return
	}
	for _, r := range removed {
		w.log.Info("removed automatically", "kind", r.Kind, "name", r.Name, "reason", r.Reason(sourceReason))
	}
	if err := w.st.InsertAudit(ctx, store.RemovalEvents(removed, sourceReason)); err != nil {
		w.log.Warn("record automatic removals in the audit log", "error", err)
	}
}
