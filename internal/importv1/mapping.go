package importv1

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/avalokhq/avalok/internal/model"
)

// v1 provider names, normalised by canonicalProvider.
const (
	provDocker     = "docker"
	provContainerd = "containerd"
	provFile       = "file"
	provJournal    = "journalctl"
	provIIS        = "iis"
	provEventLog   = "windows-eventlog"
	provKubernetes = "kubernetes"
	provSSH        = "ssh"
	provWinRM      = "winrm"
	provS3         = "s3"
	provGCS        = "gcs"
	provAzureBlob  = "azure-blob"
	provAzureFile  = "azure-file"
	provSelf       = "self"
)

func canonicalProvider(p string) string {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case "journalctl", "journald", "systemd":
		return provJournal
	case "windows-eventlog", "windowseventlog", "eventlog", "winevent", "windows-event-log":
		return provEventLog
	case "azure-blob", "azureblob":
		return provAzureBlob
	case "azure-file", "azurefile":
		return provAzureFile
	case "kubernetes", "k8s":
		return provKubernetes
	}
	return strings.ToLower(strings.TrimSpace(p))
}

// selfContained providers connect on their own (cloud APIs, the Kubernetes API) and do not
// need a host target.
func selfContained(provider string) bool {
	switch provider {
	case provKubernetes, provS3, provGCS, provAzureBlob, provAzureFile:
		return true
	}
	return false
}

// placement is one v1 (environment, target, service) combination to map.
type placement struct {
	ws     *v1Workspace
	env    string    // environment name, "" when none
	target *v1Target // nil for a service not assigned to any target
	svc    *v1Service
	sp     *svcPlan
	cfg    map[string]any // resolved provider config (service + override + target fields)
}

func (pl *placement) label() string {
	s := pl.svc.Name
	if pl.target != nil {
		s += " on " + pl.target.Name
	}
	if pl.env != "" {
		s += " (" + pl.env + ")"
	}
	return s
}

func (pl *placement) labels() model.Labels {
	l := model.Labels{}
	if pl.env != "" {
		l["env"] = pl.env
	}
	if pl.ws.Name != "" {
		l["workspace"] = pl.ws.Name
	}
	return l
}

// addWorkspace plans one v1 workspace, following v1's resolver: every target runs the
// services it names, with the service config overridden per target and the target's
// connection fields filled in where the service config doesn't set them.
func (p *planner) addWorkspace(ws *v1Workspace) {
	services := map[string]*v1Service{}
	for i := range ws.Services {
		s := &ws.Services[i]
		services[s.Name] = s
		p.ensureService(ws, s)
	}
	used := map[string]bool{}
	for ei := range ws.Environments {
		env := &ws.Environments[ei]
		for ti := range env.Targets {
			t := &env.Targets[ti]
			names := append([]string{}, t.ServiceNames...)
			for _, o := range t.Services {
				names = append(names, o.Name)
			}
			seen := map[string]bool{}
			for _, sn := range names {
				if seen[sn] {
					continue
				}
				seen[sn] = true
				svc := services[sn]
				if svc == nil {
					p.warn("Target %q in environment %q lists unknown service %q; skipped.", t.Name, env.Name, sn)
					continue
				}
				used[sn] = true
				cfg := mergeConfig(svc.Config, overrideFor(t, sn))
				p.applyCredentialProfile(t, cfg)
				p.applyResource(svc, cfg)
				switch strings.ToLower(t.Type) {
				case "ssh", "winrm":
					injectTargetFields(cfg, t)
				case "kubernetes", "k8s":
					injectKubernetesFields(cfg, t)
				}
				p.place(&placement{ws: ws, env: env.Name, target: t, svc: svc, sp: p.ensureService(ws, svc), cfg: cfg})
			}
		}
	}
	// Services no target runs: self-contained ones (cloud storage, Kubernetes) still work.
	for i := range ws.Services {
		svc := &ws.Services[i]
		if used[svc.Name] {
			continue
		}
		if selfContained(canonicalProvider(svc.Provider)) {
			cfg := mergeConfig(svc.Config, nil)
			p.applyResource(svc, cfg)
			p.place(&placement{ws: ws, svc: svc, sp: p.ensureService(ws, svc), cfg: cfg})
			continue
		}
		p.warn("Service %q is not assigned to any target, so only the service was imported. Add its sources in Catalog > Services.", svc.Name)
	}
}

