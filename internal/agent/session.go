package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/avalokhq/avalok/internal/agent/sources"
	"github.com/avalokhq/avalok/internal/agentproto"
	"github.com/avalokhq/avalok/internal/connector"
	"github.com/avalokhq/avalok/internal/model"
)

const (
	writeTimeout = 30 * time.Second
	// openStall aborts a download when the hub stops acknowledging chunks.
	openStall = 2 * time.Minute
)

// session is one connected WebSocket. Requests run concurrently, each in its own goroutine
// with a context cancelled by OpCancel or by the session ending. All frames go through one
// writer goroutine fed by outQueue.
type session struct {
	a    *Agent
	conn *websocket.Conn
	log  *slog.Logger
	out  *outQueue

	ctx    context.Context
	cancel context.CancelCauseFunc

	mu   sync.Mutex
	reqs map[string]*request
	wg   sync.WaitGroup

	lastRecv atomic.Int64
}

type request struct {
	cancel context.CancelFunc
	acked  atomic.Int64
	ackCh  chan struct{}
}

func newSession(ctx context.Context, a *Agent, conn *websocket.Conn) *session {
	s := &session{a: a, conn: conn, log: a.log, out: newOutQueue(), reqs: map[string]*request{}}
	s.ctx, s.cancel = context.WithCancelCause(ctx)
	s.lastRecv.Store(time.Now().UnixNano())
	return s
}

// run serves the session until the connection fails or ctx ends.
func (s *session) run(hello agentproto.Hello) error {
	defer s.cancel(nil)
	s.conn.SetReadLimit(agentproto.MaxFrameBytes)

	var bg sync.WaitGroup
	bg.Add(2)
	go func() { defer bg.Done(); s.writer() }()
	go func() { defer bg.Done(); s.watchdog() }()

	data, _ := json.Marshal(hello)
	s.out.push(agentproto.Frame{Type: agentproto.TypeHello, Data: data})

	err := s.reader()
	s.cancel(err)

	// Stop all requests and wait for them so no goroutine outlives the session.
	s.mu.Lock()
	for _, r := range s.reqs {
		r.cancel()
	}
	s.mu.Unlock()
	s.wg.Wait()
	s.out.close()
	bg.Wait()
	s.conn.Close(websocket.StatusGoingAway, "agent disconnecting")
	if cause := context.Cause(s.ctx); cause != nil && !errors.Is(cause, context.Canceled) {
		return cause
	}
	return err
}

func (s *session) reader() error {
	for {
		typ, data, err := s.conn.Read(s.ctx)
		if err != nil {
			if c := context.Cause(s.ctx); c != nil {
				return c
			}
			return fmt.Errorf("connection lost: %w", err)
		}
		s.lastRecv.Store(time.Now().UnixNano())
		if typ != websocket.MessageText {
			continue
		}
		var f agentproto.Frame
		if err := json.Unmarshal(data, &f); err != nil {
			s.log.Warn("ignoring malformed frame from hub", "err", err)
			continue
		}
		s.dispatch(f)
	}
}

func (s *session) writer() {
	for {
		f, ok := s.out.pop(s.ctx)
		if !ok {
			return
		}
		data, err := json.Marshal(f)
		if err != nil {
			s.log.Error("encoding frame", "type", f.Type, "err", err)
			continue
		}
		if len(data) > agentproto.MaxFrameBytes {
			s.log.Error("frame too large, dropping", "type", f.Type, "bytes", len(data))
			if f.ID != "" {
				s.out.push(agentproto.Frame{ID: f.ID, Type: agentproto.TypeError, Code: agentproto.CodeInternal, Message: "reply too large"})
			}
			continue
		}
		ctx, cancel := context.WithTimeout(s.ctx, writeTimeout)
		err = s.conn.Write(ctx, websocket.MessageText, data)
		cancel()
		if err != nil {
			s.cancel(fmt.Errorf("writing to hub: %w", err))
			return
		}
	}
}

// watchdog reconnects when the hub has been silent for 3 ping intervals.
func (s *session) watchdog() {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-t.C:
			if time.Since(time.Unix(0, s.lastRecv.Load())) > 3*agentproto.PingInterval {
				s.cancel(errors.New("no message from the hub for 60s, reconnecting"))
				return
			}
		}
	}
}

