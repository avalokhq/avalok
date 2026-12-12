// Package winrm is the agentless connector for Windows hosts reached over WinRM. It tails
// text log files (by polling), IIS site logs and Windows event log channels, and browses,
// reads and searches files with PowerShell on the host.
//
// One WinRM client is shared per Avalok connection (keyed by ID and UpdatedAt); every tail,
// read or search runs in its own WinRM shell, bounded by max_shells. Deleting the shell on
// cancel terminates the remote powershell.exe.
package winrm

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/avalokhq/avalok/internal/connector"
	"github.com/avalokhq/avalok/internal/connector/hostcmd"
	"github.com/avalokhq/avalok/internal/model"
	"github.com/avalokhq/avalok/internal/shellutil"
	"github.com/avalokhq/avalok/internal/winrmclient"
)

func init() { connector.Register(&Factory{}) }

// Factory builds WinRM connectors.
type Factory struct{}

var _ connector.Factory = (*Factory)(nil)

var pool hostcmd.Pool[*winrmclient.Client]

// Kind implements connector.Factory.
func (*Factory) Kind() model.ConnectionKind { return model.ConnWinRM }

var connectionFields = []connector.Field{
	{Key: "host", Label: "Host", Type: connector.FieldText, Required: true, Placeholder: "web-01.corp.example.com",
		Help: "Hostname or IP address of the Windows server, as reachable from the Avalok hub pods. With HTTPS, use the name on the WinRM certificate."},
	{Key: "https", Label: "Use HTTPS", Type: connector.FieldBool, Default: true,
		Help: "Recommended. Connects to the WinRM HTTPS listener (port 5986). Over plain HTTP (5985) Avalok still encrypts the traffic with NTLM, but Basic auth would send the password in clear text."},
	{Key: "port", Label: "Port", Type: connector.FieldNumber, Placeholder: "5986",
		Help: "Leave empty for the default: 5986 with HTTPS, 5985 without."},
	{Key: "username", Label: "Username", Type: connector.FieldText, Required: true, Placeholder: `CORP\avalok or avalok@corp.example.com`,
		Help: "Account Avalok logs in as. For domain accounts use DOMAIN\\user or user@domain. A dedicated account in the Remote Management Users and Event Log Readers groups is recommended."},
	{Key: "password", Label: "Password", Type: connector.FieldPassword, Required: true, Secret: true,
		Help: "Password of the account. It is encrypted at rest and never shown again."},
	{Key: "auth", Label: "Authentication", Type: connector.FieldSelect, Default: winrmclient.AuthNTLM,
		Help: "How Avalok signs in to WinRM.",
		Options: []connector.Option{
			{Value: winrmclient.AuthNTLM, Label: "NTLM", Help: "Works for local and domain accounts. Recommended."},
			{Value: winrmclient.AuthBasic, Label: "Basic", Help: "Local accounts only, and only over HTTPS. Must be enabled on the server (winrm set winrm/config/service/auth @{Basic=\"true\"})."},
		}},
	{Key: "max_shells", Label: "Max concurrent shells", Type: connector.FieldNumber, Advanced: true, Default: 10,
		Help: "How many tails, reads and searches may run at once on this server. Keep it below the server's MaxShellsPerUser (30 by default)."},
	{Key: "insecure_skip_verify", Label: "Skip TLS certificate verification", Type: connector.FieldBool, Advanced: true,
		ShowIf: map[string][]string{"https": {"true"}},
		Help:   "Warning: accepts any certificate, so a network attacker could impersonate the server and capture the password. Only for self-signed lab certificates; prefer a certificate the hub trusts."},
}

var levelOptions = []connector.Option{
	{Value: "", Label: "All", Help: "Every event."},
	{Value: "critical", Label: "Critical"},
	{Value: "error", Label: "Error and above"},
	{Value: "warning", Label: "Warning and above"},
	{Value: "information", Label: "Information and above", Help: "Everything except verbose events."},
}

var sourceSchemas = []connector.SourceSchema{
	{Kind: model.SourceFile, DisplayName: "Log files", Browsable: true,
		Description: "Tails a text log file (or the newest file in a folder or matching a wildcard) and lets you browse, read and search the files.",
		Fields: []connector.Field{
			{Key: "path", Label: "Path", Type: connector.FieldText, Required: true, Placeholder: `C:\ProgramData\MyApp\logs\app.log`,
				Help: `Absolute path of a file (C:\app\logs\app.log), a folder (C:\app\logs) or a wildcard in the file name (C:\app\logs\*.log). For folders and wildcards Avalok follows the most recently written file and switches when a newer one appears.`},
		}},
	{Kind: model.SourceIIS, DisplayName: "IIS site logs", Browsable: true,
		Description: "Follows the W3C access log of an IIS site, switching to the new file when IIS rolls over, and lets you browse older logs.",
		Fields: []connector.Field{
			{Key: "site", Label: "Site", Type: connector.FieldText, Required: true, Placeholder: "Default Web Site",
				Help: "Site name as shown in IIS Manager, or its numeric site ID. Avalok finds the site's log folder (W3SVC<id>) automatically."},
		}},
	{Kind: model.SourceEventLog, DisplayName: "Windows event log",
		Description: "Follows a Windows event log channel such as Application, System or Microsoft-Windows-PowerShell/Operational.",
		Fields: []connector.Field{
			{Key: "channel", Label: "Channel", Type: connector.FieldText, Required: true, Default: "Application", Placeholder: "Application",
				Help: "Event log name as shown by `Get-WinEvent -ListLog *`. Reading Security needs the account in Event Log Readers."},
			{Key: "provider", Label: "Provider", Type: connector.FieldText, Placeholder: "Application Error",
				Help: "Only events from this provider (event source). Leave empty for all."},
			{Key: "level", Label: "Minimum level", Type: connector.FieldSelect, Options: levelOptions,
				Help: "Only events at this level or more severe."},
		}},
}

