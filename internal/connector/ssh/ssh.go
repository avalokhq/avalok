// Package ssh is the agentless connector for Linux hosts reached over SSH. It tails files
// (tail -F), journald (journalctl), Docker (docker logs) and containerd (crictl logs), and
// browses/reads/searches files with standard POSIX tools on the host.
//
// One SSH connection is shared per Avalok connection (keyed by ID and UpdatedAt); every
// tail, read or search is a session channel on it, bounded by max_sessions.
package ssh

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/avalokhq/avalok/internal/connector"
	"github.com/avalokhq/avalok/internal/connector/hostcmd"
	"github.com/avalokhq/avalok/internal/model"
	"github.com/avalokhq/avalok/internal/shellutil"
	"github.com/avalokhq/avalok/internal/sshclient"
	gossh "golang.org/x/crypto/ssh"
)

func init() { connector.Register(&Factory{}) }

// Auth modes.
const (
	AuthPrivateKey = "private_key"
	AuthPassword   = "password"
)

// Factory builds SSH connectors.
type Factory struct{}

var _ connector.Factory = (*Factory)(nil)

var pool hostcmd.Pool[*sshclient.Client]

// Kind implements connector.Factory.
func (*Factory) Kind() model.ConnectionKind { return model.ConnSSH }

var connectionFields = []connector.Field{
	{Key: "host", Label: "Host", Type: connector.FieldText, Required: true, Placeholder: "10.0.1.15 or web-01.internal",
		Help: "Hostname or IP address of the Linux server, as reachable from the Avalok hub pods."},
	{Key: "port", Label: "Port", Type: connector.FieldNumber, Default: 22,
		Help: "SSH port on the server. Leave at 22 unless sshd listens elsewhere."},
	{Key: "username", Label: "Username", Type: connector.FieldText, Required: true, Placeholder: "avalok",
		Help: "Account Avalok logs in as. A dedicated read-only user in the adm and systemd-journal groups (and docker, if needed) is recommended."},
	{Key: "auth_mode", Label: "Authentication", Type: connector.FieldSelect, Default: AuthPrivateKey,
		Help: "How Avalok proves its identity to the server.",
		Options: []connector.Option{
			{Value: AuthPrivateKey, Label: "Private key", Help: "Recommended. Add the matching public key to ~/.ssh/authorized_keys of the user."},
			{Value: AuthPassword, Label: "Password", Help: "Only if the server allows password logins."},
		}},
	{Key: "private_key", Label: "Private key", Type: connector.FieldTextarea, Secret: true, Required: true,
		ShowIf: map[string][]string{"auth_mode": {AuthPrivateKey}}, Placeholder: "-----BEGIN OPENSSH PRIVATE KEY-----",
		Help: "Paste the whole private key file (OpenSSH or PEM format). It is encrypted at rest and never shown again."},
	{Key: "passphrase", Label: "Key passphrase", Type: connector.FieldPassword, Secret: true,
		ShowIf: map[string][]string{"auth_mode": {AuthPrivateKey}},
		Help:   "Only needed when the private key is protected by a passphrase."},
	{Key: "password", Label: "Password", Type: connector.FieldPassword, Secret: true, Required: true,
		ShowIf: map[string][]string{"auth_mode": {AuthPassword}},
		Help:   "Password of the user. It is encrypted at rest and never shown again."},
	{Key: "host_key_fingerprint", Label: "Host key fingerprint", Type: connector.FieldText, Placeholder: "SHA256:AbCdEf...",
		Help: "Pins the server's identity so Avalok can't be tricked into talking to an impostor. Leave it empty and click Test: Avalok shows the fingerprint the server presents. " +
			"Check it on the server with `ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub`, then paste it here. Separate several fingerprints with commas during a key rotation."},
	{Key: "sudo", Label: "Use sudo", Type: connector.FieldBool, Advanced: true,
		Help: "Run every command through `sudo -n` to read root-only logs. The user needs passwordless sudo (NOPASSWD) for tail, cat, grep, journalctl, docker and crictl."},
	{Key: "jump_host", Label: "Jump host", Type: connector.FieldText, Advanced: true, Placeholder: "bastion.example.com:22",
		Help: "Optional bastion to connect through (host or host:port). It uses the same credentials as the server."},
	{Key: "jump_username", Label: "Jump host username", Type: connector.FieldText, Advanced: true,
		Help: "Username on the jump host, if different from the server's username."},
	{Key: "jump_host_key_fingerprint", Label: "Jump host key fingerprint", Type: connector.FieldText, Advanced: true, Placeholder: "SHA256:...",
		Help: "Pins the jump host's identity, like Host key fingerprint. Click Test with it empty to see the jump host's fingerprint."},
	{Key: "max_sessions", Label: "Max concurrent sessions", Type: connector.FieldNumber, Advanced: true, Default: 8,
		Help: "How many tails, reads and searches may run at once over the shared SSH connection. Keep it below sshd's MaxSessions (10 by default)."},
	{Key: "insecure_ignore_host_key", Label: "Skip host key verification", Type: connector.FieldBool, Advanced: true,
		Help: "Warning: accepts any server key, so a network attacker could impersonate the server and capture the credentials. Only use it in a lab."},
}

