// Command avalok-agent reads logs on a VM (files, journald, Docker, containerd, IIS, Windows
// Event Log) or inside a Kubernetes cluster and serves them to Avalok over an outbound
// WebSocket. See internal/agent and internal/agent/install/agent.example.yaml.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/avalokhq/avalok/internal/agent"
	"github.com/avalokhq/avalok/internal/agent/sources"
	"github.com/avalokhq/avalok/internal/version"
)

const serviceName = "avalok-agent"

// exitError carries an exit code without printing anything more.
type exitError int

func (e exitError) Error() string { return fmt.Sprintf("exit %d", int(e)) }

func main() {
	root := newRoot()
	if err := root.Execute(); err != nil {
		var ee exitError
		if errors.As(err, &ee) {
			os.Exit(int(ee))
		}
		fmt.Fprintln(os.Stderr, "avalok-agent: error:", err)
		os.Exit(1)
	}
}

// globals are flags shared by all commands.
type globals struct {
	config      string
	server      string
	token       string
	name        string
	mode        string
	stateDir    string
	stateSecret string
	labels      []string
	allowFiles  string
	logLevel    string
}

func (g *globals) configPath() string {
	if g.config != "" {
		return g.config
	}
	return agent.DefaultConfigPath()
}

func (g *globals) overrides() (agent.Overrides, error) {
	ov := agent.Overrides{
		Server: g.server, Token: g.token, Name: g.name, Mode: g.mode,
		StateDir: g.stateDir, StateSecret: g.stateSecret,
	}
	for _, l := range g.labels {
		m, err := agent.ParseLabels(l)
		if err != nil {
			return ov, fmt.Errorf("--labels: %w", err)
		}
		if ov.Labels == nil {
			ov.Labels = map[string]string{}
		}
		for k, v := range m {
			ov.Labels[k] = v
		}
	}
	ov.AllowFiles = splitComma(g.allowFiles)
	return ov, nil
}

func (g *globals) load(requireServer bool) (*agent.Config, error) {
	ov, err := g.overrides()
	if err != nil {
		return nil, err
	}
	cfg, err := agent.LoadConfig(g.config, g.config != "", ov)
	if err != nil {
		return nil, err
	}
	if g.logLevel != "" {
		cfg.LogLevel = g.logLevel
	}
	if err := cfg.Validate(requireServer); err != nil {
		return nil, err
	}
	return cfg, nil
}

func splitComma(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func newRoot() *cobra.Command {
	g := &globals{}
	root := &cobra.Command{
		Use:   "avalok-agent",
		Short: "Avalok agent: serves this machine's logs to Avalok over an outbound connection",
		Long: `avalok-agent connects out to your Avalok server and serves the logs this machine's
allow-list permits (files, journald, Docker, containerd, IIS, Windows Event Log), or pod logs
when it runs in a Kubernetes cluster (mode: cluster).

Without a command it runs the agent (same as "avalok-agent run").`,
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.NoArgs,
	}
	pf := root.PersistentFlags()
	pf.StringVarP(&g.config, "config", "c", "", "config file (default "+agent.DefaultConfigPath()+")")
	pf.StringVar(&g.server, "server", "", "Avalok URL, e.g. https://avalok.example.com")
	pf.StringVar(&g.token, "token", "", "one-time enrollment token (Fleet > Agents)")
	pf.StringVar(&g.name, "name", "", "agent name shown in Avalok (default: hostname)")
	pf.StringVar(&g.mode, "mode", "", "vm or cluster")
	pf.StringVar(&g.stateDir, "state-dir", "", "directory for the agent identity (default "+agent.DefaultStateDir()+")")
	pf.StringVar(&g.stateSecret, "state-secret", "", "cluster mode: keep the identity in this Kubernetes Secret")
	pf.StringArrayVar(&g.labels, "labels", nil, "labels k=v,k2=v2 (repeatable)")
	pf.StringVar(&g.allowFiles, "allow-files", "", "comma-separated file globs the agent may read")
	pf.StringVar(&g.logLevel, "log-level", "", "debug, info, warn or error")

	run := &cobra.Command{
		Use:   "run",
		Short: "Run the agent (default)",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return runCmd(g) },
	}
	root.RunE = run.RunE

	root.AddCommand(run, enrollCmd(g), installCmd(g), uninstallCmd(g), statusCmd(g), checkConfigCmd(g), versionCmd())
	return root
}

