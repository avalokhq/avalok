// Package agentconn implements connector.Connector for sources that live on an enrolled agent.
//
// Requests travel over a Transport: in the hub that holds the agent's WebSocket it is the
// gateway itself; elsewhere (api pods, other hubs) it is an HTTP proxy to that hub.
package agentconn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/avalokhq/avalok/internal/agentproto"
	"github.com/avalokhq/avalok/internal/connector"
	"github.com/avalokhq/avalok/internal/model"
)

// Stream is one in-flight request to an agent.
type Stream interface {
	// Recv returns the next frame. It returns io.EOF after TypeEnd and an *Error after
	// TypeError. Download chunks are acknowledged by the transport when received.
	Recv(ctx context.Context) (*agentproto.Frame, error)
	// Close cancels the request if it is still running.
	Close()
}

// Transport starts requests on agents.
type Transport interface {
	Call(ctx context.Context, agentID, op string, params any) (Stream, error)
}

// ErrOffline means the agent is not connected to any hub.
var ErrOffline = errors.New("agent is offline")

// Error is an error frame from the agent.
type Error struct{ Code, Message string }

func (e *Error) Error() string {
	switch e.Code {
	case agentproto.CodeNotAllowed:
		return "blocked by the agent's local allow-list: " + e.Message + " (add the path to allow: in the agent's config file)"
	}
	return e.Message
}

// Unwrap maps agent error codes onto connector errors.
func (e *Error) Unwrap() error {
	switch e.Code {
	case agentproto.CodeNotFound:
		return connector.ErrNotFound
	case agentproto.CodeUnsupported:
		return connector.ErrNotSupported
	}
	return nil
}

// FrameError converts a TypeError frame.
func FrameError(f *agentproto.Frame) error {
	return &Error{Code: f.Code, Message: f.Message}
}

// Connector reads one agent source.
type Connector struct {
	t       Transport
	agentID string
	src     *model.Source
	ref     agentproto.SourceRef
}

// New builds a connector for an agent source.
func New(t Transport, src *model.Source) *Connector {
	return &Connector{t: t, agentID: src.AgentID, src: src, ref: agentproto.SourceRef{Kind: string(src.Kind), Config: src.Config}}
}

// Tail implements connector.Tailer.
func (c *Connector) Tail(ctx context.Context, opts connector.TailOptions, emit connector.Emitter) error {
	st, err := c.t.Call(ctx, c.agentID, agentproto.OpTail, agentproto.TailParams{
		Source: c.ref, Mode: string(opts.Mode), HistoryLines: opts.HistoryLines, Path: opts.Path,
	})
	if err != nil {
		return err
	}
	defer st.Close()
	for {
		f, err := st.Recv(ctx)
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		switch f.Type {
		case agentproto.TypeLines:
			emit.Lines(f.Lines)
		case agentproto.TypeHistoryEnd:
			emit.HistoryEnd()
		case agentproto.TypeStatus:
			emit.Status(f.State, f.Message)
		}
	}
}

// Check implements connector.Checker.
func (c *Connector) Check(ctx context.Context) model.Status {
	now := time.Now().UTC()
	var st model.Status
	if err := Result(ctx, c.t, c.agentID, agentproto.OpCheck, c.ref, &st); err != nil {
		return model.Status{Health: model.HealthDown, Message: err.Error(), CheckedAt: &now}
	}
	if st.CheckedAt == nil {
		st.CheckedAt = &now
	}
	return st
}

// Browser implements connector.Connector.
func (c *Connector) Browser() connector.Browser {
	if !c.src.Browsable() {
		return nil
	}
	return c
}

// Close implements connector.Connector.
func (c *Connector) Close() error { return nil }

// List implements connector.Browser.
func (c *Connector) List(ctx context.Context, path, cursor string, limit int) (*connector.FileList, error) {
	var out connector.FileList
	err := Result(ctx, c.t, c.agentID, agentproto.OpList, agentproto.ListParams{Source: c.ref, Path: path, Cursor: cursor, Limit: limit}, &out)
	return &out, err
}

// ReadPage implements connector.Browser.
func (c *Connector) ReadPage(ctx context.Context, path string, offset int64, maxLines int) (*connector.FilePage, error) {
	var out connector.FilePage
	err := Result(ctx, c.t, c.agentID, agentproto.OpRead, agentproto.ReadParams{Source: c.ref, Path: path, Offset: offset, MaxLines: maxLines}, &out)
	return &out, err
}

// Search implements connector.Browser.
func (c *Connector) Search(ctx context.Context, req connector.SearchRequest) (*connector.SearchResult, error) {
	var out connector.SearchResult
	err := Result(ctx, c.t, c.agentID, agentproto.OpSearch, agentproto.SearchParams{Source: c.ref, Request: req}, &out)
	return &out, err
}

// Open implements connector.Browser by streaming chunks into a pipe.
func (c *Connector) Open(ctx context.Context, path string) (io.ReadCloser, int64, error) {
	st, err := c.t.Call(ctx, c.agentID, agentproto.OpOpen, agentproto.OpenParams{Source: c.ref, Path: path})
	if err != nil {
		return nil, 0, err
	}
	f, err := st.Recv(ctx)
	if err != nil {
		st.Close()
		return nil, 0, err
	}
	var info agentproto.OpenInfo
	if f.Type != agentproto.TypeResult || json.Unmarshal(f.Data, &info) != nil {
		st.Close()
		return nil, 0, fmt.Errorf("agent sent an unexpected %q frame", f.Type)
	}
	pr, pw := io.Pipe()
	go func() {
		defer st.Close()
		for {
			f, err := st.Recv(ctx)
			if err == io.EOF {
				pw.Close()
				return
			}
			if err != nil {
				pw.CloseWithError(err)
				return
			}
			if f.Type == agentproto.TypeChunk && len(f.Chunk) > 0 {
				if _, err := pw.Write(f.Chunk); err != nil {
					return // reader closed
				}
			}
		}
	}()
	return pr, info.Size, nil
}

// Result runs a single-result request and decodes its data into out.
func Result(ctx context.Context, t Transport, agentID, op string, params, out any) error {
	st, err := t.Call(ctx, agentID, op, params)
	if err != nil {
		return err
	}
	defer st.Close()
	for {
		f, err := st.Recv(ctx)
		if err == io.EOF {
			return errors.New("agent ended the request without a result")
		}
		if err != nil {
			return err
		}
		if f.Type == agentproto.TypeResult {
			if out == nil || len(f.Data) == 0 {
				return nil
			}
			return json.Unmarshal(f.Data, out)
		}
	}
}

// Explore asks a cluster-mode agent to explore its cluster.
func Explore(ctx context.Context, t Transport, agentID, path string) ([]connector.ExploreItem, error) {
	var out []connector.ExploreItem
	err := Result(ctx, t, agentID, agentproto.OpExplore, map[string]string{"path": path}, &out)
	return out, err
}
