package sources

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/avalokhq/avalok/internal/connector"
)

const (
	pollInterval   = 250 * time.Millisecond
	historyMaxByte = 8 << 20
	emitBatch      = 500
)

// pathGuard enforces the allow-list on file paths. permit checks the logical (requested)
// path before anything touches the filesystem; permitReal re-checks the path after symlinks
// were resolved.
type pathGuard struct {
	permit     func(p string, dir bool) bool
	permitReal func(p string, dir bool) bool
}

func (g *pathGuard) clean(p string) (string, error) {
	if p == "" || !isAbs(p) {
		return "", notAllowed("%q is not an absolute path", p)
	}
	return filepath.Clean(p), nil
}

// resolveFile validates p as a readable regular file and returns its real path.
func (g *pathGuard) resolveFile(p string) (string, os.FileInfo, error) {
	p, err := g.clean(p)
	if err != nil {
		return "", nil, err
	}
	if !g.permit(p, false) {
		return "", nil, notAllowed("%s", p)
	}
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", nil, mapFSErr(p, err)
	}
	if !g.permitReal(real, false) {
		return "", nil, notAllowed("%s resolves to %s", p, real)
	}
	st, err := os.Stat(real)
	if err != nil {
		return "", nil, mapFSErr(p, err)
	}
	if !st.Mode().IsRegular() {
		return "", nil, fmt.Errorf("%s is not a regular file", p)
	}
	return real, st, nil
}

// open resolves p like resolveFile and opens it. After the open, the path the file really
// has is checked again, so swapping a directory for a symlink in between doesn't help.
// Errors are already mapped for p.
func (g *pathGuard) open(p string) (*os.File, string, error) {
	real, _, err := g.resolveFile(p)
	if err != nil {
		return nil, "", err
	}
	f, err := openShared(real)
	if err != nil {
		return nil, "", mapFSErr(p, err)
	}
	if got, ok := openedPath(f); ok && got != real && !g.permitReal(got, false) {
		f.Close()
		return nil, "", notAllowed("%s resolves to %s", p, got)
	}
	return f, real, nil
}

// resolveDir validates p as a directory and returns its real path.
func (g *pathGuard) resolveDir(p string) (string, error) {
	p, err := g.clean(p)
	if err != nil {
		return "", err
	}
	if !g.permit(p, true) {
		return "", notAllowed("%s", p)
	}
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", mapFSErr(p, err)
	}
	if !g.permitReal(real, true) {
		return "", notAllowed("%s resolves to %s", p, real)
	}
	st, err := os.Stat(real)
	if err != nil {
		return "", mapFSErr(p, err)
	}
	if !st.IsDir() {
		return "", fmt.Errorf("%s is not a directory", p)
	}
	return real, nil
}

func mapFSErr(p string, err error) error {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return notFound("%s", p)
	case errors.Is(err, fs.ErrPermission):
		return fmt.Errorf("%w: the agent's OS user cannot read %s (add it to the owning group or run as root)", ErrNotAllowed, p)
	}
	return err
}

// decoder turns one raw line into a connector.Line; ok=false drops it (e.g. a partial CRI line
// that is joined with the next). live is false for history lines.
type decoder func(text string, live bool) (connector.Line, bool)

func plainDecoder(instance string) decoder {
	return func(text string, live bool) (connector.Line, bool) {
		l := connector.Line{Instance: instance, Text: text}
		if live {
			l.Time = time.Now()
		}
		return l, true
	}
}

// follower follows one file like `tail -F`.
type follower struct {
	path  string
	guard *pathGuard
	dec   decoder
	emit  connector.Emitter

	f     *os.File
	info  os.FileInfo
	off   int64
	split lineSplitter
	buf   []byte
}

func (fw *follower) open(start int64) error {
	f, _, err := fw.guard.open(fw.path)
	if err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	if !st.Mode().IsRegular() {
		f.Close()
		return fmt.Errorf("%s is not a regular file", fw.path)
	}
	off := start
	if start < 0 {
		off = st.Size()
	} else if start > st.Size() {
		off = 0
	}
	if _, err := f.Seek(off, io.SeekStart); err != nil {
		f.Close()
		return err
	}
	fw.f, fw.info, fw.off = f, st, off
	fw.split = lineSplitter{}
	return nil
}

func (fw *follower) close() {
	if fw.f != nil {
		fw.f.Close()
		fw.f = nil
	}
}

