package agent

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/avalokhq/avalok/internal/agentproto"
	"github.com/avalokhq/avalok/internal/version"
)

func isWindows() bool { return runtime.GOOS == "windows" }

// newTransport builds the transport for talking to the hub: custom CA, optional
// insecure_skip_verify, and the proxy setting (HTTPS_PROXY from the environment by default).
func newTransport(cfg *Config) (*http.Transport, error) {
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: cfg.TLS.InsecureSkipVerify} //nolint:gosec // opt-in
	if cfg.TLS.CAFile != "" {
		pem, err := os.ReadFile(cfg.TLS.CAFile)
		if err != nil {
			return nil, fmt.Errorf("tls.ca_file: %w", err)
		}
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("tls.ca_file %s contains no PEM certificates", cfg.TLS.CAFile)
		}
		tlsCfg.RootCAs = pool
	}
	proxy := http.ProxyFromEnvironment
	switch p := strings.TrimSpace(cfg.Proxy); p {
	case "":
	case "none", "direct":
		proxy = nil
	default:
		u, err := url.Parse(p)
		if err != nil {
			return nil, fmt.Errorf("proxy: %w", err)
		}
		proxy = http.ProxyURL(u)
	}
	return &http.Transport{
		Proxy:                 proxy,
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSClientConfig:       tlsCfg,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		IdleConnTimeout:       90 * time.Second,
		MaxIdleConns:          4,
		ForceAttemptHTTP2:     false, // WebSocket upgrades need HTTP/1.1
	}, nil
}

func userAgent() string {
	return "avalok-agent/" + version.Version + " (" + runtime.GOOS + "/" + runtime.GOARCH + ")"
}

// EnrollError is a non-retryable enrollment failure (bad or used-up token).
type EnrollError struct {
	Status  int
	Message string
}

func (e *EnrollError) Error() string {
	return fmt.Sprintf("enrollment rejected (HTTP %d): %s", e.Status, e.Message)
}

// Enroll exchanges the enrollment token for the agent's identity.
func Enroll(ctx context.Context, cfg *Config, facts map[string]string) (*State, error) {
	if cfg.Token == "" {
		return nil, errors.New("not enrolled and no enrollment token: set token in the config or pass --token")
	}
	tr, err := newTransport(cfg)
	if err != nil {
		return nil, err
	}
	hc := &http.Client{Transport: tr, Timeout: 30 * time.Second}
	req := agentproto.EnrollRequest{
		Token:    cfg.Token,
		Name:     cfg.Name,
		Hostname: Hostname(),
		Mode:     cfg.Mode,
		OS:       runtime.GOOS,
		Arch:     runtime.GOARCH,
		Version:  version.Version,
		Labels:   cfg.Labels,
		Facts:    facts,
	}
	body, _ := json.Marshal(req)
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.Server+agentproto.EnrollPath, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	hreq.Header.Set("Content-Type", "application/json")
	hreq.Header.Set("User-Agent", userAgent())
	resp, err := hc.Do(hreq)
	if err != nil {
		return nil, explainNetErr(cfg, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(b))
		var e struct {
			Code    string `json:"code"`
			Detail  string `json:"detail"`
			Error   string `json:"error"`
			Message string `json:"message"`
		}
		if json.Unmarshal(b, &e) == nil {
			switch {
			case e.Detail != "":
				msg = e.Detail
			case e.Message != "":
				msg = e.Message
			case e.Error != "":
				msg = e.Error
			}
		}
		if e.Code != "revoked" && (resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden) {
			msg += " (the token is invalid, expired or used up; create a new one under Fleet > Agents)"
		}
		if resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != http.StatusTooManyRequests {
			return nil, &EnrollError{Status: resp.StatusCode, Message: msg}
		}
		return nil, fmt.Errorf("enrollment failed (HTTP %d): %s", resp.StatusCode, msg)
	}
	var er agentproto.EnrollResponse
	if err := json.Unmarshal(b, &er); err != nil || er.AgentID == "" || er.Secret == "" {
		return nil, fmt.Errorf("unexpected enrollment response from %s (is this an Avalok server?)", cfg.Server)
	}
	return &State{
		AgentID:    er.AgentID,
		Secret:     er.Secret,
		Server:     cfg.Server,
		Name:       cfg.Name,
		EnrolledAt: time.Now().UTC(),
	}, nil
}

// explainNetErr adds hints for common connectivity problems.
func explainNetErr(cfg *Config, err error) error {
	msg := err.Error()
	var hint string
	switch {
	case strings.Contains(msg, "x509"), strings.Contains(msg, "certificate"):
		hint = "the server certificate is not trusted; set tls.ca_file to your CA bundle"
	case strings.Contains(msg, "proxyconnect"):
		hint = "the proxy refused the connection; check HTTPS_PROXY / proxy in agent.yaml"
	case strings.Contains(msg, "no such host"):
		hint = "DNS cannot resolve the server; check the server URL"
	case strings.Contains(msg, "timeout"), strings.Contains(msg, "deadline"):
		hint = "the server did not answer; check firewalls/egress rules or set HTTPS_PROXY"
	case strings.Contains(msg, "connection refused"):
		hint = "nothing is listening at " + cfg.Server
	}
	if hint != "" {
		return fmt.Errorf("%w (%s)", err, hint)
	}
	return err
}
