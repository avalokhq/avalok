package ssh

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/avalokhq/avalok/internal/connector"
	"github.com/avalokhq/avalok/internal/connector/hostcmd"
	"github.com/avalokhq/avalok/internal/model"
	"github.com/avalokhq/avalok/internal/shellutil"
	"github.com/avalokhq/avalok/internal/sshclient"
)

const (
	maxTailFiles     = 50
	rescanInterval   = 30 * time.Second
	maxStatusPerProc = 50
)

// history tracks the one-time HistoryEnd call.
type history struct {
	emit connector.Emitter
	b    *hostcmd.Batcher
	done bool
}

func (h *history) end() {
	if !h.done {
		h.b.Flush()
		h.emit.HistoryEnd()
		h.done = true
	}
}

func newHistory(opts connector.TailOptions, emit connector.Emitter, b *hostcmd.Batcher) (*history, int) {
	h := &history{emit: emit, b: b}
	n := opts.HistoryLines
	if opts.Mode == connector.TailLive || n <= 0 {
		h.end()
	}
	return h, min(n, 10000)
}

// Tail implements connector.Tailer.
func (c *Conn) Tail(ctx context.Context, opts connector.TailOptions, emit connector.Emitter) error {
	b := hostcmd.NewBatcher(emit)
	defer b.Close()
	h, n := newHistory(opts, emit, b)
	switch c.src.Kind {
	case model.SourceFile:
		return c.tailFiles(ctx, opts.Path, h, n, b, emit)
	case model.SourceJournald:
		return c.tailJournal(ctx, h, n, b, emit)
	case model.SourceDocker:
		return c.tailTimestamped(ctx, h, n, b, emit, c.dockerCmds())
	case model.SourceContainerd:
		return c.tailTimestamped(ctx, h, n, b, emit, c.crictlCmds())
	}
	return connector.ErrNotSupported
}

// forwardStderr turns a process's stderr lines into status events and remembers the last.
func forwardStderr(p *sshclient.Process, emit connector.Emitter, prefix string) func() string {
	var mu sync.Mutex
	var last string
	done := make(chan struct{})
	go func() {
		defer close(done)
		count := 0
		_ = hostcmd.ScanLines(p.Stderr, 4096, func(line string) {
			line = strings.TrimSpace(strings.TrimPrefix(line, prefix))
			if line == "" {
				return
			}
			mu.Lock()
			last = line
			mu.Unlock()
			if count < maxStatusPerProc {
				state := "warning"
				if strings.Contains(line, "has been replaced") || strings.Contains(line, "has appeared") || strings.Contains(line, "truncated") {
					state = "info"
				}
				emit.Status(state, line)
			}
			count++
		})
	}()
	return func() string {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
		mu.Lock()
		defer mu.Unlock()
		return last
	}
}

func exitReason(what string, werr error, stderr string) error {
	if stderr != "" {
		return fmt.Errorf("%s stopped: %s", what, stderr)
	}
	if werr != nil {
		return fmt.Errorf("%s stopped: %w", what, werr)
	}
	return fmt.Errorf("%s stopped", what)
}

// ---- files ----

// tailTargets resolves the files to follow and whether the set can change over time.
func (c *Conn) tailTargets(ctx context.Context, only string) ([]string, bool, error) {
	if only != "" {
		p, err := (&browser{c: c}).checkFile(ctx, only)
		if err != nil {
			return nil, false, err
		}
		return []string{p}, false, nil
	}
	s := c.scope
	var script string
	if s.glob {
		script = "for f in " + s.quoted + "; do [ -f \"$f\" ] && printf '%s\\n' \"$f\"; done; true"
	} else {
		isDir, err := c.scopeIsDir(ctx)
		if err != nil {
			return nil, false, err
		}
		if !isDir {
			return []string{s.raw}, false, nil
		}
		script = "find " + s.quoted + " -mindepth 1 -maxdepth 1 \\( -type f -o -type l \\) 2>/dev/null; true"
	}
	res, err := c.run(ctx, script)
	if err != nil {
		return nil, true, err
	}
	var files []string
	for _, f := range strings.Split(string(res.Stdout), "\n") {
		if f == "" || compressedExt(f) != "" || (!s.glob && isRotated(path.Base(f))) {
			continue
		}
		files = append(files, f)
	}
	sort.Strings(files)
	return files, true, nil
}

func randomMarker() string {
	var b [8]byte
	rand.Read(b[:])
	return "__AVALOK_HISTORY_END_" + hex.EncodeToString(b[:]) + "__"
}