// drain reads everything currently available and emits complete lines.
func (fw *follower) drain(ctx context.Context) error {
	if fw.buf == nil {
		fw.buf = make([]byte, 64<<10)
	}
	var out []connector.Line
	add := func(s string) {
		if l, ok := fw.dec(s, true); ok {
			out = append(out, l)
		}
	}
	for ctx.Err() == nil {
		n, err := fw.f.Read(fw.buf)
		if n > 0 {
			fw.off += int64(n)
			fw.split.feed(fw.buf[:n], add)
			if len(out) >= emitBatch {
				fw.emit.Lines(out)
				out = nil
			}
		}
		if err == io.EOF || n == 0 {
			break
		}
		if err != nil {
			if len(out) > 0 {
				fw.emit.Lines(out)
			}
			return err
		}
	}
	if len(out) > 0 {
		fw.emit.Lines(out)
	}
	return nil
}

func (fw *follower) flushPartial() {
	var out []connector.Line
	fw.split.flush(func(s string) {
		if l, ok := fw.dec(s, true); ok {
			out = append(out, l)
		}
	})
	if len(out) > 0 {
		fw.emit.Lines(out)
	}
}

// run follows until ctx is done. start is the initial offset (-1 = end of file). It detects
// rotation (the path now names a different file: inode on Unix, file index on Windows) and
// truncation (size shrank below the read offset) and reopens.
func (fw *follower) run(ctx context.Context, start int64) {
	defer fw.close()
	waiting := ""
	for ctx.Err() == nil {
		if fw.f == nil {
			if err := fw.open(start); err != nil {
				if msg := err.Error(); msg != waiting {
					fw.emit.Status("waiting", msg)
					waiting = msg
				}
				if !sleep(ctx, time.Second) {
					return
				}
				continue
			}
			if waiting != "" {
				fw.emit.Status("following", fw.path)
				waiting = ""
			}
			start = 0
		}
		if err := fw.drain(ctx); err != nil {
			fw.emit.Status("error", fmt.Sprintf("%s: %v", fw.path, err))
			fw.close()
			continue
		}
		st, err := os.Stat(fw.path)
		switch {
		case err != nil:
			// Rotated away and not recreated yet: keep reading the old descriptor.
		case !os.SameFile(fw.info, st):
			_ = fw.drain(ctx)
			fw.flushPartial()
			fw.close()
			fw.emit.Status("rotated", fw.path+" was rotated, following the new file")
			continue
		case st.Size() < fw.off:
			if _, err := fw.f.Seek(0, io.SeekStart); err == nil {
				fw.off = 0
				fw.split = lineSplitter{}
				fw.emit.Status("truncated", fw.path+" was truncated, reading from the start")
			}
		}
		if !sleep(ctx, pollInterval) {
			return
		}
	}
}

// tailSet follows a changing set of files: one file, every file matching a glob, or only the
// newest file of a directory (date-named logs, IIS, CRI restarts).
type tailSet struct {
	guard *pathGuard
	// resolve returns candidate files, most relevant (newest) first.
	resolve  func() ([]string, error)
	max      int
	interval time.Duration
	newDec   func(path string) decoder
}

type running struct {
	fw     *follower
	cancel context.CancelFunc
	done   chan struct{}
}

func (t *tailSet) pick(c []string) []string {
	if t.max > 0 && len(c) > t.max {
		return c[:t.max]
	}
	return c
}