func (s *session) sendSources(list []agentproto.DeclaredSource) {
	data, _ := json.Marshal(list)
	s.out.push(agentproto.Frame{Type: agentproto.TypeSources, Data: data})
}

func (s *session) dispatch(f agentproto.Frame) {
	switch f.Op {
	case agentproto.OpPing:
		s.out.push(agentproto.Frame{ID: f.ID, Type: agentproto.TypePong})
		return
	case agentproto.OpCancel:
		s.mu.Lock()
		if r := s.reqs[f.ID]; r != nil {
			r.cancel()
		}
		s.mu.Unlock()
		return
	case agentproto.OpAck:
		s.mu.Lock()
		r := s.reqs[f.ID]
		s.mu.Unlock()
		if r != nil {
			for {
				cur := r.acked.Load()
				if f.Seq <= cur || r.acked.CompareAndSwap(cur, f.Seq) {
					break
				}
			}
			select {
			case r.ackCh <- struct{}{}:
			default:
			}
		}
		return
	case "":
		return
	}
	if f.ID == "" {
		s.log.Warn("ignoring request without id", "op", f.Op)
		return
	}
	s.mu.Lock()
	if _, dup := s.reqs[f.ID]; dup {
		s.mu.Unlock()
		s.sendError(f.ID, errors.New("duplicate request id"), agentproto.CodeInternal)
		return
	}
	ctx, cancel := context.WithCancel(s.ctx)
	r := &request{cancel: cancel, ackCh: make(chan struct{}, 1)}
	s.reqs[f.ID] = r
	s.wg.Add(1)
	s.mu.Unlock()

	go func() {
		defer s.wg.Done()
		defer func() {
			s.mu.Lock()
			delete(s.reqs, f.ID)
			s.mu.Unlock()
			cancel()
		}()
		defer func() {
			if p := recover(); p != nil {
				s.log.Error("request panicked", "op", f.Op, "panic", p)
				s.sendError(f.ID, fmt.Errorf("internal error: %v", p), agentproto.CodeInternal)
			}
		}()
		s.handle(ctx, f, r)
	}()
}

func (s *session) sendError(id string, err error, code string) {
	if code == "" {
		code = sources.ErrorCode(err)
	}
	s.out.push(agentproto.Frame{ID: id, Type: agentproto.TypeError, Code: code, Message: err.Error()})
}

func (s *session) sendResult(id string, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		s.sendError(id, err, agentproto.CodeInternal)
		return
	}
	s.out.push(agentproto.Frame{ID: id, Type: agentproto.TypeResult, Data: data})
}

func (s *session) end(id string) {
	s.out.push(agentproto.Frame{ID: id, Type: agentproto.TypeEnd})
}

func decodeParams(f agentproto.Frame, v any) error {
	if len(f.Params) == 0 {
		return errors.New("missing params")
	}
	if err := json.Unmarshal(f.Params, v); err != nil {
		return fmt.Errorf("bad params: %w", err)
	}
	return nil
}

func (s *session) handle(ctx context.Context, f agentproto.Frame, r *request) {
	log := s.log.With("op", f.Op, "id", f.ID)
	fail := func(err error) {
		if ctx.Err() != nil && s.ctx.Err() != nil {
			return // session gone
		}
		log.Debug("request failed", "err", err)
		s.sendError(f.ID, err, "")
	}
	switch f.Op {
	case agentproto.OpTail:
		var p agentproto.TailParams
		if err := decodeParams(f, &p); err != nil {
			fail(err)
			return
		}
		src, done, err := s.a.source(p.Source)
		if err != nil {
			fail(err)
			return
		}
		defer done()
		mode := connector.TailMode(p.Mode)
		if mode != connector.TailLive {
			mode = connector.TailRecent
		}
		em := newLineEmitter(ctx, s.out, f.ID)
		log.Debug("tail started", "kind", p.Source.Kind)
		err = src.Tail(ctx, connector.TailOptions{Mode: mode, HistoryLines: p.HistoryLines, Path: p.Path}, em)
		em.close()
		if err != nil && ctx.Err() == nil {
			fail(err)
			return
		}
		if s.ctx.Err() == nil {
			s.end(f.ID)
		}

	case agentproto.OpList, agentproto.OpRead, agentproto.OpSearch, agentproto.OpOpen:
		s.handleBrowse(ctx, f, r, fail)

	case agentproto.OpCheck:
		var ref agentproto.SourceRef
		if err := decodeParams(f, &ref); err != nil {
			fail(err)
			return
		}
		src, done, err := s.a.source(ref)
		if err != nil {
			now := time.Now()
			s.sendResult(f.ID, model.Status{Health: model.HealthDown, Message: err.Error(), CheckedAt: &now})
			return
		}
		defer done()
		cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		s.sendResult(f.ID, src.Check(cctx))

	case agentproto.OpExplore:
		var p struct {
			Path string `json:"path"`
		}
		if len(f.Params) > 0 {
			if err := json.Unmarshal(f.Params, &p); err != nil {
				// Accept a bare JSON string too.
				_ = json.Unmarshal(f.Params, &p.Path)
			}
		}
		items, err := s.a.explore(ctx, p.Path)
		if err != nil {
			fail(err)
			return
		}
		if items == nil {
			items = []connector.ExploreItem{}
		}
		s.sendResult(f.ID, items)
		s.end(f.ID)

	default:
		s.sendError(f.ID, fmt.Errorf("unknown op %q (agent too old?)", f.Op), agentproto.CodeUnsupported)
	}
}

