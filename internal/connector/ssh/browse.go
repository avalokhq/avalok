package ssh

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/avalokhq/avalok/internal/connector"
	"github.com/avalokhq/avalok/internal/shellutil"
	"github.com/avalokhq/avalok/internal/sshclient"
)

// Exit codes used by our scripts.
const (
	exitNotFound   = 3
	exitNotAllowed = 4
)

// scope is the set of paths a file source may tail and browse.
//
//   - glob: files matching the pattern (plus their rotations, e.g. app.log.1.gz)
//   - dir:  everything below the directory
//   - file: the file and its rotations in the same directory
//
// Whether a plain path is a file or a directory is only known on the host, so it is
// resolved lazily (see Conn.scopeKind).
type scope struct {
	raw    string
	glob   bool
	quoted string // GlobQuote(raw) for globs, Quote(raw) otherwise
}

func newScope(p string) (*scope, error) {
	if p == "" {
		return nil, errors.New("Path is required")
	}
	if strings.ContainsAny(p, "\n\r\x00") {
		return nil, errors.New("Path must be a single line")
	}
	if !strings.HasPrefix(p, "/") {
		return nil, errors.New("Use an absolute path starting with /")
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return nil, errors.New("Path must not contain ..")
		}
	}
	s := &scope{raw: path.Clean(p)}
	if shellutil.HasGlob(p) {
		q, err := shellutil.GlobQuote(s.raw)
		if err != nil {
			return nil, err
		}
		if strings.ContainsAny(path.Dir(s.raw), "*?[") && strings.Count(s.raw, "/") > 12 {
			return nil, errors.New("Glob is too deep")
		}
		s.glob, s.quoted = true, q
	} else {
		s.quoted = shellutil.Quote(s.raw)
	}
	return s, nil
}

// checkScript prints a short status and exits non-zero when nothing is readable.
func (s *scope) checkScript() string {
	if s.glob {
		return "n=0; for f in " + s.quoted + "; do [ -r \"$f\" ] && [ -f \"$f\" ] && n=$((n+1)); done; " +
			"[ $n -gt 0 ] || { echo 'no readable file matches " + strings.ReplaceAll(s.raw, "'", "") + "' >&2; exit 3; }; echo \"$n readable files\""
	}
	return "p=" + s.quoted + "; if [ -d \"$p\" ]; then [ -r \"$p\" ] && [ -x \"$p\" ] || { echo 'directory is not readable' >&2; exit 4; }; echo 'directory is readable'; " +
		"elif [ -f \"$p\" ]; then [ -r \"$p\" ] || { echo 'file is not readable' >&2; exit 4; }; echo 'file is readable'; " +
		"else echo 'file does not exist (yet)' >&2; exit 3; fi"
}

var rotationSuffixes = []string{".gz", ".bz2", ".xz", ".zst", ".zip"}

// compressedExt returns the compression extension of name, or "".
func compressedExt(name string) string {
	for _, ext := range rotationSuffixes {
		if strings.HasSuffix(name, ext) {
			return ext
		}
	}
	return ""
}

// stripRotation removes rotation suffixes: app.log.1, app.log.2.gz, app.log-20240101.gz.
func stripRotation(name string) string {
	name = strings.TrimSuffix(name, compressedExt(name))
	if i := strings.LastIndexAny(name, ".-"); i > 0 {
		suffix := name[i+1:]
		if suffix != "" && isDigits(suffix) && (name[i] == '.' || len(suffix) >= 8) {
			return name[:i]
		}
	}
	return name
}

func isDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

// isRotated reports whether name looks like an old rotation rather than a live log.
func isRotated(name string) bool { return stripRotation(name) != name }

// scopeKind resolves whether a non-glob scope is a directory. Successful answers are cached.
type kindCache struct {
	mu    sync.Mutex
	known bool
	dir   bool
}