func (t *tailSet) run(ctx context.Context, opts connector.TailOptions, emit connector.Emitter) error {
	cands, err := t.resolve()
	if err != nil {
		return err
	}
	cur := t.pick(cands)
	seen := map[string]bool{}
	for _, p := range cands {
		seen[p] = true
	}
	offsets := map[string]int64{}
	decs := map[string]decoder{}
	decFor := func(p string) decoder {
		if d, ok := decs[p]; ok {
			return d
		}
		d := t.newDec(p)
		decs[p] = d
		return d
	}

	if opts.Mode != connector.TailLive && opts.HistoryLines > 0 {
		var hist []connector.Line
		for i := len(cur) - 1; i >= 0; i-- { // oldest first
			p := cur[i]
			lines, end, err := t.history(p, opts.HistoryLines, decFor(p))
			if err != nil {
				if errors.Is(err, ErrNotAllowed) && len(cur) == 1 {
					return err
				}
				continue
			}
			offsets[p] = end
			hist = append(hist, lines...)
		}
		// Interleave files by time when every line carries one (CRI logs).
		timed := len(cur) > 1
		for i := range hist {
			if hist[i].Time.IsZero() {
				timed = false
				break
			}
		}
		if timed {
			sort.SliceStable(hist, func(i, j int) bool { return hist[i].Time.Before(hist[j].Time) })
		}
		if len(hist) > opts.HistoryLines {
			hist = hist[len(hist)-opts.HistoryLines:]
		}
		for len(hist) > 0 {
			n := min(len(hist), emitBatch)
			emit.Lines(hist[:n])
			hist = hist[n:]
		}
	}
	emit.HistoryEnd()
	if len(cur) == 0 {
		emit.Status("waiting", "no matching files yet")
	}

	var wg sync.WaitGroup
	run := map[string]*running{}
	start := func(p string) {
		off, ok := offsets[p]
		if !ok {
			off = -1
			if !seen[p] {
				off = 0 // created after the tail started: read it from the beginning
			}
		}
		fctx, cancel := context.WithCancel(ctx)
		r := &running{
			fw:     &follower{path: p, guard: t.guard, dec: decFor(p), emit: emit},
			cancel: cancel,
			done:   make(chan struct{}),
		}
		run[p] = r
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer close(r.done)
			r.fw.run(fctx, off)
		}()
	}
	stop := func(p string) {
		r := run[p]
		r.cancel()
		<-r.done
		offsets[p] = r.fw.off
		delete(run, p)
	}
	for _, p := range cur {
		start(p)
	}
	defer func() {
		for _, r := range run {
			r.cancel()
		}
		wg.Wait()
	}()
	if t.interval <= 0 {
		<-ctx.Done()
		return nil
	}
	tick := time.NewTicker(t.interval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
		cands, err := t.resolve()
		if err != nil {
			continue
		}
		want := map[string]bool{}
		for _, p := range t.pick(cands) {
			want[p] = true
		}
		for p := range run {
			if !want[p] {
				stop(p)
			}
		}
		for _, p := range t.pick(cands) {
			if run[p] == nil {
				emit.Status("following", p)
				start(p)
			}
		}
		for _, p := range cands {
			seen[p] = true
		}
	}
}

// history reads the last n complete lines of p and returns the offset to follow from.
func (t *tailSet) history(p string, n int, dec decoder) ([]connector.Line, int64, error) {
	f, _, err := t.guard.open(p)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, 0, err
	}
	start, end, err := lastLinesRange(f, st.Size(), n, true, historyMaxByte)
	if err != nil {
		return nil, 0, err
	}
	raw, err := readLinesRange(f, start, end)
	if err != nil {
		return nil, 0, err
	}
	out := make([]connector.Line, 0, len(raw))
	for _, s := range raw {
		if l, ok := dec(s, false); ok {
			out = append(out, l)
		}
	}
	return out, end, nil
}

// compressedExt reports archive extensions that are skipped when following.
func compressedExt(name string) bool {
	n := strings.ToLower(name)
	for _, ext := range []string{".gz", ".zip", ".bz2", ".xz", ".zst", ".7z", ".tgz"} {
		if strings.HasSuffix(n, ext) {
			return true
		}
	}
	return false
}

type fileCand struct {
	path string
	mod  time.Time
}

func sortNewest(c []fileCand) []string {
	sort.SliceStable(c, func(i, j int) bool {
		if c[i].mod.Equal(c[j].mod) {
			return c[i].path > c[j].path
		}
		return c[i].mod.After(c[j].mod)
	})
	out := make([]string, len(c))
	for i := range c {
		out[i] = c[i].path
	}
	return out
}

// listFollowable returns the followable regular files directly in dir, newest first.
func listFollowable(dir string, permit func(string, bool) bool, match func(name string) bool) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var c []fileCand
	for _, e := range entries {
		if compressedExt(e.Name()) || (match != nil && !match(e.Name())) {
			continue
		}
		p := filepath.Join(dir, e.Name())
		if !permit(p, false) {
			continue
		}
		st, err := os.Stat(p)
		if err != nil || !st.Mode().IsRegular() {
			continue
		}
		c = append(c, fileCand{p, st.ModTime()})
	}
	return sortNewest(c)
}

// expandGlob returns files matching the glob (with ** support), newest first.
func expandGlob(pattern string, permit func(string, bool) bool) []string {
	const maxVisit = 50000
	segs := splitPath(pattern)
	root := globRoot(pattern)
	var c []fileCand
	visited := 0
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		visited++
		if visited > maxVisit {
			return filepath.SkipAll
		}
		if err != nil {
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		ps := splitPath(p)
		if d.IsDir() {
			if p != root && (!prefixSegs(segs, ps) || !permit(p, true)) {
				return filepath.SkipDir
			}
			return nil
		}
		if compressedExt(d.Name()) || !matchSegs(segs, ps) || !permit(p, false) {
			return nil
		}
		st, err := os.Stat(p)
		if err != nil || !st.Mode().IsRegular() {
			return nil
		}
		c = append(c, fileCand{p, st.ModTime()})
		return nil
	})
	return sortNewest(c)
}
