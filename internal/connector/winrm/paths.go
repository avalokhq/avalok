package winrm

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/avalokhq/avalok/internal/model"
	"github.com/avalokhq/avalok/internal/winrmclient"
)

// cleanPath validates and normalizes an absolute Windows path (C:\dir\file or
// \\server\share\file). Forward slashes are accepted.
func cleanPath(p string) (string, error) {
	p = strings.ReplaceAll(strings.TrimSpace(p), "/", `\`)
	if p == "" {
		return "", errors.New("Path is required")
	}
	if strings.ContainsAny(p, "\x00\r\n\t\"<>|") {
		return "", errors.New(`Path contains characters Windows does not allow (" < > |)`)
	}
	var prefix, rest string
	switch {
	case strings.HasPrefix(p, `\\`):
		prefix, rest = `\\`, p[2:]
	case len(p) >= 2 && p[1] == ':' && (p[0] >= 'a' && p[0] <= 'z' || p[0] >= 'A' && p[0] <= 'Z'):
		prefix, rest = strings.ToUpper(p[:1])+`:\`, p[2:]
		if rest != "" && rest[0] != '\\' {
			return "", errors.New(`Use an absolute path such as C:\logs\app.log`)
		}
	default:
		return "", errors.New(`Use an absolute path such as C:\logs\app.log`)
	}
	var segs []string
	for _, s := range strings.Split(rest, `\`) {
		switch s {
		case "", ".":
			continue
		case "..":
			return "", errors.New("Path must not contain ..")
		}
		if strings.Contains(s, ":") {
			return "", errors.New("Path must not contain : after the drive letter")
		}
		segs = append(segs, s)
	}
	if prefix == `\\` && len(segs) < 2 {
		return "", errors.New(`UNC paths need a server and a share: \\server\share\...`)
	}
	return prefix + strings.Join(segs, `\`), nil
}

func isRoot(p string) bool { return len(p) == 3 && p[1] == ':' }

func parentOf(p string) string {
	if isRoot(p) {
		return p
	}
	i := strings.LastIndex(p, `\`)
	if i < 0 {
		return p
	}
	d := p[:i]
	if len(d) == 2 && d[1] == ':' {
		return d + `\`
	}
	return d
}

func baseOf(p string) string {
	if isRoot(p) {
		return p
	}
	return p[strings.LastIndex(p, `\`)+1:]
}

func joinPath(dir, name string) string {
	if strings.HasSuffix(dir, `\`) {
		return dir + name
	}
	return dir + `\` + name
}

// under reports whether p is strictly inside dir (case-insensitive, like NTFS).
func under(p, dir string) bool {
	prefix := strings.ToLower(dir)
	if !strings.HasSuffix(prefix, `\`) {
		prefix += `\`
	}
	lp := strings.ToLower(p)
	return len(lp) > len(prefix) && strings.HasPrefix(lp, prefix)
}

func hasWildcard(s string) bool { return strings.ContainsAny(s, "*?") }

// matchName matches a file name against a * / ? wildcard, case-insensitively.
func matchName(pattern, name string) bool {
	ok, _ := path.Match(strings.ToLower(pattern), strings.ToLower(name))
	return ok
}

var compressedExts = []string{".gz", ".zip", ".7z", ".bz2", ".xz", ".zst"}

func compressed(name string) bool {
	l := strings.ToLower(name)
	for _, e := range compressedExts {
		if strings.HasSuffix(l, e) {
			return true
		}
	}
	return false
}

// stem is the file name without its last extension ("app.log" -> "app").
func stem(name string) string {
	if i := strings.LastIndex(name, "."); i > 0 {
		return name[:i]
	}
	return name
}

// scope is the set of paths a source may tail and browse.
//
//   - wildcard: files in dir matching filter (filter != "")
//   - dirOnly:  everything below raw (IIS log folders)
//   - otherwise raw is a file (its rotations alongside are browsable) or a folder, which
//     is only known on the host.
type scope struct {
	raw     string
	filter  string
	dirOnly bool
}

func newScope(p string) (*scope, error) {
	c, err := cleanPath(p)
	if err != nil {
		return nil, err
	}
	if !hasWildcard(c) {
		return &scope{raw: c}, nil
	}
	dir, name := parentOf(c), baseOf(c)
	if hasWildcard(dir) {
		return nil, errors.New(`Wildcards are only supported in the file name, e.g. C:\logs\*.log`)
	}
	if strings.ContainsAny(name, "[]") {
		return nil, errors.New("Use only * and ? as wildcards")
	}
	return &scope{raw: dir, filter: name}, nil
}

func (s *scope) display() string {
	if s.filter != "" {
		return joinPath(s.raw, s.filter)
	}
	return s.raw
}

// iisSite is a resolved IIS site.
type iisSite struct {
	ID, State, Name, Dir string
	How                  string // module | config | default
}

// root returns the scope of a file or IIS source.
func (c *Conn) root(ctx context.Context) (*scope, error) {
	if c.src.Kind != model.SourceIIS {
		return c.scope, nil
	}
	site, err := c.resolveIIS(ctx)
	if err != nil {
		return nil, err
	}
	return &scope{raw: site.Dir, dirOnly: true}, nil
}

func (c *Conn) iisState() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.iis == nil {
		return ""
	}
	return c.iis.State
}

// resolveIIS finds the site's log folder, cached for 10 minutes.
func (c *Conn) resolveIIS(ctx context.Context) (*iisSite, error) {
	c.mu.Lock()
	if c.iis != nil && time.Since(c.iisAt) < 10*time.Minute {
		s := c.iis
		c.mu.Unlock()
		return s, nil
	}
	c.mu.Unlock()
	want := strings.TrimSpace(c.cfg("site"))
	sites, how, sysLogs, err := listIIS(ctx, c.run, want)
	if err != nil {
		return nil, err
	}
	var site *iisSite
	if len(sites) > 0 {
		site = &sites[0]
	} else {
		id := strings.TrimPrefix(strings.ToUpper(want), "W3SVC")
		if id == "" || !isDigits(id) {
			msg := fmt.Sprintf("IIS site %q was not found", want)
			if strings.HasPrefix(how, "denied") || how == "none" {
				msg += " (the account cannot read the IIS configuration; enter the numeric site ID instead, shown in IIS Manager)"
			}
			return nil, errors.New(msg)
		}
		site = &iisSite{ID: id, Name: want, How: "default", Dir: sysLogs}
	}
	site.Dir = joinPath(strings.TrimRight(site.Dir, `\`), "W3SVC"+site.ID)
	if site.How == "" {
		site.How = how
	}
	c.mu.Lock()
	c.iis, c.iisAt = site, time.Now()
	c.mu.Unlock()
	return site, nil
}

func isDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

// listIIS runs iisSitesPS. how is module|config|none|denied <msg>; sysLogs is the default
// %SystemDrive%\inetpub\logs\LogFiles.
func listIIS(ctx context.Context, run func(context.Context, string) (*winrmclient.Result, error), site string) (sites []iisSite, how, sysLogs string, err error) {
	res, err := run(ctx, "$Site="+ps(site)+"\n"+iisSitesPS)
	if err != nil {
		return nil, "", "", err
	}
	sysLogs = `C:\inetpub\logs\LogFiles`
	for _, line := range strings.Split(res.Stdout, "\n") {
		line = strings.TrimRight(line, "\r")
		switch {
		case strings.HasPrefix(line, "S|"):
			f := strings.SplitN(line, "|", 5)
			if len(f) == 5 {
				sites = append(sites, iisSite{ID: f[1], State: f[2], Name: f[3], Dir: f[4]})
			}
		case strings.HasPrefix(line, "M "):
			how = line[2:]
		case strings.HasPrefix(line, "D "):
			sysLogs = line[2:]
		}
	}
	for i := range sites {
		sites[i].How = strings.Fields(how + " ")[0]
	}
	return sites, how, sysLogs, nil
}

// isRotationOf reports whether name is the log base itself or one of its rotations, e.g. for
// "app.log": "app.log.1", "app.log.2024-01-31.gz", "app.1.log", "app-20240131.log" or
// "app_2024-01-31.zip". The part added to the name must be a number or date, so sibling files
// that merely share the stem (appsettings.json, app.config) never match.
func isRotationOf(name, base string) bool {
	name, base = strings.ToLower(name), strings.ToLower(base)
	if name == base {
		return true
	}
	if rest, ok := strings.CutPrefix(name, base); ok && rest != "" && strings.ContainsRune(".-_", rune(rest[0])) {
		return rotationSuffix(trimCompressed(rest[1:]))
	}
	st := stem(base)
	ext := base[len(st):] // ".log", or "" when the base has no extension
	n := trimCompressed(name)
	if rest, ok := strings.CutPrefix(n, st); ok && rest != "" && strings.ContainsRune(".-_", rune(rest[0])) {
		if mid, ok := strings.CutSuffix(rest[1:], ext); ok && (ext != "" || mid != "") {
			return rotationSuffix(mid)
		}
	}
	return false
}

// rotationSuffix: digits with date/number separators, at least one digit.
func rotationSuffix(s string) bool {
	digit := false
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			digit = true
		case r == '-' || r == '_' || r == '.':
		default:
			return false
		}
	}
	return digit
}

func trimCompressed(name string) string {
	for _, ext := range compressedExts {
		if t, ok := strings.CutSuffix(name, ext); ok {
			return t
		}
	}
	return name
}
