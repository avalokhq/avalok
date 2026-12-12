package ssh

import (
	"context"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/avalokhq/avalok/internal/connector"
	"github.com/avalokhq/avalok/internal/model"
	"github.com/avalokhq/avalok/internal/shellutil"
	"github.com/avalokhq/avalok/internal/sshclient"
)

const pinHint = "On the server run `ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub` (or the ecdsa/rsa key matching the type shown) and compare. If it matches, paste the fingerprint into Host key fingerprint."

// Test implements connector.ConnectionTester. It uses a dedicated client so unsaved
// settings are tested as entered.
func (f *Factory) Test(ctx context.Context, conn *model.Connection) []connector.TestStep {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	cfg := clientConfig(conn)
	client := sshclient.New(cfg)
	defer client.Close()
	sudo := connector.ConfigBool(conn.Config, "sudo")

	err := client.Connect(ctx)
	info := client.Info()
	var steps []connector.TestStep
	add := func(s connector.TestStep) { steps = append(steps, s) }
	var hk *sshclient.HostKeyError
	errors.As(err, &hk)

	if err != nil && info.Stage == sshclient.StageAuthConfig {
		add(connector.TestStep{Name: "Credentials", Message: err.Error(),
			Hint: "Check the private key (whole file, including the BEGIN/END lines), its passphrase, or the password."})
		return steps
	}

	if cfg.JumpHost != "" {
		name := "Jump host " + info.JumpAddr
		switch {
		case info.Stage == sshclient.StageJumpDial:
			add(connector.TestStep{Name: name, Message: err.Error(),
				Hint: "Check the jump host address and that the hub pods can reach it (firewalls, security groups)."})
			return steps
		case info.Stage == sshclient.StageJumpHandshake && hk != nil:
			add(hostKeyStep("Jump host key", hk, "jump host"))
			return steps
		case info.Stage == sshclient.StageJumpHandshake:
			add(connector.TestStep{Name: name, Message: err.Error(),
				Hint: "Avalok logs into the jump host with the same key or password as the server. Check the jump host username and that the key is authorized there."})
			return steps
		}
		msg := "connected"
		if info.JumpHostKeyFingerprint != "" {
			msg = fmt.Sprintf("connected, host key %s %s", info.JumpHostKeyType, info.JumpHostKeyFingerprint)
		}
		add(connector.TestStep{Name: name, OK: true, Message: msg, Warning: cfg.InsecureIgnoreHostKey,
			Hint: map[bool]string{true: "Host key verification is off; pin the fingerprint instead."}[cfg.InsecureIgnoreHostKey]})
	}

	tcp := "TCP connection to " + cfg.Addr()
	if info.Stage == sshclient.StageDial {
		hint := "Check the host and port, that sshd is running, and that the hub pods can reach the server (firewalls, security groups)."
		if cfg.JumpHost != "" {
			hint = "The jump host could not reach the server: check the host and port as seen from the jump host, and AllowTcpForwarding on the jump host."
		}
		add(connector.TestStep{Name: tcp, Message: err.Error(), Hint: hint})
		return steps
	}
	add(connector.TestStep{Name: tcp, OK: true, Message: "reachable"})

	// Handshake: host key, then authentication.
	if hk != nil {
		add(hostKeyStep("Host key", hk, "server"))
		return steps
	}
	if info.HostKeyFingerprint == "" && err != nil {
		add(connector.TestStep{Name: "SSH handshake", Message: err.Error(),
			Hint: "The server did not complete an SSH handshake. Check that the port is an SSH server and supports modern algorithms."})
		return steps
	}
	keyMsg := fmt.Sprintf("%s %s", info.HostKeyType, info.HostKeyFingerprint)
	if info.HostKeyVerified {
		add(connector.TestStep{Name: "Host key", OK: true, Message: keyMsg + " matches the pinned fingerprint"})
	} else {
		add(connector.TestStep{Name: "Host key", OK: true, Warning: true, Message: keyMsg + " accepted without verification",
			Hint: "Skip host key verification is on. " + pinHint + " Then turn the option off."})
	}
	if err != nil {
		add(connector.TestStep{Name: "Authentication as " + cfg.User, Message: err.Error(),
			Hint: authHint(conn, info)})
		return steps
	}
	add(connector.TestStep{Name: "Authentication as " + cfg.User, OK: true, Message: "logged in (" + info.ServerVersion + ")"})

	if sudo {
		if _, err := client.Run(ctx, "true", true); err != nil {
			add(connector.TestStep{Name: "sudo", Message: explain(err, true).Error(),
				Hint: "Add a sudoers rule such as `" + cfg.User + " ALL=(root) NOPASSWD: ALL` (or limit it to tail, cat, grep, find, stat, journalctl, docker, crictl and the decompressors), or turn off Use sudo."})
			return steps
		}
		add(connector.TestStep{Name: "sudo", OK: true, Message: "passwordless sudo works"})
	}

	steps = append(steps, toolSteps(ctx, client, sudo)...)
	return steps
}

