package sources

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/avalokhq/avalok/internal/connector"
	"github.com/avalokhq/avalok/internal/model"
)

// containerdSource reads the CRI log files that the kubelet/containerd write under
// /var/log/pods/<namespace>_<pod>_<uid>/<container>/<restart>.log.
//
// Why files instead of `crictl logs -f`: the files are the source of truth crictl itself
// reads, need no CRI socket access (only read access to /var/log/pods), survive container
// restarts (a new <n>.log appears and the agent switches to it) and log rotation (followed like
// tail -F), and do not depend on crictl being installed and configured.
//
// Config: container (name or id, required), pod (glob, optional), namespace (glob, optional).
// Matching several pods (replicas) follows each of them; Instance is "pod/container".
type containerdSource struct {
	env       Env
	container string
	pod       string
	namespace string
	guard     *pathGuard
}

const maxCRIContainers = 32

var (
	criLogName = regexp.MustCompile(`^\d+\.log$`)
	hexID      = regexp.MustCompile(`^[0-9a-f]{12,64}$`)
	k8sName    = regexp.MustCompile(`^[a-zA-Z0-9*?\[\]._-]{1,253}$`)
)

func criRoots() (pods, containers string) {
	if runtime.GOOS == "windows" {
		return `C:\var\log\pods`, `C:\var\log\containers`
	}
	return "/var/log/pods", "/var/log/containers"
}

func newContainerd(cfg map[string]any, env Env) (Source, error) {
	s := &containerdSource{
		env:       env,
		container: strings.TrimSpace(cfgString(cfg, "container")),
		pod:       strings.TrimSpace(cfgString(cfg, "pod")),
		namespace: strings.TrimSpace(cfgString(cfg, "namespace")),
	}
	if s.container == "" {
		return nil, invalidConfig("container is required")
	}
	for _, v := range []string{s.container, s.pod, s.namespace} {
		if v != "" && !k8sName.MatchString(v) {
			return nil, invalidConfig("%q is not a valid name", v)
		}
	}
	pods, containers := criRoots()
	s.guard = &pathGuard{
		permit: func(p string, dir bool) bool {
			return under(pods, p) || under(containers, p)
		},
		permitReal: func(p string, dir bool) bool { return under(pods, p) },
	}
	return s, nil
}

func globOK(pattern, v string) bool {
	if pattern == "" {
		return true
	}
	ok, _ := path.Match(pattern, v)
	return ok
}

// resolve returns the current log file of every matching container, newest first.
func (s *containerdSource) resolve() ([]string, error) {
	podsRoot, containersRoot := criRoots()
	var dirs []string
	entries, err := os.ReadDir(podsRoot)
	if err != nil {
		return nil, mapFSErr(podsRoot, err)
	}
	for _, e := range entries {
		parts := strings.SplitN(e.Name(), "_", 3)
		if !e.IsDir() || len(parts) != 3 {
			continue
		}
		if !globOK(s.namespace, parts[0]) || !globOK(s.pod, parts[1]) {
			continue
		}
		d := filepath.Join(podsRoot, e.Name(), s.container)
		if st, err := os.Stat(d); err == nil && st.IsDir() {
			dirs = append(dirs, d)
		}
	}
	if len(dirs) == 0 && hexID.MatchString(s.container) {
		// Container id: /var/log/containers/<pod>_<ns>_<container>-<id>.log -> /var/log/pods/...
		links, _ := os.ReadDir(containersRoot)
		for _, l := range links {
			name := strings.TrimSuffix(l.Name(), ".log")
			i := strings.LastIndexByte(name, '-')
			if i < 0 || !strings.HasPrefix(name[i+1:], s.container) {
				continue
			}
			real, err := filepath.EvalSymlinks(filepath.Join(containersRoot, l.Name()))
			if err == nil && under(podsRoot, real) {
				dirs = append(dirs, filepath.Dir(real))
			}
		}
	}
	var c []fileCand
	for _, d := range dirs {
		files, err := os.ReadDir(d)
		if err != nil {
			continue
		}
		best, bestN := "", -1
		for _, f := range files {
			if !criLogName.MatchString(f.Name()) {
				continue
			}
			if n, _ := strconv.Atoi(strings.TrimSuffix(f.Name(), ".log")); n > bestN {
				best, bestN = f.Name(), n
			}
		}
		if best == "" {
			continue
		}
		p := filepath.Join(d, best)
		if st, err := os.Stat(p); err == nil {
			c = append(c, fileCand{p, st.ModTime()})
		}
	}
	return sortNewest(c), nil
}

// criInstance derives "pod/container" from .../<ns>_<pod>_<uid>/<container>/<n>.log.
func criInstance(p string) string {
	container := filepath.Base(filepath.Dir(p))
	parts := strings.SplitN(filepath.Base(filepath.Dir(filepath.Dir(p))), "_", 3)
	if len(parts) == 3 {
		return parts[1] + "/" + container
	}
	return container
}

// criDecoder parses "<RFC3339Nano> <stdout|stderr> <P|F>[:tags] <message>" and joins partial
// (P) lines with the following full (F) line.
func criDecoder(instance string) decoder {
	var partial strings.Builder
	return func(raw string, live bool) (connector.Line, bool) {
		parts := strings.SplitN(raw, " ", 4)
		if len(parts) < 3 {
			return connector.Line{Instance: instance, Text: raw, Time: time.Now()}, true
		}
		t, err := time.Parse(time.RFC3339Nano, parts[0])
		if err != nil {
			return connector.Line{Instance: instance, Text: raw, Time: time.Now()}, true
		}
		msg := ""
		if len(parts) == 4 {
			msg = parts[3]
		}
		if strings.HasPrefix(parts[2], "P") {
			if partial.Len() < maxLineBytes {
				partial.WriteString(msg)
			}
			return connector.Line{}, false
		}
		if partial.Len() > 0 {
			msg = partial.String() + msg
			partial.Reset()
		}
		return connector.Line{Time: t, Instance: instance, Stream: parts[1], Text: truncate(msg)}, true
	}
}

func (s *containerdSource) Tail(ctx context.Context, opts connector.TailOptions, emit connector.Emitter) error {
	t := &tailSet{
		guard:    s.guard,
		resolve:  s.resolve,
		max:      maxCRIContainers,
		interval: 2 * time.Second,
		newDec:   func(p string) decoder { return criDecoder(criInstance(p)) },
	}
	return t.run(ctx, opts, emit)
}

func (s *containerdSource) Check(ctx context.Context) model.Status {
	files, err := s.resolve()
	if err != nil {
		return statusDown(err)
	}
	if len(files) == 0 {
		return statusDegraded(fmt.Sprintf("no CRI log files for container %q", s.container))
	}
	if _, _, err := s.guard.resolveFile(files[0]); err != nil {
		return statusDown(err)
	}
	return statusOK(fmt.Sprintf("%d container(s) found", len(files)))
}

func (s *containerdSource) Browser() connector.Browser { return nil }