func overrideFor(t *v1Target, svc string) map[string]any {
	for _, o := range t.Services {
		if o.Name == svc {
			return o.Config
		}
	}
	return nil
}

func mergeConfig(base, override map[string]any) map[string]any {
	out := make(map[string]any, len(base)+len(override))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range override {
		out[k] = v
	}
	return out
}

// setDefault sets cfg[key] when the service config does not already set it (v1 semantics).
func setDefault(cfg map[string]any, key string, v any) {
	if _, ok := cfg[key]; ok {
		return
	}
	switch t := v.(type) {
	case string:
		if t == "" {
			return
		}
	case flexBool:
		if !t {
			return
		}
		v = true
	case nil:
		return
	}
	cfg[key] = v
}

func injectTargetFields(cfg map[string]any, t *v1Target) {
	setDefault(cfg, "host", t.Host)
	setDefault(cfg, "user", t.User)
	setDefault(cfg, "port", t.Port)
	setDefault(cfg, "key_path", t.KeyPath)
	setDefault(cfg, "password", t.Password)
	setDefault(cfg, "passphrase", t.Passphrase)
	setDefault(cfg, "sudo", t.Sudo)
	setDefault(cfg, "use_https", t.UseHTTPS)
	setDefault(cfg, "insecure", t.Insecure)
}

func injectKubernetesFields(cfg map[string]any, t *v1Target) {
	setDefault(cfg, "context", t.Context)
	setDefault(cfg, "namespace", t.Namespace)
	setDefault(cfg, "kubeconfig", t.Kubeconfig)
	setDefault(cfg, "proxy_url", t.ProxyURL)
	setDefault(cfg, "api_server_url", t.APIServerURL)
	setDefault(cfg, "bearer_token", t.BearerToken)
	setDefault(cfg, "ca_cert", t.CACert)
	setDefault(cfg, "kubeconfig_content", t.KubeconfigContent)
	setDefault(cfg, "insecure_skip_tls", t.InsecureSkipTLS)
}

// applyCredentialProfile fills connection fields from a v1 server credential profile.
func (p *planner) applyCredentialProfile(t *v1Target, cfg map[string]any) {
	if t.CredentialProfile == "" {
		return
	}
	cred, ok := p.credentials[t.CredentialProfile]
	if !ok {
		p.warn("Target %q used the v1 credential profile %q, which is not part of this import. Enter its credentials on the imported connection in Fleet > Connections.", t.Name, t.CredentialProfile)
		return
	}
	for k, v := range cred.Config {
		setDefault(cfg, k, v)
	}
}

// applyResource fills Kubernetes API fields from a v1 server resource.
func (p *planner) applyResource(svc *v1Service, cfg map[string]any) {
	if svc.Resource == "" {
		return
	}
	res, ok := p.resources[svc.Resource]
	if !ok {
		p.warn("Service %q used the v1 cluster resource %q, which is not part of this import. Paste a kubeconfig for its connection in Fleet > Connections.", svc.Name, svc.Resource)
		return
	}
	for k, v := range res.Config {
		setDefault(cfg, k, v)
	}
	setDefault(cfg, "_resource", res.Name)
}

