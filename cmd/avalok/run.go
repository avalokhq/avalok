package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/avalokhq/avalok/internal/app"
	"github.com/avalokhq/avalok/internal/config"
	"github.com/avalokhq/avalok/internal/store"
)

func runCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "run",
		Short: "Start the server (the role comes from AVALOK_ROLE: all, api, hub or worker)",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return runServer(cmd.Context()) },
	}
}

func runServer(context.Context) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	ring := newLogRing(2000)
	log := newLogger(cfg.Log, io.MultiWriter(os.Stdout, ring))
	slog.SetDefault(log)
	ctx, stop := signalContext()
	defer stop()
	if err := app.Run(ctx, cfg, log, ring); err != nil {
		log.Error("avalok stopped with an error", "error", err)
		fmt.Fprintln(os.Stderr, "\n"+err.Error())
		if hint := hintFor(err); hint != "" {
			fmt.Fprintln(os.Stderr, "\n"+hint)
		}
		return exitError(1)
	}
	return nil
}

// loadConfig loads and validates configuration, printing every problem at once.
func loadConfig() (*config.Config, error) {
	cfg, err := config.Load(configPath)
	if err != nil {
		return nil, err
	}
	if err := cfg.Validate(); err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		fmt.Fprintln(os.Stderr, "\nRun `avalok doctor` for a full check. Docs: https://avalok.dev/docs/configuration/")
		return nil, exitError(2)
	}
	return cfg, nil
}

func hintFor(err error) string {
	var ce *store.ConnectError
	if asErr(err, &ce) {
		return "Run `avalok doctor` to test the database connection step by step."
	}
	return ""
}

func newLogger(c config.LogConfig, w io.Writer) *slog.Logger {
	var lvl slog.Level
	switch strings.ToLower(c.Level) {
	case "debug":
		lvl = slog.LevelDebug
	case "warn", "warning":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}
	opts := &slog.HandlerOptions{Level: lvl}
	if strings.ToLower(c.Format) == "text" {
		return slog.New(slog.NewTextHandler(w, opts))
	}
	return slog.New(slog.NewJSONHandler(w, opts))
}

// logRing keeps the last N log lines for the support bundle.
type logRing struct {
	mu    sync.Mutex
	lines []string
	next  int
	full  bool
}

func newLogRing(n int) *logRing { return &logRing{lines: make([]string, n)} }

func (r *logRing) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, l := range strings.Split(strings.TrimRight(string(p), "\n"), "\n") {
		r.lines[r.next] = l
		r.next = (r.next + 1) % len(r.lines)
		if r.next == 0 {
			r.full = true
		}
	}
	return len(p), nil
}

// Recent implements api.LogSource.
func (r *logRing) Recent() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.full {
		return append([]string(nil), r.lines[:r.next]...)
	}
	return append(append([]string(nil), r.lines[r.next:]...), r.lines[:r.next]...)
}

// cliLogger is a quiet text logger for one-shot commands.
func cliLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
}

// openStore connects for one-shot commands, waiting up to wait for the database.
func openStore(ctx context.Context, cfg *config.Config, wait time.Duration) (*store.Store, error) {
	c := *cfg
	c.Database.ConnectTimeout = wait
	st, _, err := app.Open(ctx, &c, cliLogger())
	return st, err
}
