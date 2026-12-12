package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/avalokhq/avalok/internal/broker"
	"github.com/avalokhq/avalok/internal/config"
	"github.com/avalokhq/avalok/internal/secrets"
	"github.com/avalokhq/avalok/internal/store"
)

// doctor checks an installation step by step and explains each failure in plain words. It
// targets the problems people actually hit: "localhost" inside containers, databases on the
// host, wrong passwords, missing keys and blocked ports.
func doctorCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Check configuration, database, broker and networking, and explain any problem",
		Long: `Runs every startup check without starting the server and prints what is wrong and how to fix it.

  Docker:     docker compose run --rm avalok doctor
  Podman:     podman exec avalok /avalok doctor
  Kubernetes: kubectl -n avalok exec deploy/avalok -- /avalok doctor`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			d := &doctor{out: cmd.OutOrStdout()}
			d.run()
			fmt.Fprintln(d.out)
			if d.failed > 0 {
				fmt.Fprintf(d.out, "%d problem(s) found. Fix the items marked ✗ and run `avalok doctor` again.\n", d.failed)
				return exitError(1)
			}
			if d.warned > 0 {
				fmt.Fprintf(d.out, "Avalok can start. %d warning(s) above are worth a look.\n", d.warned)
			} else {
				fmt.Fprintln(d.out, "Everything looks good.")
			}
			return nil
		},
	}
}

type doctor struct {
	out            io.Writer
	failed, warned int
}

func (d *doctor) ok(name, msg string) { fmt.Fprintf(d.out, "  ✓ %-18s %s\n", name, msg) }

func (d *doctor) warn(name, msg, hint string) {
	d.warned++
	fmt.Fprintf(d.out, "  ! %-18s %s\n", name, msg)
	d.hint(hint)
}

func (d *doctor) fail(name, msg, hint string) {
	d.failed++
	fmt.Fprintf(d.out, "  ✗ %-18s %s\n", name, msg)
	d.hint(hint)
}

func (d *doctor) hint(h string) {
	for _, l := range strings.Split(strings.TrimSpace(h), "\n") {
		if l != "" {
			fmt.Fprintf(d.out, "    %-18s → %s\n", "", l)
		}
	}
}

func (d *doctor) section(title string) { fmt.Fprintf(d.out, "\n%s\n", title) }

// inContainer reports whether we run in Docker, Podman or Kubernetes.
func inContainer() string {
	if os.Getenv("KUBERNETES_SERVICE_HOST") != "" {
		return "kubernetes"
	}
	if _, err := os.Stat("/run/.containerenv"); err == nil {
		return "podman"
	}
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return "docker"
	}
	return ""
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (d *doctor) run() {
	d.section("Configuration")
	cfg, err := config.Load(configPath)
	if err != nil {
		d.fail("config", err.Error(), "Fix the file or variable named above.")
		return
	}
	src := "environment variables"
	if p := firstNonEmptyStr(configPath, os.Getenv("AVALOK_CONFIG")); p != "" {
		src = p + " + environment variables"
	}
	d.ok("source", src)
	d.ok("role", string(cfg.Role))
	env := inContainer()
	if env != "" {
		d.ok("runtime", "running inside "+env)
	} else {
		d.ok("runtime", "running directly on this machine")
	}
	if err := cfg.Validate(); err != nil {
		d.fail("settings", "invalid", strings.TrimPrefix(err.Error(), "configuration problems:\n"))
	} else {
		d.ok("settings", "valid")
	}

	d.section("Encryption key")
	if cfg.Secrets.KEK == "" {
		d.fail("kek", "AVALOK_SECRETS_KEK is not set", "Generate one: openssl rand -base64 32  (or: avalok admin generate-key)\nStore it safely: without it, saved credentials cannot be decrypted.")
	} else if _, err := secrets.New(cfg.Secrets.KEK, cfg.Secrets.PreviousKEKs); err != nil {
		d.fail("kek", err.Error(), "The key must be 32 random bytes, base64-encoded (44 characters).")
	} else {
		d.ok("kek", "valid")
	}

	d.checkDatabase(cfg, env)
	d.checkBroker(cfg, env)
	d.checkPorts(cfg)

	d.section("Access")
	if cfg.Server.PublicURL == "" {
		d.warn("public url", "not set", "Set AVALOK_PUBLIC_URL to the address people type in the browser (e.g. https://avalok.example.com).\nSSO and agent install commands need it.")
	} else {
		d.ok("public url", cfg.Server.PublicURL)
	}
	sso := len(cfg.Auth.AllOIDC()) + len(cfg.Auth.AllSAML())
	switch {
	case !cfg.Auth.Local && sso == 0:
		d.warn("sign-in", "local sign-in is off and no SSO provider is configured here", "Unless providers were added in the UI, nobody can sign in. Set AVALOK_AUTH_LOCAL=true to recover.")
	case sso > 0:
		d.ok("sign-in", fmt.Sprintf("%d SSO provider(s) from configuration; local sign-in %s", sso, onOff(cfg.Auth.Local)))
	default:
		d.ok("sign-in", "local admin account (add SSO later under Admin > SSO settings)")
	}
}