// place maps one placement to a connection and a source.
func (p *planner) place(pl *placement) {
	provider := canonicalProvider(pl.svc.Provider)
	ttype := ""
	if pl.target != nil {
		ttype = strings.ToLower(strings.TrimSpace(pl.target.Type))
		if ttype == "k8s" {
			ttype = "kubernetes"
		}
	}
	switch provider {
	case "":
		p.fail("source", pl.label(), "the v1 service has no provider")
		return
	case provSelf:
		p.warn("Service %q tailed Avalok's own logs; v2 does not need a source for that.", pl.svc.Name)
		return
	case provS3, provGCS, provAzureBlob, provAzureFile:
		p.placeObjectStorage(pl, provider)
		return
	case provKubernetes:
		p.placeKubernetes(pl, ttype)
		return
	case provDocker, provContainerd, provFile, provJournal, provIIS, provEventLog, provSSH, provWinRM:
	default:
		p.fail("source", pl.label(), fmt.Sprintf("v1 provider %q has no v2 equivalent", pl.svc.Provider))
		return
	}

	// Host-based providers: pick the transport.
	transport := ttype
	switch ttype {
	case "ssh", "winrm":
	case "", "local":
		// v1 "local" ran the provider on the machine running Avalok. The ssh, winrm and
		// journalctl providers could still reach a remote host from their own config.
		switch {
		case (provider == provSSH || provider == provJournal) && str(pl.cfg, "host") != "":
			transport = "ssh"
		case provider == provWinRM && str(pl.cfg, "host") != "":
			transport = "winrm"
		default:
			p.fail("source", pl.label(), "ran on the v1 machine itself; install avalok-agent on that host (Fleet > Agents) and add this source there")
			return
		}
	case "kubernetes":
		p.fail("source", pl.label(), fmt.Sprintf("a %s service cannot run on a kubernetes target", provider))
		return
	default:
		p.fail("source", pl.label(), fmt.Sprintf("unknown v1 target type %q", pl.target.Type))
		return
	}

	kind, srcCfg, msg := hostSource(provider, pl.cfg, p)
	if msg != "" {
		p.fail("source", pl.label(), msg)
		return
	}
	if transport == "ssh" && (kind == model.SourceIIS || kind == model.SourceEventLog) {
		p.fail("source", pl.label(), fmt.Sprintf("%s logs need a Windows host; v2 reads them over WinRM or with avalok-agent", kind))
		return
	}
	if transport == "winrm" && (kind == model.SourceJournald || kind == model.SourceDocker || kind == model.SourceContainerd) {
		p.fail("source", pl.label(), fmt.Sprintf("%s sources are not available over WinRM", kind))
		return
	}

	var cp *connPlan
	if transport == "ssh" {
		cp = p.sshConn(pl)
		if provider == provJournal && truthy(pl.cfg["sudo"]) {
			cp.conn.Config["sudo"] = true
		}
	} else {
		cp = p.winrmConn(pl)
	}
	p.addSource(cp, pl.sp, kind, pl.svc.Name, pl.env, srcCfg, pl.labels())
}

// hostSource maps a host-based v1 provider config to a v2 source kind and config. A non-empty
// message means the config cannot be mapped.
func hostSource(provider string, cfg map[string]any, p *planner) (model.SourceKind, map[string]any, string) {
	switch provider {
	case provFile, provSSH, provWinRM:
		path := str(cfg, "path")
		if path == "" {
			if str(cfg, "command") != "" {
				return "", nil, "custom commands are not supported in v2; tail a file, journal unit or container instead"
			}
			return "", nil, "no path configured"
		}
		return model.SourceFile, map[string]any{"path": path}, ""
	case provDocker:
		c := str(cfg, "container_name")
		if c == "" {
			return "", nil, "no container_name configured"
		}
		if str(cfg, "host") != "" && str(cfg, "user") == "" {
			p.warn("Docker container %q used a remote daemon (host %q); v2 reads Docker over SSH or avalok-agent on the Docker host.", c, str(cfg, "host"))
		}
		return model.SourceDocker, map[string]any{"container": c}, ""
	case provContainerd:
		c := str(cfg, "container_name")
		if c == "" {
			return "", nil, "no container_name configured"
		}
		if ns := str(cfg, "namespace"); (ns != "" && ns != "k8s.io") || str(cfg, "socket") != "" {
			p.warn("containerd container %q used a custom namespace or socket; v2 uses the host's crictl defaults.", c)
		}
		return model.SourceContainerd, map[string]any{"container": c}, ""
	case provJournal:
		out := map[string]any{}
		if u := str(cfg, "unit"); u != "" {
			out["unit"] = u
		}
		if pr := strings.ToLower(str(cfg, "priority")); pr != "" {
			out["priority"] = journalPriority(pr)
		}
		return model.SourceJournald, out, ""
	case provIIS:
		if site := str(cfg, "site"); site != "" {
			if str(cfg, "log_dir") != "" {
				p.warn("IIS site %q had a custom log_dir; v2 resolves the site's log directory from IIS.", site)
			}
			return model.SourceIIS, map[string]any{"site": site}, ""
		}
		dir := firstNonEmpty(str(cfg, "log_dir"), `C:\inetpub\logs\LogFiles`)
		// v1 without a site tailed the whole IIS log directory; v2 file sources accept a directory.
		return model.SourceFile, map[string]any{"path": dir}, ""
	case provEventLog:
		out := map[string]any{"channel": firstNonEmpty(str(cfg, "channel"), "Application")}
		if src := str(cfg, "source"); src != "" {
			out["provider"] = src
		}
		switch lvl := strings.ToLower(str(cfg, "level")); lvl {
		case "critical", "error", "warning", "information":
			out["level"] = lvl
		case "info":
			out["level"] = "information"
		}
		return model.SourceEventLog, out, ""
	}
	return "", nil, "unsupported provider"
}

