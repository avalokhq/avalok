package winrm

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/avalokhq/avalok/internal/connector"
	"github.com/avalokhq/avalok/internal/winrmclient"
)

const (
	readCap     = 4 << 20  // bytes per page
	gzCap       = 64 << 20 // decompressed .gz files paged in memory on the host
	maxSearchFS = 100      // files per search
)

type browser struct{ c *Conn }

var _ connector.Browser = (*browser)(nil)

// listing is the result of listPS.
type listing struct {
	isDir   bool
	entries []connector.FileEntry
}

func (c *Conn) list(ctx context.Context, p string) (*listing, error) {
	res, err := c.run(ctx, "$P="+ps(p)+"\n"+listPS)
	if err != nil {
		return nil, err
	}
	l := &listing{}
	for _, line := range strings.Split(res.Stdout, "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "K d" {
			l.isDir = true
			continue
		}
		f := strings.SplitN(line, "|", 4)
		if len(f) != 4 || (f[0] != "d" && f[0] != "f") {
			continue
		}
		size, _ := strconv.ParseInt(f[1], 10, 64)
		mt, _ := strconv.ParseInt(f[2], 10, 64)
		l.entries = append(l.entries, connector.FileEntry{Path: f[3], Name: baseOf(f[3]), IsDir: f[0] == "d", Size: size, Modified: time.Unix(mt, 0).UTC()})
	}
	return l, nil
}

// rootIsDir reports whether a plain file source path is a folder (positive answers cached).
func (c *Conn) rootIsDir(ctx context.Context, s *scope) (bool, error) {
	if s.dirOnly || s.filter != "" {
		return true, nil
	}
	c.mu.Lock()
	known := c.isDir
	c.mu.Unlock()
	if known {
		return true, nil
	}
	res, err := c.run(ctx, "$P="+ps(s.raw)+"\n"+probePS)
	if err != nil {
		return false, err
	}
	d := strings.TrimSpace(res.Stdout) == "d"
	if d {
		c.mu.Lock()
		c.isDir = true
		c.mu.Unlock()
	}
	return d, nil
}

// allowFile reports whether the (clean) file path p belongs to the source.
func (c *Conn) allowFile(ctx context.Context, s *scope, p string) (bool, error) {
	switch {
	case s.filter != "":
		if !strings.EqualFold(parentOf(p), s.raw) {
			return false, nil
		}
		b := baseOf(p)
		return matchName(s.filter, b) || matchName(s.filter, stem(b)), nil
	case under(p, s.raw):
		return true, nil
	case s.dirOnly:
		return false, nil
	case strings.EqualFold(p, s.raw):
		return true, nil
	case strings.EqualFold(parentOf(p), parentOf(s.raw)) && strings.HasPrefix(strings.ToLower(baseOf(p)), strings.ToLower(stem(baseOf(s.raw)))):
		isDir, err := c.rootIsDir(ctx, s)
		return !isDir, err
	}
	return false, nil
}

func (b *browser) checkFile(ctx context.Context, p string) (string, *scope, error) {
	s, err := b.c.root(ctx)
	if err != nil {
		return "", nil, err
	}
	cp, err := cleanPath(p)
	if err != nil {
		return "", nil, connector.Invalid("path", err.Error())
	}
	ok, err := b.c.allowFile(ctx, s, cp)
	if err != nil {
		return "", nil, err
	}
	if !ok {
		return "", nil, connector.Invalid("path", "Path is outside this source")
	}
	return cp, s, nil
}

