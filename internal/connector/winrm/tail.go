package winrm

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/avalokhq/avalok/internal/connector"
	"github.com/avalokhq/avalok/internal/connector/hostcmd"
	"github.com/avalokhq/avalok/internal/model"
)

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

// Tail implements connector.Tailer.
func (c *Conn) Tail(ctx context.Context, opts connector.TailOptions, emit connector.Emitter) error {
	b := hostcmd.NewBatcher(emit)
	defer b.Close()
	h := &history{emit: emit, b: b}
	n := min(opts.HistoryLines, 10000)
	if opts.Mode == connector.TailLive || n <= 0 {
		h.end()
	}
	switch c.src.Kind {
	case model.SourceFile, model.SourceIIS:
		return c.tailFile(ctx, opts.Path, h, n, b, emit)
	case model.SourceEventLog:
		return c.tailEvents(ctx, h, n, b, emit)
	}
	return connector.ErrNotSupported
}

func boolNum(v bool) int {
	if v {
		return 1
	}
	return 0
}

// lineSplitter turns data chunks of one file into lines.
type lineSplitter struct {
	b        *hostcmd.Batcher
	instance string
	partial  []byte
	skipping bool // inside an over-long line that was already emitted truncated
}

func (s *lineSplitter) emit(line []byte) {
	line = bytes.TrimSuffix(line, []byte("\r"))
	s.b.Add(connector.Line{Instance: s.instance, Text: string(line)})
}

func (s *lineSplitter) write(data []byte) {
	s.partial = append(s.partial, data...)
	for {
		i := bytes.IndexByte(s.partial, '\n')
		if i < 0 {
			if len(s.partial) > hostcmd.MaxLineBytes {
				if !s.skipping {
					s.b.Add(connector.Line{Instance: s.instance, Text: string(s.partial[:hostcmd.MaxLineBytes]) + hostcmd.TruncatedMarker})
				}
				s.partial, s.skipping = s.partial[:0], true
			}
			return
		}
		if s.skipping {
			s.skipping = false
		} else if i > hostcmd.MaxLineBytes {
			s.b.Add(connector.Line{Instance: s.instance, Text: string(s.partial[:hostcmd.MaxLineBytes]) + hostcmd.TruncatedMarker})
		} else {
			s.emit(s.partial[:i])
		}
		s.partial = s.partial[i+1:]
	}
}

// flush emits a pending incomplete line (on file switch).
func (s *lineSplitter) flush() {
	if len(s.partial) > 0 && !s.skipping {
		s.emit(s.partial)
	}
	s.partial, s.skipping = nil, false
}

func (c *Conn) tailFile(ctx context.Context, only string, h *history, n int, b *hostcmd.Batcher, emit connector.Emitter) error {
	var (
		curPath string
		curPos  int64 = -1
	)
	return hostcmd.Follow(ctx, emit, isFatal, func(ctx context.Context, attempt int) error {
		s, err := c.root(ctx)
		if err != nil {
			return err
		}
		target, filter, mode := s.raw, s.filter, "auto"
		switch {
		case only != "":
			cp, _, err := (&browser{c: c}).checkFile(ctx, only)
			if err != nil {
				return err
			}
			target, filter, mode = cp, "", "file"
		case s.filter != "":
			mode = "dir"
		case s.dirOnly:
			mode, filter = "dir", "*.log"
		}
		script := fmt.Sprintf("$P=%s;$F=%s;$Mode=%s;$N=%d;$Hist=%d;$RPath=%s;$RPos=%d\n%s",
			ps(target), ps(filter), ps(mode), n, boolNum(!h.done), ps(curPath), curPos, tailFilePS)
		proc, err := c.client.Start(ctx, script)
		if err != nil {
			return err
		}
		defer proc.Close()
		sp := &lineSplitter{b: b, instance: curPath}
		waiting := false
		var lastErr string
		scanErr := hostcmd.ScanLines(proc.Stdout, 1<<20, func(line string) {
			line = strings.TrimPrefix(line, "\ufeff")
			kind, rest, _ := strings.Cut(line, " ")
			switch kind {
			case "D":
				data, err := base64.StdEncoding.DecodeString(rest)
				if err != nil {
					return
				}
				sp.write(data)
				curPos += int64(len(data))
				waiting = false
			case "S":
				sp.flush()
				pos, p, _ := strings.Cut(rest, " ")
				prev := curPath
				curPath = p
				curPos, _ = strconv.ParseInt(pos, 10, 64)
				sp.instance = p
				if prev != "" && !strings.EqualFold(prev, p) {
					emit.Status("info", "now following "+p)
				}
				waiting = false
			case "R":
				sp.flush()
				curPos = 0
				emit.Status("info", "file was truncated or replaced; reading from the start")
			case "H":
				h.end()
			case "W":
				if !waiting {
					emit.Status("waiting", "no file matches "+s.display()+" yet")
					waiting = true
				}
			case "E":
				if rest != lastErr {
					emit.Status("warning", rest)
					lastErr = rest
				}
			}
		})
		// Resume after the last complete line on reconnect.
		curPos -= int64(len(sp.partial))
		if ctx.Err() != nil {
			return ctx.Err()
		}
		h.end()
		if scanErr != nil {
			return explain(scanErr)
		}
		if msg := proc.Stderr(); msg != "" {
			return errors.New(msg)
		}
		return errors.New("tail script ended")
	})
}

