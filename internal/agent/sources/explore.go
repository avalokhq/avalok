package sources

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/avalokhq/avalok/internal/connector"
	"github.com/avalokhq/avalok/internal/model"
)

// Explore answers OpExplore for an agent in VM mode, so admins can pick logs in the UI instead
// of writing them into the agent config. It only shows what the local allow-list permits; the
// sources it suggests are validated again by New when they are read.
//
// Paths: "" lists the categories; "files", "files:<dir>", "journald", "docker", "containerd",
// "containerd:<namespace>", "iis" and "eventlog" list their items.
func Explore(ctx context.Context, allow *Allow, p string) ([]connector.ExploreItem, error) {
	if allow == nil {
		return nil, notAllowed("no allow-list configured")
	}
	cat, arg, _ := strings.Cut(p, ":")
	var (
		items []connector.ExploreItem
		err   error
	)
	switch cat {
	case "":
		items = exploreRoot(allow)
	case "files":
		if arg == "" {
			items = exploreFileRoots(allow)
		} else {
			items, err = exploreDir(ctx, allow, arg)
		}
	case "journald":
		if !allow.Journald.Enabled() {
			return nil, notAllowed("journald is not enabled (allow.journald)")
		}
		items, err = exploreJournald(ctx, allow)
	case "docker":
		if !allow.Docker {
			return nil, notAllowed("docker is not enabled (allow.docker)")
		}
		items, err = exploreDocker(ctx)
	case "containerd":
		if !allow.Containerd {
			return nil, notAllowed("containerd is not enabled (allow.containerd)")
		}
		items, err = exploreContainerd(arg)
	case "iis":
		if !allow.IIS {
			return nil, notAllowed("iis is not enabled (allow.iis)")
		}
		items, err = exploreIIS()
	case "eventlog":
		items = exploreEventLog(allow)
	default:
		return nil, notFound("explore path %q", p)
	}
	if err != nil {
		return nil, err
	}
	if len(items) > exploreMax {
		items = items[:exploreMax]
	}
	return items, nil
}

// exploreMax keeps one reply well under agentproto.MaxFrameBytes.
const exploreMax = 2000

func category(path, name string) connector.ExploreItem {
	return connector.ExploreItem{Name: name, Path: path, Type: "category"}
}

func leaf(name, path, typ string, kind model.SourceKind, cfg map[string]any) connector.ExploreItem {
	return connector.ExploreItem{Name: name, Path: path, Type: typ, Leaf: true,
		Suggested: &model.Source{Name: sourceName(name), Kind: kind, Config: cfg}}
}

var nonNameChars = regexp.MustCompile(`[^a-z0-9._-]+`)

// sourceName turns a file, unit or container name into a suggested source name.
func sourceName(s string) string {
	s = strings.TrimSuffix(strings.TrimSuffix(strings.ToLower(s), ".log"), ".service")
	s = strings.Trim(nonNameChars.ReplaceAllString(s, "-"), "-._")
	if len(s) > 63 {
		s = strings.Trim(s[:63], "-._")
	}
	return s
}

func exploreRoot(a *Allow) []connector.ExploreItem {
	windows := runtime.GOOS == "windows"
	var out []connector.ExploreItem
	if len(a.Files) > 0 {
		out = append(out, category("files", "Log files"))
	}
	if a.Journald.Enabled() && runtime.GOOS == "linux" {
		out = append(out, category("journald", "systemd journal"))
	}
	if a.Docker && !windows {
		out = append(out, category("docker", "Docker containers"))
	}
	if a.Containerd {
		out = append(out, category("containerd", "Kubernetes containers (containerd)"))
	}
	if a.IIS && windows {
		out = append(out, category("iis", "IIS sites"))
	}
	if len(a.EventLog) > 0 && windows {
		out = append(out, category("eventlog", "Windows Event Log"))
	}
	return out
}