func hostKeyStep(name string, hk *sshclient.HostKeyError, what string) connector.TestStep {
	if hk.Expected == "" {
		return connector.TestStep{Name: name, Message: fmt.Sprintf("the %s presented %s %s, which is not pinned yet", what, hk.KeyType, hk.Fingerprint),
			Hint: pinHint}
	}
	return connector.TestStep{Name: name,
		Message: fmt.Sprintf("the %s presented %s %s but %s is pinned", what, hk.KeyType, hk.Fingerprint, hk.Expected),
		Hint:    "The server's key changed or someone is intercepting the connection. Verify the key on the server before updating the pinned fingerprint."}
}

func authHint(conn *model.Connection, info sshclient.ConnInfo) string {
	if authMode(conn.Config) == AuthPassword {
		return "Check the username and password, and that sshd allows PasswordAuthentication for this user."
	}
	return "Check the username and that the public key matching this private key is in ~" + connector.ConfigString(conn.Config, "username") +
		"/.ssh/authorized_keys (mode 600, owned by the user). Methods tried: " + strings.Join(info.AuthMethods, ", ") + "."
}

const toolsScript = `printf 'os %s\n' "$(uname -sr 2>/dev/null)"
for t in tail grep find stat awk gzip journalctl docker crictl; do
  if command -v "$t" >/dev/null 2>&1; then echo "have $t"; else echo "miss $t"; fi
done
if command -v journalctl >/dev/null 2>&1; then
  if journalctl -n 1 --no-pager 2>&1 >/dev/null | grep -q 'not seeing messages'; then echo 'journal limited'; else echo 'journal ok'; fi
fi
if command -v docker >/dev/null 2>&1; then
  if v=$(docker version --format '{{.Server.Version}}' 2>&1); then echo "docker ok $v"; else echo "docker err $(printf '%s' "$v" | tail -n 1)"; fi
fi
if command -v crictl >/dev/null 2>&1; then
  if v=$(crictl ps -q 2>&1); then echo 'crictl ok'; else echo "crictl err $(printf '%s' "$v" | tail -n 1)"; fi
fi
true`