// ---- event log ----

var levelCond = map[string]string{
	"critical":    "Level=1",
	"error":       "(Level=1 or Level=2)",
	"warning":     "(Level=1 or Level=2 or Level=3)",
	"information": "(Level=0 or Level=1 or Level=2 or Level=3 or Level=4)",
}

var levelNames = map[int]string{0: "Information", 1: "Critical", 2: "Error", 3: "Warning", 4: "Information", 5: "Verbose"}

// xpathLiteral quotes s for XPath 1.0 (which has no escapes).
func xpathLiteral(s string) (string, error) {
	switch {
	case !strings.Contains(s, "'"):
		return "'" + s + "'", nil
	case !strings.Contains(s, `"`):
		return `"` + s + `"`, nil
	}
	return "", connector.Invalid("provider", "Provider names with both ' and \" are not supported")
}

func (c *Conn) eventCond() (string, error) {
	var conds []string
	if p := strings.TrimSpace(c.cfg("provider")); p != "" {
		lit, err := xpathLiteral(p)
		if err != nil {
			return "", err
		}
		conds = append(conds, "Provider[@Name="+lit+"]")
	}
	if l := levelCond[c.cfg("level")]; l != "" {
		conds = append(conds, l)
	}
	return strings.Join(conds, " and "), nil
}

// eventLine parses "V rid ms level id b64provider b64message".
func eventLine(rest string) (rid int64, l connector.Line, ok bool) {
	f := strings.Split(rest, " ")
	if len(f) != 6 {
		return 0, l, false
	}
	rid, err := strconv.ParseInt(f[0], 10, 64)
	if err != nil {
		return 0, l, false
	}
	ms, _ := strconv.ParseInt(f[1], 10, 64)
	lv, _ := strconv.Atoi(f[2])
	prov, _ := base64.StdEncoding.DecodeString(f[4])
	msg, _ := base64.StdEncoding.DecodeString(f[5])
	text := strings.TrimSpace(strings.ReplaceAll(string(msg), "\r\n", "\n"))
	if text == "" {
		text = "(no message text: the provider's message file is not installed on the host)"
	}
	name := levelNames[lv]
	if name == "" {
		name = "Level " + f[2]
	}
	l = connector.Line{
		Instance: string(prov),
		Text:     fmt.Sprintf("[%s] %s (event %s): %s", name, prov, f[3], text),
	}
	if ms > 0 {
		l.Time = time.UnixMilli(ms).UTC()
	}
	if len(l.Text) > hostcmd.MaxLineBytes {
		l.Text = l.Text[:hostcmd.MaxLineBytes] + hostcmd.TruncatedMarker
	}
	return rid, l, true
}

func (c *Conn) tailEvents(ctx context.Context, h *history, n int, b *hostcmd.Batcher, emit connector.Emitter) error {
	cond, err := c.eventCond()
	if err != nil {
		return err
	}
	var last int64 = -1
	return hostcmd.Follow(ctx, emit, isFatal, func(ctx context.Context, attempt int) error {
		after := int64(-1)
		if attempt > 0 {
			after = last
		}
		script := fmt.Sprintf("$C=%s;$Cond=%s;$After=%d;$Hist=%d;$N=%d\n%s",
			ps(c.cfg("channel")), ps(cond), after, boolNum(!h.done), n, tailEventsPS)
		proc, err := c.client.Start(ctx, script)
		if err != nil {
			return err
		}
		defer proc.Close()
		var lastErr string
		scanErr := hostcmd.ScanLines(proc.Stdout, 4<<20, func(line string) {
			line = strings.TrimPrefix(line, "\ufeff")
			kind, rest, _ := strings.Cut(line, " ")
			switch kind {
			case "V":
				rid, l, ok := eventLine(rest)
				if !ok || (last >= 0 && rid <= last && attempt > 0) {
					return
				}
				if rid > last {
					last = rid
				}
				b.Add(l)
			case "H":
				h.end()
			case "E":
				if rest != lastErr {
					emit.Status("warning", rest)
					lastErr = rest
				}
			}
		})
		if ctx.Err() != nil {
			return ctx.Err()
		}
		h.end()
		if scanErr != nil {
			return explain(scanErr)
		}
		if msg := proc.Stderr(); msg != "" {
			return errors.New(msg)
		}
		return errors.New("event log script ended")
	})
}