// exploreFileRoots lists the fixed starting folder of every allowed file glob.
func exploreFileRoots(a *Allow) []connector.ExploreItem {
	seen := map[string]bool{}
	var out []connector.ExploreItem
	for _, g := range a.Files {
		root := globRoot(g)
		if seen[normPath(root)] {
			continue
		}
		seen[normPath(root)] = true
		st, err := os.Stat(root)
		switch {
		case err != nil:
			continue
		case st.IsDir():
			out = append(out, connector.ExploreItem{Name: root, Path: "files:" + root, Type: "folder"})
		case a.FileAllowed(root):
			out = append(out, leaf(filepath.Base(root), "files:"+root, "file", model.SourceFile, map[string]any{"path": root}))
		}
	}
	return out
}

// rotated matches files a log rotator made from another file in the same folder. Reading the
// current file follows these too, so they are not offered on their own.
var rotated = regexp.MustCompile(`(\.\d+|[-_.]\d{8}(\d{2,6})?)(\.(gz|bz2|xz|zst))?$|\.(gz|bz2|xz|zst)$`)

// exploreDir lists one folder through the same guard the file source uses, so symlinks and
// paths outside the allow-list are never shown.
func exploreDir(ctx context.Context, a *Allow, dir string) ([]connector.ExploreItem, error) {
	dir = filepath.Clean(dir)
	src, err := newFileSource(map[string]any{"path": dir + string(filepath.Separator)}, Env{Allow: a})
	if err != nil {
		return nil, err
	}
	list, err := src.Browser().List(ctx, "", "", listMax)
	if err != nil {
		return nil, err
	}
	var dirs, files []connector.ExploreItem
	hasFiles := false
	for _, e := range list.Entries {
		if e.IsDir {
			dirs = append(dirs, connector.ExploreItem{Name: e.Name, Path: "files:" + e.Path, Type: "folder"})
			continue
		}
		hasFiles = true
		if rotated.MatchString(e.Name) {
			continue
		}
		files = append(files, leaf(e.Name, "files:"+e.Path, "file", model.SourceFile, map[string]any{"path": e.Path}))
	}
	var out []connector.ExploreItem
	if hasFiles {
		// A folder source follows whichever file is newest, for apps that start a new file
		// per day or per run.
		it := leaf("Newest file in "+filepath.Base(dir), "files:"+dir+string(filepath.Separator), "folder", model.SourceFile,
			map[string]any{"path": dir + string(filepath.Separator)})
		it.Suggested.Name = sourceName(filepath.Base(dir))
		out = append(out, it)
	}
	return append(append(out, dirs...), files...), nil
}

func exploreJournald(ctx context.Context, a *Allow) ([]connector.ExploreItem, error) {
	units, err := journalUnits(ctx)
	if err != nil {
		return nil, err
	}
	var out []connector.ExploreItem
	if a.Journald.All {
		it := leaf("Whole journal", "journald:*", "journal", model.SourceJournald, map[string]any{})
		it.Suggested.Name = "journal"
		out = append(out, it)
	}
	for _, u := range units {
		if a.UnitAllowed(u) {
			out = append(out, leaf(u, "journald:"+u, "unit", model.SourceJournald, map[string]any{"unit": u}))
		}
	}
	return out, nil
}

