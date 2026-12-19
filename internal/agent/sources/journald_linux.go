//go:build linux

package sources

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/avalokhq/avalok/internal/connector"
	"github.com/avalokhq/avalok/internal/model"
)

// journaldSource runs journalctl. History uses a bounded `journalctl -n N` so the end of the
// history is known exactly, then follows with `--after-cursor` so nothing is lost or repeated
// across journalctl restarts.
//
// Config: unit, identifier, priority (name or 0-7; that level and more severe).
type journaldSource struct {
	env        Env
	unit       string
	identifier string
	priority   string
}

func newJournald(cfg map[string]any, env Env) (Source, error) {
	s := &journaldSource{
		env:        env,
		unit:       strings.TrimSpace(cfgString(cfg, "unit")),
		identifier: strings.TrimSpace(cfgString(cfg, "identifier")),
	}
	p, ok := journalPriority(cfgString(cfg, "priority"))
	if !ok {
		return nil, invalidConfig("priority must be emerg..debug or 0-7")
	}
	s.priority = p
	if !validJournalArg(s.unit) || !validJournalArg(s.identifier) {
		return nil, invalidConfig("unit and identifier must not start with '-'")
	}
	a := env.Allow
	switch {
	case s.unit != "":
		if !a.UnitAllowed(s.unit) {
			return nil, notAllowed("journald unit %s", s.unit)
		}
	case !a.Journald.All:
		return nil, notAllowed("reading the whole journal needs allow.journald: true; set a unit")
	}
	return s, nil
}

func (s *journaldSource) args(extra ...string) []string {
	args := []string{"--no-pager", "-q", "-o", "json"}
	if s.unit != "" {
		args = append(args, "-u", s.unit)
	}
	if s.identifier != "" {
		args = append(args, "-t", s.identifier)
	}
	if s.priority != "" {
		args = append(args, "-p", s.priority)
	}
	return append(args, extra...)
}

// run starts journalctl and streams parsed lines in batches; it returns the last cursor seen.
func (s *journaldSource) run(ctx context.Context, args []string, emit func([]connector.Line)) (string, error) {
	cmd := exec.CommandContext(ctx, "journalctl", args...)
	cmd.WaitDelay = 2 * time.Second
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return "", unsupported("journalctl is not installed")
		}
		return "", err
	}
	lines := make(chan []byte, 256)
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(out)
		sc.Buffer(make([]byte, 256<<10), 4<<20)
		for sc.Scan() {
			b := append([]byte(nil), sc.Bytes()...)
			select {
			case lines <- b:
			case <-ctx.Done():
				return
			}
		}
	}()
	var (
		cursor string
		batch  []connector.Line
	)
	flush := func() {
		if len(batch) > 0 {
			emit(batch)
			batch = nil
		}
	}
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
loop:
	for {
		select {
		case b, ok := <-lines:
			if !ok {
				break loop
			}
			if l, c, ok := parseJournalLine(b); ok {
				batch = append(batch, l)
				if c != "" {
					cursor = c
				}
			}
			if len(batch) >= emitBatch {
				flush()
			}
		case <-tick.C:
			flush()
		}
	}
	flush()
	err = cmd.Wait()
	if ctx.Err() != nil {
		return cursor, nil
	}
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if strings.Contains(msg, "insufficient permissions") || strings.Contains(msg, "Permission denied") {
			return cursor, fmt.Errorf("%w: journalctl: %s (add the agent user to the systemd-journal group)", ErrNotAllowed, msg)
		}
		if msg == "" {
			msg = err.Error()
		}
		return cursor, fmt.Errorf("journalctl: %s", msg)
	}
	return cursor, nil
}

func (s *journaldSource) Tail(ctx context.Context, opts connector.TailOptions, emit connector.Emitter) error {
	cursor := ""
	if opts.Mode != connector.TailLive && opts.HistoryLines > 0 {
		c, err := s.run(ctx, s.args("-n", strconv.Itoa(opts.HistoryLines)), emit.Lines)
		if err != nil {
			return err
		}
		cursor = c
	}
	emit.HistoryEnd()
	delay := time.Second
	for ctx.Err() == nil {
		extra := []string{"-f", "-n", "0"}
		if cursor != "" {
			extra = []string{"-f", "--after-cursor", cursor}
		}
		started := time.Now()
		c, err := s.run(ctx, s.args(extra...), emit.Lines)
		if c != "" {
			cursor = c
		}
		if ctx.Err() != nil {
			return nil
		}
		if errors.Is(err, ErrNotAllowed) || errors.Is(err, connector.ErrNotSupported) {
			return err
		}
		if time.Since(started) > time.Minute {
			delay = time.Second
		}
		msg := "journalctl exited, restarting"
		if err != nil {
			msg = err.Error() + ", restarting"
		}
		emit.Status("reconnecting", msg)
		if !sleep(ctx, delay) {
			return nil
		}
		delay = backoff(delay, 30*time.Second)
	}
	return nil
}

func (s *journaldSource) Check(ctx context.Context) model.Status {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	n := 0
	if _, err := s.run(ctx, s.args("-n", "1"), func(l []connector.Line) { n += len(l) }); err != nil {
		return statusDown(err)
	}
	if n == 0 {
		return statusDegraded("no journal entries match yet")
	}
	return statusOK("journal readable")
}

func (s *journaldSource) Browser() connector.Browser { return nil }

// journalUnits lists the systemd units that have entries in the journal.
func journalUnits(ctx context.Context) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "journalctl", "--no-pager", "-F", "_SYSTEMD_UNIT")
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && len(ee.Stderr) > 0 {
			return nil, fmt.Errorf("journalctl: %s", strings.TrimSpace(string(ee.Stderr)))
		}
		return nil, fmt.Errorf("journalctl: %w", err)
	}
	var units []string
	for _, u := range strings.Split(string(out), "\n") {
		if u = strings.TrimSpace(u); u != "" && validJournalArg(u) {
			units = append(units, u)
		}
	}
	sort.Strings(units)
	return units, nil
}