func (c *Conn) scopeIsDir(ctx context.Context) (bool, error) {
	if c.scope.glob {
		return false, nil
	}
	c.kind.mu.Lock()
	defer c.kind.mu.Unlock()
	if c.kind.known {
		return c.kind.dir, nil
	}
	res, err := c.run(ctx, "if [ -d "+c.scope.quoted+" ]; then echo dir; else echo file; fi")
	if err != nil {
		return false, err
	}
	c.kind.dir = strings.TrimSpace(string(res.Stdout)) == "dir"
	// A missing path may become a directory later; only cache positive answers.
	if c.kind.dir {
		c.kind.known = true
	}
	return c.kind.dir, nil
}

// cleanPath validates a user-supplied path.
func cleanPath(p string) (string, error) {
	if !strings.HasPrefix(p, "/") || strings.ContainsAny(p, "\n\r\x00") {
		return "", connector.Invalid("path", "Use an absolute path")
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return "", connector.Invalid("path", "Path must not contain ..")
		}
	}
	return path.Clean(p), nil
}

func globMatch(pattern, p string) bool {
	ok, _ := path.Match(pattern, p)
	return ok
}

// allowFile reports whether file p belongs to the source.
func (c *Conn) allowFile(ctx context.Context, p string) (bool, error) {
	s := c.scope
	if s.glob {
		return globMatch(s.raw, p) || globMatch(s.raw, path.Join(path.Dir(p), stripRotation(path.Base(p)))), nil
	}
	isDir, err := c.scopeIsDir(ctx)
	if err != nil {
		return false, err
	}
	if isDir {
		return strings.HasPrefix(p, s.raw+"/") || s.raw == "/", nil
	}
	return p == s.raw || (path.Dir(p) == path.Dir(s.raw) && stripRotation(path.Base(p)) == path.Base(s.raw)), nil
}

// listDir describes how to list a directory within scope; filter limits entries to the
// source's files (single-file sources).
func (c *Conn) listTarget(ctx context.Context, p string) (dir string, filter func(string) bool, err error) {
	s := c.scope
	if s.glob {
		return "", nil, connector.Invalid("path", "Glob sources can only be listed at the root")
	}
	isDir, err := c.scopeIsDir(ctx)
	if err != nil {
		return "", nil, err
	}
	if p == "" {
		p = s.raw
		if !isDir {
			p = path.Dir(s.raw)
		}
	}
	p, err = cleanPath(p)
	if err != nil {
		return "", nil, err
	}
	if isDir {
		if p != s.raw && !strings.HasPrefix(p, s.raw+"/") && s.raw != "/" {
			return "", nil, connector.Invalid("path", "Path is outside this source")
		}
		return p, nil, nil
	}
	if p != path.Dir(s.raw) {
		return "", nil, connector.Invalid("path", "Path is outside this source")
	}
	base := path.Base(s.raw)
	return p, func(name string) bool { return name == base || stripRotation(name) == base }, nil
}

const statFmt = "'%F|%s|%Y|%n'"

func parseStat(out []byte) []connector.FileEntry {
	var entries []connector.FileEntry
	seen := map[string]bool{}
	for _, line := range strings.Split(string(out), "\n") {
		parts := strings.SplitN(line, "|", 4)
		if len(parts) != 4 || seen[parts[3]] {
			continue
		}
		var isDir bool
		switch {
		case parts[0] == "directory":
			isDir = true
		case strings.Contains(parts[0], "regular"):
		default:
			continue
		}
		size, _ := strconv.ParseInt(parts[1], 10, 64)
		mtime, _ := strconv.ParseInt(parts[2], 10, 64)
		seen[parts[3]] = true
		entries = append(entries, connector.FileEntry{
			Path: parts[3], Name: path.Base(parts[3]), IsDir: isDir, Size: size, Modified: time.Unix(mtime, 0).UTC(),
		})
	}
	return entries
}

