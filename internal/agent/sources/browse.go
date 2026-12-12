package sources

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/avalokhq/avalok/internal/connector"
)

// Limits keep every reply well under agentproto.MaxFrameBytes.
const (
	listDefault     = 500
	listMax         = 5000
	pageDefault     = 200
	pageMax         = 5000
	pageMaxBytes    = 2 << 20
	searchMaxHits   = 1000
	searchHitBytes  = 2 << 10
	searchBudget    = 256 << 20 // bytes scanned (decompressed) per search
	searchMaxFiles  = 5000
	searchMaxDepth  = 12
	searchMaxRegexp = 1024
)

// fsBrowser implements connector.Browser over a local directory tree, guarded by pathGuard.
type fsBrowser struct {
	root  string
	guard *pathGuard
}

var _ connector.Browser = (*fsBrowser)(nil)

// abs maps a request path to an absolute path; "" is the browser root, relative paths are
// relative to it.
func (b *fsBrowser) abs(p string) string {
	if p == "" {
		return b.root
	}
	if !isAbs(p) {
		if onWindows && (strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, "//")) {
			return p // rejected later
		}
		p = filepath.Join(b.root, p)
	}
	return filepath.Clean(p)
}

func (b *fsBrowser) List(ctx context.Context, p, cursor string, limit int) (*connector.FileList, error) {
	if limit <= 0 {
		limit = listDefault
	}
	limit = min(limit, listMax)
	dir := b.abs(p)
	real, err := b.guard.resolveDir(dir)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(real)
	if err != nil {
		return nil, mapFSErr(dir, err)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	out := &connector.FileList{Entries: []connector.FileEntry{}}
	for _, e := range entries {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		name := e.Name()
		if cursor != "" && name <= cursor {
			continue
		}
		child := filepath.Join(dir, name)
		var st os.FileInfo
		if e.Type()&fs.ModeSymlink != 0 {
			// Only show symlinks whose target is allowed too.
			target, err := filepath.EvalSymlinks(filepath.Join(real, name))
			if err != nil {
				continue
			}
			if st, err = os.Stat(target); err != nil {
				continue
			}
			if !b.guard.permitReal(target, st.IsDir()) {
				continue
			}
		} else if st, err = e.Info(); err != nil {
			continue
		}
		isDir := st.IsDir()
		if !isDir && !st.Mode().IsRegular() {
			continue
		}
		if !b.guard.permit(child, isDir) {
			continue
		}
		if len(out.Entries) == limit {
			out.NextCursor = out.Entries[len(out.Entries)-1].Name
			break
		}
		fe := connector.FileEntry{Path: child, Name: name, IsDir: isDir, Modified: st.ModTime()}
		if !isDir {
			fe.Size = st.Size()
		}
		out.Entries = append(out.Entries, fe)
	}
	return out, nil
}

func (b *fsBrowser) openFile(p string) (*os.File, os.FileInfo, string, error) {
	logical := b.abs(p)
	real, _, err := b.guard.resolveFile(logical)
	if err != nil {
		return nil, nil, "", err
	}
	f, err := openShared(real)
	if err != nil {
		return nil, nil, "", mapFSErr(logical, err)
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, "", err
	}
	if !st.Mode().IsRegular() {
		f.Close()
		return nil, nil, "", fmt.Errorf("%s is not a regular file", logical)
	}
	return f, st, logical, nil
}

func (b *fsBrowser) ReadPage(ctx context.Context, p string, offset int64, maxLines int) (*connector.FilePage, error) {
	if maxLines <= 0 {
		maxLines = pageDefault
	}
	maxLines = min(maxLines, pageMax)
	f, st, logical, err := b.openFile(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if isGzip(f, f.Name()) {
		return readPageGzip(ctx, f, st.Size(), logical, offset, maxLines)
	}
	size := st.Size()
	page := &connector.FilePage{Path: logical, Size: size, Lines: []string{}}
	if offset < 0 {
		start, end, err := lastLinesRange(f, size, maxLines, false, pageMaxBytes)
		if err != nil {
			return nil, err
		}
		lines, err := readLinesRange(f, start, end)
		if err != nil {
			return nil, err
		}
		page.Offset, page.NextOffset, page.EOF = start, end, true
		if lines != nil {
			page.Lines = lines
		}
		return page, nil
	}
	if offset > size {
		offset = size
	}
	page.Offset = offset
	br := bufio.NewReaderSize(ctxReader{ctx, io.NewSectionReader(f, offset, size-offset)}, 64<<10)
	next, bytes := offset, 0
	for len(page.Lines) < maxLines && bytes < pageMaxBytes {
		line, n, err := readLine(br)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		next += n
		bytes += len(line)
		page.Lines = append(page.Lines, line)
	}
	page.NextOffset = next
	page.EOF = next >= size
	return page, nil
}

// readPageGzip pages through the decompressed content. Offsets are decompressed byte offsets.
// Size is the gzip ISIZE trailer (exact for single-member files under 4 GiB) until the end is
// reached, when it becomes the real decompressed size.
func readPageGzip(ctx context.Context, f *os.File, compSize int64, logical string, offset int64, maxLines int) (*connector.FilePage, error) {
	r, _, err := openContent(ctx, f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", logical, err)
	}
	cr := &countingReader{r: r}
	br := bufio.NewReaderSize(cr, 64<<10)
	page := &connector.FilePage{Path: logical, Compressed: true, Size: gzipISize(f, compSize), Lines: []string{}}
	if offset < 0 {
		// Keep a ring of the last maxLines lines while streaming through the file.
		type entry struct {
			off  int64
			text string
		}
		ring := make([]entry, 0, maxLines)
		head := 0
		var pos int64
		for {
			line, n, err := readLine(br)
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, err
			}
			e := entry{pos, line}
			if len(ring) < maxLines {
				ring = append(ring, e)
			} else {
				ring[head] = e
				head = (head + 1) % maxLines
			}
			pos += n
		}
		ordered := append(append([]entry{}, ring[head:]...), ring[:head]...)
		total := 0
		cut := len(ordered)
		for cut > 0 && total+len(ordered[cut-1].text) <= pageMaxBytes {
			total += len(ordered[cut-1].text)
			cut--
		}
		ordered = ordered[cut:]
		page.Offset, page.NextOffset, page.Size, page.EOF = pos, pos, pos, true
		if len(ordered) > 0 {
			page.Offset = ordered[0].off
		}
		for _, e := range ordered {
			page.Lines = append(page.Lines, e.text)
		}
		return page, nil
	}
	if offset > 0 {
		if _, err := io.CopyN(io.Discard, br, offset); err != nil {
			if err == io.EOF {
				page.Offset, page.NextOffset, page.Size, page.EOF = cr.n, cr.n, cr.n, true
				return page, nil
			}
			return nil, err
		}
	}
	page.Offset = offset
	next, bytes := offset, 0
	for len(page.Lines) < maxLines && bytes < pageMaxBytes {
		line, n, err := readLine(br)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		next += n
		bytes += len(line)
		page.Lines = append(page.Lines, line)
	}
	page.NextOffset = next
	if _, err := br.Peek(1); err == io.EOF {
		page.EOF = true
		page.Size = next
	} else if page.Size < next {
		page.Size = next + 1
	}
	return page, nil
}

func (b *fsBrowser) Open(ctx context.Context, p string) (io.ReadCloser, int64, error) {
	f, st, _, err := b.openFile(p)
	if err != nil {
		return nil, 0, err
	}
	return f, st.Size(), nil
}

func (b *fsBrowser) Search(ctx context.Context, req connector.SearchRequest) (*connector.SearchResult, error) {
	if req.Pattern == "" {
		return nil, fmt.Errorf("search pattern is empty")
	}
	maxHits := req.MaxHits
	if maxHits <= 0 || maxHits > searchMaxHits {
		maxHits = searchMaxHits
	}
	var match func(string) bool
	if req.Regex {
		if len(req.Pattern) > searchMaxRegexp {
			return nil, fmt.Errorf("regex is too long")
		}
		re, err := regexp.Compile("(?i)" + req.Pattern) // case-insensitive, like grep -i on SSH sources
		if err != nil {
			return nil, fmt.Errorf("invalid regex: %w", err)
		}
		match = re.MatchString
	} else {
		needle := strings.ToLower(req.Pattern)
		match = func(s string) bool { return strings.Contains(strings.ToLower(s), needle) }
	}

	target := b.abs(req.Path)
	files, truncated, err := b.searchFiles(ctx, target)
	if err != nil {
		return nil, err
	}
	res := &connector.SearchResult{Hits: []connector.SearchHit{}, Truncated: truncated}
	budget := int64(searchBudget)
	for _, p := range files {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if len(res.Hits) >= maxHits || budget <= 0 {
			res.Truncated = true
			break
		}
		scanned, err := b.searchFile(ctx, p, match, maxHits, budget, res)
		budget -= scanned
		if errors.Is(err, errBudget) {
			res.Truncated = true
			break
		}
		if err != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	return res, nil
}

// searchFiles returns the files to search for target (a file or a directory), newest first.
func (b *fsBrowser) searchFiles(ctx context.Context, target string) ([]string, bool, error) {
	if _, _, err := b.guard.resolveFile(target); err == nil {
		return []string{target}, false, nil
	}
	realRoot, err := b.guard.resolveDir(target)
	if err != nil {
		return nil, false, err
	}
	var c []fileCand
	truncated := false
	base := len(splitPath(realRoot))
	err = filepath.WalkDir(realRoot, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		// Map the real path back under the logical target so scope checks apply.
		rel, rerr := filepath.Rel(realRoot, p)
		if rerr != nil {
			return nil
		}
		logical := filepath.Join(target, rel)
		if d.IsDir() {
			if p != realRoot && (len(splitPath(p))-base > searchMaxDepth || !b.guard.permit(logical, true)) {
				return filepath.SkipDir
			}
			return nil
		}
		if len(c) >= searchMaxFiles {
			truncated = true
			return filepath.SkipAll
		}
		if !b.guard.permit(logical, false) {
			return nil
		}
		if _, st, err := b.guard.resolveFile(logical); err == nil {
			c = append(c, fileCand{logical, st.ModTime()})
		}
		return nil
	})
	if err != nil && ctx.Err() != nil {
		return nil, false, ctx.Err()
	}
	return sortNewest(c), truncated, nil
}

func (b *fsBrowser) searchFile(ctx context.Context, p string, match func(string) bool, maxHits int, budget int64, res *connector.SearchResult) (int64, error) {
	f, _, _, err := b.openFile(p)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	r, _, err := openContent(ctx, f)
	if err != nil {
		return 0, err
	}
	br := bufio.NewReaderSize(r, 64<<10)
	var scanned, lineNo int64
	for {
		line, n, err := readLine(br)
		if err == io.EOF {
			return scanned, nil
		}
		if err != nil {
			return scanned, err
		}
		lineNo++
		scanned += n
		if match(line) {
			if len(line) > searchHitBytes {
				line = line[:searchHitBytes] + truncMark
			}
			res.Hits = append(res.Hits, connector.SearchHit{Path: p, Line: lineNo, Text: line})
			if len(res.Hits) >= maxHits {
				return scanned, nil
			}
		}
		if scanned >= budget {
			return scanned, errBudget
		}
	}
}
