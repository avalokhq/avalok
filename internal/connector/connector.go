// Package connector defines how the hub talks to log sources.
//
// A connector is constructed per (connection, source) pair by a Factory registered for a
// connection kind. Connectors must be safe to call concurrently and must honour ctx
// cancellation promptly: the hub cancels ctx when the last viewer leaves.
package connector

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"sync"
	"time"

	"github.com/avalokhq/avalok/internal/model"
)

// Line is one log line. Instance identifies where in the source it came from (pod/container,
// object key, host:file) so merged multi-instance streams stay readable.
type Line struct {
	Time     time.Time `json:"t,omitempty"`
	Instance string    `json:"i,omitempty"`
	Stream   string    `json:"s,omitempty"` // stdout | stderr | "" when unknown
	Text     string    `json:"m"`
}

// TailMode chooses where a tail starts.
type TailMode string

const (
	// TailRecent starts with the last HistoryLines lines, then follows.
	TailRecent TailMode = "tail"
	// TailLive only delivers lines produced after the tail starts.
	TailLive TailMode = "live"
)

// TailOptions configures a tail.
type TailOptions struct {
	Mode         TailMode
	HistoryLines int
	// Path narrows a browsable source to one file/object (e.g. tail a specific S3 object).
	Path string
}

// Emitter receives lines and lifecycle events from a running tail. Implementations are provided
// by the hub and are safe for concurrent use.
type Emitter interface {
	// Lines delivers a batch of lines. Connectors should batch where natural (one read call).
	Lines(lines []Line)
	// HistoryEnd marks the end of the initial history in TailRecent mode. Call once, even when
	// there was no history.
	HistoryEnd()
	// Status reports a non-fatal state change ("pod api-7f9 restarted", "reconnecting").
	Status(state, message string)
}

// Tailer is implemented by every connector.
type Tailer interface {
	// Tail streams the source until ctx is cancelled or an unrecoverable error occurs. It must
	// return ctx.Err() (or nil) on cancellation. Transient upstream errors should be retried
	// internally with backoff and reported through Emitter.Status; returning an error makes the
	// hub restart the tail with its own backoff.
	Tail(ctx context.Context, opts TailOptions, emit Emitter) error
}

