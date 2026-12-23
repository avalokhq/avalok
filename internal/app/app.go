// Package app wires Avalok's components together for a role (all, api, hub, worker) and runs
// them until SIGTERM. One image serves every role; see docs/design/v2-architecture.md.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/avalokhq/avalok/internal/api"
	"github.com/avalokhq/avalok/internal/audit"
	"github.com/avalokhq/avalok/internal/authn"
	"github.com/avalokhq/avalok/internal/broker"
	"github.com/avalokhq/avalok/internal/config"
	"github.com/avalokhq/avalok/internal/connector/agentconn"
	"github.com/avalokhq/avalok/internal/hub"
	"github.com/avalokhq/avalok/internal/netutil"
	"github.com/avalokhq/avalok/internal/secrets"
	"github.com/avalokhq/avalok/internal/store"
	"github.com/avalokhq/avalok/internal/telemetry"
	"github.com/avalokhq/avalok/internal/version"
	"github.com/avalokhq/avalok/internal/worker"

	// Agentless connectors register themselves.
	_ "github.com/avalokhq/avalok/internal/connector/azureblob"
	_ "github.com/avalokhq/avalok/internal/connector/azurefile"
	_ "github.com/avalokhq/avalok/internal/connector/gcs"
	_ "github.com/avalokhq/avalok/internal/connector/kubernetes"
	_ "github.com/avalokhq/avalok/internal/connector/s3"
	_ "github.com/avalokhq/avalok/internal/connector/ssh"
	_ "github.com/avalokhq/avalok/internal/connector/winrm"
)

// hubRPCLabel derives the internal RPC token from the KEK, so every replica agrees on it
// without another secret to manage.
const hubRPCLabel = "hub-rpc"

// Open connects to the database (waiting for it) and returns the store and secret box.
func Open(ctx context.Context, cfg *config.Config, log *slog.Logger) (*store.Store, *secrets.Box, error) {
	box, err := secrets.New(cfg.Secrets.KEK, cfg.Secrets.PreviousKEKs)
	if err != nil {
		return nil, nil, fmt.Errorf("%w\nhint: generate a key with: openssl rand -base64 32 (or: avalok admin generate-key)", err)
	}
	st, err := store.Open(ctx, store.Options{URL: cfg.DatabaseURL(), MaxConns: cfg.Database.MaxConns,
		Wait: cfg.Database.ConnectTimeout, Log: log, Box: box})
	if err != nil {
		return nil, nil, err
	}
	return st, box, nil
}

