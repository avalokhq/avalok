package objstore

import (
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/avalokhq/avalok/internal/connector"
	"github.com/avalokhq/avalok/internal/model"
)

// Poll interval bounds for the polling tail.
const (
	DefaultPollInterval = 5 * time.Second
	MinPollInterval     = 2 * time.Second
)

// SourceConfig is the parsed object-prefix source config shared by every cloud.
type SourceConfig struct {
	// Bucket is the bucket, container or share name.
	Bucket string
	// Prefix is the folder the source is scoped to, normalized to "" or "a/b/".
	Prefix string
	// Path is an optional fixed object key (full key inside the bucket) to tail instead of the
	// newest object under Prefix.
	Path string
	// Pattern is an optional glob matched against object names (the last key segment) when
	// picking the newest object, e.g. "*.log".
	Pattern      string
	PollInterval time.Duration
}

// Match reports whether key passes the configured pattern.
func (c SourceConfig) Match(key string) bool {
	if c.Pattern == "" {
		return true
	}
	ok, err := path.Match(c.Pattern, baseName(key))
	return err == nil && ok
}

// ParseSourceConfig reads an object-prefix source config. bucketKey is "bucket", "container"
// or "share".
func ParseSourceConfig(cfg map[string]any, bucketKey string) SourceConfig {
	return SourceConfig{
		Bucket:       strings.TrimSpace(connector.ConfigString(cfg, bucketKey)),
		Prefix:       NormalizePrefix(connector.ConfigString(cfg, "prefix")),
		Path:         strings.TrimLeft(strings.TrimSpace(connector.ConfigString(cfg, "path")), "/"),
		Pattern:      strings.TrimSpace(connector.ConfigString(cfg, "pattern")),
		PollInterval: ParsePollInterval(cfg["poll_interval"]),
	}
}

// ParsePollInterval accepts seconds (number or numeric string) or a Go duration ("10s", "1m").
// Empty means DefaultPollInterval; values below MinPollInterval are raised to it.
func ParsePollInterval(v any) time.Duration {
	d := DefaultPollInterval
	switch t := v.(type) {
	case float64:
		d = time.Duration(t * float64(time.Second))
	case int:
		d = time.Duration(t) * time.Second
	case int64:
		d = time.Duration(t) * time.Second
	case string:
		t = strings.TrimSpace(t)
		if t == "" {
			break
		}
		if pd, err := time.ParseDuration(t); err == nil {
			d = pd
		} else {
			var n float64
			if _, err := fmt.Sscan(t, &n); err == nil {
				d = time.Duration(n * float64(time.Second))
			}
		}
	}
	if d < MinPollInterval {
		d = MinPollInterval
	}
	return d
}

// BucketNoun describes how a cloud names its top-level container, for forms and messages.
type BucketNoun struct {
	Key   string // config key: bucket | container | share
	Label string // "Bucket" | "Container" | "File share"
	Help  string
	// Placeholder for the bucket field.
	Placeholder string
	// PrefixHelp overrides the help of the prefix field (Azure Files calls it a directory).
	PrefixHelp string
}

// SourceFields returns the object-prefix source form for a cloud.
func SourceFields(b BucketNoun) []connector.Field {
	prefixHelp := b.PrefixHelp
	if prefixHelp == "" {
		prefixHelp = "Folder inside the " + strings.ToLower(b.Label) + " this source covers, e.g. logs/api/. " +
			"Live tail follows the newest object anywhere under it, and the file browser and search are limited to it. " +
			"Leave empty for the whole " + strings.ToLower(b.Label) + "."
	}
	return []connector.Field{
		{Key: b.Key, Label: b.Label, Type: connector.FieldText, Required: true, Placeholder: b.Placeholder, Help: b.Help},
		{Key: "prefix", Label: "Prefix", Type: connector.FieldText, Placeholder: "logs/api/", Help: prefixHelp},
		{Key: "path", Label: "Fixed object", Type: connector.FieldText, Placeholder: "logs/api/current.log",
			Help: "Optional. Full path of one object to always tail instead of the newest one under the prefix. " +
				"Use this when your app appends to a single, well-known object."},
		{Key: "pattern", Label: "File name pattern", Type: connector.FieldText, Placeholder: "*.log", Advanced: true,
			Help: "Optional glob matched against object names when picking the newest object to tail, e.g. *.log to " +
				"ignore rotated .gz archives. Browsing and search still show every object."},
		{Key: "poll_interval", Label: "Poll interval (seconds)", Type: connector.FieldNumber, Default: 5, Advanced: true,
			Help: "How often live tail checks for new data. Object storage has no push notifications, so lines show up " +
				"with up to this much delay. Minimum 2 seconds; lower values mean more list/read requests (and cost)."},
	}
}

// SourceSchema returns the object-prefix source schema for a cloud.
func SourceSchema(b BucketNoun, cloud string) connector.SourceSchema {
	return connector.SourceSchema{
		Kind:        model.SourceObjectPrefix,
		DisplayName: "Objects under a prefix",
		Description: "Tails the newest log object under a " + strings.ToLower(b.Label) + " prefix in " + cloud +
			" by polling for new bytes, and lets users browse, read, search and download the objects there. " +
			".gz objects are decompressed on the fly.",
		Browsable: true,
		Fields:    SourceFields(b),
	}
}

// ValidateSource checks an object-prefix source. nameCheck validates the bucket name and returns
// a message, or "" when valid; it may be nil.
func ValidateSource(src *model.Source, b BucketNoun, nameCheck func(string) string) error {
	if src.Kind != model.SourceObjectPrefix {
		return connector.Invalid("kind", fmt.Sprintf("this connection only supports %q sources", model.SourceObjectPrefix))
	}
	if err := connector.RequireFields(SourceFields(b), src.Config, nil, nil); err != nil {
		return err
	}
	c := ParseSourceConfig(src.Config, b.Key)
	var bucketMsg, prefixMsg, pathMsg, patternMsg, pollMsg string
	if nameCheck != nil {
		bucketMsg = nameCheck(c.Bucket)
	}
	if _, err := CleanRel(c.Prefix); err != nil {
		prefixMsg = "must not contain '.', '..' or backslashes"
	}
	if c.Path != "" {
		if _, err := CleanRel(c.Path); err != nil || strings.HasSuffix(c.Path, "/") {
			pathMsg = "must be the full path of one object, without '..'"
		} else if !strings.HasPrefix(c.Path, c.Prefix) {
			pathMsg = "must be inside the prefix (" + c.Prefix + ")"
		}
	}
	if c.Pattern != "" {
		if _, err := path.Match(c.Pattern, "x"); err != nil {
			patternMsg = "is not a valid glob pattern"
		}
	}
	if v, ok := src.Config["poll_interval"]; ok && v != nil && v != "" {
		if s, isStr := v.(string); isStr {
			if _, err := time.ParseDuration(s); err != nil {
				var n float64
				if _, err := fmt.Sscan(s, &n); err != nil {
					pollMsg = "must be a number of seconds"
				}
			}
		}
	}
	return connector.Invalid(b.Key, bucketMsg, "prefix", prefixMsg, "path", pathMsg, "pattern", patternMsg, "poll_interval", pollMsg)
}
