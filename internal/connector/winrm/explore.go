package winrm

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/avalokhq/avalok/internal/connector"
	"github.com/avalokhq/avalok/internal/model"
	"github.com/avalokhq/avalok/internal/winrmclient"
)

// Test implements connector.ConnectionTester using the settings as entered.
func (f *Factory) Test(ctx context.Context, conn *model.Connection) []connector.TestStep {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	cfg := clientConfig(conn)
	client := winrmclient.New(cfg)
	defer client.Close()
	cfg = client.Config() // with defaults (port)
	var steps []connector.TestStep
	add := func(s connector.TestStep) { steps = append(steps, s) }

	tcp := "TCP connection to " + cfg.Addr()
	d := net.Dialer{Timeout: 10 * time.Second}
	nc, err := d.DialContext(ctx, "tcp", cfg.Addr())
	if err != nil {
		listener := "HTTPS listener (port 5986): create one with `winrm quickconfig -transport:https` and a server certificate"
		if !cfg.HTTPS {
			listener = "HTTP listener (port 5985): run `winrm quickconfig` on the server"
		}
		add(connector.TestStep{Name: tcp, Message: err.Error(),
			Hint: "Check the host and port, the Windows Firewall rule for WinRM, and that WinRM has an " + listener + "."})
		return steps
	}
	add(connector.TestStep{Name: tcp, OK: true, Message: "reachable"})

	if cfg.HTTPS {
		step := tlsStep(ctx, nc, cfg)
		add(step)
		if !step.OK {
			return steps
		}
	} else {
		nc.Close()
		add(connector.TestStep{Name: "Transport", OK: true, Warning: true, Message: "plain HTTP; messages are encrypted by NTLM",
			Hint: "Prefer the HTTPS listener (5986) so the connection is protected by TLS."})
	}

	res, err := client.Run(ctx, testPS)
	auth := "Authentication as " + cfg.User
	if err != nil {
		msg := err.Error()
		hint := "Check the WinRM service on the server (`winrm enumerate winrm/config/listener`)."
		switch {
		case strings.Contains(msg, "authentication failed"):
			hint = "Check the username (DOMAIN\\user for domain accounts) and password. The account must be an administrator or in Remote Management Users. For Basic auth, Basic must be enabled on the server and only local accounts work."
		case strings.Contains(msg, "Access is denied"), strings.Contains(msg, "access is denied"):
			hint = "The account signed in but may not use WinRM: add it to Remote Management Users (or allow it with `Set-PSSessionConfiguration Microsoft.PowerShell -ShowSecurityDescriptorUI`)."
		}
		add(connector.TestStep{Name: auth, Message: msg, Hint: hint})
		return steps
	}
	facts := map[string]string{}
	var logs []string
	for _, line := range strings.Split(res.Stdout, "\n") {
		k, v, _ := strings.Cut(strings.TrimRight(line, "\r"), " ")
		if k == "log" {
			logs = append(logs, v)
			continue
		}
		facts[k] = v
	}
	add(connector.TestStep{Name: auth, OK: true, Message: fmt.Sprintf("signed in as %s on %s", facts["user"], facts["host"])})

	psv := facts["ps"]
	major, _ := strconv.Atoi(strings.SplitN(psv, ".", 2)[0])
	if major < 3 {
		add(connector.TestStep{Name: "PowerShell", Message: "version " + psv, Hint: "Avalok needs Windows PowerShell 3.0 or newer (5.1 recommended)."})
	} else {
		add(connector.TestStep{Name: "PowerShell", OK: true, Message: "version " + psv})
	}

	switch {
	case facts["webadmin"] == "1":
		add(connector.TestStep{Name: "IIS WebAdministration module", OK: true, Message: "available"})
	case facts["iis"] == "1":
		add(connector.TestStep{Name: "IIS WebAdministration module", OK: true, Warning: true, Message: "IIS is installed but the module is missing",
			Hint: "Install the IIS Management Scripts and Tools feature (Install-WindowsFeature Web-Scripting-Tools). Without it Avalok reads applicationHost.config, or you can enter numeric site IDs."})
	default:
		add(connector.TestStep{Name: "IIS WebAdministration module", OK: true, Warning: true, Message: "IIS is not installed on this server",
			Hint: "Only needed for IIS sources."})
	}

	for _, l := range logs {
		name, rest, _ := strings.Cut(l, " ")
		if strings.HasPrefix(rest, "ok") {
			add(connector.TestStep{Name: name + " event log", OK: true, Message: "readable"})
			continue
		}
		add(connector.TestStep{Name: name + " event log", OK: true, Warning: true, Message: strings.TrimSpace(strings.TrimPrefix(rest, "denied")),
			Hint: "Add the account to the Event Log Readers group to read this channel."})
	}
	if facts["admin"] != "1" {
		add(connector.TestStep{Name: "Privileges", OK: true, Message: "not an administrator (recommended)",
			Hint: "Grant read access to the log folders you need; IIS log folders are readable by administrators only by default."})
	}
	return steps
}