func parseLevel(s string) slog.Level {
	switch strings.ToLower(s) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	}
	return slog.LevelInfo
}

func runCmd(g *globals) error {
	if isWindowsService() {
		w, err := serviceLogWriter()
		if err != nil {
			return err
		}
		return runService(func(ctx context.Context) error { return runAgent(ctx, g, w) })
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return runAgent(ctx, g, os.Stderr)
}

func runAgent(ctx context.Context, g *globals, w io.Writer) error {
	ov, err := g.overrides()
	if err != nil {
		return err
	}
	level := new(slog.LevelVar)
	log := slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: level}))
	slog.SetDefault(log)
	a, err := agent.New(agent.Options{ConfigPath: g.config, Explicit: g.config != "", Overrides: ov, Log: log})
	if err != nil {
		log.Error("cannot start", "err", err)
		return err
	}
	lv := a.Config().LogLevel
	if g.logLevel != "" {
		lv = g.logLevel
	}
	level.Set(parseLevel(lv))
	a.WatchReload(ctx)
	err = a.Run(ctx)
	if err != nil {
		log.Error("agent stopped", "err", err)
	}
	return err
}

func enrollCmd(g *globals) *cobra.Command {
	var force bool
	c := &cobra.Command{
		Use:   "enroll",
		Short: "Exchange an enrollment token for this agent's identity",
		Long: `Enrolls the agent with the server using a one-time token and stores the identity in the
state directory. Does nothing when already enrolled with the same server unless --force is
given (use --force after the agent was revoked in Avalok).`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := g.load(true)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			if cfg.Token == "" {
				st, _, _ := agent.LoadState(ctx, cfg)
				if st.Enrolled() && !force {
					fmt.Printf("already enrolled as %s with %s\n", st.AgentID, st.Server)
					return nil
				}
				return errors.New("--token is required (create one under Fleet > Agents > Enroll agents)")
			}
			st, fresh, err := agent.EnrollNow(ctx, cfg, force)
			if err != nil {
				return err
			}
			if !fresh {
				fmt.Printf("already enrolled as %s with %s (use --force to enroll again)\n", st.AgentID, st.Server)
				return nil
			}
			if err := fixStateOwnership(cfg); err != nil {
				fmt.Fprintln(os.Stderr, "avalok-agent: warning:", err)
			}
			fmt.Printf("enrolled as %s (%s) with %s\n", st.AgentID, cfg.Name, st.Server)
			fmt.Println("restart the agent service to connect with the new identity")
			return nil
		},
	}
	c.Flags().BoolVar(&force, "force", false, "enroll again even if already enrolled")
	return c
}