func exploreDocker(ctx context.Context) ([]connector.ExploreItem, error) {
	hc, err := dockerHTTPClient()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	s := &dockerSource{hc: hc}
	resp, err := s.get(ctx, "/containers/json", map[string][]string{"all": {"1"}})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var list []struct {
		Names  []string          `json:"Names"`
		Image  string            `json:"Image"`
		State  string            `json:"State"`
		Status string            `json:"Status"`
		Labels map[string]string `json:"Labels"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&list); err != nil {
		return nil, fmt.Errorf("docker: listing containers: %w", err)
	}
	out := make([]connector.ExploreItem, 0, len(list))
	for _, c := range list {
		if len(c.Names) == 0 {
			continue
		}
		name := strings.TrimPrefix(c.Names[0], "/")
		it := leaf(name, "docker:"+name, "container", model.SourceDocker, map[string]any{"container": name})
		st := model.Status{Health: model.HealthOK, Message: c.Status}
		if c.State != "running" {
			st.Health = model.HealthDegraded
		}
		it.Status = &st
		it.Labels = model.Labels{"image": trimLabel(c.Image)}
		if svc := c.Labels["com.docker.compose.service"]; svc != "" {
			it.Labels["app"] = trimLabel(svc)
		}
		out = append(out, it)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func trimLabel(v string) string {
	if len(v) > 63 {
		return v[:63]
	}
	return v
}

// Pod name endings added by controllers: "-<replicaset hash>-<5 chars>" for Deployments,
// "-<5 chars>" for DaemonSets and Jobs, "-<n>" for StatefulSets.
var (
	podSuffix   = regexp.MustCompile(`-[a-z0-9]{5}$`)
	rsHash      = regexp.MustCompile(`-[a-z0-9]{6,10}$`)
	stsOrdinal  = regexp.MustCompile(`-\d+$`)
	hasDigitRun = regexp.MustCompile(`\d`)
)

// podBase guesses the workload a pod belongs to, so a source keeps matching after restarts.
func podBase(pod string) string {
	if loc := stsOrdinal.FindStringIndex(pod); loc != nil {
		return pod[:loc[0]]
	}
	if loc := podSuffix.FindStringIndex(pod); loc != nil {
		base := pod[:loc[0]]
		if l := rsHash.FindStringIndex(base); l != nil && hasDigitRun.MatchString(base[l[0]:]) {
			base = base[:l[0]]
		}
		return base
	}
	return pod
}

// exploreContainerd lists namespaces under /var/log/pods, then one item per workload and
// container in a namespace.
func exploreContainerd(ns string) ([]connector.ExploreItem, error) {
	podsRoot, _ := criRoots()
	entries, err := os.ReadDir(podsRoot)
	if err != nil {
		return nil, mapFSErr(podsRoot, err)
	}
	type key struct{ base, container string }
	namespaces := map[string]bool{}
	workloads := map[key]int{}
	exact := map[string]bool{} // bases that are a whole pod name (no controller suffix)
	for _, e := range entries {
		parts := strings.SplitN(e.Name(), "_", 3)
		if !e.IsDir() || len(parts) != 3 {
			continue
		}
		if ns == "" {
			namespaces[parts[0]] = true
			continue
		}
		if parts[0] != ns {
			continue
		}
		containers, err := os.ReadDir(filepath.Join(podsRoot, e.Name()))
		if err != nil {
			continue
		}
		base := podBase(parts[1])
		if base == parts[1] {
			exact[base] = true
		}
		for _, c := range containers {
			if c.IsDir() {
				workloads[key{base, c.Name()}]++
			}
		}
	}
	var out []connector.ExploreItem
	if ns == "" {
		for n := range namespaces {
			out = append(out, connector.ExploreItem{Name: n, Path: "containerd:" + n, Type: "namespace"})
		}
	} else {
		for k, pods := range workloads {
			name := k.base
			if k.container != k.base {
				name += " / " + k.container
			}
			pod := k.base + "-*"
			if exact[k.base] {
				pod = k.base
			}
			it := leaf(name, "containerd:"+ns+"/"+k.base+"/"+k.container, "container", model.SourceContainerd,
				map[string]any{"namespace": ns, "pod": pod, "container": k.container})
			it.Suggested.Name = sourceName(k.base + "-" + k.container)
			if k.container == k.base {
				it.Suggested.Name = sourceName(k.base)
			}
			it.Labels = model.Labels{"namespace": ns, "pods": fmt.Sprint(pods)}
			out = append(out, it)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// commonChannels are offered when allow.eventlog contains "*".
var commonChannels = []string{"Application", "System", "Setup"}

func exploreEventLog(a *Allow) []connector.ExploreItem {
	var names []string
	seen := map[string]bool{}
	add := func(ch string) {
		if !seen[strings.ToLower(ch)] {
			seen[strings.ToLower(ch)] = true
			names = append(names, ch)
		}
	}
	for _, ch := range a.EventLog {
		if ch == "*" {
			for _, c := range commonChannels {
				add(c)
			}
			continue
		}
		add(ch)
	}
	out := make([]connector.ExploreItem, 0, len(names))
	for _, ch := range names {
		out = append(out, leaf(ch, "eventlog:"+ch, "channel", model.SourceEventLog, map[string]any{"channel": ch}))
	}
	return out
}