// Schema implements connector.Factory.
func (*Factory) Schema() connector.KindSchema {
	return connector.KindSchema{
		Kind:        model.ConnWinRM,
		DisplayName: "Windows host (WinRM)",
		Description: "Agentless access to a Windows server over WinRM: log files, IIS sites and the Windows event log. Prefer the Avalok agent when you can install it.",
		Category:    "host",
		DocsPath:    "/docs/sources/winrm/",
		Fields:      connectionFields,
		Sources:     sourceSchemas,
	}
}

var hostRe = regexp.MustCompile(`^[A-Za-z0-9._:\[\]-]+$`)

// ValidateConnection implements connector.Factory.
func (f *Factory) ValidateConnection(conn *model.Connection) error {
	if err := connector.RequireFields(connectionFields, conn.Config, conn.Secret, conn.SecretKeys); err != nil {
		return err
	}
	cfg := conn.Config
	var pairs []string
	if h := connector.ConfigString(cfg, "host"); !hostRe.MatchString(strings.TrimSpace(h)) {
		pairs = append(pairs, "host", "Enter only a hostname or IP address (no http:// or path)")
	}
	if p := connector.ConfigInt(cfg, "port", 0); p < 0 || p > 65535 {
		pairs = append(pairs, "port", "Port must be between 1 and 65535")
	}
	switch a := authOf(cfg); a {
	case winrmclient.AuthNTLM:
	case winrmclient.AuthBasic:
		if !useHTTPS(cfg) {
			pairs = append(pairs, "auth", "Basic authentication sends the password in clear text over HTTP: turn on HTTPS or use NTLM")
		}
	default:
		pairs = append(pairs, "auth", "Choose NTLM or Basic")
	}
	if n := connector.ConfigInt(cfg, "max_shells", 10); n < 1 || n > 30 {
		pairs = append(pairs, "max_shells", "Must be between 1 and 30")
	}
	return connector.Invalid(pairs...)
}

func authOf(cfg map[string]any) string {
	if a := connector.ConfigString(cfg, "auth"); a != "" {
		return a
	}
	return winrmclient.AuthNTLM
}

// useHTTPS defaults to true when the key is absent.
func useHTTPS(cfg map[string]any) bool {
	if _, ok := cfg["https"]; !ok {
		return true
	}
	return connector.ConfigBool(cfg, "https")
}

var levels = map[string]bool{"": true, "critical": true, "error": true, "warning": true, "information": true}

// ValidateSource implements connector.Factory.
func (f *Factory) ValidateSource(src *model.Source) error {
	schema, ok := f.Schema().SchemaFor(src.Kind)
	if !ok {
		return connector.Invalid("kind", fmt.Sprintf("WinRM connections support file, iis and eventlog sources, not %q", src.Kind))
	}
	if err := connector.RequireFields(schema.Fields, src.Config, nil, nil); err != nil {
		return err
	}
	cfg := src.Config
	switch src.Kind {
	case model.SourceFile:
		if _, err := newScope(connector.ConfigString(cfg, "path")); err != nil {
			return connector.Invalid("path", err.Error())
		}
	case model.SourceIIS:
		return connector.Invalid("site", singleLine(connector.ConfigString(cfg, "site")))
	case model.SourceEventLog:
		return connector.Invalid(
			"channel", singleLine(connector.ConfigString(cfg, "channel")),
			"provider", singleLine(connector.ConfigString(cfg, "provider")),
			"level", map[bool]string{false: "Unknown level"}[levels[connector.ConfigString(cfg, "level")]],
		)
	}
	return nil
}

func singleLine(v string) string {
	if strings.ContainsAny(v, "\r\n\x00") {
		return "Must be a single line"
	}
	return ""
}