// journalPriority maps numeric priorities to the names v2 uses.
func journalPriority(p string) string {
	names := []string{"emerg", "alert", "crit", "err", "warning", "notice", "info", "debug"}
	if n, err := strconv.Atoi(p); err == nil && n >= 0 && n < len(names) {
		return names[n]
	}
	switch p {
	case "error":
		return "err"
	case "warn":
		return "warning"
	case "critical":
		return "crit"
	case "emergency":
		return "emerg"
	}
	return p
}

// sshConn plans an SSH connection from the resolved config.
func (p *planner) sshConn(pl *placement) *connPlan {
	host := str(pl.cfg, "host")
	user := str(pl.cfg, "user")
	port := intOr(pl.cfg["port"], 22)
	key := fmt.Sprintf("ssh|%s@%s:%d", user, strings.ToLower(host), port)
	preferred := host
	if pl.target != nil && strings.EqualFold(pl.target.Type, "ssh") {
		preferred = pl.target.Name
	}
	cp := p.ensureConn(key, preferred, func() *model.Connection {
		return &model.Connection{Kind: model.ConnSSH, Description: "Imported from Avalok v1 (" + userAt(user, host) + ")",
			Config: map[string]any{"host": host, "port": port, "username": user}}
	})
	c := cp.conn
	if user == "" {
		p.warn("SSH connection %q has no username in the v1 config (v1 used the local user); set one in Fleet > Connections.", c.Name)
	}
	if truthy(pl.cfg["sudo"]) {
		c.Config["sudo"] = true
	}
	// Credentials: the first placement that provides one wins.
	if _, set := c.Config["auth_mode"]; set {
		return cp
	}
	pk, pw := str(pl.cfg, "private_key"), str(pl.cfg, "password")
	switch {
	case pk != "":
		c.Config["auth_mode"] = "private_key"
		c.Secret["private_key"] = pk
		if pp := str(pl.cfg, "passphrase"); pp != "" {
			c.Secret["passphrase"] = pp
		}
	case pw != "" && str(pl.cfg, "key_path") == "":
		c.Config["auth_mode"] = "password"
		c.Secret["password"] = pw
	case str(pl.cfg, "key_path") != "":
		c.Config["auth_mode"] = "private_key"
		if pp := str(pl.cfg, "passphrase"); pp != "" {
			c.Secret["passphrase"] = pp
		}
		p.warn("v1 read the SSH key for %q from %s, which the server cannot access. Upload the private key for connection %s in Fleet > Connections.",
			userAt(user, host), str(pl.cfg, "key_path"), c.Name)
	default:
		c.Config["auth_mode"] = "private_key"
		p.warn("No SSH credentials for %q in the v1 config (v1 used ssh-agent or default keys). Upload the private key for connection %s in Fleet > Connections.",
			userAt(user, host), c.Name)
	}
	return cp
}

// winrmConn plans a WinRM connection from the resolved config.
func (p *planner) winrmConn(pl *placement) *connPlan {
	host := str(pl.cfg, "host")
	user := str(pl.cfg, "user")
	https := truthy(pl.cfg["use_https"])
	port := intOr(pl.cfg["port"], 0)
	key := fmt.Sprintf("winrm|%s@%s:%d|%t", user, strings.ToLower(host), port, https)
	preferred := host
	if pl.target != nil && strings.EqualFold(pl.target.Type, "winrm") {
		preferred = pl.target.Name
	}
	cp := p.ensureConn(key, preferred, func() *model.Connection {
		cfg := map[string]any{"host": host, "username": user, "https": https}
		if port > 0 {
			cfg["port"] = port
		} else if !https {
			cfg["port"] = 5985 // v1's plain-HTTP default; v2 defaults to HTTPS
		}
		if truthy(pl.cfg["insecure"]) {
			cfg["insecure_skip_verify"] = true
		}
		return &model.Connection{Kind: model.ConnWinRM, Description: "Imported from Avalok v1 (" + userAt(user, host) + ")", Config: cfg}
	})
	if cp.conn.Secret["password"] == "" {
		if pw := str(pl.cfg, "password"); pw != "" {
			cp.conn.Secret["password"] = pw
		} else {
			p.warn("No WinRM password for %q in the v1 config. Enter it for connection %s in Fleet > Connections.", userAt(user, host), cp.conn.Name)
		}
	}
	if !https {
		p.warn("WinRM connection %s uses plain HTTP as in v1; consider enabling HTTPS.", cp.conn.Name)
	}
	return cp
}