// listFiles lists entries of the source at p (p == "" is the root).
func (c *Conn) listEntries(ctx context.Context, p string) ([]connector.FileEntry, error) {
	var script string
	var filter func(string) bool
	if c.scope.glob {
		if p != "" {
			return nil, connector.Invalid("path", "Glob sources can only be listed at the root")
		}
		script = "for f in " + c.scope.quoted + " " + c.scope.quoted + "*; do [ -f \"$f\" ] && LC_ALL=C stat -L -c " + statFmt + " -- \"$f\"; done 2>/dev/null; true"
	} else {
		dir, flt, err := c.listTarget(ctx, p)
		if err != nil {
			return nil, err
		}
		filter = flt
		q := shellutil.Quote(dir)
		script = "[ -d " + q + " ] || exit 3; LC_ALL=C find " + q + " -mindepth 1 -maxdepth 1 -exec stat -L -c " + statFmt + " {} + 2>/dev/null; true"
	}
	res, err := c.run(ctx, script)
	if err != nil {
		return nil, notFound(err)
	}
	entries := parseStat(res.Stdout)
	if filter != nil {
		kept := entries[:0]
		for _, e := range entries {
			if !e.IsDir && filter(e.Name) {
				kept = append(kept, e)
			}
		}
		entries = kept
	}
	if c.scope.glob {
		kept := entries[:0]
		for _, e := range entries {
			if ok, _ := c.allowFile(ctx, e.Path); ok {
				kept = append(kept, e)
			}
		}
		entries = kept
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return entries[i].Path < entries[j].Path
	})
	return entries, nil
}

func notFound(err error) error {
	var ee *sshclient.ExitError
	if errors.As(err, &ee) {
		switch ee.Code {
		case exitNotFound:
			return connector.ErrNotFound
		case exitNotAllowed:
			return fmt.Errorf("permission denied: %s", strings.TrimSpace(ee.Stderr))
		}
	}
	return err
}

type browser struct{ c *Conn }

var _ connector.Browser = (*browser)(nil)

// List implements connector.Browser. Cursor is a numeric offset.
func (b *browser) List(ctx context.Context, p, cursor string, limit int) (*connector.FileList, error) {
	entries, err := b.c.listEntries(ctx, p)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 5000 {
		limit = 500
	}
	start, _ := strconv.Atoi(cursor)
	if start < 0 || start > len(entries) {
		start = len(entries)
	}
	end := min(start+limit, len(entries))
	out := &connector.FileList{Entries: entries[start:end]}
	if out.Entries == nil {
		out.Entries = []connector.FileEntry{}
	}
	if end < len(entries) {
		out.NextCursor = strconv.Itoa(end)
	}
	return out, nil
}

func (b *browser) checkFile(ctx context.Context, p string) (string, error) {
	p, err := cleanPath(p)
	if err != nil {
		return "", err
	}
	ok, err := b.c.allowFile(ctx, p)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", connector.Invalid("path", "Path is outside this source")
	}
	return p, nil
}

// decompressCmd returns a command writing the decompressed file to stdout.
func decompressCmd(p string) string {
	q := shellutil.Quote(p)
	switch compressedExt(p) {
	case ".gz":
		return "gzip -dc -- " + q
	case ".bz2":
		return "bzip2 -dc -- " + q
	case ".xz":
		return "xz -dc -- " + q
	case ".zst":
		return "zstd -dcq -- " + q
	case ".zip":
		return "unzip -p " + q
	}
	return "cat -- " + q
}

const readCap = 8 << 20

