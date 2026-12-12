package sources

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/avalokhq/avalok/internal/connector"
	"github.com/avalokhq/avalok/internal/model"
)

type fileKind int

const (
	kindFile fileKind = iota // one file (plus rotated siblings when browsing)
	kindDir                  // a directory: follow its newest file
	kindGlob                 // every file matching a glob
)

const (
	maxGlobFiles = 64
	rescanEvery  = 5 * time.Second
)

// fileSource reads one file, the newest file of a directory, or all files matching a glob.
//
// Config: path (required, absolute), newest (bool, glob only: follow only the newest match).
type fileSource struct {
	env    Env
	path   string
	kind   fileKind
	root   string
	segs   []string
	newest bool
	guard  *pathGuard
}

func newFileSource(cfg map[string]any, env Env) (*fileSource, error) {
	p := strings.TrimSpace(cfgString(cfg, "path"))
	if p == "" {
		return nil, invalidConfig("path is required")
	}
	if !isAbs(p) {
		return nil, notAllowed("path %q must be absolute", p)
	}
	trailing := strings.HasSuffix(p, "/") || (onWindows && strings.HasSuffix(p, `\`))
	p = filepath.Clean(p)
	s := &fileSource{env: env, path: p, newest: connector.ConfigBool(cfg, "newest")}
	a := env.Allow
	switch {
	case isGlob(p):
		s.kind, s.root, s.segs = kindGlob, globRoot(p), splitPath(p)
		if !a.DirAllowed(s.root) {
			return nil, notAllowed("%s", p)
		}
	default:
		// Check the allow-list before stat'ing the path.
		if !a.FileAllowed(p) && !a.DirAllowed(p) {
			return nil, notAllowed("%s", p)
		}
		st, err := os.Stat(p)
		if trailing || (err == nil && st.IsDir()) {
			if !a.DirAllowed(p) {
				return nil, notAllowed("%s", p)
			}
			s.kind, s.root = kindDir, p
		} else {
			if !a.FileAllowed(p) {
				return nil, notAllowed("%s", p)
			}
			s.kind, s.root = kindFile, filepath.Dir(p)
		}
	}
	s.guard = &pathGuard{permit: s.permit, permitReal: s.permitReal}
	return s, nil
}

// permit applies the source scope AND the allow-list to a logical path.
func (s *fileSource) permit(p string, dir bool) bool {
	a := s.env.Allow
	if dir {
		if !a.DirAllowed(p) {
			return false
		}
	} else if !a.FileAllowed(p) {
		return false
	}
	if !under(s.root, p) {
		return false
	}
	switch s.kind {
	case kindDir:
		return true
	case kindGlob:
		ps := splitPath(p)
		if dir {
			return prefixSegs(s.segs, ps) || matchSegs(s.segs, ps)
		}
		return matchSegs(s.segs, ps)
	default: // kindFile: the file and its rotated siblings (syslog.1, app.log-20261212.gz)
		if dir {
			return normPath(p) == normPath(s.root)
		}
		if normPath(filepath.Dir(p)) != normPath(s.root) {
			return false
		}
		base := normPath(filepath.Base(s.path))
		name := normPath(filepath.Base(p))
		if name == base {
			return true
		}
		for _, sep := range []string{".", "-", "_"} {
			if strings.HasPrefix(name, base+sep) {
				return true
			}
		}
		return false
	}
}

// permitReal re-checks a symlink-resolved path against the allow-list only (the logical path
// already passed the scope check).
func (s *fileSource) permitReal(p string, dir bool) bool {
	if dir {
		return s.env.Allow.DirAllowed(p)
	}
	return s.env.Allow.FileAllowed(p)
}

// instance is the file's base name. The hub knows which agent (host) a stream comes from and
// can prefix it when merging streams from several hosts.
func (s *fileSource) instance(p string) string {
	return filepath.Base(p)
}

func (s *fileSource) tailSet(narrow string) (*tailSet, error) {
	t := &tailSet{
		guard:  s.guard,
		newDec: func(p string) decoder { return plainDecoder(s.instance(p)) },
	}
	if narrow != "" {
		p := filepath.Clean(narrow)
		if !isAbs(narrow) {
			p = filepath.Join(s.root, narrow)
		}
		if !s.permit(p, false) {
			return nil, notAllowed("%s", narrow)
		}
		t.resolve = func() ([]string, error) { return []string{p}, nil }
		return t, nil
	}
	switch s.kind {
	case kindFile:
		t.resolve = func() ([]string, error) { return []string{s.path}, nil }
	case kindDir:
		t.max, t.interval = 1, 2*time.Second
		t.resolve = func() ([]string, error) { return listFollowable(s.path, s.permit, nil), nil }
	case kindGlob:
		t.max, t.interval = maxGlobFiles, rescanEvery
		if s.newest {
			t.max, t.interval = 1, 2*time.Second
		}
		t.resolve = func() ([]string, error) { return expandGlob(s.path, s.permit), nil }
	}
	return t, nil
}

func (s *fileSource) Tail(ctx context.Context, opts connector.TailOptions, emit connector.Emitter) error {
	t, err := s.tailSet(opts.Path)
	if err != nil {
		return err
	}
	return t.run(ctx, opts, emit)
}

func (s *fileSource) Check(ctx context.Context) model.Status {
	t, err := s.tailSet("")
	if err != nil {
		return statusDown(err)
	}
	files, _ := t.resolve()
	files = t.pick(files)
	readable := 0
	var lastErr error
	for _, p := range files {
		real, _, err := s.guard.resolveFile(p)
		if err == nil {
			var f *os.File
			if f, err = openShared(real); err == nil {
				f.Close()
				readable++
				continue
			}
			err = mapFSErr(p, err)
		}
		lastErr = err
	}
	switch {
	case readable == 0 && lastErr != nil:
		return statusDown(lastErr)
	case readable == 0:
		return statusDegraded("no matching files yet")
	case lastErr != nil:
		return statusDegraded(fmt.Sprintf("%d file(s) readable; %v", readable, lastErr))
	}
	return statusOK(fmt.Sprintf("%d file(s) readable", readable))
}

func (s *fileSource) Browser() connector.Browser {
	return &fsBrowser{root: s.root, guard: s.guard}
}