// placeKubernetes maps a v1 kubernetes service to a kubernetes connection + k8s-workload source.
func (p *planner) placeKubernetes(pl *placement, ttype string) {
	if ttype != "" && ttype != "kubernetes" && ttype != "local" {
		p.fail("source", pl.label(), fmt.Sprintf("a kubernetes service cannot run on a %s target", ttype))
		return
	}
	cfg := pl.cfg
	src := map[string]any{"namespace": firstNonEmpty(str(cfg, "namespace"), "default")}
	if sel := str(cfg, "selector"); sel != "" {
		// v1: the selector overrides workload-based lookups.
		src["selector"] = sel
	} else {
		for _, k := range []string{"deployment", "statefulset", "daemonset", "job", "cronjob", "pod"} {
			if name := str(cfg, k); name != "" {
				src["workload_kind"] = k
				src["workload_name"] = name
				break
			}
		}
	}
	if src["selector"] == nil && src["workload_name"] == nil {
		p.fail("source", pl.label(), "no deployment, statefulset, daemonset, pod or selector configured")
		return
	}
	if c := str(cfg, "container"); c != "" {
		src["container"] = c
	}
	if truthy(cfg["all_containers"]) {
		src["all_containers"] = true
	}

	kubecfg, kpath, ctxName := str(cfg, "kubeconfig_content"), str(cfg, "kubeconfig"), str(cfg, "context")
	server := str(cfg, "api_server_url")
	key := "k8s|" + kpath + "|" + shortHash(kubecfg) + "|" + server + "|" + ctxName
	preferred := firstNonEmpty(ctxName, str(cfg, "_resource"), hostOf(server), "kubernetes")
	if pl.target != nil && ttype == "kubernetes" {
		preferred = pl.target.Name
	}
	cp := p.ensureConn(key, preferred, func() *model.Connection {
		c := &model.Connection{Kind: model.ConnKubernetes, Description: "Imported from Avalok v1",
			// v1 tailed only what was configured; keep v2 from auto-adding every workload.
			Config: map[string]any{"mode": "kubeconfig", "discovery": false}, Secret: map[string]string{}}
		return c
	})
	if _, done := cp.conn.Secret["kubeconfig"]; !done {
		p.kubeCredentials(cp, cfg, kubecfg, kpath, ctxName, server)
	}
	if str(cfg, "proxy_url") != "" && kubecfg != "" {
		p.warn("Kubernetes connection %s used proxy_url %s in v1; add proxy-url to its kubeconfig.", cp.conn.Name, str(cfg, "proxy_url"))
	}
	p.addSource(cp, pl.sp, model.SourceK8sWorkload, pl.svc.Name, pl.env, src, pl.labels())
}

func (p *planner) kubeCredentials(cp *connPlan, cfg map[string]any, kubecfg, kpath, ctxName, server string) {
	c := cp.conn
	switch {
	case kubecfg != "":
		c.Secret["kubeconfig"] = kubecfg
		if ctxName != "" {
			c.Config["context"] = ctxName
		}
	case server != "":
		kc, warn := buildKubeconfig(server, str(cfg, "bearer_token"), str(cfg, "ca_cert"), truthy(cfg["insecure_skip_tls"]), str(cfg, "proxy_url"))
		c.Secret["kubeconfig"] = kc
		if warn != "" {
			p.warn("Kubernetes connection %s: %s", c.Name, warn)
		}
		if str(cfg, "bearer_token") == "" {
			p.warn("Kubernetes connection %s has no bearer token in the v1 config; paste a complete kubeconfig in Fleet > Connections.", c.Name)
		}
	case kpath != "":
		if ctxName != "" {
			c.Config["context"] = ctxName
		}
		p.warn("v1 read the kubeconfig from %s, which the server cannot access. Paste its contents for connection %s in Fleet > Connections.", kpath, c.Name)
	default:
		if ctxName != "" {
			c.Config["context"] = ctxName
		}
		p.warn("v1 used the default kubeconfig (~/.kube/config) for %s. Paste its contents for connection %s in Fleet > Connections, or switch it to in-cluster mode if Avalok runs in that cluster.", firstNonEmpty(ctxName, "the current context"), c.Name)
	}
}