func tlsStep(ctx context.Context, nc net.Conn, cfg winrmclient.Config) connector.TestStep {
	defer nc.Close()
	name := "TLS certificate"
	tc := tls.Client(nc, &tls.Config{ServerName: cfg.Host, InsecureSkipVerify: true, MinVersion: tls.VersionTLS12})
	hctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := tc.HandshakeContext(hctx); err != nil {
		return connector.TestStep{Name: name, Message: err.Error(),
			Hint: "The port did not complete a TLS handshake. Is it the HTTPS listener (5986)? For the HTTP listener turn HTTPS off."}
	}
	certs := tc.ConnectionState().PeerCertificates
	if len(certs) == 0 {
		return connector.TestStep{Name: name, Message: "server sent no certificate"}
	}
	leaf := certs[0]
	inter := x509.NewCertPool()
	for _, c := range certs[1:] {
		inter.AddCert(c)
	}
	desc := fmt.Sprintf("%s, issued by %s, expires %s", leaf.Subject.CommonName, leaf.Issuer.CommonName, leaf.NotAfter.Format("2006-01-02"))
	_, verr := leaf.Verify(x509.VerifyOptions{DNSName: cfg.Host, Intermediates: inter})
	switch {
	case verr == nil:
		return connector.TestStep{Name: name, OK: true, Message: desc}
	case cfg.Insecure:
		return connector.TestStep{Name: name, OK: true, Warning: true, Message: desc + " (not trusted: " + verr.Error() + ")",
			Hint: "Verification is skipped. Use a certificate from a CA the hub trusts, with the host name in it, then turn Skip TLS certificate verification off."}
	}
	return connector.TestStep{Name: name, Message: desc + ": " + verr.Error(),
		Hint: "Use a certificate issued for this host name by a CA the hub trusts (connect with the name on the certificate). For a lab with a self-signed certificate, turn on Skip TLS certificate verification."}
}

const maxExploreItems = 500

const exploreRootPS = "$Site=''\n" + iisSitesPS + `
if (Test-Path -LiteralPath ([Environment]::ExpandEnvironmentVariables('%SystemDrive%\inetpub\logs\LogFiles'))) { [Console]::Out.WriteLine('X') }
` + exploreLogsPS

