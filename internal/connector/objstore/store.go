// Package objstore is the shared engine behind the object-storage connectors (S3, Azure Blob,
// Azure Files, GCS).
//
// Each cloud implements the small Store interface for one bucket/container/share. Everything
// else (browsing, ranged line reads, gzip handling, search, polling tail, health checks and the
// explore tree) is implemented once here on top of Store.
//
// Paths: a source is scoped to a prefix inside the bucket. Store methods take full object keys;
// connector.Browser methods and TailOptions.Path take paths relative to the source prefix, which
// are cleaned and may never escape it.
package objstore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/avalokhq/avalok/internal/connector"
)

// Object describes one stored object.
type Object struct {
	Key      string
	Size     int64
	Modified time.Time
	ETag     string
	// Gzip is true when the object is stored gzip-encoded (Content-Encoding: gzip). Objects whose
	// key ends in .gz are treated as gzip regardless. Only Stat is required to fill it in.
	Gzip bool
}

// ListResult is one page of a single-level listing.
type ListResult struct {
	// Dirs are full common prefixes, each ending in "/".
	Dirs []string
	// Objects directly under the listed prefix.
	Objects    []Object
	NextCursor string
}

// ErrStop can be returned from a Walk callback to end the walk early without error.
var ErrStop = errors.New("stop walk")

// Store is one bucket, container or share. Implementations must be safe for concurrent use and
// must return an error wrapping connector.ErrNotFound for missing objects.
type Store interface {
	// List lists one level under prefix ("" or ending in "/") using "/" as the delimiter.
	// cursor is the opaque NextCursor of a previous page; limit <= 0 means the store default.
	List(ctx context.Context, prefix, cursor string, limit int) (*ListResult, error)
	// Walk calls fn for every object under prefix, at any depth. Order is unspecified. fn may
	// return ErrStop to end the walk; Walk then returns nil.
	Walk(ctx context.Context, prefix string, fn func(Object) error) error
	// Stat returns the current size, modification time, etag and encoding of key.
	Stat(ctx context.Context, key string) (*Object, error)
	// ReadRange returns n raw bytes of key starting at off. n <= 0 means "to the end".
	ReadRange(ctx context.Context, key string, off, n int64) (io.ReadCloser, error)
	// Open streams the whole raw object and returns its size.
	Open(ctx context.Context, key string) (io.ReadCloser, int64, error)
}

// ErrorDescriber is optionally implemented by stores to turn SDK errors into one short,
// actionable sentence ("access denied: grant s3:ListBucket on ...").
type ErrorDescriber interface {
	Describe(err error) string
}

// describe renders err with the store's describer when there is one.
func describe(s Store, err error) string {
	if err == nil {
		return ""
	}
	if d, ok := s.(ErrorDescriber); ok {
		if msg := d.Describe(err); msg != "" {
			return msg
		}
	}
	return err.Error()
}

// MaxNewestScan caps how many objects Newest looks at. Prefixes larger than this should be
// narrowed (a deeper prefix or a pattern) or use a fixed path; the newest object among the first
// MaxNewestScan listed is used and Newest reports truncation.
const MaxNewestScan = 50_000

// Newest returns the most recently modified object under prefix whose key passes match (nil
// matches everything). It scans at most MaxNewestScan objects; scanned is the number of objects
// looked at, so callers can poll large prefixes less often. Returns connector.ErrNotFound when
// nothing matches.
func Newest(ctx context.Context, s Store, prefix string, match func(key string) bool) (obj *Object, scanned int, err error) {
	var best *Object
	err = s.Walk(ctx, prefix, func(o Object) error {
		scanned++
		if strings.HasSuffix(o.Key, "/") {
			return nil // directory placeholder objects
		}
		if match == nil || match(o.Key) {
			if best == nil || o.Modified.After(best.Modified) || (o.Modified.Equal(best.Modified) && o.Key > best.Key) {
				c := o
				best = &c
			}
		}
		if scanned >= MaxNewestScan {
			return ErrStop
		}
		return nil
	})
	if err != nil {
		return nil, scanned, err
	}
	if best == nil {
		return nil, scanned, fmt.Errorf("%w: no objects under %q", connector.ErrNotFound, prefix)
	}
	return best, scanned, nil
}

// WalkByList implements Store.Walk for stores that only have a single-level List (Azure Files),
// by descending into every directory. Directories are visited depth first.
func WalkByList(ctx context.Context, s Store, prefix string, fn func(Object) error) error {
	err := walkByList(ctx, s, prefix, fn)
	if errors.Is(err, ErrStop) {
		return nil
	}
	return err
}

func walkByList(ctx context.Context, s Store, prefix string, fn func(Object) error) error {
	cursor := ""
	for {
		res, err := s.List(ctx, prefix, cursor, 0)
		if err != nil {
			return err
		}
		for _, o := range res.Objects {
			if err := fn(o); err != nil {
				return err
			}
		}
		for _, d := range res.Dirs {
			if err := walkByList(ctx, s, d, fn); err != nil {
				return err
			}
		}
		if res.NextCursor == "" {
			return nil
		}
		cursor = res.NextCursor
	}
}

// IsGzip reports whether obj must be decompressed to be read as text.
func IsGzip(obj *Object) bool {
	return obj.Gzip || strings.HasSuffix(strings.ToLower(obj.Key), ".gz")
}

// NormalizePrefix trims a leading "/" and makes a non-empty prefix end in "/".
func NormalizePrefix(p string) string {
	p = strings.TrimLeft(strings.TrimSpace(p), "/")
	if p != "" && !strings.HasSuffix(p, "/") {
		p += "/"
	}
	return p
}

// CleanRel validates a path relative to a source prefix. It strips leading slashes and rejects
// "." and ".." segments and backslashes so a relative path can never escape the prefix.
func CleanRel(rel string) (string, error) {
	rel = strings.TrimLeft(rel, "/")
	if strings.ContainsAny(rel, "\\\x00") {
		return "", fmt.Errorf("invalid path %q", rel)
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == ".." || seg == "." {
			return "", fmt.Errorf("invalid path %q: '.' and '..' are not allowed", rel)
		}
	}
	return rel, nil
}

// baseName returns the last segment of a key or prefix ("a/b/" -> "b", "a/b.log" -> "b.log").
func baseName(key string) string {
	key = strings.TrimSuffix(key, "/")
	if i := strings.LastIndexByte(key, '/'); i >= 0 {
		return key[i+1:]
	}
	return key
}