func toolSteps(ctx context.Context, client *sshclient.Client, sudo bool) []connector.TestStep {
	res, err := client.Run(ctx, toolsScript, sudo)
	if err != nil {
		return []connector.TestStep{{Name: "Run commands", Message: explain(err, sudo).Error(),
			Hint: "Avalok needs a POSIX shell (sh) on the server; restricted shells and ForceCommand are not supported."}}
	}
	have := map[string]bool{}
	var found, missing []string
	var steps []connector.TestStep
	os := ""
	for _, line := range strings.Split(string(res.Stdout), "\n") {
		k, v, _ := strings.Cut(line, " ")
		switch k {
		case "os":
			os = v
		case "have":
			have[v] = true
			found = append(found, v)
		case "miss":
			missing = append(missing, v)
		case "journal":
			if v == "limited" {
				steps = append(steps, connector.TestStep{Name: "journald access", OK: true, Warning: true,
					Message: "the user only sees its own journal entries",
					Hint:    "Add the user to the systemd-journal (or adm) group, or turn on Use sudo."})
			} else {
				steps = append(steps, connector.TestStep{Name: "journald access", OK: true, Message: "system journal is readable"})
			}
		case "docker":
			st, detail, _ := strings.Cut(v, " ")
			if st == "ok" {
				steps = append(steps, connector.TestStep{Name: "Docker access", OK: true, Message: "Docker " + detail})
			} else {
				steps = append(steps, connector.TestStep{Name: "Docker access", OK: true, Warning: true, Message: detail,
					Hint: "Add the user to the docker group, or turn on Use sudo, to follow container logs."})
			}
		case "crictl":
			st, detail, _ := strings.Cut(v, " ")
			if st == "ok" {
				steps = append(steps, connector.TestStep{Name: "containerd access", OK: true, Message: "crictl can list containers"})
			} else {
				steps = append(steps, connector.TestStep{Name: "containerd access", OK: true, Warning: true, Message: detail,
					Hint: "crictl usually needs root: turn on Use sudo, and make sure /etc/crictl.yaml points at the runtime socket."})
			}
		}
	}
	tools := connector.TestStep{Name: "Tools", OK: true, Message: strings.TrimSpace(os + ": found " + strings.Join(found, ", "))}
	if len(missing) > 0 {
		tools.Message += "; not found " + strings.Join(missing, ", ")
	}
	if !have["tail"] || !have["grep"] {
		tools.OK = false
		tools.Hint = "tail and grep are required (coreutils/grep packages)."
	}
	return append([]connector.TestStep{tools}, steps...)
}

const maxExploreItems = 500

// Explore implements connector.Explorer. Path "" lists /var/log, running systemd services
// and containers; a path starting with "/" lists that directory.
func (f *Factory) Explore(ctx context.Context, conn *model.Connection, p string) ([]connector.ExploreItem, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	client := sshclient.New(clientConfig(conn))
	defer client.Close()
	sudo := connector.ConfigBool(conn.Config, "sudo")
	if p != "" {
		return exploreDir(ctx, client, sudo, conn.ID, p)
	}
	script := "printf '\\036files\\n'; for f in /var/log/*; do [ -e \"$f\" ] && LC_ALL=C stat -L -c " + statFmt + " -- \"$f\"; done 2>/dev/null\n" +
		"printf '\\036units\\n'; command -v systemctl >/dev/null 2>&1 && systemctl list-units --type=service --state=running --plain --no-legend --no-pager 2>/dev/null | head -n 200\n" +
		"printf '\\036docker\\n'; command -v docker >/dev/null 2>&1 && docker ps --format '{{.Names}}|{{.Image}}|{{.Status}}' 2>/dev/null | head -n 200\n" +
		"printf '\\036crictl\\n'; command -v crictl >/dev/null 2>&1 && crictl ps -o json 2>/dev/null\n" +
		"true"
	res, err := client.Run(ctx, script, sudo)
	if err != nil {
		return nil, explain(err, sudo)
	}
	var items []connector.ExploreItem
	for _, sec := range strings.Split(string(res.Stdout), "\x1e")[1:] {
		name, body, _ := strings.Cut(sec, "\n")
		switch name {
		case "files":
			items = append(items, fileItems(conn.ID, parseStat([]byte(body)))...)
		case "units":
			for _, line := range strings.Split(body, "\n") {
				fs := strings.Fields(line)
				if len(fs) == 0 || !strings.HasSuffix(fs[0], ".service") {
					continue
				}
				unit := fs[0]
				desc := ""
				if len(fs) > 4 {
					desc = strings.Join(fs[4:], " ")
				}
				items = append(items, connector.ExploreItem{
					Name: unit, Path: "unit:" + unit, Type: "service", Leaf: true,
					Labels: model.Labels{"description": desc},
					Status: &model.Status{Health: model.HealthOK, Message: "running"},
					Suggested: &model.Source{Name: strings.TrimSuffix(unit, ".service"), Kind: model.SourceJournald,
						ConnectionID: conn.ID, Config: map[string]any{"unit": unit}},
				})
			}
		case "docker":
			for _, line := range strings.Split(body, "\n") {
				parts := strings.SplitN(line, "|", 3)
				if len(parts) != 3 || parts[0] == "" {
					continue
				}
				items = append(items, connector.ExploreItem{
					Name: parts[0], Path: "docker:" + parts[0], Type: "container", Leaf: true,
					Labels: model.Labels{"image": parts[1], "runtime": "docker"},
					Status: &model.Status{Health: model.HealthOK, Message: parts[2]},
					Suggested: &model.Source{Name: parts[0], Kind: model.SourceDocker,
						ConnectionID: conn.ID, Config: map[string]any{"container": parts[0]}},
				})
			}
		case "crictl":
			body = strings.TrimSpace(body)
			if body == "" {
				continue
			}
			list, err := parseCRI([]byte(body))
			if err != nil {
				continue
			}
			seen := map[string]bool{}
			for _, ct := range list {
				n := ct.Metadata.Name
				if n == "" || seen[n] {
					continue
				}
				seen[n] = true
				labels := model.Labels{"runtime": "containerd", "image": ct.Image.Image}
				if ns := ct.Labels["io.kubernetes.pod.namespace"]; ns != "" {
					labels["namespace"] = ns
				}
				if pod := ct.Labels["io.kubernetes.pod.name"]; pod != "" {
					labels["pod"] = pod
				}
				items = append(items, connector.ExploreItem{
					Name: n, Path: "cri:" + n, Type: "container", Leaf: true, Labels: labels,
					Status: &model.Status{Health: model.HealthOK, Message: "running"},
					Suggested: &model.Source{Name: n, Kind: model.SourceContainerd,
						ConnectionID: conn.ID, Config: map[string]any{"container": n}},
				})
			}
		}
	}
	if len(items) > maxExploreItems {
		items = items[:maxExploreItems]
	}
	return items, nil
}

