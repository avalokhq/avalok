// Package agentproto is the wire protocol between avalok-agent and the hub's agent gateway.
//
// Transport: the agent dials OUT to wss://<public-url>/agent/v1/connect through the same
// ingress as the UI, so VMs need no inbound ports and remote clusters expose nothing.
//
// Enrollment (once):
//
//	POST /agent/v1/enroll  {EnrollRequest}  ->  {EnrollResponse}
//
// The one-time enrollment token is exchanged for a per-agent secret which the agent stores in
// its state file (0600). Every connect sends "Authorization: Bearer <agent_id>.<secret>".
// Revoking the agent in the UI invalidates the secret and closes the socket.
//
// Framing: one JSON object per WebSocket text message (Frame). The hub issues requests with a
// unique ID; the agent answers with frames carrying the same ID. Streams (tail, open) send many
// frames and finish with TypeEnd or TypeError. The hub cancels with OpCancel.
package agentproto

import (
	"encoding/json"
	"time"

	"github.com/avalokhq/avalok/internal/connector"
)

// Version is bumped on incompatible protocol changes. The hub accepts agents with the same
// major protocol version and shows "upgrade required" otherwise.
const Version = 1

const (
	EnrollPath  = "/agent/v1/enroll"
	ConnectPath = "/agent/v1/connect"
)

// EnrollRequest is sent once with the enrollment token.
type EnrollRequest struct {
	Token    string            `json:"token"`
	Name     string            `json:"name,omitempty"` // defaults to hostname
	Hostname string            `json:"hostname"`
	Mode     string            `json:"mode"` // vm | cluster
	OS       string            `json:"os"`
	Arch     string            `json:"arch"`
	Version  string            `json:"version"`
	Labels   map[string]string `json:"labels,omitempty"`
	Facts    map[string]string `json:"facts,omitempty"`
}

// EnrollResponse carries the agent's identity and secret. Shown only once.
type EnrollResponse struct {
	AgentID string `json:"agent_id"`
	Secret  string `json:"secret"`
}

// Hello is the first frame the agent sends after connecting.
type Hello struct {
	Protocol int               `json:"protocol"`
	Version  string            `json:"version"`
	Hostname string            `json:"hostname"`
	Mode     string            `json:"mode"`
	OS       string            `json:"os"`
	Arch     string            `json:"arch"`
	Labels   map[string]string `json:"labels,omitempty"`
	// Facts include cloud metadata when available: cloud=aws|azure|gcp, region, zone,
	// instance_id, instance_type, account/subscription, and tag:<Key>=<value> for instance tags.
	Facts map[string]string `json:"facts,omitempty"`
	// Allowed is a human-readable summary of the local allow-list ("file:/var/log/**",
	// "journald:*", "eventlog:Application").
	Allowed []string `json:"allowed,omitempty"`
	// Sources are log sources declared in the agent's local config; the hub registers them in
	// the catalog (origin=discovered) so they appear without any UI setup.
	Sources []DeclaredSource `json:"sources,omitempty"`
}

// DeclaredSource is a source configured on the agent itself.
type DeclaredSource struct {
	Name    string            `json:"name"`
	Kind    string            `json:"kind"` // model.SourceKind
	Service string            `json:"service,omitempty"`
	Config  map[string]any    `json:"config"`
	Labels  map[string]string `json:"labels,omitempty"`
}

// Ops sent by the hub.
const (
	OpTail   = "tail"   // Params: TailParams; agent streams TypeLines/TypeHistoryEnd/TypeStatus
	OpCancel = "cancel" // stops request ID
	OpList   = "list"   // Params: ListParams -> TypeResult connector.FileList
	OpRead   = "read"   // Params: ReadParams -> TypeResult connector.FilePage
	OpOpen   = "open"   // Params: OpenParams -> TypeResult OpenInfo, then TypeChunk..., TypeEnd
	OpAck    = "ack"    // flow control for OpOpen: hub acknowledges Seq chunks
	OpSearch = "search" // Params: SearchParams -> TypeResult connector.SearchResult
	OpCheck  = "check"  // Params: SourceRef -> TypeResult model.Status
	OpPing   = "ping"   // agent answers TypePong
	// Kubernetes cluster-mode agents also answer OpExplore (connector.ExploreItem list).
	OpExplore = "explore"
)

// Frame types sent by the agent.
const (
	TypeHello      = "hello"
	TypeLines      = "lines"
	TypeHistoryEnd = "history_end"
	TypeStatus     = "status"
	TypeResult     = "result"
	TypeChunk      = "chunk"
	TypeEnd        = "end"
	TypeError      = "error"
	TypePong       = "pong"
	// TypeSources updates the declared sources after a local config reload.
	TypeSources = "sources"
)

// Frame is the envelope for every message in both directions.
type Frame struct {
	ID     string          `json:"id,omitempty"`
	Op     string          `json:"op,omitempty"`   // hub -> agent
	Type   string          `json:"type,omitempty"` // agent -> hub
	Params json.RawMessage `json:"params,omitempty"`
	Data   json.RawMessage `json:"data,omitempty"`

	Lines []connector.Line `json:"lines,omitempty"`
	// Chunk carries download bytes (base64 via encoding/json []byte).
	Chunk []byte `json:"chunk,omitempty"`
	Seq   int64  `json:"seq,omitempty"`

	State   string `json:"state,omitempty"`
	Message string `json:"message,omitempty"`
	// Code is a machine-readable error: not_allowed | not_found | unsupported | internal.
	Code string `json:"code,omitempty"`
}

// SourceRef identifies what to read on the agent.
type SourceRef struct {
	Kind   string         `json:"kind"`
	Config map[string]any `json:"config"`
}

type TailParams struct {
	Source       SourceRef `json:"source"`
	Mode         string    `json:"mode"` // tail | live
	HistoryLines int       `json:"history_lines"`
	Path         string    `json:"path,omitempty"`
}

type ListParams struct {
	Source SourceRef `json:"source"`
	Path   string    `json:"path"`
	Cursor string    `json:"cursor,omitempty"`
	Limit  int       `json:"limit"`
}

type ReadParams struct {
	Source   SourceRef `json:"source"`
	Path     string    `json:"path"`
	Offset   int64     `json:"offset"`
	MaxLines int       `json:"max_lines"`
}

type OpenParams struct {
	Source SourceRef `json:"source"`
	Path   string    `json:"path"`
}

// OpenInfo is the first result of OpOpen.
type OpenInfo struct {
	Size int64 `json:"size"`
}

type SearchParams struct {
	Source  SourceRef               `json:"source"`
	Request connector.SearchRequest `json:"request"`
}

// Flow control and limits.
const (
	// ChunkSize is the raw size of one download chunk.
	ChunkSize = 256 << 10
	// ChunkWindow is how many unacknowledged chunks the agent may have in flight.
	ChunkWindow = 8
	// LinesBatchMax caps lines per TypeLines frame; agents flush at least every LinesFlush.
	LinesBatchMax = 500
	LinesFlush    = 100 * time.Millisecond
	// PingInterval: the hub pings; the agent reconnects if it hears nothing for 3 intervals.
	PingInterval = 20 * time.Second
	// MaxFrameBytes bounds a single message.
	MaxFrameBytes = 4 << 20
)

// Error codes.
const (
	CodeNotAllowed  = "not_allowed"
	CodeNotFound    = "not_found"
	CodeUnsupported = "unsupported"
	CodeInternal    = "internal"
)