// ReadPage implements connector.Browser.
func (b *browser) ReadPage(ctx context.Context, p string, offset int64, maxLines int) (*connector.FilePage, error) {
	p, err := b.checkFile(ctx, p)
	if err != nil {
		return nil, err
	}
	if maxLines <= 0 {
		maxLines = 500
	}
	maxLines = min(maxLines, 5000)
	q := shellutil.Quote(p)
	compressed := compressedExt(p) != ""
	pre := "f=" + q + "; [ -f \"$f\" ] || exit 3; [ -r \"$f\" ] || { echo 'file is not readable' >&2; exit 4; }; wc -c < \"$f\"; "
	var script string
	switch {
	case offset < 0 && !compressed:
		script = pre + fmt.Sprintf("tail -n %d -- \"$f\" | tail -c %d", maxLines, readCap)
	case offset < 0:
		// One pass: count decompressed bytes and keep the last lines in a ring.
		script = pre + decompressCmd(p) + fmt.Sprintf(` | LC_ALL=C awk -v m=%d '{n+=length($0)+1; b[NR%%m]=$0} END{print n+0; s=NR-m+1; if(s<1)s=1; for(i=s;i<=NR;i++) print b[i%%m]}'`, maxLines)
	case !compressed:
		script = pre + fmt.Sprintf("tail -c +%d -- \"$f\" | head -c %d | head -n %d", offset+1, readCap, maxLines+1)
	default:
		script = pre + decompressCmd(p) + fmt.Sprintf(" | tail -c +%d | head -c %d | head -n %d", offset+1, readCap, maxLines+1)
	}
	res, err := b.c.run(ctx, script)
	if err != nil {
		return nil, notFound(err)
	}
	out := res.Stdout
	nl := bytes.IndexByte(out, '\n')
	if nl < 0 {
		return nil, fmt.Errorf("unexpected output from host")
	}
	size, _ := strconv.ParseInt(strings.TrimSpace(string(out[:nl])), 10, 64)
	data := out[nl+1:]
	page := &connector.FilePage{Path: p, Size: size, Compressed: compressed, Lines: []string{}}

	if offset < 0 {
		total := size
		if compressed {
			// awk printed the decompressed byte count first.
			nl2 := bytes.IndexByte(data, '\n')
			if nl2 < 0 {
				nl2 = len(data)
			}
			total, _ = strconv.ParseInt(strings.TrimSpace(string(data[:nl2])), 10, 64)
			if nl2 < len(data) {
				data = data[nl2+1:]
			} else {
				data = nil
			}
		} else if len(data) >= readCap {
			// The first line was cut by tail -c; drop it.
			if i := bytes.IndexByte(data, '\n'); i >= 0 {
				data = data[i+1:]
			}
		}
		lines := splitLines(data)
		used := int64(0)
		for _, l := range lines {
			used += int64(len(l)) + 1
		}
		page.Lines = lines
		page.Offset = max(total-used, 0)
		if !compressed && len(data) > 0 && data[len(data)-1] != '\n' {
			page.Offset = max(total-used+1, 0)
		}
		page.NextOffset = total
		page.EOF = true
		if compressed {
			page.Size = total
		}
		return page, nil
	}

	capped := len(data) >= readCap
	lines := splitLines(data)
	partialLast := len(data) > 0 && data[len(data)-1] != '\n'
	if capped && partialLast && len(lines) > 1 {
		lines = lines[:len(lines)-1]
		partialLast = false
	}
	more := capped || len(lines) > maxLines
	if len(lines) > maxLines {
		lines = lines[:maxLines]
		partialLast = false
	}
	next := offset
	for i, l := range lines {
		next += int64(len(l))
		if !(partialLast && i == len(lines)-1) {
			next++
		}
	}
	page.Offset = offset
	page.Lines = lines
	page.NextOffset = next
	page.EOF = !more
	if compressed && page.EOF {
		page.Size = next
	}
	if !compressed && next >= size {
		page.EOF = true
	}
	return page, nil
}

// splitLines splits on \n, trimming a trailing \r, without a final empty element.
func splitLines(b []byte) []string {
	if len(b) == 0 {
		return []string{}
	}
	if b[len(b)-1] == '\n' {
		b = b[:len(b)-1]
	}
	parts := strings.Split(string(b), "\n")
	for i, l := range parts {
		parts[i] = strings.TrimSuffix(l, "\r")
	}
	return parts
}

// Open implements connector.Browser; it streams the raw file with cat.
func (b *browser) Open(ctx context.Context, p string) (io.ReadCloser, int64, error) {
	p, err := b.checkFile(ctx, p)
	if err != nil {
		return nil, 0, err
	}
	q := shellutil.Quote(p)
	res, err := b.c.run(ctx, "[ -f "+q+" ] || exit 3; [ -r "+q+" ] || { echo 'file is not readable' >&2; exit 4; }; wc -c < "+q)
	if err != nil {
		return nil, 0, notFound(err)
	}
	size, _ := strconv.ParseInt(strings.TrimSpace(string(res.Stdout)), 10, 64)
	proc, err := b.c.client.Start(ctx, "exec cat -- "+q, b.c.sudo)
	if err != nil {
		return nil, 0, err
	}
	go func() { _, _ = io.Copy(io.Discard, proc.Stderr) }()
	return &procReader{p: proc}, size, nil
}