// Explore implements connector.Explorer. Path "" lists event log channels with records,
// IIS sites and the IIS log folder; a Windows path lists that folder.
func (f *Factory) Explore(ctx context.Context, conn *model.Connection, p string) ([]connector.ExploreItem, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	client := winrmclient.New(clientConfig(conn))
	defer client.Close()
	run := func(ctx context.Context, script string) (*winrmclient.Result, error) {
		res, err := client.Run(ctx, script)
		return res, explain(err)
	}
	if p != "" {
		return exploreDir(ctx, run, conn.ID, p)
	}
	res, err := run(ctx, exploreRootPS)
	if err != nil {
		return nil, err
	}
	var items []connector.ExploreItem
	var sysLogs string
	hasLogs := false
	for _, line := range strings.Split(res.Stdout, "\n") {
		line = strings.TrimRight(line, "\r")
		switch {
		case strings.HasPrefix(line, "S|"):
			f := strings.SplitN(line, "|", 5)
			if len(f) != 5 {
				continue
			}
			id, state, name, dir := f[1], f[2], f[3], f[4]
			st := &model.Status{Health: model.HealthUnknown}
			if state != "" {
				st.Message = strings.ToLower(state)
				st.Health = model.HealthDegraded
				if strings.EqualFold(state, "started") {
					st.Health = model.HealthOK
				}
			}
			items = append(items, connector.ExploreItem{
				Name: name, Path: "iis:" + id, Type: "iis-site", Leaf: true, Status: st,
				Labels: model.Labels{"site_id": id, "log_dir": joinPath(strings.TrimRight(dir, `\`), "W3SVC"+id)},
				Suggested: &model.Source{Name: name, Kind: model.SourceIIS, ConnectionID: conn.ID,
					Config: map[string]any{"site": name}},
			})
		case strings.HasPrefix(line, "D "):
			sysLogs = line[2:]
		case line == "X":
			hasLogs = true
		case strings.HasPrefix(line, "L|"):
			f := strings.SplitN(line, "|", 4)
			if len(f) != 4 {
				continue
			}
			items = append(items, connector.ExploreItem{
				Name: f[3], Path: "eventlog:" + f[3], Type: "eventlog", Leaf: true,
				Labels: model.Labels{"records": f[1], "last_written": f[2]},
				Suggested: &model.Source{Name: f[3], Kind: model.SourceEventLog, ConnectionID: conn.ID,
					Config: map[string]any{"channel": f[3]}},
			})
		}
	}
	if hasLogs && sysLogs != "" {
		items = append(items, connector.ExploreItem{
			Name: sysLogs, Path: sysLogs, Type: "directory",
			Suggested: &model.Source{Name: "iis-logs", Kind: model.SourceFile, ConnectionID: conn.ID,
				Config: map[string]any{"path": sysLogs}},
		})
	}
	if len(items) > maxExploreItems {
		items = items[:maxExploreItems]
	}
	return items, nil
}

func exploreDir(ctx context.Context, run func(context.Context, string) (*winrmclient.Result, error), connID, p string) ([]connector.ExploreItem, error) {
	cp, err := cleanPath(p)
	if err != nil {
		return nil, connector.Invalid("path", err.Error())
	}
	res, err := run(ctx, "$P="+ps(cp)+"\n"+listPS)
	if err != nil {
		if errors.Is(err, connector.ErrNotFound) {
			return nil, connector.ErrNotFound
		}
		return nil, err
	}
	isDir := false
	var items []connector.ExploreItem
	for _, line := range strings.Split(res.Stdout, "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "K d" {
			isDir = true
			continue
		}
		f := strings.SplitN(line, "|", 4)
		if len(f) != 4 || (f[0] != "d" && f[0] != "f") {
			continue
		}
		dir := f[0] == "d"
		if !isDir && !strings.EqualFold(f[3], cp) {
			continue // p is a file: only itself
		}
		name := baseOf(f[3])
		if !dir && compressed(name) {
			continue
		}
		typ := "file"
		if dir {
			typ = "directory"
		}
		items = append(items, connector.ExploreItem{
			Name: name, Path: f[3], Type: typ, Leaf: !dir,
			Labels: model.Labels{"size": f[1]},
			Suggested: &model.Source{Name: stem(name), Kind: model.SourceFile, ConnectionID: connID,
				Config: map[string]any{"path": f[3]}},
		})
		if len(items) >= maxExploreItems {
			break
		}
	}
	return items, nil
}