var priorityOptions = []connector.Option{
	{Value: "", Label: "All", Help: "Every message."},
	{Value: "emerg", Label: "Emergency (0)"},
	{Value: "alert", Label: "Alert (1) and above"},
	{Value: "crit", Label: "Critical (2) and above"},
	{Value: "err", Label: "Error (3) and above"},
	{Value: "warning", Label: "Warning (4) and above"},
	{Value: "notice", Label: "Notice (5) and above"},
	{Value: "info", Label: "Info (6) and above"},
	{Value: "debug", Label: "Debug (7) and above"},
}

var sourceSchemas = []connector.SourceSchema{
	{Kind: model.SourceFile, DisplayName: "Log files", Browsable: true,
		Description: "Tails a file, every file in a directory, or every file matching a glob, and lets you browse, read and search them (including .gz rotations).",
		Fields: []connector.Field{
			{Key: "path", Label: "Path", Type: connector.FieldText, Required: true, Placeholder: "/var/log/nginx/access.log",
				Help: "Absolute path of a file (/var/log/app.log), a directory (/var/log/app) or a glob (/var/log/app/*.log). Directories and globs follow every matching file; each line shows which file it came from."},
		}},
	{Kind: model.SourceJournald, DisplayName: "systemd journal",
		Description: "Follows the systemd journal with journalctl, optionally narrowed to one unit, identifier or priority.",
		Fields: []connector.Field{
			{Key: "unit", Label: "Unit", Type: connector.FieldText, Placeholder: "nginx.service",
				Help: "systemd unit to follow (journalctl -u). Leave empty for every unit."},
			{Key: "identifier", Label: "Syslog identifier", Type: connector.FieldText, Placeholder: "sshd",
				Help: "Only messages with this syslog identifier (journalctl -t), e.g. for programs that log through syslog."},
			{Key: "priority", Label: "Minimum priority", Type: connector.FieldSelect, Options: priorityOptions,
				Help: "Only messages at this level or more severe (journalctl -p)."},
		}},
	{Kind: model.SourceDocker, DisplayName: "Docker container",
		Description: "Follows a Docker container's stdout and stderr with docker logs.",
		Fields: []connector.Field{
			{Key: "container", Label: "Container", Type: connector.FieldText, Required: true, Placeholder: "api",
				Help: "Container name or ID as shown by `docker ps`. Using the name keeps working after the container is recreated."},
		}},
	{Kind: model.SourceContainerd, DisplayName: "containerd container",
		Description: "Follows a containerd/CRI-O container with crictl logs. Typically needs sudo.",
		Fields: []connector.Field{
			{Key: "container", Label: "Container", Type: connector.FieldText, Required: true, Placeholder: "api",
				Help: "Container name (as shown by `crictl ps`) or container ID. With a name, Avalok follows the newest container of that name, so restarts are picked up."},
		}},
}