func (d *doctor) checkDatabase(cfg *config.Config, env string) {
	d.section("Database")
	d.ok("url", cfg.RedactedDatabaseURL())
	host, port := cfg.Database.Host, cfg.Database.Port
	if cfg.Database.URL != "" {
		if h, p, ok := hostPortFromURL(cfg.Database.URL); ok {
			host, port = h, p
		}
	}
	if env != "" && isLoopback(host) {
		d.fail("host", fmt.Sprintf("%q points at this container, not at your database", host), loopbackHint(env))
		return
	}
	if host == "host.docker.internal" && env == "" {
		d.warn("host", "host.docker.internal only resolves inside containers", "Running directly on the machine? Use localhost instead.")
	}
	addrs, err := net.LookupHost(host)
	if err != nil {
		hint := "Check the spelling of AVALOK_DATABASE_HOST."
		switch env {
		case "docker", "podman":
			hint += "\nIn Compose, use the database service name (e.g. postgres) and make sure both services share a network."
		case "kubernetes":
			hint += "\nIn Kubernetes, use the Service name, e.g. avalok-postgresql or my-db.my-namespace.svc."
		}
		d.fail("dns", fmt.Sprintf("cannot resolve %q: %v", host, err), hint)
		return
	}
	d.ok("dns", fmt.Sprintf("%s → %s", host, strings.Join(addrs, ", ")))

	conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), 5*time.Second)
	if err != nil {
		d.fail("network", fmt.Sprintf("cannot reach %s:%d: %v", host, port, err),
			"Is PostgreSQL running and listening on that port?\nIf it runs on the host machine, it must listen on more than 127.0.0.1 (listen_addresses = '*')\nand pg_hba.conf must allow this machine's address. Firewalls can also block the port.")
		return
	}
	conn.Close()
	d.ok("network", fmt.Sprintf("%s:%d is reachable", host, port))

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	box, err := secrets.New(cfg.Secrets.KEK, cfg.Secrets.PreviousKEKs)
	if err != nil {
		box = nil
	}
	st, err := store.Open(ctx, store.Options{URL: cfg.DatabaseURL(), MaxConns: 2, Wait: 5 * time.Second, Log: cliLogger(), Box: box})
	if err != nil {
		var ce *store.ConnectError
		if asErr(err, &ce) {
			d.fail("login", ce.Err.Error(), store.Diagnose(ce.Err, ce.Host))
		} else {
			d.fail("login", err.Error(), "")
		}
		return
	}
	defer st.Close()
	ver, _ := st.ServerVersion(ctx)
	d.ok("login", "connected ("+firstNonEmptyStr(ver, "PostgreSQL")+")")
	cur, latest, err := st.MigrationStatus(ctx)
	switch {
	case err != nil:
		d.fail("schema", err.Error(), "")
	case cur == 0:
		d.warn("schema", "empty database", "This is normal for a new install: `avalok run` (role all) or `avalok migrate` creates the tables.")
	case cur < latest:
		d.warn("schema", fmt.Sprintf("version %d, this release needs %d", cur, latest), "Run `avalok migrate` (role all does it automatically on start).")
	default:
		d.ok("schema", fmt.Sprintf("up to date (version %d)", cur))
	}
}