// Run starts the configured role and blocks until ctx is cancelled (SIGTERM), then shuts
// down gracefully.
func Run(ctx context.Context, cfg *config.Config, log *slog.Logger, logs api.LogSource) error {
	started := time.Now()
	log.Info("starting avalok", "version", version.Get().Version, "role", cfg.Role, "database", cfg.RedactedDatabaseURL(),
		"broker", cfg.Broker.Mode)
	telemetry.BuildInfo.WithLabelValues(version.Get().Version, version.Get().Commit, string(cfg.Role)).Set(1)

	st, box, err := Open(ctx, cfg, log)
	if err != nil {
		return err
	}
	defer st.Close()

	if err := ensureMigrated(ctx, cfg, st, log); err != nil {
		return err
	}

	br, err := broker.Open(cfg.Broker.Mode, cfg.Broker.NATSURL, log)
	if err != nil {
		return fmt.Errorf("broker: %w\nhint: check that NATS is running and AVALOK_BROKER_NATS_URL is right", err)
	}
	defer br.Close()

	aud := audit.New(st, log)
	defer aud.Close()

	rpcToken := box.Derive(hubRPCLabel)
	distributed := cfg.Role != config.RoleAll

	// background loops stop when runCtx ends; servers drain first
	runCtx, stopLoops := context.WithCancel(context.WithoutCancel(ctx))
	defer stopLoops()

	var ready atomic.Bool
	var (
		h      *hub.Hub
		remote *hub.Remote
		fabric hub.Fabric
	)
	if cfg.RunsHub() {
		h = hub.New(cfg.Hub, st, br, distributed, log)
		h.Gateway.SetTrustedProxies(netutil.ParseProxies(cfg.Server.TrustedProxies))
		if distributed {
			// route agent calls to agents connected to other hub replicas
			hr := hub.NewRemote(st, br, rpcToken, log)
			go hr.Run(runCtx)
			h.Remote = hr
		}
		go h.Run(runCtx, advertiseAddr(cfg))
		fabric = h.Local()
	}
	if cfg.RunsAPI() && distributed {
		remote = hub.NewRemote(st, br, rpcToken, log)
		go remote.Run(runCtx)
		fabric = remote
	}

	var w *worker.Worker
	if cfg.RunsWorker() {
		var transport agentconn.Transport
		switch {
		case h != nil:
			transport = h.Transport()
		default:
			remote := hub.NewRemote(st, br, rpcToken, log)
			go remote.Run(runCtx)
			transport = remote
		}
		w = worker.New(cfg, st, transport, log)
		go w.Run(runCtx)
	}

	var (
		apiSrv *api.Server
		public *http.Server
	)
	if cfg.RunsAPI() {
		auth := authn.New(cfg, st, box, log)
		if err := auth.SyncManaged(ctx); err != nil {
			log.Warn("syncing SSO providers from configuration failed", "error", err)
		}
		if err := auth.Bootstrap(ctx); err != nil {
			return fmt.Errorf("creating the first admin account: %w", err)
		}
		var gw *hub.Gateway
		if h != nil {
			gw = h.Gateway
		}
		apiSrv = api.New(api.Deps{Config: cfg, Store: st, Auth: auth, Audit: aud, Broker: br, Fabric: fabric,
			Gateway: gw, Worker: w, Box: box, Logs: logs, Log: log, Started: started})
		defer apiSrv.Close()
		public = &http.Server{Addr: cfg.Server.Addr, Handler: apiSrv.Handler(), ReadHeaderTimeout: 15 * time.Second,
			IdleTimeout: 2 * time.Minute}
	} else if h != nil {
		// hub-only replicas take agent connections on the public port
		public = &http.Server{Addr: cfg.Server.Addr, Handler: hubPublicHandler(h), ReadHeaderTimeout: 15 * time.Second}
	}

	internal := &http.Server{Addr: cfg.Server.InternalAddr, Handler: internalHandler(st, br, h, rpcToken, &ready),
		ReadHeaderTimeout: 10 * time.Second}

	errc := make(chan error, 2)
	serve := func(name string, srv *http.Server, tls bool) {
		ln, err := net.Listen("tcp", srv.Addr)
		if err != nil {
			errc <- fmt.Errorf("%s listener on %s: %w\nhint: another process may use the port; change it with AVALOK_SERVER_ADDR / AVALOK_SERVER_INTERNAL_ADDR", name, srv.Addr, err)
			return
		}
		log.Info("listening", "server", name, "addr", srv.Addr)
		if tls {
			err = srv.ServeTLS(ln, cfg.Server.TLSCert, cfg.Server.TLSKey)
		} else {
			err = srv.Serve(ln)
		}
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			errc <- fmt.Errorf("%s server: %w", name, err)
		}
	}
	go serve("internal", internal, false)
	if public != nil {
		go serve("public", public, cfg.Server.TLSCert != "")
	}
	go updateGauges(runCtx, st, h)

	ready.Store(true)
	if cfg.RunsAPI() {
		log.Info("avalok is ready", "url", firstNonEmpty(cfg.Server.PublicURL, "http://localhost"+portOf(cfg.Server.Addr)))
	} else {
		log.Info("avalok is ready")
	}

	var runErr error
	select {
	case <-ctx.Done():
		log.Info("shutting down", "grace", cfg.Server.ShutdownGrace)
	case runErr = <-errc:
		log.Error("server failed", "error", runErr)
	}

	// 1. fail readiness so load balancers stop sending new traffic
	ready.Store(false)
	shutCtx, cancel := context.WithTimeout(context.Background(), cfg.Server.ShutdownGrace)
	defer cancel()
	// 2. tell browsers to reconnect elsewhere and resume their streams
	if apiSrv != nil {
		apiSrv.Drain()
	}
	if h != nil {
		h.Gateway.CloseAll()
	}
	if public != nil {
		_ = public.Shutdown(shutCtx)
	}
	// 3. stop upstreams and background loops
	if h != nil {
		h.Shutdown(shutCtx)
	}
	stopLoops()
	_ = internal.Shutdown(shutCtx)
	log.Info("stopped")
	return runErr
}