// Schema implements connector.Factory.
func (*Factory) Schema() connector.KindSchema {
	return connector.KindSchema{
		Kind:        model.ConnSSH,
		DisplayName: "SSH host",
		Description: "Agentless access to a Linux server over SSH: log files, journald, Docker and containerd. Prefer the Avalok agent when you can install it.",
		Category:    "host",
		DocsPath:    "/docs/sources/ssh/",
		Fields:      connectionFields,
		Sources:     sourceSchemas,
	}
}

// ValidateConnection implements connector.Factory.
func (f *Factory) ValidateConnection(conn *model.Connection) error {
	if err := connector.RequireFields(connectionFields, conn.Config, conn.Secret, conn.SecretKeys); err != nil {
		return err
	}
	cfg := conn.Config
	pairs := []string{}
	if port := connector.ConfigInt(cfg, "port", 22); port < 1 || port > 65535 {
		pairs = append(pairs, "port", "Port must be between 1 and 65535")
	}
	if h := connector.ConfigString(cfg, "host"); strings.ContainsAny(h, " /\t\n@") {
		pairs = append(pairs, "host", "Enter only a hostname or IP address")
	}
	switch mode := authMode(cfg); mode {
	case AuthPrivateKey, AuthPassword:
	default:
		pairs = append(pairs, "auth_mode", "Choose private key or password")
	}
	if key := conn.Secret["private_key"]; key != "" && authMode(cfg) == AuthPrivateKey {
		var err error
		if pp := conn.Secret["passphrase"]; pp != "" {
			_, err = gossh.ParsePrivateKeyWithPassphrase([]byte(key), []byte(pp))
		} else {
			_, err = gossh.ParsePrivateKey([]byte(key))
		}
		var missing *gossh.PassphraseMissingError
		switch {
		case errors.As(err, &missing):
			pairs = append(pairs, "passphrase", "This key is encrypted: enter its passphrase")
		case err != nil:
			pairs = append(pairs, "private_key", "Not a valid private key: "+err.Error())
		}
	}
	insecure := connector.ConfigBool(cfg, "insecure_ignore_host_key")
	pairs = append(pairs, "host_key_fingerprint", fingerprintProblem(connector.ConfigString(cfg, "host_key_fingerprint"), insecure, "server"))
	if connector.ConfigString(cfg, "jump_host") != "" {
		pairs = append(pairs, "jump_host_key_fingerprint", fingerprintProblem(connector.ConfigString(cfg, "jump_host_key_fingerprint"), insecure, "jump host"))
	}
	if n := connector.ConfigInt(cfg, "max_sessions", 8); n < 1 || n > 64 {
		pairs = append(pairs, "max_sessions", "Must be between 1 and 64")
	}
	return connector.Invalid(pairs...)
}

func fingerprintProblem(fp string, insecure bool, what string) string {
	if strings.TrimSpace(fp) == "" {
		if insecure {
			return ""
		}
		return "Pin the " + what + "'s host key: click Test to see its fingerprint, verify it and paste it here"
	}
	for _, p := range strings.FieldsFunc(fp, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' }) {
		n := sshclient.NormalizeFingerprint(p)
		if len(n) < len("SHA256:")+40 || strings.ContainsAny(n[7:], ":=") {
			return "Expected a SHA256 fingerprint like SHA256:AbCd... (MD5 fingerprints are not supported)"
		}
	}
	return ""
}

func authMode(cfg map[string]any) string {
	if m := connector.ConfigString(cfg, "auth_mode"); m != "" {
		return m
	}
	return AuthPrivateKey
}

var priorities = map[string]bool{"": true, "emerg": true, "alert": true, "crit": true, "err": true, "warning": true, "notice": true, "info": true, "debug": true,
	"0": true, "1": true, "2": true, "3": true, "4": true, "5": true, "6": true, "7": true}