func installCmd(g *globals) *cobra.Command {
	var o installOpts
	var proxy string
	c := &cobra.Command{
		Use:   "install",
		Short: "Install the agent as a service (systemd on Linux, Windows service)",
		Long: `Writes the config (creating it from the commented example when missing, otherwise updating
only the settings given as flags), registers the service and starts it. With --token the
agent is enrolled before the service starts. Safe to run again.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			o.ConfigPath = g.configPath()
			ov, err := g.overrides()
			if err != nil {
				return err
			}
			created, err := writeConfig(o.ConfigPath, configEdits{
				Server: ov.Server, Name: ov.Name, Mode: ov.Mode, StateDir: ov.StateDir,
				StateSecret: ov.StateSecret, Proxy: proxy, Labels: ov.Labels, AllowFiles: ov.AllowFiles,
			})
			if err != nil {
				return fmt.Errorf("writing %s: %w", o.ConfigPath, err)
			}
			if created {
				fmt.Printf("created %s\n", o.ConfigPath)
			} else {
				fmt.Printf("updated %s\n", o.ConfigPath)
			}
			// Load the written file only (the token is never stored in it).
			gcfg := *g
			gcfg.config = o.ConfigPath
			cfg, err := gcfg.load(false)
			if err != nil {
				return err
			}
			o.Config = cfg
			if err := installService(o); err != nil {
				return err
			}
			if g.token != "" {
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
				defer cancel()
				if err := cfg.Validate(true); err != nil {
					return err
				}
				st, fresh, err := agent.EnrollNow(ctx, cfg, false)
				if err != nil {
					return err
				}
				if err := fixStateOwnership(cfg); err != nil {
					fmt.Fprintln(os.Stderr, "avalok-agent: warning:", err)
				}
				if fresh {
					fmt.Printf("enrolled as %s\n", st.AgentID)
				}
			}
			if o.NoStart {
				return nil
			}
			if err := startService(); err != nil {
				return err
			}
			fmt.Println("service started; check with: avalok-agent status")
			return nil
		},
	}
	f := c.Flags()
	f.StringVar(&o.User, "user", "", "Linux: service user (default avalok-agent, created if missing; root reads every file)")
	f.BoolVar(&o.NoStart, "no-start", false, "register the service but do not start it")
	f.StringVar(&proxy, "proxy", "", `proxy URL to store in the config ("none" for direct)`)
	return c
}

func uninstallCmd(g *globals) *cobra.Command {
	var purge bool
	c := &cobra.Command{
		Use:   "uninstall",
		Short: "Stop and remove the service",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := g.load(false)
			if err != nil {
				if !purge {
					return err
				}
				cfg = nil
			}
			return uninstallService(g.configPath(), cfg, purge)
		},
	}
	c.Flags().BoolVar(&purge, "purge", false, "also delete the config and the agent identity")
	return c
}

func statusCmd(g *globals) *cobra.Command {
	var quiet bool
	var wait time.Duration
	c := &cobra.Command{
		Use:   "status",
		Short: "Show enrollment and connection status",
		Long: `Shows whether the agent is enrolled, the last successful connection and the last error.
--quiet prints nothing and exits 0 only when enrolled. --wait waits for the running service
to connect (exit 1 if it reports an error or does not connect in time).`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := g.load(false)
			if err != nil {
				if quiet {
					return exitError(2)
				}
				return err
			}
			ctx := context.Background()
			st, where, err := agent.LoadState(ctx, cfg)
			if quiet {
				if err != nil || !st.Enrolled() {
					return exitError(1)
				}
				return nil
			}
			code := 0
			if wait > 0 && err == nil && st.Enrolled() {
				start := time.Now()
				deadline := start.Add(wait)
				code = 1
				for time.Now().Before(deadline) {
					st, _, err = agent.LoadState(ctx, cfg)
					if err != nil {
						break
					}
					if st != nil && st.LastConnectedAt != nil && st.LastConnectedAt.After(start.Add(-3*time.Second)) {
						code = 0
						break
					}
					if st != nil && st.LastErrorAt != nil && st.LastErrorAt.After(start) {
						break
					}
					time.Sleep(500 * time.Millisecond)
				}
			}
			printStatus(cfg, st, where, err)
			if wait > 0 && code != 0 {
				if st.Enrolled() && st.LastError == "" {
					fmt.Println("\nnot connected yet; follow the logs to see progress")
				}
				return exitError(code)
			}
			if err != nil || !st.Enrolled() {
				return exitError(1)
			}
			return nil
		},
	}
	c.Flags().BoolVarP(&quiet, "quiet", "q", false, "no output; exit 0 when enrolled")
	c.Flags().DurationVar(&wait, "wait", 0, "wait up to this long for the service to connect")
	return c
}

func ago(t time.Time) string {
	d := time.Since(t).Round(time.Second)
	if d < 0 {
		d = 0
	}
	return t.Local().Format("2006-01-02 15:04:05") + " (" + d.String() + " ago)"
}

func printStatus(cfg *agent.Config, st *agent.State, where string, stErr error) {
	row := func(k, v string) { fmt.Printf("%-15s %s\n", k+":", v) }
	if cfg.Path != "" {
		row("Config", cfg.Path)
	} else {
		row("Config", "none found (using environment and flags)")
	}
	row("Server", orNone(cfg.Server))
	row("Mode", cfg.Mode)
	row("Service", serviceStatus())
	switch {
	case stErr != nil:
		row("Enrolled", "unknown: "+stErr.Error())
	case !st.Enrolled():
		row("Enrolled", "no (run: avalok-agent enroll --token <TOKEN>)")
	default:
		row("Enrolled", fmt.Sprintf("yes, agent %s since %s", st.AgentID, st.EnrolledAt.Local().Format("2006-01-02")))
		if st.Server != "" && st.Server != cfg.Server {
			row("Note", "enrolled with "+st.Server+", config says "+cfg.Server)
		}
	}
	row("State", where)
	if st != nil && st.LastConnectedAt != nil {
		row("Last connected", ago(*st.LastConnectedAt))
	} else if st.Enrolled() {
		row("Last connected", "never")
	}
	if st != nil && st.LastError != "" {
		at := ""
		if st.LastErrorAt != nil {
			at = " at " + ago(*st.LastErrorAt)
		}
		row("Last error", st.LastError+at)
	}
	row("Allowed", orNone(strings.Join(cfg.AllowedSummary(), ", ")))
	if len(cfg.Sources) > 0 {
		names := make([]string, 0, len(cfg.Sources))
		for _, s := range cfg.Sources {
			names = append(names, s.Name+" ("+s.Kind+")")
		}
		row("Sources", strings.Join(names, ", "))
	}
}

func orNone(s string) string {
	if s == "" {
		return "(none)"
	}
	return s
}

func checkConfigCmd(g *globals) *cobra.Command {
	return &cobra.Command{
		Use:   "check-config",
		Short: "Validate the config and the declared sources without connecting",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := g.load(true)
			if err != nil {
				return err
			}
			if cfg.Path == "" {
				fmt.Printf("no config file at %s; using environment and flags\n", g.configPath())
			} else {
				fmt.Printf("config %s is valid\n", cfg.Path)
			}
			fmt.Printf("server:  %s\nmode:    %s\nname:    %s\n", cfg.Server, cfg.Mode, cfg.Name)
			if len(cfg.Labels) > 0 {
				keys := make([]string, 0, len(cfg.Labels))
				for k := range cfg.Labels {
					keys = append(keys, k+"="+cfg.Labels[k])
				}
				sort.Strings(keys)
				fmt.Printf("labels:  %s\n", strings.Join(keys, ", "))
			}
			fmt.Printf("allowed: %s\n", orNone(strings.Join(cfg.AllowedSummary(), ", ")))
			bad := 0
			for _, s := range cfg.Sources {
				if s.Kind == "k8s-workload" {
					fmt.Printf("source %-20s ok (served through the cluster connector)\n", s.Name)
					continue
				}
				_, err := sources.New(s.Kind, s.Config, sources.Env{Allow: &cfg.Allow, Hostname: agent.Hostname()})
				if err != nil {
					bad++
					fmt.Printf("source %-20s ERROR: %v\n", s.Name, err)
					continue
				}
				fmt.Printf("source %-20s ok\n", s.Name)
			}
			if bad > 0 {
				return fmt.Errorf("%d declared source(s) are invalid or blocked by the allow-list", bad)
			}
			return nil
		},
	}
}

func versionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the version",
		Args:  cobra.NoArgs,
		Run: func(cmd *cobra.Command, _ []string) {
			fmt.Printf("avalok-agent %s (commit %s, built %s) %s/%s\n",
				version.Version, version.Commit, version.BuildDate, runtime.GOOS, runtime.GOARCH)
		},
	}
}
