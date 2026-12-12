package sources

import (
	"fmt"
	"path"
	"path/filepath"
	"runtime"
	"strings"

	"gopkg.in/yaml.v3"
)

// Allow is the agent's LOCAL allow-list. The agent enforces it itself, before touching the
// filesystem or spawning anything, so a compromised hub cannot make the agent read arbitrary
// data. The hub only sees a summary (Summary) for display.
type Allow struct {
	// Files are path globs. "*" matches within one path segment, "**" matches any number of
	// segments. nil means the OS default (see DefaultFiles); an explicit empty list allows no
	// files at all.
	Files []string `yaml:"files"`
	// Journald is either `true` (every unit) or a list of unit globs.
	Journald JournaldAllow `yaml:"journald"`
	// Docker allows reading container logs through the Docker Engine API.
	Docker bool `yaml:"docker"`
	// Containerd allows reading CRI container log files under /var/log/pods.
	Containerd bool `yaml:"containerd"`
	// IIS allows resolving IIS sites and reading their W3C log directories.
	IIS bool `yaml:"iis"`
	// EventLog lists Windows Event Log channels ("Application", "System", "*" for any).
	EventLog []string `yaml:"eventlog"`
	// Namespaces (cluster mode) are namespace globs the agent may read pod logs from.
	// nil or empty means every namespace the agent's ServiceAccount can read.
	Namespaces []string `yaml:"namespaces"`
}

// JournaldAllow is `journald: true|false|[unit globs]`.
type JournaldAllow struct {
	All   bool
	Units []string
}

// UnmarshalYAML accepts a bool or a list of unit globs.
func (j *JournaldAllow) UnmarshalYAML(n *yaml.Node) error {
	switch n.Kind {
	case yaml.ScalarNode:
		var b bool
		if err := n.Decode(&b); err != nil {
			return fmt.Errorf("allow.journald: expected true, false or a list of units")
		}
		*j = JournaldAllow{All: b}
		return nil
	case yaml.SequenceNode:
		var units []string
		if err := n.Decode(&units); err != nil {
			return fmt.Errorf("allow.journald: %w", err)
		}
		*j = JournaldAllow{Units: units}
		return nil
	}
	return fmt.Errorf("allow.journald: expected true, false or a list of units")
}

// MarshalYAML writes the bool or list form.
func (j JournaldAllow) MarshalYAML() (any, error) {
	if len(j.Units) > 0 && !j.All {
		return j.Units, nil
	}
	return j.All, nil
}

// Enabled reports whether any journald access is allowed.
func (j JournaldAllow) Enabled() bool { return j.All || len(j.Units) > 0 }

// DefaultFiles is the default file allow-list for the current OS.
func DefaultFiles() []string {
	if runtime.GOOS == "windows" {
		return []string{`C:\inetpub\logs\**`, `C:\ProgramData\**\*.log`}
	}
	return []string{"/var/log/**"}
}

// Normalize applies defaults. Call once after decoding.
func (a *Allow) Normalize() {
	if a.Files == nil {
		a.Files = DefaultFiles()
	}
	out := a.Files[:0:0]
	for _, g := range a.Files {
		g = strings.TrimSpace(g)
		if g != "" {
			out = append(out, g)
		}
	}
	a.Files = out
}

// Validate reports malformed globs.
func (a *Allow) Validate() error {
	for _, g := range a.Files {
		if !isAbs(g) {
			return fmt.Errorf("allow.files: %q must be an absolute path", g)
		}
		for _, seg := range splitPath(g) {
			if seg == "**" {
				continue
			}
			if _, err := path.Match(seg, ""); err != nil {
				return fmt.Errorf("allow.files: %q: bad pattern %q", g, seg)
			}
		}
	}
	for _, u := range a.Journald.Units {
		if _, err := path.Match(u, ""); err != nil {
			return fmt.Errorf("allow.journald: bad unit pattern %q", u)
		}
	}
	for _, ns := range a.Namespaces {
		if _, err := path.Match(ns, ""); err != nil {
			return fmt.Errorf("allow.namespaces: bad pattern %q", ns)
		}
	}
	return nil
}

// FileAllowed reports whether the absolute path p matches a file glob. Paths with "." or ".."
// segments are rejected, so "/var/log/../../etc/shadow" cannot match "/var/log/**".
func (a *Allow) FileAllowed(p string) bool {
	if !isAbs(p) || hasDotSegment(p) {
		return false
	}
	ps := splitPath(p)
	for _, g := range a.Files {
		if matchSegs(splitPath(g), ps) {
			return true
		}
	}
	return false
}

// DirAllowed reports whether the directory p could contain allowed files (it is a prefix of,
// or matched by, some glob). Listings still filter every entry individually.
func (a *Allow) DirAllowed(p string) bool {
	if !isAbs(p) || hasDotSegment(p) {
		return false
	}
	ps := splitPath(p)
	for _, g := range a.Files {
		gs := splitPath(g)
		if prefixSegs(gs, ps) || matchSegs(gs, ps) {
			return true
		}
	}
	return false
}