// FileEntry is one item in a browsable source.
type FileEntry struct {
	Path     string    `json:"path"`
	Name     string    `json:"name"`
	IsDir    bool      `json:"is_dir"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
}

// FileList is one page of a directory/prefix listing.
type FileList struct {
	Entries    []FileEntry `json:"entries"`
	NextCursor string      `json:"next_cursor,omitempty"`
}

// FilePage is a window of lines from a file. Gzip files are transparently decompressed.
type FilePage struct {
	Path       string   `json:"path"`
	Size       int64    `json:"size"`
	Offset     int64    `json:"offset"`      // byte offset this page starts at
	NextOffset int64    `json:"next_offset"` // byte offset of the next page; == Size at EOF
	Lines      []string `json:"lines"`
	EOF        bool     `json:"eof"`
	Compressed bool     `json:"compressed"`
}

// SearchHit is one matching line.
type SearchHit struct {
	Path string `json:"path"`
	Line int64  `json:"line"`
	Text string `json:"text"`
}

// SearchRequest searches files under a path.
type SearchRequest struct {
	Path    string `json:"path"`
	Pattern string `json:"pattern"`
	Regex   bool   `json:"regex"`
	MaxHits int    `json:"max_hits"`
}

// SearchResult carries hits and whether the search stopped early.
type SearchResult struct {
	Hits      []SearchHit `json:"hits"`
	Truncated bool        `json:"truncated"`
}

// Browser is implemented by connectors whose sources contain files (object storage, VM files).
type Browser interface {
	List(ctx context.Context, path, cursor string, limit int) (*FileList, error)
	// ReadPage reads up to maxLines lines starting at byte offset. offset < 0 means "the last
	// maxLines lines of the file".
	ReadPage(ctx context.Context, path string, offset int64, maxLines int) (*FilePage, error)
	// Open streams the raw file for download. The caller closes the reader.
	Open(ctx context.Context, path string) (io.ReadCloser, int64, error)
	Search(ctx context.Context, req SearchRequest) (*SearchResult, error)
}

// Checker reports health without tailing.
type Checker interface {
	Check(ctx context.Context) model.Status
}

// Source bundles what a factory needs to build a connector for one source.
type Source struct {
	Connection *model.Connection // nil for agent sources
	Source     *model.Source
}

// Connector is the full set of capabilities for one source. Browser may be nil.
type Connector interface {
	Tailer
	Checker
	// Browser returns nil when the source kind is not browsable.
	Browser() Browser
	Close() error
}

// ConnectionTester tests a connection's credentials without any source. Returned steps are
// shown in the UI ("Resolved credentials", "Listed namespaces", ...).
type ConnectionTester interface {
	Test(ctx context.Context, conn *model.Connection) []TestStep
}

// TestStep is one line of a connection test report.
type TestStep struct {
	Name    string `json:"name"`
	OK      bool   `json:"ok"`
	Warning bool   `json:"warning,omitempty"`
	Message string `json:"message,omitempty"`
	Hint    string `json:"hint,omitempty"` // what the user should do when !OK
}

// ExploreItem is one node when exploring a connection to create sources (namespaces,
// workloads, buckets, prefixes).
type ExploreItem struct {
	Name   string        `json:"name"`
	Path   string        `json:"path"`
	Type   string        `json:"type"` // namespace | deployment | statefulset | daemonset | job | cronjob | pod | bucket | prefix | object
	Leaf   bool          `json:"leaf"`
	Labels model.Labels  `json:"labels,omitempty"`
	Status *model.Status `json:"status,omitempty"`
	// Suggested is the source config to create when the user picks this item.
	Suggested *model.Source `json:"suggested,omitempty"`
}

// Explorer lets the UI walk a connection to pick sources. Path "" is the root.
type Explorer interface {
	Explore(ctx context.Context, conn *model.Connection, path string) ([]ExploreItem, error)
}

// FieldType controls how the UI renders a form field.
type FieldType string

const (
	FieldText     FieldType = "text"
	FieldPassword FieldType = "password" // stored encrypted, never returned by the API
	FieldTextarea FieldType = "textarea" // secret textareas (kubeconfig, keys) set Secret too
	FieldSelect   FieldType = "select"
	FieldBool     FieldType = "bool"
	FieldNumber   FieldType = "number"
	FieldList     FieldType = "list" // comma/newline separated strings
)

// Option is one choice of a select field.
type Option struct {
	Value string `json:"value"`
	Label string `json:"label"`
	Help  string `json:"help,omitempty"`
}

// Field describes one config entry. Every field carries plain-language help so the UI can
// explain each entry without the user opening the docs.
type Field struct {
	Key         string    `json:"key"`
	Label       string    `json:"label"`
	Type        FieldType `json:"type"`
	Required    bool      `json:"required,omitempty"`
	Secret      bool      `json:"secret,omitempty"`
	Placeholder string    `json:"placeholder,omitempty"`
	Help        string    `json:"help,omitempty"`
	Default     any       `json:"default,omitempty"`
	Options     []Option  `json:"options,omitempty"`
	// ShowIf shows the field only when another field has one of the listed values,
	// e.g. {"auth_mode": ["static"]}.
	ShowIf map[string][]string `json:"show_if,omitempty"`
	// Advanced fields are collapsed under "Advanced" in the UI.
	Advanced bool `json:"advanced,omitempty"`
}

// SourceSchema describes the config form for a source kind under a connection kind.
type SourceSchema struct {
	Kind        model.SourceKind `json:"kind"`
	DisplayName string           `json:"display_name"`
	Description string           `json:"description,omitempty"`
	Browsable   bool             `json:"browsable"`
	Fields      []Field          `json:"fields"`
}

// KindSchema describes a connection kind for the UI.
type KindSchema struct {
	Kind        model.ConnectionKind `json:"kind"`
	DisplayName string               `json:"display_name"`
	Description string               `json:"description"`
	// Category groups kinds in the UI: kubernetes | object-storage | host.
	Category string `json:"category"`
	// DocsPath is the docs page for this kind, relative to the docs site (e.g. /docs/sources/s3/).
	DocsPath string         `json:"docs_path,omitempty"`
	Fields   []Field        `json:"fields"`
	Sources  []SourceSchema `json:"sources"`
}

// Factory builds connectors for one connection kind.
type Factory interface {
	Kind() model.ConnectionKind
	// Schema describes the connection and source forms. SourceKinds are taken from it.
	Schema() KindSchema
	New(src Source) (Connector, error)
	ConnectionTester
	Explorer
	// ValidateConnection checks config/secret before saving; return field-specific messages
	// as *ValidationError.
	ValidateConnection(conn *model.Connection) error
	// ValidateSource checks a source's config before it is saved.
	ValidateSource(src *model.Source) error
}

// Discovered is a source found by automatic discovery, with the service it belongs to.
type Discovered struct {
	Source        model.Source // Origin=discovered, DiscoveryKey set, ConnectionID set
	ServiceName   string       // e.g. the app.kubernetes.io/name label or the workload name
	ServiceLabels model.Labels
}

// Discoverer is optionally implemented by factories that can find sources on their own
// (Kubernetes: workloads annotated avalok.io/enabled="true"). The worker calls it on every
// discovery interval and reconciles the catalog: new keys are created, missing keys deleted.
type Discoverer interface {
	Discover(ctx context.Context, conn *model.Connection) ([]Discovered, error)
}

// ErrNotSupported is returned for capabilities a connector lacks.
var ErrNotSupported = errors.New("not supported by this source")

// ErrNotFound is returned when a path/object does not exist.
var ErrNotFound = errors.New("not found")

// ValidationError maps field keys to human-readable problems. The API returns it as 422 with
// field_errors so the form can highlight each field.
type ValidationError struct {
	Fields map[string]string
}

func (e *ValidationError) Error() string {
	keys := make([]string, 0, len(e.Fields))
	for k := range e.Fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	msg := "invalid configuration:"
	for _, k := range keys {
		msg += " " + k + ": " + e.Fields[k] + ";"
	}
	return msg
}

// Invalid builds a ValidationError from key/message pairs, skipping empty messages, and
// returns nil when there are none.
func Invalid(pairs ...string) error {
	f := map[string]string{}
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			f[pairs[i]] = pairs[i+1]
		}
	}
	if len(f) == 0 {
		return nil
	}
	return &ValidationError{Fields: f}
}

// RequireFields reports missing required fields of a schema against cfg/secret.
func RequireFields(fields []Field, cfg map[string]any, secret map[string]string, existingSecretKeys []string) error {
	missing := map[string]string{}
	have := map[string]bool{}
	for _, k := range existingSecretKeys {
		have[k] = true
	}
	for _, f := range fields {
		if !f.Required || !visible(f, cfg) {
			continue
		}
		if f.Secret {
			if secret[f.Key] == "" && !have[f.Key] {
				missing[f.Key] = f.Label + " is required"
			}
			continue
		}
		if ConfigString(cfg, f.Key) == "" {
			missing[f.Key] = f.Label + " is required"
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return &ValidationError{Fields: missing}
}

func visible(f Field, cfg map[string]any) bool {
	for key, vals := range f.ShowIf {
		cur := ConfigString(cfg, key)
		ok := false
		for _, v := range vals {
			if v == cur {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

// SchemaFor returns the source schema for kind within a connection schema.
func (s KindSchema) SchemaFor(kind model.SourceKind) (SourceSchema, bool) {
	for _, src := range s.Sources {
		if src.Kind == kind {
			return src, true
		}
	}
	return SourceSchema{}, false
}

var (
	mu        sync.RWMutex
	factories = map[model.ConnectionKind]Factory{}
)

// Register adds a factory. Called from each connector package's init.
func Register(f Factory) {
	mu.Lock()
	defer mu.Unlock()
	factories[f.Kind()] = f
}

// Get returns the factory for kind.
func Get(kind model.ConnectionKind) (Factory, error) {
	mu.RLock()
	defer mu.RUnlock()
	f, ok := factories[kind]
	if !ok {
		return nil, fmt.Errorf("no connector registered for %q", kind)
	}
	return f, nil
}

// Kinds lists registered connection kinds, sorted.
func Kinds() []model.ConnectionKind {
	mu.RLock()
	defer mu.RUnlock()
	out := make([]model.ConnectionKind, 0, len(factories))
	for k := range factories {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// ConfigString reads a string config value.
func ConfigString(cfg map[string]any, key string) string {
	if v, ok := cfg[key]; ok {
		switch t := v.(type) {
		case string:
			return t
		case fmt.Stringer:
			return t.String()
		case nil:
			return ""
		default:
			return fmt.Sprint(t)
		}
	}
	return ""
}

// ConfigBool reads a bool config value ("true"/true).
func ConfigBool(cfg map[string]any, key string) bool {
	switch t := cfg[key].(type) {
	case bool:
		return t
	case string:
		return t == "true" || t == "1" || t == "yes"
	}
	return false
}

// ConfigInt reads an int config value with a default.
func ConfigInt(cfg map[string]any, key string, def int) int {
	switch t := cfg[key].(type) {
	case float64:
		return int(t)
	case int:
		return t
	case int64:
		return int(t)
	case string:
		var n int
		if _, err := fmt.Sscan(t, &n); err == nil {
			return n
		}
	}
	return def
}