// ensureMigrated applies migrations (role all with auto_migrate) or checks they were applied.
func ensureMigrated(ctx context.Context, cfg *config.Config, st *store.Store, log *slog.Logger) error {
	if cfg.Role == config.RoleAll && cfg.Database.AutoMigrate {
		if err := st.Migrate(ctx); err != nil {
			return fmt.Errorf("database migration failed: %w", err)
		}
		return nil
	}
	return WaitMigrated(ctx, st, log, 2*time.Minute)
}

// WaitMigrated waits until the schema is current (another pod or Job runs `avalok migrate`).
func WaitMigrated(ctx context.Context, st *store.Store, log *slog.Logger, wait time.Duration) error {
	deadline := time.Now().Add(wait)
	for {
		cur, latest, err := st.MigrationStatus(ctx)
		if err == nil && cur >= latest {
			return nil
		}
		if time.Now().After(deadline) {
			if err != nil {
				return fmt.Errorf("checking database schema: %w", err)
			}
			return fmt.Errorf("database schema is at version %d but this release needs %d\nhint: run `avalok migrate` (the Helm chart runs it as a pre-upgrade Job)", cur, latest)
		}
		log.Info("waiting for database migrations", "current", cur, "latest", latest)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
}

// advertiseAddr is how other replicas reach this hub's internal port.
func advertiseAddr(cfg *config.Config) string {
	if cfg.Hub.AdvertiseAddr != "" {
		return cfg.Hub.AdvertiseAddr
	}
	port := strings.TrimPrefix(portOf(cfg.Server.InternalAddr), ":")
	if ip := os.Getenv("POD_IP"); ip != "" {
		return net.JoinHostPort(ip, port)
	}
	host, _ := os.Hostname()
	return net.JoinHostPort(host, port)
}

func portOf(addr string) string {
	if i := strings.LastIndex(addr, ":"); i >= 0 {
		return addr[i:]
	}
	return ""
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

// hubPublicHandler serves agent enrollment and connections on hub-only replicas.
func hubPublicHandler(h *hub.Hub) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	mux.HandleFunc("POST /agent/v1/enroll", h.Gateway.ServeEnroll)
	mux.HandleFunc("GET /agent/v1/connect", h.Gateway.ServeConnect)
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "this is an Avalok hub; open the Avalok web address instead", http.StatusNotFound)
	})
	return mux
}

// internalHandler serves probes, metrics and hub RPC on the internal port.
func internalHandler(st *store.Store, br broker.Broker, h *hub.Hub, rpcToken string, ready *atomic.Bool) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /livez", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if !ready.Load() {
			http.Error(w, "starting or shutting down", http.StatusServiceUnavailable)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		if err := st.Ping(ctx); err != nil {
			http.Error(w, "database: "+err.Error(), http.StatusServiceUnavailable)
			return
		}
		if err := br.Ping(ctx); err != nil {
			http.Error(w, "broker: "+err.Error(), http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("ok"))
	})
	mux.Handle("GET /metrics", telemetry.Handler())
	if h != nil {
		mux.Handle("/internal/", h.RPCHandler(rpcToken))
	}
	return mux
}

// updateGauges copies component counters into Prometheus every few seconds.
func updateGauges(ctx context.Context, st *store.Store, h *hub.Hub) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	var lastLines uint64
	for {
		pctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		if st.Ping(pctx) == nil {
			telemetry.DBUp.Set(1)
		} else {
			telemetry.DBUp.Set(0)
		}
		cancel()
		if h != nil {
			m := h.Metrics()
			telemetry.HubUpstreams.Set(float64(m.Upstreams.Load()))
			telemetry.AgentsConnected.Set(float64(h.Gateway.Count()))
			if n := m.LinesIn.Load(); n >= lastLines {
				telemetry.HubLines.Add(float64(n - lastLines))
				lastLines = n
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
