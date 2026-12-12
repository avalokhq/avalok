// Package sources implements the log sources an avalok-agent can read locally: files,
// journald, Docker, containerd (CRI log files), IIS and the Windows Event Log.
//
// Every source enforces the agent's local allow-list (Allow) before it touches the filesystem
// or spawns a process. File paths are cleaned, checked, resolved with EvalSymlinks and checked
// again, so symlinks cannot escape the allow-list.
package sources

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"time"

	"github.com/avalokhq/avalok/internal/agentproto"
	"github.com/avalokhq/avalok/internal/connector"
	"github.com/avalokhq/avalok/internal/model"
)

// Source is one local source built from a SourceRef.
type Source interface {
	// Tail streams lines until ctx is cancelled. It follows connector.Tailer semantics.
	Tail(ctx context.Context, opts connector.TailOptions, emit connector.Emitter) error
	// Check reports whether the source is readable right now.
	Check(ctx context.Context) model.Status
	// Browser returns nil for non-browsable kinds.
	Browser() connector.Browser
}

// Env is what sources need from the agent.
type Env struct {
	Allow    *Allow
	Hostname string
	Log      *slog.Logger
}

// ErrNotAllowed is returned when the local allow-list denies an operation.
var ErrNotAllowed = errors.New("not allowed by the agent's local allow-list")

func notAllowed(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrNotAllowed, fmt.Sprintf(format, args...))
}

func unsupported(format string, args ...any) error {
	return fmt.Errorf("%w: %s", connector.ErrNotSupported, fmt.Sprintf(format, args...))
}

func notFound(format string, args ...any) error {
	return fmt.Errorf("%w: %s", connector.ErrNotFound, fmt.Sprintf(format, args...))
}

// invalidConfig is reported as an internal error with a clear message.
func invalidConfig(format string, args ...any) error {
	return fmt.Errorf("invalid source config: "+format, args...)
}

// ErrorCode maps an error to an agentproto error code.
func ErrorCode(err error) string {
	switch {
	case errors.Is(err, ErrNotAllowed), errors.Is(err, fs.ErrPermission):
		return agentproto.CodeNotAllowed
	case errors.Is(err, connector.ErrNotFound), errors.Is(err, fs.ErrNotExist):
		return agentproto.CodeNotFound
	case errors.Is(err, connector.ErrNotSupported):
		return agentproto.CodeUnsupported
	}
	return agentproto.CodeInternal
}

// New builds a local source for kind/config. It validates the config against the allow-list
// but does not start reading.
func New(kind string, cfg map[string]any, env Env) (Source, error) {
	if env.Allow == nil {
		return nil, notAllowed("no allow-list configured")
	}
	if env.Log == nil {
		env.Log = slog.Default()
	}
	if cfg == nil {
		cfg = map[string]any{}
	}
	switch model.SourceKind(kind) {
	case model.SourceFile:
		return newFileSource(cfg, env)
	case model.SourceJournald:
		if !env.Allow.Journald.Enabled() {
			return nil, notAllowed("journald is not enabled (allow.journald)")
		}
		return newJournald(cfg, env)
	case model.SourceDocker:
		if !env.Allow.Docker {
			return nil, notAllowed("docker is not enabled (allow.docker)")
		}
		return newDocker(cfg, env)
	case model.SourceContainerd:
		if !env.Allow.Containerd {
			return nil, notAllowed("containerd is not enabled (allow.containerd)")
		}
		return newContainerd(cfg, env)
	case model.SourceIIS:
		if !env.Allow.IIS {
			return nil, notAllowed("iis is not enabled (allow.iis)")
		}
		return newIIS(cfg, env)
	case model.SourceEventLog:
		if len(env.Allow.EventLog) == 0 {
			return nil, notAllowed("no event log channels are allowed (allow.eventlog)")
		}
		return newEventLog(cfg, env)
	case model.SourceK8sWorkload:
		return nil, unsupported("k8s-workload sources need an agent in cluster mode")
	}
	return nil, unsupported("unknown source kind %q", kind)
}

// Kinds lists the kinds this build can serve on this OS (for diagnostics).
func Kinds() []model.SourceKind {
	return []model.SourceKind{model.SourceFile, model.SourceJournald, model.SourceDocker,
		model.SourceContainerd, model.SourceIIS, model.SourceEventLog}
}

// ---- shared helpers ----

const (
	// maxLineBytes truncates very long lines so a single frame stays small.
	maxLineBytes = 64 << 10
	truncMark    = " …[truncated]"
)

func truncate(s string) string {
	if len(s) > maxLineBytes {
		return s[:maxLineBytes] + truncMark
	}
	return s
}

func statusOK(msg string) model.Status {
	now := time.Now()
	return model.Status{Health: model.HealthOK, Message: msg, CheckedAt: &now}
}

func statusDown(err error) model.Status {
	now := time.Now()
	return model.Status{Health: model.HealthDown, Message: err.Error(), CheckedAt: &now}
}

func statusDegraded(msg string) model.Status {
	now := time.Now()
	return model.Status{Health: model.HealthDegraded, Message: msg, CheckedAt: &now}
}

// sleep waits d or until ctx is done; it reports false when ctx ended.
func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// backoff doubles d up to max.
func backoff(d, max time.Duration) time.Duration {
	d *= 2
	if d > max {
		return max
	}
	return d
}

func cfgString(cfg map[string]any, key string) string { return connector.ConfigString(cfg, key) }

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