func fileItems(connID string, entries []connector.FileEntry) []connector.ExploreItem {
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return entries[i].Name < entries[j].Name
	})
	var items []connector.ExploreItem
	for _, e := range entries {
		if !e.IsDir && (isRotated(e.Name) || compressedExt(e.Name) != "") {
			continue
		}
		typ := "file"
		if e.IsDir {
			typ = "directory"
		}
		items = append(items, connector.ExploreItem{
			Name: e.Name, Path: e.Path, Type: typ, Leaf: !e.IsDir,
			Labels: model.Labels{"size": fmt.Sprint(e.Size)},
			Suggested: &model.Source{Name: strings.TrimSuffix(e.Name, path.Ext(e.Name)), Kind: model.SourceFile,
				ConnectionID: connID, Config: map[string]any{"path": e.Path}},
		})
		if len(items) >= maxExploreItems {
			break
		}
	}
	return items
}

func exploreDir(ctx context.Context, client *sshclient.Client, sudo bool, connID, p string) ([]connector.ExploreItem, error) {
	dir, err := cleanPath(p)
	if err != nil {
		return nil, err
	}
	q := shellutil.Quote(dir)
	script := "[ -d " + q + " ] || { echo 'not a directory' >&2; exit 3; }; " +
		"find " + q + " -mindepth 1 -maxdepth 1 -exec env LC_ALL=C stat -L -c " + statFmt + " -- {} + 2>/dev/null | head -n 5000; true"
	res, err := client.Run(ctx, script, sudo)
	if err != nil {
		var ee *sshclient.ExitError
		if errors.As(err, &ee) && ee.Code == exitNotFound {
			return nil, connector.ErrNotFound
		}
		return nil, explain(err, sudo)
	}
	return fileItems(connID, parseStat(res.Stdout)), nil
}
