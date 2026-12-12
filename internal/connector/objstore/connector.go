package objstore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/avalokhq/avalok/internal/connector"
)

// Defaults for Options.
const (
	DefaultSearchBudget    int64 = 512 << 20
	DefaultDecompressLimit int64 = 256 << 20
	DefaultPageLines             = 500
	MaxPageLines                 = 5000
	DefaultSearchHits            = 1000
	MaxSearchHits                = 10000
)

// ErrScanLimit is returned when a read would need to decompress more than DecompressLimit bytes.
var ErrScanLimit = errors.New("offset is beyond the decompression scan limit for compressed files")

// Options configures a Connector for one source.
type Options struct {
	Store  Store
	Source SourceConfig
	// Display is a human name for messages, e.g. "s3://bucket/prefix/".
	Display string
	// SearchBudget caps the decompressed bytes one Search may scan. Default 512 MB.
	SearchBudget int64
	// DecompressLimit caps the decompressed bytes scanned to serve one ReadPage or tail history
	// on a .gz object. Default 256 MB.
	DecompressLimit int64
	// OnClose runs when the connector is closed (releases per-source resources, if any).
	OnClose func() error
}

// Connector implements connector.Connector and connector.Browser for one object-prefix source.
// It holds no mutable state outside Tail calls and is safe for concurrent use.
type Connector struct {
	opts Options
}

var (
	_ connector.Connector = (*Connector)(nil)
	_ connector.Browser   = (*Connector)(nil)
)

// New builds a connector. Options.Source.Prefix must already be normalized (ParseSourceConfig
// does it).
func New(opts Options) *Connector {
	if opts.SearchBudget <= 0 {
		opts.SearchBudget = DefaultSearchBudget
	}
	if opts.DecompressLimit <= 0 {
		opts.DecompressLimit = DefaultDecompressLimit
	}
	if opts.Source.PollInterval < MinPollInterval {
		opts.Source.PollInterval = ParsePollInterval(nil)
	}
	if opts.Display == "" {
		opts.Display = opts.Source.Bucket + "/" + opts.Source.Prefix
	}
	return &Connector{opts: opts}
}

// Browser implements connector.Connector.
func (c *Connector) Browser() connector.Browser { return c }

// Close implements connector.Connector.
func (c *Connector) Close() error {
	if c.opts.OnClose != nil {
		return c.opts.OnClose()
	}
	return nil
}

// key maps a path relative to the source prefix to a full object key.
func (c *Connector) key(rel string) (string, error) {
	rel, err := CleanRel(rel)
	if err != nil {
		return "", err
	}
	return c.opts.Source.Prefix + rel, nil
}

// rel maps a full key back to a path relative to the source prefix.
func (c *Connector) rel(key string) string {
	return strings.TrimPrefix(key, c.opts.Source.Prefix)
}

// List implements connector.Browser. path is a directory relative to the source prefix.
func (c *Connector) List(ctx context.Context, path, cursor string, limit int) (*connector.FileList, error) {
	dir, err := c.key(path)
	if err != nil {
		return nil, err
	}
	dir = NormalizePrefix(dir)
	if limit <= 0 || limit > 5000 {
		limit = 1000
	}
	res, err := c.opts.Store.List(ctx, dir, cursor, limit)
	if err != nil {
		return nil, fmt.Errorf("listing %s: %s", dir, describe(c.opts.Store, err))
	}
	out := &connector.FileList{Entries: make([]connector.FileEntry, 0, len(res.Dirs)+len(res.Objects)), NextCursor: res.NextCursor}
	for _, d := range res.Dirs {
		out.Entries = append(out.Entries, connector.FileEntry{Path: c.rel(d), Name: baseName(d), IsDir: true})
	}
	for _, o := range res.Objects {
		if strings.HasSuffix(o.Key, "/") {
			continue // folder placeholder object
		}
		out.Entries = append(out.Entries, connector.FileEntry{Path: c.rel(o.Key), Name: baseName(o.Key), Size: o.Size, Modified: o.Modified})
	}
	return out, nil
}