// entries lists p ("" = the source root) restricted to the source.
func (b *browser) entries(ctx context.Context, p string) ([]connector.FileEntry, error) {
	s, err := b.c.root(ctx)
	if err != nil {
		return nil, err
	}
	target := s.raw
	if p != "" {
		cp, err := cleanPath(p)
		if err != nil {
			return nil, connector.Invalid("path", err.Error())
		}
		if s.filter != "" || (!under(cp, s.raw) && !strings.EqualFold(cp, s.raw)) {
			return nil, connector.Invalid("path", "Path is outside this source")
		}
		target = cp
	}
	l, err := b.c.list(ctx, target)
	if err != nil {
		return nil, err
	}
	if p != "" && !l.isDir {
		return nil, connector.Invalid("path", "Not a folder")
	}
	out := l.entries[:0]
	for _, e := range l.entries {
		switch {
		case s.filter != "":
			if e.IsDir || !(matchName(s.filter, e.Name) || matchName(s.filter, stem(e.Name))) {
				continue
			}
		case !l.isDir: // single-file source: the file and its rotations
			if e.IsDir {
				continue
			}
			if !strings.EqualFold(e.Path, s.raw) && !strings.HasPrefix(strings.ToLower(e.Name), strings.ToLower(stem(baseOf(s.raw)))) {
				continue
			}
		}
		out = append(out, e)
	}
	if p == "" && l.isDir && s.filter == "" && !s.dirOnly {
		b.c.mu.Lock()
		b.c.isDir = true
		b.c.mu.Unlock()
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IsDir != out[j].IsDir {
			return out[i].IsDir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

// List implements connector.Browser.
func (b *browser) List(ctx context.Context, p, cursor string, limit int) (*connector.FileList, error) {
	all, err := b.entries(ctx, p)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 500
	}
	limit = min(limit, 5000)
	start := 0
	if cursor != "" {
		start, err = strconv.Atoi(cursor)
		if err != nil || start < 0 {
			return nil, connector.Invalid("cursor", "Invalid cursor")
		}
	}
	start = min(start, len(all))
	end := min(start+limit, len(all))
	out := &connector.FileList{Entries: all[start:end]}
	if end < len(all) {
		out.NextCursor = strconv.Itoa(end)
	}
	return out, nil
}

// ReadPage implements connector.Browser.
func (b *browser) ReadPage(ctx context.Context, p string, offset int64, maxLines int) (*connector.FilePage, error) {
	cp, _, err := b.checkFile(ctx, p)
	if err != nil {
		return nil, err
	}
	if maxLines <= 0 {
		maxLines = 500
	}
	maxLines = min(maxLines, 50000)
	o := offset
	if o < 0 {
		o = -1
	}
	script := fmt.Sprintf("$P=%s;$O=%d;$N=%d;$Cap=%d;$GzCap=%d\n%s", ps(cp), o, maxLines, readCap, gzCap, readPagePS)
	res, err := b.c.run(ctx, script)
	if err != nil {
		return nil, err
	}
	head, rest, _ := strings.Cut(res.Stdout, "\n")
	f := strings.Split(strings.TrimSpace(head), "\ufeff")
	if len(f) != 4 {
		return nil, fmt.Errorf("unexpected output from host: %.200q", res.Stdout)
	}
	size, _ := strconv.ParseInt(f[0], 10, 64)
	start, _ := strconv.ParseInt(f[1], 10, 64)
	end, _ := strconv.ParseInt(f[2], 10, 64)
	data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(rest))
	if err != nil {
		return nil, fmt.Errorf("decoding page: %w", err)
	}
	lines := splitLines(data)
	if offset < 0 && len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return &connector.FilePage{
		Path: cp, Size: size, Offset: start, NextOffset: end, Lines: lines,
		EOF: end >= size, Compressed: f[3] == "1",
	}, nil
}

func splitLines(b []byte) []string {
	if len(b) == 0 {
		return []string{}
	}
	s := strings.TrimSuffix(string(b), "\n")
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		l = strings.TrimSuffix(l, "\r")
		if len(l) > 64<<10 {
			l = l[:64<<10] + " …[truncated]"
		}
		lines[i] = l
	}
	return lines
}