// procReader exposes a process's stdout and reports a failed exit at EOF.
type procReader struct {
	p *sshclient.Process
}

func (r *procReader) Read(b []byte) (int, error) {
	n, err := r.p.Stdout.Read(b)
	if err == io.EOF {
		if werr := r.p.Wait(); werr != nil {
			return n, fmt.Errorf("reading remote file: %w", werr)
		}
	}
	return n, err
}

func (r *procReader) Close() error { return r.p.Close() }

// Search implements connector.Browser with grep (case-insensitive), decompressing
// rotated files on the fly.
func (b *browser) Search(ctx context.Context, req connector.SearchRequest) (*connector.SearchResult, error) {
	if req.Pattern == "" {
		return nil, connector.Invalid("pattern", "Enter something to search for")
	}
	if strings.ContainsAny(req.Pattern, "\n\r\x00") {
		return nil, connector.Invalid("pattern", "Pattern must be a single line")
	}
	maxHits := req.MaxHits
	if maxHits <= 0 {
		maxHits = 500
	}
	maxHits = min(maxHits, 5000)

	files, err := b.searchFiles(ctx, req.Path)
	if err != nil {
		return nil, err
	}
	if len(files) > 500 {
		files = files[:500]
	}
	result := &connector.SearchResult{Hits: []connector.SearchHit{}}
	if len(files) == 0 {
		return result, nil
	}
	mode := "-F"
	if req.Regex {
		mode = "-E"
	}
	grep := "grep -a -n -i " + mode + " -e " + shellutil.Quote(req.Pattern)
	var sb strings.Builder
	sb.WriteString("for f in " + shellutil.QuoteAll(files) + "; do printf '\\036%s\\n' \"$f\"; case \"$f\" in ")
	for _, ext := range rotationSuffixes {
		sb.WriteString("*" + ext + ") " + strings.Replace(decompressCmd("X"+ext), shellutil.Quote("X"+ext), "\"$f\"", 1) + " 2>/dev/null | " + grep + ";; ")
	}
	sb.WriteString("*) " + grep + " -- \"$f\";; esac; done 2>/dev/null")
	fmt.Fprintf(&sb, " | head -n %d", maxHits+len(files)+1)

	sctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	res, err := b.c.client.RunLimit(sctx, sb.String(), b.c.sudo, 16<<20)
	if err != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	timedOut := sctx.Err() != nil
	var ee *sshclient.ExitError
	if err != nil && !timedOut && !errors.As(err, &ee) {
		return nil, explain(err, b.c.sudo)
	}
	if res == nil {
		return nil, err
	}
	cur := ""
	for _, line := range strings.Split(string(res.Stdout), "\n") {
		if strings.HasPrefix(line, "\x1e") {
			cur = line[1:]
			continue
		}
		i := strings.IndexByte(line, ':')
		if i <= 0 {
			continue
		}
		n, err := strconv.ParseInt(line[:i], 10, 64)
		if err != nil {
			continue
		}
		if len(result.Hits) >= maxHits {
			result.Truncated = true
			break
		}
		text := strings.TrimSuffix(line[i+1:], "\r")
		if len(text) > 4096 {
			text = text[:4096] + "…"
		}
		result.Hits = append(result.Hits, connector.SearchHit{Path: cur, Line: n, Text: text})
	}
	if timedOut {
		result.Truncated = true
	}
	return result, nil
}

// searchFiles resolves the files a search covers: the source root, a directory within it
// (not recursive) or a single file.
func (b *browser) searchFiles(ctx context.Context, p string) ([]string, error) {
	var entries []connector.FileEntry
	var err error
	if p == "" || !b.c.scope.glob {
		entries, err = b.c.listEntries(ctx, p)
	}
	if p != "" && (b.c.scope.glob || err != nil) {
		f, ferr := b.checkFile(ctx, p)
		if ferr != nil {
			return nil, ferr
		}
		return []string{f}, nil
	}
	if err != nil {
		return nil, err
	}
	var files []string
	for _, e := range entries {
		if !e.IsDir {
			files = append(files, e.Path)
		}
	}
	return files, nil
}