// ReadPage implements connector.Browser.
//
// For uncompressed objects offsets are raw byte offsets served with ranged reads. For gzip
// objects offsets refer to decompressed bytes: the object is streamed from the start and
// skipped forward, and at most DecompressLimit decompressed bytes are scanned per call. When
// the limit stops a "last lines" read before the end, the page ends with a marker line and
// EOF=false; a forward read starting beyond the limit fails with ErrScanLimit.
func (c *Connector) ReadPage(ctx context.Context, path string, offset int64, maxLines int) (*connector.FilePage, error) {
	key, err := c.key(path)
	if err != nil {
		return nil, err
	}
	if maxLines <= 0 {
		maxLines = DefaultPageLines
	}
	maxLines = min(maxLines, MaxPageLines)
	obj, err := c.opts.Store.Stat(ctx, key)
	if err != nil {
		return nil, c.wrap(key, err)
	}
	page := &connector.FilePage{Path: c.rel(key), Size: obj.Size, Lines: []string{}}
	if IsGzip(obj) {
		return c.readGzipPage(ctx, key, obj, page, offset, maxLines)
	}
	if offset < 0 {
		lines, first, err := readLastLines(ctx, c.opts.Store, key, obj.Size, maxLines)
		if err != nil {
			return nil, c.wrap(key, err)
		}
		page.Lines = append(page.Lines, lines...)
		page.Offset, page.NextOffset, page.EOF = first, obj.Size, true
		return page, nil
	}
	if offset >= obj.Size {
		page.Offset, page.NextOffset, page.EOF = obj.Size, obj.Size, true
		return page, nil
	}
	rr := newRangeReader(ctx, c.opts.Store, key, offset, obj.Size)
	defer rr.Close()
	res, err := readForward(rr, maxLines, maxPageBytes)
	if err != nil {
		return nil, c.wrap(key, err)
	}
	page.Lines = append(page.Lines, res.lines...)
	page.Offset = offset
	page.NextOffset = offset + res.consumed
	page.EOF = res.eof || page.NextOffset >= obj.Size
	return page, nil
}

func (c *Connector) readGzipPage(ctx context.Context, key string, obj *Object, page *connector.FilePage, offset int64, maxLines int) (*connector.FilePage, error) {
	page.Compressed = true
	limit := c.opts.DecompressLimit
	if offset < 0 {
		lines, first, total, eof, err := gzipLastLines(ctx, c.opts.Store, key, maxLines, limit)
		if err != nil {
			return nil, c.wrap(key, err)
		}
		page.Lines = append(page.Lines, lines...)
		page.Offset, page.NextOffset, page.EOF = first, total, eof
		if eof {
			page.Size = total
		} else {
			page.Lines = append(page.Lines, fmt.Sprintf("[avalok] stopped after decompressing %d MB of this file; download it to see the rest", limit>>20))
		}
		return page, nil
	}
	if offset > limit {
		return nil, fmt.Errorf("%w (%d MB); download the file instead", ErrScanLimit, limit>>20)
	}
	zr, closer, err := gzipStream(ctx, c.opts.Store, key)
	if err != nil {
		return nil, c.wrap(key, err)
	}
	defer closer.Close()
	cr := &countingReader{r: zr, limit: limit}
	if offset > 0 {
		skipped, err := io.CopyN(io.Discard, cr, offset)
		if err == io.EOF {
			page.Offset, page.NextOffset, page.EOF, page.Size = skipped, skipped, true, skipped
			return page, nil
		}
		if err != nil {
			return nil, c.wrap(key, err)
		}
	}
	res, err := readForward(cr, maxLines, maxPageBytes)
	if err != nil && !errors.Is(err, errScanLimit) {
		return nil, c.wrap(key, err)
	}
	page.Lines = append(page.Lines, res.lines...)
	page.Offset = offset
	page.NextOffset = offset + res.consumed
	page.EOF = res.eof
	if res.eof {
		page.Size = page.NextOffset
	}
	return page, nil
}

// Open implements connector.Browser. It streams the raw (still compressed) object.
func (c *Connector) Open(ctx context.Context, path string) (io.ReadCloser, int64, error) {
	key, err := c.key(path)
	if err != nil {
		return nil, 0, err
	}
	if key == "" || strings.HasSuffix(key, "/") {
		return nil, 0, fmt.Errorf("%w: %q is a folder", connector.ErrNotFound, path)
	}
	rc, size, err := c.opts.Store.Open(ctx, key)
	if err != nil {
		return nil, 0, c.wrap(key, err)
	}
	return rc, size, nil
}

// wrap keeps ErrNotFound detectable and makes other errors readable.
func (c *Connector) wrap(key string, err error) error {
	if errors.Is(err, connector.ErrNotFound) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return fmt.Errorf("%s: %s", key, describe(c.opts.Store, err))
}