func (c *Conn) tailFiles(ctx context.Context, only string, h *history, n int, b *hostcmd.Batcher, emit connector.Emitter) error {
	return hostcmd.Follow(ctx, emit, isFatal, func(ctx context.Context, _ int) error {
		for {
			files, multi, err := c.tailTargets(ctx, only)
			if err != nil {
				return err
			}
			if len(files) == 0 {
				h.end()
				emit.Status("waiting", "no files match "+c.scope.raw+" yet")
				if !hostcmd.Sleep(ctx, 15*time.Second) {
					return ctx.Err()
				}
				continue
			}
			if len(files) > maxTailFiles {
				emit.Status("warning", fmt.Sprintf("%d files match; following the first %d", len(files), maxTailFiles))
				files = files[:maxTailFiles]
			}
			changed, err := c.followFiles(ctx, files, multi, h, n, b, emit)
			if !changed {
				return err
			}
			emit.Status("info", "the set of matching files changed; following the new set")
		}
	})
}

// followFiles runs one `tail -F` over files. It returns changed=true when a rescan found a
// different file set (the caller restarts with the new set).
func (c *Conn) followFiles(ctx context.Context, files []string, multi bool, h *history, n int, b *hostcmd.Batcher, emit connector.Emitter) (bool, error) {
	qf := shellutil.QuoteAll(files)
	marker := ""
	script := "exec tail -n 0 -F -- " + qf
	if !h.done {
		marker = randomMarker()
		per := max((n+len(files)-1)/len(files), 1)
		script = fmt.Sprintf("tail -n %d -- %s; printf '\\n%%s\\n' %s; %s", per, qf, marker, script)
	}
	proc, err := c.client.Start(ctx, script, c.sudo)
	if err != nil {
		return false, explain(err, c.sudo)
	}
	defer proc.Close()
	lastErr := forwardStderr(proc, emit, "tail: ")

	var changed atomic.Bool
	if multi {
		go func() {
			t := time.NewTicker(rescanInterval)
			defer t.Stop()
			for {
				select {
				case <-proc.Done():
					return
				case <-ctx.Done():
					return
				case <-t.C:
					now, _, err := c.tailTargets(ctx, "")
					if err != nil {
						continue
					}
					if len(now) > maxTailFiles {
						now = now[:maxTailFiles]
					}
					if !slices.Equal(now, files) {
						changed.Store(true)
						proc.Close()
						return
					}
				}
			}
		}()
	}

	set := make(map[string]bool, len(files))
	for _, f := range files {
		set[f] = true
	}
	cur := files[0]
	pendingBlank := 0
	add := func(text string) {
		for ; pendingBlank > 0; pendingBlank-- {
			b.Add(connector.Line{Instance: cur, Text: ""})
		}
		b.Add(connector.Line{Instance: cur, Text: text})
	}
	_ = hostcmd.ScanLines(proc.Stdout, hostcmd.MaxLineBytes, func(line string) {
		if marker != "" && !h.done {
			if line == marker {
				pendingBlank = 0 // the blank line printed before the marker
				h.end()
				return
			}
			if strings.HasSuffix(line, marker) {
				add(strings.TrimSuffix(line, marker))
				pendingBlank = 0
				h.end()
				return
			}
		}
		if multi || !h.done {
			if strings.HasPrefix(line, "==> ") && strings.HasSuffix(line, " <==") {
				if name := line[4 : len(line)-4]; set[name] {
					if pendingBlank > 0 {
						pendingBlank--
					}
					for ; pendingBlank > 0; pendingBlank-- {
						b.Add(connector.Line{Instance: cur, Text: ""})
					}
					cur = name
					return
				}
			}
			if line == "" {
				pendingBlank++
				return
			}
		}
		add(line)
	})
	werr := proc.Wait()
	if changed.Load() {
		return true, nil
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	h.end()
	return false, exitReason("tail", werr, lastErr())
}

// ---- journald ----

func (c *Conn) journalArgs() string {
	var args []string
	if u := c.cfg("unit"); u != "" {
		args = append(args, "-u", shellutil.Quote(u))
	}
	if id := c.cfg("identifier"); id != "" {
		args = append(args, "-t", shellutil.Quote(id))
	}
	if p := c.cfg("priority"); p != "" {
		args = append(args, "-p", shellutil.Quote(p))
	}
	return strings.Join(args, " ")
}

// journalLine converts one `journalctl -o json` record.
func journalLine(raw string) (connector.Line, string, bool) {
	var rec map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &rec); err != nil {
		return connector.Line{Text: raw}, "", raw != ""
	}
	str := func(k string) string {
		v, ok := rec[k]
		if !ok {
			return ""
		}
		var s string
		if json.Unmarshal(v, &s) == nil {
			return s
		}
		var bs []byte
		if json.Unmarshal(v, &bs) == nil { // binary fields are byte arrays
			return string(bs)
		}
		var ints []int
		if json.Unmarshal(v, &ints) == nil {
			out := make([]byte, len(ints))
			for i, x := range ints {
				out[i] = byte(x)
			}
			return string(out)
		}
		return ""
	}
	l := connector.Line{Text: strings.TrimRight(str("MESSAGE"), "\n")}
	if us, err := strconv.ParseInt(str("__REALTIME_TIMESTAMP"), 10, 64); err == nil {
		l.Time = time.UnixMicro(us).UTC()
	}
	l.Instance = str("SYSLOG_IDENTIFIER")
	if l.Instance == "" {
		l.Instance = str("_COMM")
	}
	if len(l.Text) > hostcmd.MaxLineBytes {
		l.Text = l.Text[:hostcmd.MaxLineBytes] + hostcmd.TruncatedMarker
	}
	return l, str("__CURSOR"), true
}