// Open implements connector.Browser.
func (b *browser) Open(ctx context.Context, p string) (io.ReadCloser, int64, error) {
	cp, _, err := b.checkFile(ctx, p)
	if err != nil {
		return nil, 0, err
	}
	proc, err := b.c.client.Start(ctx, "$P="+ps(cp)+"\n"+openPS)
	if err != nil {
		return nil, 0, err
	}
	br := bufio.NewReaderSize(proc.Stdout, 512<<10)
	head, err := br.ReadString('\n')
	if err != nil {
		proc.Close()
		return nil, 0, explain(err)
	}
	head = strings.TrimPrefix(strings.TrimSpace(head), "\ufeff")
	if !strings.HasPrefix(head, "S ") {
		proc.Close()
		return nil, 0, fmt.Errorf("unexpected output from host: %.200q", head)
	}
	size, _ := strconv.ParseInt(head[2:], 10, 64)
	return &b64Reader{br: br, proc: proc}, size, nil
}

// b64Reader decodes the base64 lines of openPS.
type b64Reader struct {
	br   *bufio.Reader
	proc *winrmclient.Process
	buf  []byte
	err  error
}

func (r *b64Reader) Read(p []byte) (int, error) {
	for len(r.buf) == 0 {
		if r.err != nil {
			return 0, r.err
		}
		line, err := r.br.ReadString('\n')
		if line = strings.TrimSpace(line); line != "" {
			data, derr := base64.StdEncoding.DecodeString(line)
			if derr != nil {
				r.err = fmt.Errorf("decoding download: %w", derr)
			} else {
				r.buf = data
			}
		}
		if err != nil && r.err == nil {
			if errors.Is(err, io.EOF) {
				r.err = io.EOF
			} else {
				r.err = explain(err)
			}
		}
	}
	n := copy(p, r.buf)
	r.buf = r.buf[n:]
	return n, nil
}

func (r *b64Reader) Close() error { return r.proc.Close() }

// Search implements connector.Browser. Compressed files are skipped.
func (b *browser) Search(ctx context.Context, req connector.SearchRequest) (*connector.SearchResult, error) {
	if strings.TrimSpace(req.Pattern) == "" {
		return nil, connector.Invalid("pattern", "Enter something to search for")
	}
	maxHits := req.MaxHits
	if maxHits <= 0 {
		maxHits = 1000
	}
	maxHits = min(maxHits, 10000)
	files, err := b.searchFiles(ctx, req.Path)
	if err != nil {
		return nil, err
	}
	out := &connector.SearchResult{Hits: []connector.SearchHit{}}
	if len(files) == 0 {
		return out, nil
	}
	quoted := make([]string, len(files))
	for i, f := range files {
		quoted[i] = ps(f)
	}
	simple := "$true"
	if req.Regex {
		simple = "$false"
	}
	script := fmt.Sprintf("$Files=@(%s);$Pat=%s;$Simple=%s;$Max=%d\n%s", strings.Join(quoted, ","), ps(req.Pattern), simple, maxHits+1, searchPS)
	sctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	res, err := b.c.run(sctx, script)
	if err != nil {
		if ctx.Err() != nil || res == nil || !errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		out.Truncated = true
	}
	for _, line := range strings.Split(res.Stdout, "\n") {
		line = strings.TrimRight(line, "\r")
		f := strings.SplitN(line, "|", 3)
		if len(f) != 3 {
			continue
		}
		n, err := strconv.ParseInt(f[1], 10, 64)
		if err != nil {
			continue
		}
		if len(out.Hits) >= maxHits {
			out.Truncated = true
			break
		}
		out.Hits = append(out.Hits, connector.SearchHit{Path: f[0], Line: n, Text: f[2]})
	}
	return out, nil
}

// searchFiles resolves the files to search for path p ("" = whole source), newest first.
func (b *browser) searchFiles(ctx context.Context, p string) ([]string, error) {
	if p != "" {
		if cp, _, err := b.checkFile(ctx, p); err == nil {
			l, err := b.c.list(ctx, cp)
			if err != nil {
				return nil, err
			}
			if !l.isDir {
				return []string{cp}, nil
			}
		}
	}
	entries, err := b.entries(ctx, p)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].Modified.After(entries[j].Modified) })
	var files []string
	for _, e := range entries {
		if e.IsDir || compressed(e.Name) {
			continue
		}
		files = append(files, e.Path)
		if len(files) >= maxSearchFS {
			break
		}
	}
	return files, nil
}