// buildKubeconfig turns v1's api_server_url/bearer_token/ca_cert into a kubeconfig, which is
// how v2 stores token-based cluster access.
func buildKubeconfig(server, token, ca string, insecure bool, proxy string) (string, string) {
	cluster := map[string]any{"server": server}
	warn := ""
	ca = strings.TrimSpace(ca)
	switch {
	case insecure:
		cluster["insecure-skip-tls-verify"] = true
	case strings.HasPrefix(ca, "-----BEGIN"):
		cluster["certificate-authority-data"] = base64.StdEncoding.EncodeToString([]byte(ca + "\n"))
	case ca != "" && !strings.ContainsAny(ca, `/\ `):
		cluster["certificate-authority-data"] = ca // already base64, as in kubeconfigs
	case ca != "":
		warn = "the CA certificate was a file path (" + ca + "); add certificate-authority-data to its kubeconfig."
	}
	if proxy != "" {
		cluster["proxy-url"] = proxy
	}
	user := map[string]any{}
	if token != "" {
		user["token"] = token
	}
	doc := map[string]any{
		"apiVersion":      "v1",
		"kind":            "Config",
		"clusters":        []any{map[string]any{"name": "imported", "cluster": cluster}},
		"users":           []any{map[string]any{"name": "imported", "user": user}},
		"contexts":        []any{map[string]any{"name": "imported", "context": map[string]any{"cluster": "imported", "user": "imported"}}},
		"current-context": "imported",
	}
	out, _ := yaml.Marshal(doc)
	return string(out), warn
}