func (c *Conn) tailJournal(ctx context.Context, h *history, n int, b *hostcmd.Batcher, emit connector.Emitter) error {
	args := c.journalArgs()
	cursor := ""
	return hostcmd.Follow(ctx, emit, isFatal, func(ctx context.Context, _ int) error {
		if !h.done {
			res, err := c.run(ctx, fmt.Sprintf("journalctl --no-pager -o json -n %d %s", n, args))
			if err != nil {
				return err
			}
			for _, raw := range strings.Split(string(res.Stdout), "\n") {
				if l, cur, ok := journalLine(raw); ok {
					b.Add(l)
					if cur != "" {
						cursor = cur
					}
				}
			}
			h.end()
		}
		script := "exec journalctl --no-pager -o json -f " + args
		if cursor != "" {
			script += " --after-cursor=" + shellutil.Quote(cursor)
		} else {
			script += " -n 0"
		}
		proc, err := c.client.Start(ctx, script, c.sudo)
		if err != nil {
			return explain(err, c.sudo)
		}
		defer proc.Close()
		lastErr := forwardStderr(proc, emit, "")
		_ = hostcmd.ScanLines(proc.Stdout, 1<<20, func(raw string) {
			if l, cur, ok := journalLine(raw); ok {
				b.Add(l)
				if cur != "" {
					cursor = cur
				}
			}
		})
		werr := proc.Wait()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return explain(exitReason("journalctl", werr, lastErr()), c.sudo)
	})
}

// ---- docker / crictl ----

type tsCmds struct {
	what     string
	instance string
	// history returns the script printing the last n lines with timestamps.
	history func(ctx context.Context, n int) (string, error)
	// follow returns the script following from since (zero: from now).
	follow func(ctx context.Context, since time.Time) (string, error)
}

func (c *Conn) dockerCmds() tsCmds {
	q := shellutil.Quote(c.cfg("container"))
	return tsCmds{
		what:     "docker logs",
		instance: c.cfg("container"),
		history: func(context.Context, int) (string, error) {
			return "", nil
		},
		follow: func(_ context.Context, since time.Time) (string, error) {
			if since.IsZero() {
				return "exec docker logs -f --timestamps --tail 0 -- " + q, nil
			}
			return "exec docker logs -f --timestamps --since " + since.Format(time.RFC3339Nano) + " -- " + q, nil
		},
	}
}

func (c *Conn) crictlCmds() tsCmds {
	return tsCmds{
		what:     "crictl logs",
		instance: c.cfg("container"),
		history: func(ctx context.Context, n int) (string, error) {
			id, _, err := c.resolveCRI(ctx)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("crictl logs --timestamps --tail %d %s", n, shellutil.Quote(id)), nil
		},
		follow: func(ctx context.Context, since time.Time) (string, error) {
			id, _, err := c.resolveCRI(ctx)
			if err != nil {
				return "", err
			}
			if since.IsZero() {
				return "exec crictl logs -f --timestamps --tail 0 " + shellutil.Quote(id), nil
			}
			return "exec crictl logs -f --timestamps --since " + since.Format(time.RFC3339Nano) + " " + shellutil.Quote(id), nil
		},
	}
}

// parseTS splits "2024-01-02T15:04:05.123456789Z message".
func parseTS(line, stream, instance string) connector.Line {
	l := connector.Line{Instance: instance, Stream: stream, Text: line}
	if i := strings.IndexByte(line, ' '); i > 0 {
		if t, err := time.Parse(time.RFC3339Nano, line[:i]); err == nil {
			l.Time, l.Text = t.UTC(), line[i+1:]
		}
	} else if t, err := time.Parse(time.RFC3339Nano, line); err == nil {
		l.Time, l.Text = t.UTC(), ""
	}
	return l
}

