package hub

import (
	"context"

	"github.com/avalokhq/avalok/internal/connector"
	"github.com/avalokhq/avalok/internal/model"
)

// Event types flowing from a hub upstream to viewers.
const (
	EvLines      = "lines"
	EvHistoryEnd = "history_end"
	EvStatus     = "status"
	EvSkipped    = "skipped"
	EvClosed     = "closed"
)

// Status states.
const (
	StateConnecting   = "connecting"
	StateLive         = "live"
	StateReconnecting = "reconnecting"
	StateError        = "error"
)

// Event is one upstream event. Seq is the seq of the first line for EvLines.
type Event struct {
	Type    string           `json:"type"`
	Key     string           `json:"key,omitempty"` // upstream key (source id + path)
	Seq     uint64           `json:"seq,omitempty"`
	Lines   []connector.Line `json:"lines,omitempty"`
	State   string           `json:"state,omitempty"`
	Message string           `json:"message,omitempty"`
	Count   uint64           `json:"count,omitempty"`
	Reason  string           `json:"reason,omitempty"`
}

// AttachRequest asks for an upstream's history and keeps it running.
type AttachRequest struct {
	Source *model.Source `json:"source"`
	Path   string        `json:"path,omitempty"`
	// Live=true skips history. Otherwise up to History lines are returned, starting at
	// ResumeFrom when it is > 0.
	Live       bool   `json:"live,omitempty"`
	History    int    `json:"history"`
	ResumeFrom uint64 `json:"resume_from,omitempty"`
}

// AttachResult is the snapshot returned on attach. Events with Seq < NextSeq are already
// covered by the snapshot and must be dropped by the subscriber.
type AttachResult struct {
	Key     string           `json:"key"`
	Seq     uint64           `json:"seq"` // seq of Lines[0]
	Lines   []connector.Line `json:"lines"`
	NextSeq uint64           `json:"next_seq"`
	Gap     uint64           `json:"gap,omitempty"` // resume_from lines no longer buffered
	Warm    bool             `json:"warm"`          // upstream history already delivered
	State   string           `json:"state"`
	Message string           `json:"message,omitempty"`
}

// Streams is what the api tier uses to watch sources. The local implementation calls the
// in-process hub; the remote one routes to the owner hub (internal HTTP + broker).
type Streams interface {
	// Attach starts (or joins) the upstream and delivers events to fn until detach is called.
	// fn is called from a single goroutine per attachment and must not block for long.
	Attach(ctx context.Context, req AttachRequest, fn func(Event)) (*AttachResult, func(), error)
}

// UpstreamKey identifies one upstream: a source, optionally narrowed to a path.
func UpstreamKey(sourceID, path string) string {
	if path == "" {
		return sourceID
	}
	return sourceID + "|" + path
}