// ValidateSource implements connector.Factory.
func (f *Factory) ValidateSource(src *model.Source) error {
	schema, ok := f.Schema().SchemaFor(src.Kind)
	if !ok {
		return connector.Invalid("kind", fmt.Sprintf("SSH connections support file, journald, docker and containerd sources, not %q", src.Kind))
	}
	if err := connector.RequireFields(schema.Fields, src.Config, nil, nil); err != nil {
		return err
	}
	cfg := src.Config
	switch src.Kind {
	case model.SourceFile:
		_, err := newScope(connector.ConfigString(cfg, "path"))
		if err != nil {
			return connector.Invalid("path", err.Error())
		}
	case model.SourceJournald:
		return connector.Invalid(
			"unit", plainValue(connector.ConfigString(cfg, "unit")),
			"identifier", plainValue(connector.ConfigString(cfg, "identifier")),
			"priority", map[bool]string{false: "Unknown priority"}[priorities[connector.ConfigString(cfg, "priority")]],
		)
	case model.SourceDocker, model.SourceContainerd:
		return connector.Invalid("container", containerProblem(connector.ConfigString(cfg, "container")))
	}
	return nil
}

func plainValue(v string) string {
	if strings.ContainsAny(v, "\n\r\x00") {
		return "Must be a single line"
	}
	if strings.HasPrefix(v, "-") {
		return "Must not start with -"
	}
	return ""
}

func containerProblem(v string) string {
	if v == "" {
		return ""
	}
	if p := plainValue(v); p != "" {
		return p
	}
	for _, r := range v {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '.' || r == '-') {
			return "Container names may only contain letters, digits, _ . and -"
		}
	}
	return ""
}

// clientConfig maps a connection to an sshclient configuration.
func clientConfig(conn *model.Connection) sshclient.Config {
	cfg := conn.Config
	c := sshclient.Config{
		Host:                   strings.TrimSpace(connector.ConfigString(cfg, "host")),
		Port:                   connector.ConfigInt(cfg, "port", 22),
		User:                   connector.ConfigString(cfg, "username"),
		HostKeyFingerprint:     connector.ConfigString(cfg, "host_key_fingerprint"),
		InsecureIgnoreHostKey:  connector.ConfigBool(cfg, "insecure_ignore_host_key"),
		JumpHost:               strings.TrimSpace(connector.ConfigString(cfg, "jump_host")),
		JumpUser:               connector.ConfigString(cfg, "jump_username"),
		JumpHostKeyFingerprint: connector.ConfigString(cfg, "jump_host_key_fingerprint"),
		MaxSessions:            connector.ConfigInt(cfg, "max_sessions", 8),
	}
	if authMode(cfg) == AuthPassword {
		c.Password = conn.Secret["password"]
	} else {
		c.PrivateKey = conn.Secret["private_key"]
		c.Passphrase = conn.Secret["passphrase"]
	}
	return c
}

// New implements connector.Factory.
func (f *Factory) New(src connector.Source) (connector.Connector, error) {
	if src.Connection == nil || src.Source == nil {
		return nil, errors.New("ssh: connection and source are required")
	}
	if err := f.ValidateSource(src.Source); err != nil {
		return nil, err
	}
	conn := src.Connection
	client, release, err := pool.Get(hostcmd.ConnKey(conn.ID, conn.UpdatedAt), func() (*sshclient.Client, error) {
		return sshclient.New(clientConfig(conn)), nil
	})
	if err != nil {
		return nil, err
	}
	c := &Conn{
		client:  client,
		release: release,
		src:     src.Source,
		host:    connector.ConfigString(conn.Config, "host"),
		sudo:    connector.ConfigBool(conn.Config, "sudo"),
	}
	if src.Source.Kind == model.SourceFile {
		c.scope, _ = newScope(connector.ConfigString(src.Source.Config, "path"))
	}
	return c, nil
}

// Conn is the connector for one source on one SSH host.
type Conn struct {
	client  *sshclient.Client
	release func()
	src     *model.Source
	host    string
	sudo    bool
	scope   *scope // file sources only
	kind    kindCache
}

var _ connector.Connector = (*Conn)(nil)

func (c *Conn) cfg(key string) string { return connector.ConfigString(c.src.Config, key) }

// Browser implements connector.Connector.
func (c *Conn) Browser() connector.Browser {
	if c.src.Kind == model.SourceFile {
		return &browser{c: c}
	}
	return nil
}

// Close implements connector.Connector. The shared SSH connection closes with its last user.
func (c *Conn) Close() error {
	c.release()
	return nil
}