func (c *Conn) tailTimestamped(ctx context.Context, h *history, n int, b *hostcmd.Batcher, emit connector.Emitter, cmds tsCmds) error {
	var mu sync.Mutex
	var last time.Time
	return hostcmd.Follow(ctx, emit, isFatal, func(ctx context.Context, _ int) error {
		if !h.done {
			script, err := cmds.history(ctx, n)
			if err != nil {
				return err
			}
			if script == "" { // docker
				script = fmt.Sprintf("docker logs --timestamps --tail %d -- %s", n, shellutil.Quote(c.cfg("container")))
			}
			res, err := c.run(ctx, script)
			if err != nil {
				return err
			}
			var lines []connector.Line
			for _, s := range []struct {
				out    []byte
				stream string
			}{{res.Stdout, "stdout"}, {res.Stderr, "stderr"}} {
				for _, raw := range strings.Split(strings.TrimSuffix(string(s.out), "\n"), "\n") {
					if raw != "" {
						lines = append(lines, parseTS(strings.TrimSuffix(raw, "\r"), s.stream, cmds.instance))
					}
				}
			}
			sort.SliceStable(lines, func(i, j int) bool { return lines[i].Time.Before(lines[j].Time) })
			for _, l := range lines {
				if len(l.Text) > hostcmd.MaxLineBytes {
					l.Text = l.Text[:hostcmd.MaxLineBytes] + hostcmd.TruncatedMarker
				}
				b.Add(l)
				if l.Time.After(last) {
					last = l.Time
				}
			}
			h.end()
		}
		mu.Lock()
		since := last
		mu.Unlock()
		script, err := cmds.follow(ctx, since)
		if err != nil {
			return err
		}
		proc, err := c.client.Start(ctx, script, c.sudo)
		if err != nil {
			return explain(err, c.sudo)
		}
		defer proc.Close()
		var lastErr string
		var wg sync.WaitGroup
		wg.Add(2)
		scan := func(stream string, r interface{ Read([]byte) (int, error) }) {
			defer wg.Done()
			_ = hostcmd.ScanLines(r, hostcmd.MaxLineBytes, func(raw string) {
				l := parseTS(raw, stream, cmds.instance)
				mu.Lock()
				defer mu.Unlock()
				if !since.IsZero() && !l.Time.IsZero() && !l.Time.After(since) {
					return // already delivered before the reconnect
				}
				if stream == "stderr" && l.Time.IsZero() {
					lastErr = raw // a CLI error, not a log line
					emit.Status("warning", raw)
					return
				}
				if l.Time.After(last) {
					last = l.Time
				}
				b.Add(l)
			})
		}
		go scan("stdout", proc.Stdout)
		go scan("stderr", proc.Stderr)
		wg.Wait()
		werr := proc.Wait()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		mu.Lock()
		defer mu.Unlock()
		return explain(exitReason(cmds.what, werr, lastErr), c.sudo)
	})
}

// criContainer is the subset of `crictl ps -o json` we use.
type criContainer struct {
	ID       string                 `json:"id"`
	PodID    string                 `json:"podSandboxId"`
	State    string                 `json:"state"`
	Created  string                 `json:"createdAt"`
	Image    struct{ Image string } `json:"image"`
	Metadata struct {
		Name string `json:"name"`
	} `json:"metadata"`
	Labels map[string]string `json:"labels"`
}

func parseCRI(out []byte) ([]criContainer, error) {
	var v struct {
		Containers []criContainer `json:"containers"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		return nil, fmt.Errorf("unexpected crictl output: %w", err)
	}
	return v.Containers, nil
}

// resolveCRI finds the container for the configured name or ID: running ones first,
// then the newest.
func (c *Conn) resolveCRI(ctx context.Context) (id, state string, err error) {
	want := c.cfg("container")
	res, err := c.run(ctx, "crictl ps -a -o json")
	if err != nil {
		return "", "", err
	}
	list, err := parseCRI(res.Stdout)
	if err != nil {
		return "", "", err
	}
	var best *criContainer
	for i := range list {
		ct := &list[i]
		if ct.Metadata.Name != want && ct.ID != want && !(len(want) >= 12 && strings.HasPrefix(ct.ID, want)) {
			continue
		}
		if best == nil {
			best = ct
			continue
		}
		bRun, cRun := best.State == "CONTAINER_RUNNING", ct.State == "CONTAINER_RUNNING"
		if cRun != bRun {
			if cRun {
				best = ct
			}
			continue
		}
		bc, _ := strconv.ParseInt(best.Created, 10, 64)
		cc, _ := strconv.ParseInt(ct.Created, 10, 64)
		if cc > bc {
			best = ct
		}
	}
	if best == nil {
		return "", "", errors.New("no container named " + want + " on this host (crictl ps -a)")
	}
	return best.ID, best.State, nil
}
