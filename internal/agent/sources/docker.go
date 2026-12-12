package sources

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/avalokhq/avalok/internal/connector"
	"github.com/avalokhq/avalok/internal/model"
)

// dockerSource reads container logs from the Docker Engine API over its local socket, with
// plain net/http (no Docker SDK).
//
// Config: container (name or id).
type dockerSource struct {
	env       Env
	container string
	hc        *http.Client
}

var containerRef = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,254}$`)

func newDocker(cfg map[string]any, env Env) (Source, error) {
	c := strings.TrimPrefix(strings.TrimSpace(cfgString(cfg, "container")), "/")
	if c == "" {
		return nil, invalidConfig("container is required")
	}
	if !containerRef.MatchString(c) {
		return nil, invalidConfig("container %q is not a valid name or id", c)
	}
	hc, err := dockerHTTPClient()
	if err != nil {
		return nil, err
	}
	return &dockerSource{env: env, container: c, hc: hc}, nil
}

type containerInfo struct {
	ID     string `json:"Id"`
	Name   string `json:"Name"`
	Config struct {
		Tty bool `json:"Tty"`
	} `json:"Config"`
	State struct {
		Running bool   `json:"Running"`
		Status  string `json:"Status"`
	} `json:"State"`
	RestartCount int `json:"RestartCount"`
}

func (s *dockerSource) get(ctx context.Context, path string, q url.Values) (*http.Response, error) {
	u := "http://docker" + path
	if q != nil {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.hc.Do(req)
	if err != nil {
		if strings.Contains(err.Error(), "permission denied") {
			return nil, fmt.Errorf("%w: cannot open the Docker socket (add the agent user to the docker group)", ErrNotAllowed)
		}
		if strings.Contains(err.Error(), "no such file") || strings.Contains(err.Error(), "connection refused") {
			return nil, fmt.Errorf("docker is not running on this host: %v", err)
		}
		return nil, err
	}
	if resp.StatusCode == http.StatusNotFound {
		resp.Body.Close()
		return nil, notFound("container %s", s.container)
	}
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		var m struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(b, &m) == nil && m.Message != "" {
			return nil, fmt.Errorf("docker: %s", m.Message)
		}
		return nil, fmt.Errorf("docker: HTTP %d", resp.StatusCode)
	}
	return resp, nil
}

func (s *dockerSource) inspect(ctx context.Context) (*containerInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	resp, err := s.get(ctx, "/containers/"+url.PathEscape(s.container)+"/json", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var info containerInfo
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&info); err != nil {
		return nil, fmt.Errorf("docker inspect: %w", err)
	}
	return &info, nil
}

// logs streams /containers/{id}/logs and calls emit per decoded batch. Lines with a timestamp
// not after `after` are skipped (de-duplicates the history/follow boundary). It returns the
// timestamp of the last line.
func (s *dockerSource) logs(ctx context.Context, info *containerInfo, q url.Values, after time.Time, emit func([]connector.Line)) (time.Time, error) {
	q.Set("stdout", "1")
	q.Set("stderr", "1")
	q.Set("timestamps", "1")
	resp, err := s.get(ctx, "/containers/"+url.PathEscape(info.ID)+"/logs", q)
	if err != nil {
		return after, err
	}
	defer resp.Body.Close()
	inst := strings.TrimPrefix(info.Name, "/")
	last := after
	var out []connector.Line
	add := func(stream string) func(string) {
		return func(raw string) {
			l := connector.Line{Instance: inst, Stream: stream, Text: raw}
			if i := strings.IndexByte(raw, ' '); i > 0 {
				if t, err := time.Parse(time.RFC3339Nano, raw[:i]); err == nil {
					if !after.IsZero() && !t.After(after) {
						return
					}
					l.Time, l.Text = t, raw[i+1:]
					last = t
				}
			}
			if l.Time.IsZero() {
				l.Time = time.Now()
			}
			out = append(out, l)
		}
	}
	flush := func() {
		if len(out) > 0 {
			emit(out)
			out = nil
		}
	}
	body := bufio.NewReaderSize(resp.Body, 64<<10)
	if info.Config.Tty {
		// TTY containers send a raw stream.
		var sp lineSplitter
		buf := make([]byte, 32<<10)
		for {
			n, err := body.Read(buf)
			if n > 0 {
				sp.feed(buf[:n], add(""))
				flush()
			}
			if err != nil {
				sp.flush(add(""))
				flush()
				return last, ignoreEOF(ctx, err)
			}
		}
	}
	// Multiplexed stream: 8-byte header [stream, 0, 0, 0, size(4, big endian)] + payload.
	var outSp, errSp lineSplitter
	var hdr [8]byte
	payload := make([]byte, 0, 32<<10)
	for {
		if _, err := io.ReadFull(body, hdr[:]); err != nil {
			outSp.flush(add("stdout"))
			errSp.flush(add("stderr"))
			flush()
			return last, ignoreEOF(ctx, err)
		}
		size := int(binary.BigEndian.Uint32(hdr[4:]))
		if size > 16<<20 {
			return last, fmt.Errorf("docker: frame of %d bytes is too large", size)
		}
		if cap(payload) < size {
			payload = make([]byte, size)
		}
		payload = payload[:size]
		if _, err := io.ReadFull(body, payload); err != nil {
			flush()
			return last, ignoreEOF(ctx, err)
		}
		switch hdr[0] {
		case 2:
			errSp.feed(payload, add("stderr"))
		default:
			outSp.feed(payload, add("stdout"))
		}
		if body.Buffered() == 0 || len(out) >= emitBatch {
			flush()
		}
	}
}

func ignoreEOF(ctx context.Context, err error) error {
	if err == io.EOF || err == io.ErrUnexpectedEOF || ctx.Err() != nil {
		return nil
	}
	return err
}

func (s *dockerSource) Tail(ctx context.Context, opts connector.TailOptions, emit connector.Emitter) error {
	info, err := s.inspect(ctx)
	if err != nil {
		return err
	}
	var last time.Time
	if opts.Mode != connector.TailLive && opts.HistoryLines > 0 {
		q := url.Values{"tail": {strconv.Itoa(opts.HistoryLines)}}
		if last, err = s.logs(ctx, info, q, time.Time{}, emit.Lines); err != nil {
			return err
		}
	}
	emit.HistoryEnd()
	if last.IsZero() {
		last = time.Now()
	}
	delay := time.Second
	stateMsg := ""
	note := func(state, msg string) {
		if msg != stateMsg {
			emit.Status(state, msg)
			stateMsg = msg
		}
	}
	for ctx.Err() == nil {
		info, err := s.inspect(ctx)
		switch {
		case err != nil:
			note("waiting", err.Error())
		case !info.State.Running:
			note("waiting", fmt.Sprintf("container %s is %s", strings.TrimPrefix(info.Name, "/"), info.State.Status))
		default:
			if stateMsg != "" {
				note("running", fmt.Sprintf("container %s is running", strings.TrimPrefix(info.Name, "/")))
			}
			q := url.Values{
				"follow": {"1"},
				"since":  {fmt.Sprintf("%d.%09d", last.Unix(), last.Nanosecond())},
			}
			started := time.Now()
			l, err := s.logs(ctx, info, q, last, emit.Lines)
			last = l
			if ctx.Err() != nil {
				return nil
			}
			if err != nil {
				note("reconnecting", err.Error())
			}
			if time.Since(started) > time.Minute {
				delay = time.Second
			}
		}
		if !sleep(ctx, delay) {
			return nil
		}
		delay = backoff(delay, 10*time.Second)
	}
	return nil
}

func (s *dockerSource) Check(ctx context.Context) model.Status {
	info, err := s.inspect(ctx)
	if err != nil {
		return statusDown(err)
	}
	if !info.State.Running {
		return statusDegraded("container is " + info.State.Status)
	}
	return statusOK("container is running")
}

func (s *dockerSource) Browser() connector.Browser { return nil }
