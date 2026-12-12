//go:build windows

package sources

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/avalokhq/avalok/internal/connector"
	"github.com/avalokhq/avalok/internal/model"
)

// eventLogSource polls a Windows Event Log channel every 2s with
// `wevtutil qe <channel> /q:*[System[EventRecordID>N]] /f:RenderedXml`, tracking the highest
// EventRecordID seen. wevtutil ships with every Windows version and renders messages with
// the publisher's resources, which avoids hand-written EvtQuery/EvtFormatMessage bindings.
//
// Config: channel (required), provider (optional), level (critical|error|warning|information|
// verbose: that level and more severe).
type eventLogSource struct {
	env      Env
	channel  string
	provider string
	level    int
}

const (
	eventPoll  = 2 * time.Second
	eventBatch = 500
)

func newEventLog(cfg map[string]any, env Env) (Source, error) {
	s := &eventLogSource{
		env:      env,
		channel:  strings.TrimSpace(cfgString(cfg, "channel")),
		provider: strings.TrimSpace(cfgString(cfg, "provider")),
	}
	if s.channel == "" {
		return nil, invalidConfig("channel is required")
	}
	if !validEventName(s.channel) || !validEventName(s.provider) {
		return nil, invalidConfig("channel/provider contain invalid characters")
	}
	lvl, ok := eventLevel(cfgString(cfg, "level"))
	if !ok {
		return nil, invalidConfig("level must be critical, error, warning, information or verbose")
	}
	s.level = lvl
	if !env.Allow.ChannelAllowed(s.channel) {
		return nil, notAllowed("event log channel %s", s.channel)
	}
	return s, nil
}

func (s *eventLogSource) query(ctx context.Context, xpath string, count int, reverse bool) ([]winEvent, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	args := []string{"qe", s.channel, "/q:" + xpath, "/f:RenderedXml", "/c:" + strconv.Itoa(count)}
	if reverse {
		args = append(args, "/rd:true")
	}
	cmd := exec.CommandContext(ctx, "wevtutil", args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, unsupported("wevtutil.exe was not found")
		}
		msg := strings.TrimSpace(stderr.String() + " " + stdout.String())
		low := strings.ToLower(msg)
		switch {
		case strings.Contains(low, "could not be found"), strings.Contains(low, "not found"):
			return nil, notFound("event log channel %s", s.channel)
		case strings.Contains(low, "access is denied"):
			return nil, fmt.Errorf("%w: access to the %s log is denied (run the agent as LocalSystem or add its account to Event Log Readers)", ErrNotAllowed, s.channel)
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("wevtutil: %s", msg)
	}
	// wevtutil may emit text in the console code page; keep the XML decodable.
	out := bytes.ToValidUTF8(stdout.Bytes(), []byte("?"))
	evs, err := parseWinEvents(bytes.NewReader(out))
	if err != nil && len(evs) == 0 {
		return nil, fmt.Errorf("parsing wevtutil output: %w", err)
	}
	sort.Slice(evs, func(i, j int) bool { return evs[i].System.EventRecordID < evs[j].System.EventRecordID })
	return evs, nil
}

// head returns the newest record id of the channel regardless of filters.
func (s *eventLogSource) head(ctx context.Context) (uint64, error) {
	evs, err := s.query(ctx, "*", 1, true)
	if err != nil || len(evs) == 0 {
		return 0, err
	}
	return evs[len(evs)-1].System.EventRecordID, nil
}

func emitEvents(evs []winEvent, emit func([]connector.Line)) uint64 {
	var last uint64
	lines := make([]connector.Line, 0, len(evs))
	for i := range evs {
		lines = append(lines, evs[i].line())
		last = evs[i].System.EventRecordID
	}
	if len(lines) > 0 {
		emit(lines)
	}
	return last
}

func (s *eventLogSource) Tail(ctx context.Context, opts connector.TailOptions, emit connector.Emitter) error {
	last, err := s.head(ctx)
	if err != nil {
		return err
	}
	if opts.Mode != connector.TailLive && opts.HistoryLines > 0 {
		evs, err := s.query(ctx, eventXPath(0, s.provider, s.level), min(opts.HistoryLines, 5000), true)
		if err != nil {
			return err
		}
		if l := emitEvents(evs, emit.Lines); l > last {
			last = l
		}
	}
	emit.HistoryEnd()
	lastHeadCheck := time.Now()
	failing := false
	for sleep(ctx, eventPoll) {
		evs, err := s.query(ctx, eventXPath(last, s.provider, s.level), eventBatch, false)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if !failing {
				emit.Status("reconnecting", err.Error())
				failing = true
			}
			continue
		}
		if failing {
			emit.Status("following", "event log readable again")
			failing = false
		}
		if l := emitEvents(evs, emit.Lines); l > last {
			last = l
		}
		if time.Since(lastHeadCheck) > 30*time.Second {
			lastHeadCheck = time.Now()
			if h, err := s.head(ctx); err == nil && h < last {
				emit.Status("cleared", "the "+s.channel+" log was cleared")
				last = h
			}
		}
	}
	return nil
}

func (s *eventLogSource) Check(ctx context.Context) model.Status {
	if _, err := s.query(ctx, "*", 1, true); err != nil {
		return statusDown(err)
	}
	return statusOK("channel " + s.channel + " readable")
}

func (s *eventLogSource) Browser() connector.Browser { return nil }