// placeObjectStorage maps the v1 cloud providers to an object storage connection and an
// object-prefix source.
func (p *planner) placeObjectStorage(pl *placement, provider string) {
	cfg := pl.cfg
	src := map[string]any{}
	if pre := firstNonEmpty(str(cfg, "prefix"), str(cfg, "directory")); pre != "" {
		src["prefix"] = pre
	}
	if pat := str(cfg, "pattern"); pat != "" {
		src["pattern"] = pat
	}
	if secs := pollSeconds(cfg["poll_interval"]); secs > 0 {
		src["poll_interval"] = secs
	}

	var cp *connPlan
	switch provider {
	case provS3:
		bucket := str(cfg, "bucket")
		if bucket == "" {
			p.fail("source", pl.label(), "no bucket configured")
			return
		}
		src["bucket"] = bucket
		region, endpoint, ak := str(cfg, "region"), str(cfg, "endpoint"), str(cfg, "access_key_id")
		key := "s3|" + region + "|" + endpoint + "|" + ak
		cp = p.ensureConn(key, firstNonEmpty(hostOf(endpoint), joinName("s3", region)), func() *model.Connection {
			c := map[string]any{"auth_mode": "default"}
			if region != "" {
				c["region"] = region
			}
			if endpoint != "" {
				c["endpoint"] = endpoint
			}
			if truthy(cfg["force_path_style"]) {
				c["force_path_style"] = true
			}
			sec := map[string]string{}
			if ak != "" {
				c["auth_mode"] = "static"
				c["access_key_id"] = ak
				if sk := str(cfg, "secret_access_key"); sk != "" {
					sec["secret_access_key"] = sk
				}
			}
			return &model.Connection{Kind: model.ConnS3, Description: "Imported from Avalok v1", Config: c, Secret: sec}
		})
		if ak != "" && cp.conn.Secret["secret_access_key"] == "" {
			p.warn("S3 connection %s has no secret access key in the v1 config; enter it in Fleet > Connections.", cp.conn.Name)
		}
	case provGCS:
		bucket := str(cfg, "bucket")
		if bucket == "" {
			p.fail("source", pl.label(), "no bucket configured")
			return
		}
		src["bucket"] = bucket
		creds, file := str(cfg, "credentials_json"), str(cfg, "credentials_file")
		key := "gcs|" + shortHash(creds) + "|" + file
		cp = p.ensureConn(key, "gcs", func() *model.Connection {
			c := map[string]any{"auth_mode": "default"}
			sec := map[string]string{}
			if creds != "" || file != "" {
				c["auth_mode"] = "service_account_json"
			}
			if creds != "" {
				sec["service_account_json"] = creds
			}
			return &model.Connection{Kind: model.ConnGCS, Description: "Imported from Avalok v1", Config: c, Secret: sec}
		})
		if creds == "" && file != "" {
			p.warn("v1 read the GCS service account key from %s, which the server cannot access. Upload it for connection %s in Fleet > Connections.", file, cp.conn.Name)
		}
	case provAzureBlob, provAzureFile:
		kind, noun, v1Key := model.ConnAzureBlob, "container", "container"
		if provider == provAzureFile {
			kind, noun, v1Key = model.ConnAzureFile, "share", "share_name"
		}
		target := str(cfg, v1Key)
		if target == "" {
			p.fail("source", pl.label(), "no "+v1Key+" configured")
			return
		}
		src[noun] = target
		account := firstNonEmpty(str(cfg, "account_name"), connStringField(str(cfg, "connection_string"), "AccountName"))
		key := string(kind) + "|" + account + "|" + shortHash(str(cfg, "account_key")+str(cfg, "sas_token")+str(cfg, "connection_string"))
		cp = p.ensureConn(key, firstNonEmpty(account, string(kind)), func() *model.Connection {
			c := map[string]any{"account_name": account, "auth_mode": "default"}
			sec := map[string]string{}
			for _, mode := range []string{"connection_string", "account_key", "sas_token"} {
				if v := str(cfg, mode); v != "" {
					c["auth_mode"] = mode
					sec[mode] = v
					break
				}
			}
			if suffix := connStringField(str(cfg, "connection_string"), "EndpointSuffix"); suffix != "" {
				c["endpoint_suffix"] = suffix
			}
			return &model.Connection{Kind: kind, Description: "Imported from Avalok v1", Config: c, Secret: sec}
		})
		if account == "" {
			p.warn("Azure connection %s has no storage account name in the v1 config; set it in Fleet > Connections.", cp.conn.Name)
		}
	}
	p.addSource(cp, pl.sp, model.SourceObjectPrefix, pl.svc.Name, pl.env, src, pl.labels())
}

// ---- small helpers ----

func str(m map[string]any, key string) string {
	switch v := m[key].(type) {
	case string:
		return strings.TrimSpace(v)
	case nil:
		return ""
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	default:
		return strings.TrimSpace(fmt.Sprint(v))
	}
}

func truthy(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case flexBool:
		return bool(t)
	case string:
		switch strings.ToLower(strings.TrimSpace(t)) {
		case "true", "yes", "y", "on", "1":
			return true
		}
	case float64:
		return t != 0
	case int:
		return t != 0
	}
	return false
}

// intOr reads a port-like value given as number or string.
func intOr(v any, def int) int {
	switch t := v.(type) {
	case float64:
		return int(t)
	case int:
		return t
	case int64:
		return int(t)
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(t)); err == nil {
			return n
		}
	}
	return def
}

// pollSeconds reads v1's poll_interval (seconds or a Go duration like "30s").
func pollSeconds(v any) int {
	if s, ok := v.(string); ok {
		if d, err := time.ParseDuration(strings.TrimSpace(s)); err == nil {
			return int(d.Seconds())
		}
	}
	return intOr(v, 0)
}

func userAt(user, host string) string {
	if user == "" {
		return host
	}
	return user + "@" + host
}

func hostOf(raw string) string {
	if raw == "" {
		return ""
	}
	if u, err := url.Parse(raw); err == nil && u.Hostname() != "" {
		return u.Hostname()
	}
	return raw
}

func joinName(parts ...string) string {
	out := []string{}
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, "-")
}

// connStringField extracts Key=value from an Azure connection string.
func connStringField(cs, key string) string {
	for _, part := range strings.Split(cs, ";") {
		if k, v, ok := strings.Cut(part, "="); ok && strings.EqualFold(strings.TrimSpace(k), key) {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// shortHash identifies secret material in dedupe keys without keeping it in the key.
func shortHash(s string) string {
	if s == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:8])
}