// run executes script on the host (under sudo when enabled) and turns well-known failures
// into readable errors.
func (c *Conn) run(ctx context.Context, script string) (*sshclient.Result, error) {
	res, err := c.client.Run(ctx, script, c.sudo)
	return res, explain(err, c.sudo)
}

// explain rewrites common remote failures.
func explain(err error, sudo bool) error {
	var ee *sshclient.ExitError
	if !errors.As(err, &ee) {
		return err
	}
	msg := strings.ToLower(ee.Stderr)
	switch {
	case sudo && (strings.Contains(msg, "a password is required") || strings.Contains(msg, "a terminal is required")):
		return fmt.Errorf("sudo needs a password: allow the user to run commands with NOPASSWD in sudoers, or turn off Use sudo (%w)", err)
	case sudo && strings.Contains(msg, "requiretty"):
		return fmt.Errorf("sudo requires a tty: remove `Defaults requiretty` for this user (%w)", err)
	case ee.Code == 127 || strings.Contains(msg, "command not found"):
		return fmt.Errorf("a required command is missing on the host (%w)", err)
	case strings.Contains(msg, "permission denied"):
		hint := "turn on Use sudo or add the user to the right group (adm, systemd-journal, docker)"
		if sudo {
			hint = "even with sudo"
		}
		return fmt.Errorf("permission denied, %s (%w)", hint, err)
	}
	return err
}

// Check implements connector.Checker.
func (c *Conn) Check(ctx context.Context) model.Status {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	now := time.Now()
	st := func(h model.Health, msg string) model.Status {
		return model.Status{Health: h, Message: msg, CheckedAt: &now}
	}
	var script string
	switch c.src.Kind {
	case model.SourceFile:
		script = c.scope.checkScript()
	case model.SourceJournald:
		if u := c.cfg("unit"); u != "" {
			script = "command -v journalctl >/dev/null || { echo 'journalctl not found'; exit 2; }; systemctl is-active -- " + shellutil.Quote(u) + " || true"
		} else {
			script = "command -v journalctl >/dev/null && echo active || { echo 'journalctl not found'; exit 2; }"
		}
	case model.SourceDocker:
		script = "docker inspect -f '{{.State.Status}}' -- " + shellutil.Quote(c.cfg("container"))
	case model.SourceContainerd:
		id, state, err := c.resolveCRI(ctx)
		if err != nil {
			return st(model.HealthDown, err.Error())
		}
		if state != "CONTAINER_RUNNING" {
			return st(model.HealthDegraded, fmt.Sprintf("container %s is %s", short(id), strings.ToLower(strings.TrimPrefix(state, "CONTAINER_"))))
		}
		return st(model.HealthOK, "container "+short(id)+" is running")
	}
	res, err := c.run(ctx, script)
	if err != nil {
		msg := err.Error()
		if res != nil && len(res.Stdout) > 0 {
			msg = strings.TrimSpace(string(res.Stdout))
		}
		return st(model.HealthDown, msg)
	}
	out := strings.TrimSpace(string(res.Stdout))
	switch c.src.Kind {
	case model.SourceFile:
		return st(model.HealthOK, out)
	case model.SourceJournald:
		if out == "active" {
			return st(model.HealthOK, "active")
		}
		return st(model.HealthDegraded, "unit is "+out)
	case model.SourceDocker:
		if out == "running" {
			return st(model.HealthOK, "container is running")
		}
		return st(model.HealthDegraded, "container is "+out)
	}
	return st(model.HealthOK, out)
}

func short(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

// isFatal reports errors that retrying will not fix; they are returned to the hub.
func isFatal(err error) bool {
	var ve *connector.ValidationError
	var hk *sshclient.HostKeyError
	if errors.As(err, &ve) || errors.As(err, &hk) || errors.Is(err, connector.ErrNotFound) {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "unable to authenticate") || strings.Contains(msg, "no SSH credentials") ||
		strings.Contains(msg, "parse private key") || strings.Contains(msg, "sudo needs a password") ||
		strings.Contains(msg, "required command is missing")
}