func clientConfig(conn *model.Connection) winrmclient.Config {
	cfg := conn.Config
	return winrmclient.Config{
		Host:          strings.TrimSpace(connector.ConfigString(cfg, "host")),
		Port:          connector.ConfigInt(cfg, "port", 0),
		HTTPS:         useHTTPS(cfg),
		Insecure:      useHTTPS(cfg) && connector.ConfigBool(cfg, "insecure_skip_verify"),
		User:          connector.ConfigString(cfg, "username"),
		Password:      conn.Secret["password"],
		Auth:          authOf(cfg),
		MaxConcurrent: connector.ConfigInt(cfg, "max_shells", 10),
	}
}

// New implements connector.Factory.
func (f *Factory) New(src connector.Source) (connector.Connector, error) {
	if src.Connection == nil || src.Source == nil {
		return nil, errors.New("winrm: connection and source are required")
	}
	if err := f.ValidateSource(src.Source); err != nil {
		return nil, err
	}
	conn := src.Connection
	client, release, err := pool.Get(hostcmd.ConnKey(conn.ID, conn.UpdatedAt), func() (*winrmclient.Client, error) {
		return winrmclient.New(clientConfig(conn)), nil
	})
	if err != nil {
		return nil, err
	}
	c := &Conn{client: client, release: release, src: src.Source}
	if src.Source.Kind == model.SourceFile {
		c.scope, _ = newScope(connector.ConfigString(src.Source.Config, "path"))
	}
	return c, nil
}

// Conn is the connector for one source on one Windows host.
type Conn struct {
	client  *winrmclient.Client
	release func()
	src     *model.Source
	scope   *scope // file sources; IIS sources get theirs from resolveIIS

	mu    sync.Mutex
	isDir bool // positive answers cached
	iis   *iisSite
	iisAt time.Time
}

var _ connector.Connector = (*Conn)(nil)

func (c *Conn) cfg(key string) string { return connector.ConfigString(c.src.Config, key) }

// Browser implements connector.Connector.
func (c *Conn) Browser() connector.Browser {
	switch c.src.Kind {
	case model.SourceFile, model.SourceIIS:
		return &browser{c: c}
	}
	return nil
}

// Close implements connector.Connector.
func (c *Conn) Close() error {
	c.release()
	return nil
}

// Exit codes used by our scripts.
const (
	exitNotFound = 3
	exitDenied   = 4
)

// run executes a script and maps well-known failures.
func (c *Conn) run(ctx context.Context, script string) (*winrmclient.Result, error) {
	res, err := c.client.Run(ctx, script)
	return res, explain(err)
}

func explain(err error) error {
	var ee *winrmclient.ExitError
	if !errors.As(err, &ee) {
		return err
	}
	msg := strings.ToLower(ee.Message)
	switch {
	case ee.Code == exitNotFound:
		return fmt.Errorf("%w: %s", connector.ErrNotFound, ee.Message)
	case ee.Code == exitDenied, strings.Contains(msg, "access is denied"), strings.Contains(msg, "is denied"), strings.Contains(msg, "unauthorized"):
		return fmt.Errorf("access denied: give the account read access (for event logs: the Event Log Readers group) (%s)", ee.Message)
	}
	return err
}

// ps quotes a value as a PowerShell single-quoted string literal.
func ps(s string) string { return shellutil.PSQuote(s) }

// Check implements connector.Checker.
func (c *Conn) Check(ctx context.Context) model.Status {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	now := time.Now()
	st := func(h model.Health, msg string) model.Status {
		return model.Status{Health: h, Message: msg, CheckedAt: &now}
	}
	switch c.src.Kind {
	case model.SourceFile, model.SourceIIS:
		root, err := c.root(ctx)
		if err != nil {
			return st(model.HealthDown, err.Error())
		}
		script := "$P=" + ps(root.raw) + ";$F=" + ps(root.filter) + "\n" + checkFilesPS
		res, err := c.run(ctx, script)
		if err != nil {
			return st(model.HealthDown, err.Error())
		}
		out := strings.TrimSpace(res.Stdout)
		if strings.HasPrefix(out, "empty") {
			return st(model.HealthDegraded, "no log files yet in "+root.display())
		}
		if c.src.Kind == model.SourceIIS && c.iisState() != "" && !strings.EqualFold(c.iisState(), "started") {
			return st(model.HealthDegraded, "site is "+strings.ToLower(c.iisState())+"; "+out)
		}
		return st(model.HealthOK, out)
	case model.SourceEventLog:
		res, err := c.run(ctx, "$C="+ps(c.cfg("channel"))+"\n"+checkChannelPS)
		if err != nil {
			return st(model.HealthDown, err.Error())
		}
		out := strings.TrimSpace(res.Stdout)
		if strings.HasPrefix(out, "disabled") {
			return st(model.HealthDegraded, "channel is disabled")
		}
		return st(model.HealthOK, out)
	}
	return st(model.HealthUnknown, "")
}

// isFatal reports errors retrying will not fix.
func isFatal(err error) bool {
	var ve *connector.ValidationError
	if errors.As(err, &ve) {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "authentication failed") || strings.Contains(msg, "TLS certificate problem") ||
		strings.Contains(msg, "There is not an event log") || strings.HasPrefix(msg, "IIS site")
}