func (s *session) handleBrowse(ctx context.Context, f agentproto.Frame, r *request, fail func(error)) {
	var ref agentproto.SourceRef
	var p struct {
		Source agentproto.SourceRef `json:"source"`
	}
	if err := decodeParams(f, &p); err != nil {
		fail(err)
		return
	}
	ref = p.Source
	src, done, err := s.a.source(ref)
	if err != nil {
		fail(err)
		return
	}
	defer done()
	b := src.Browser()
	if b == nil {
		fail(fmt.Errorf("%w: %s sources cannot be browsed", connector.ErrNotSupported, ref.Kind))
		return
	}
	switch f.Op {
	case agentproto.OpList:
		var lp agentproto.ListParams
		_ = json.Unmarshal(f.Params, &lp)
		res, err := b.List(ctx, lp.Path, lp.Cursor, lp.Limit)
		if err != nil {
			fail(err)
			return
		}
		s.sendResult(f.ID, res)
	case agentproto.OpRead:
		var rp agentproto.ReadParams
		_ = json.Unmarshal(f.Params, &rp)
		res, err := b.ReadPage(ctx, rp.Path, rp.Offset, rp.MaxLines)
		if err != nil {
			fail(err)
			return
		}
		s.sendResult(f.ID, res)
	case agentproto.OpSearch:
		var sp agentproto.SearchParams
		_ = json.Unmarshal(f.Params, &sp)
		res, err := b.Search(ctx, sp.Request)
		if err != nil {
			fail(err)
			return
		}
		s.sendResult(f.ID, res)
	case agentproto.OpOpen:
		var op agentproto.OpenParams
		_ = json.Unmarshal(f.Params, &op)
		s.download(ctx, f.ID, b, op.Path, r, fail)
	}
}

// download streams a file in ChunkSize chunks with at most ChunkWindow unacknowledged.
func (s *session) download(ctx context.Context, id string, b connector.Browser, path string, r *request, fail func(error)) {
	rc, size, err := b.Open(ctx, path)
	if err != nil {
		fail(err)
		return
	}
	defer rc.Close()
	s.sendResult(id, agentproto.OpenInfo{Size: size})
	buf := make([]byte, agentproto.ChunkSize)
	var seq int64
	for {
		for seq-r.acked.Load() >= agentproto.ChunkWindow {
			t := time.NewTimer(openStall)
			select {
			case <-ctx.Done():
				t.Stop()
				return
			case <-r.ackCh:
				t.Stop()
			case <-t.C:
				fail(errors.New("download stalled: the hub stopped acknowledging chunks"))
				return
			}
		}
		n, err := io.ReadFull(rc, buf)
		if n > 0 {
			seq++
			chunk := make([]byte, n)
			copy(chunk, buf[:n])
			s.out.push(agentproto.Frame{ID: id, Type: agentproto.TypeChunk, Seq: seq, Chunk: chunk})
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			break
		}
		if err != nil {
			if ctx.Err() == nil {
				fail(err)
			}
			return
		}
		if ctx.Err() != nil {
			return
		}
	}
	s.end(id)
}