func loopbackHint(env string) string {
	switch env {
	case "kubernetes":
		return "Inside a pod, localhost is the pod itself. Use the database Service name,\ne.g. AVALOK_DATABASE_HOST=avalok-postgresql (bundled) or your managed database's hostname."
	default:
		return "Inside a container, localhost is the container itself.\n" +
			"• Database in the same Compose project: AVALOK_DATABASE_HOST=postgres (the service name).\n" +
			"• Database on the host machine: AVALOK_DATABASE_HOST=host.docker.internal\n" +
			"  (Linux: add `extra_hosts: [\"host.docker.internal:host-gateway\"]`; Podman: host.containers.internal),\n" +
			"  and make PostgreSQL listen on more than 127.0.0.1.\n" +
			"• Easiest: use the bundled database in deploy/compose/compose.yaml."
	}
}

func (d *doctor) checkBroker(cfg *config.Config, env string) {
	d.section("Broker")
	if cfg.Broker.Mode != "nats" {
		if cfg.Role == config.RoleAll {
			d.ok("mode", "memory (single process; fine for one replica)")
		} else {
			d.fail("mode", "memory, but role "+string(cfg.Role)+" runs with other processes", "Set AVALOK_BROKER_MODE=nats and AVALOK_BROKER_NATS_URL.")
		}
		return
	}
	if env != "" && strings.Contains(cfg.Broker.NATSURL, "localhost") {
		d.fail("url", cfg.Broker.NATSURL+" points at this container", "Use the NATS Service name, e.g. nats://avalok-nats:4222.")
		return
	}
	b, err := broker.Open("nats", cfg.Broker.NATSURL, cliLogger())
	if err != nil {
		d.fail("connect", err.Error(), "Check that NATS is running and AVALOK_BROKER_NATS_URL is right.")
		return
	}
	defer b.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := b.Ping(ctx); err != nil {
		d.fail("ping", err.Error(), "")
		return
	}
	d.ok("connect", cfg.Broker.NATSURL)
}

func (d *doctor) checkPorts(cfg *config.Config) {
	d.section("Ports")
	for _, p := range []struct{ name, addr, env string }{
		{"web/api", cfg.Server.Addr, "AVALOK_SERVER_ADDR"},
		{"internal", cfg.Server.InternalAddr, "AVALOK_SERVER_INTERNAL_ADDR"},
	} {
		ln, err := net.Listen("tcp", p.addr)
		if err != nil {
			d.warn(p.name, p.addr+" is in use", "Fine if Avalok is already running here; otherwise another program holds the port.\nChange it with "+p.env+".")
			continue
		}
		ln.Close()
		d.ok(p.name, p.addr+" is free")
	}
	if cfg.Server.TLSCert != "" {
		for _, f := range []string{cfg.Server.TLSCert, cfg.Server.TLSKey} {
			if _, err := os.Stat(f); err != nil {
				d.fail("tls", err.Error(), "Mount the certificate and key, or terminate TLS at your ingress/proxy instead.")
			}
		}
	}
}

func hostPortFromURL(raw string) (string, int, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return "", 0, false
	}
	port := 5432
	if p, err := strconv.Atoi(u.Port()); err == nil {
		port = p
	}
	return u.Hostname(), port, true
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

func firstNonEmptyStr(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}