// UnitAllowed reports whether a systemd unit may be read.
func (a *Allow) UnitAllowed(unit string) bool {
	if a.Journald.All {
		return true
	}
	for _, u := range a.Journald.Units {
		if ok, _ := path.Match(u, unit); ok {
			return true
		}
		// "nginx" also allows "nginx.service".
		if !strings.Contains(u, ".") {
			if ok, _ := path.Match(u+".service", unit); ok {
				return true
			}
		}
	}
	return false
}

// ChannelAllowed reports whether a Windows Event Log channel may be read.
func (a *Allow) ChannelAllowed(ch string) bool {
	for _, c := range a.EventLog {
		if c == "*" || strings.EqualFold(c, ch) {
			return true
		}
	}
	return false
}

// NamespaceAllowed reports whether pods in namespace ns may be read (cluster mode).
func (a *Allow) NamespaceAllowed(ns string) bool {
	if len(a.Namespaces) == 0 {
		return true
	}
	for _, g := range a.Namespaces {
		if ok, _ := path.Match(g, ns); ok {
			return true
		}
	}
	return false
}

// Summary is the human-readable list sent to the hub in Hello.Allowed.
func (a *Allow) Summary(clusterMode bool) []string {
	var out []string
	if clusterMode {
		if len(a.Namespaces) == 0 {
			out = append(out, "k8s:*")
		}
		for _, ns := range a.Namespaces {
			out = append(out, "k8s:"+ns)
		}
		return out
	}
	for _, g := range a.Files {
		out = append(out, "file:"+g)
	}
	if a.Journald.All {
		out = append(out, "journald:*")
	}
	for _, u := range a.Journald.Units {
		out = append(out, "journald:"+u)
	}
	if a.Docker {
		out = append(out, "docker:*")
	}
	if a.Containerd {
		out = append(out, "containerd:*")
	}
	if a.IIS {
		out = append(out, "iis:*")
	}
	for _, c := range a.EventLog {
		out = append(out, "eventlog:"+c)
	}
	return out
}

// ---- path helpers ----

var onWindows = runtime.GOOS == "windows"

func isAbs(p string) bool {
	if onWindows {
		// Reject UNC and device paths (\\server\share, \\?\, \\.\) outright.
		if strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, "//") {
			return false
		}
	}
	return filepath.IsAbs(p)
}

// normPath turns a path into the comparable form: forward slashes, lower case on Windows,
// no trailing slash.
func normPath(p string) string {
	if onWindows {
		p = strings.ToLower(strings.ReplaceAll(p, `\`, "/"))
	}
	if len(p) > 1 {
		p = strings.TrimRight(p, "/")
	}
	return p
}

func splitPath(p string) []string {
	n := normPath(p)
	if n == "/" {
		return []string{""}
	}
	return strings.Split(n, "/")
}

// hasDotSegment reports whether p contains a "." or ".." segment.
func hasDotSegment(p string) bool {
	for _, s := range splitPath(p) {
		if s == "." || s == ".." {
			return true
		}
	}
	return false
}

// matchSegs matches path segments against glob segments where "**" spans any number of
// segments (including zero).
func matchSegs(g, p []string) bool {
	for len(g) > 0 {
		if g[0] == "**" {
			g = g[1:]
			if len(g) == 0 {
				return true
			}
			for i := 0; i <= len(p); i++ {
				if matchSegs(g, p[i:]) {
					return true
				}
			}
			return false
		}
		if len(p) == 0 {
			return false
		}
		if ok, err := path.Match(g[0], p[0]); err != nil || !ok {
			return false
		}
		g, p = g[1:], p[1:]
	}
	return len(p) == 0
}

// prefixSegs reports whether p could be a leading directory of a path matched by g.
func prefixSegs(g, p []string) bool {
	for len(p) > 0 {
		if len(g) == 0 {
			return false
		}
		if g[0] == "**" {
			return true
		}
		if ok, err := path.Match(g[0], p[0]); err != nil || !ok {
			return false
		}
		g, p = g[1:], p[1:]
	}
	return true
}

// under reports whether p is dir or inside dir.
func under(dir, p string) bool {
	d, q := splitPath(dir), splitPath(p)
	if len(q) < len(d) {
		return false
	}
	for i := range d {
		if d[i] != q[i] {
			return false
		}
	}
	return true
}

// isGlob reports whether p contains glob metacharacters.
func isGlob(p string) bool {
	return strings.ContainsAny(p, "*?[")
}

// globRoot is the longest leading directory of glob g without metacharacters.
func globRoot(g string) string {
	g = filepath.Clean(g)
	dir := g
	for isGlob(dir) {
		dir = filepath.Dir(dir)
	}
	return dir
}
