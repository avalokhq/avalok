// Package winrmclient runs PowerShell scripts on Windows hosts over WinRM.
//
// Every script runs in its own WinRM shell; deleting the shell (on Close or ctx
// cancellation) terminates the remote powershell.exe, so cancelled tails never linger.
package winrmclient

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/masterzen/winrm"
	"github.com/masterzen/winrm/soap"
)

// Auth modes.
const (
	AuthNTLM  = "ntlm"
	AuthBasic = "basic"
)

// Config describes a WinRM endpoint.
type Config struct {
	Host     string
	Port     int // default 5986 with HTTPS, 5985 without
	HTTPS    bool
	Insecure bool // skip TLS verification
	User     string
	Password string
	Auth     string // ntlm (default) | basic

	// MaxConcurrent bounds concurrent shells (default 10; Windows allows 30 per user by
	// default).
	MaxConcurrent int
	// Wait is how long an operation waits for a free slot (default 20s).
	Wait time.Duration
}

func (c *Config) defaults() {
	if c.Port == 0 {
		if c.HTTPS {
			c.Port = 5986
		} else {
			c.Port = 5985
		}
	}
	if c.Auth == "" {
		c.Auth = AuthNTLM
	}
	if c.MaxConcurrent <= 0 {
		c.MaxConcurrent = 10
	}
	if c.Wait <= 0 {
		c.Wait = 20 * time.Second
	}
}

// Addr is host:port.
func (c Config) Addr() string { return net.JoinHostPort(c.Host, strconv.Itoa(c.Port)) }

// ErrBusy is returned when no slot frees up in time.
var ErrBusy = errors.New("all WinRM shells to this host are in use")

// ExitError is returned when a script exits non-zero. Message is the cleaned stderr.
type ExitError struct {
	Code    int
	Message string
}

func (e *ExitError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("powershell exited with status %d", e.Code)
	}
	return e.Message
}

// Client is safe for concurrent use.
type Client struct {
	cfg Config
	sem chan struct{}

	mu     sync.Mutex
	shared *winrm.Client // nil when each operation needs its own client (HTTP + NTLM)
}

// New returns a client; no network traffic happens until a script runs.
func New(cfg Config) *Client {
	cfg.defaults()
	return &Client{cfg: cfg, sem: make(chan struct{}, cfg.MaxConcurrent)}
}

// Config returns the effective configuration.
func (c *Client) Config() Config { return c.cfg }

// lockedTransport serializes requests of transports that are not safe for concurrent use
// (the NTLM message encryption used over plain HTTP keeps per-session sequence numbers).
type lockedTransport struct {
	mu    sync.Mutex
	inner winrm.Transporter
}

func (l *lockedTransport) Transport(ep *winrm.Endpoint) error { return l.inner.Transport(ep) }
func (l *lockedTransport) Post(c *winrm.Client, m *soap.SoapMessage) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.inner.Post(c, m)
}

func (c *Client) build() (*winrm.Client, error) {
	ep := winrm.NewEndpoint(c.cfg.Host, c.cfg.Port, c.cfg.HTTPS, c.cfg.Insecure, nil, nil, nil, 60*time.Second)
	params := winrm.NewParameters("PT20S", "en-US", 153600)
	switch {
	case c.cfg.Auth == AuthBasic:
	case c.cfg.HTTPS:
		params.TransportDecorator = func() winrm.Transporter { return &winrm.ClientNTLM{} }
	default:
		params.TransportDecorator = func() winrm.Transporter {
			enc, err := winrm.NewEncryption("ntlm")
			if err != nil {
				return &winrm.ClientNTLM{}
			}
			return &lockedTransport{inner: enc}
		}
	}
	cl, err := winrm.NewClientWithParameters(ep, c.cfg.User, c.cfg.Password, params)
	if err != nil {
		return nil, fmt.Errorf("winrm client for %s: %w", c.cfg.Addr(), err)
	}
	return cl, nil
}

func (c *Client) client() (*winrm.Client, error) {
	if c.cfg.Auth == AuthNTLM && !c.cfg.HTTPS {
		return c.build()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.shared == nil {
		cl, err := c.build()
		if err != nil {
			return nil, err
		}
		c.shared = cl
	}
	return c.shared, nil
}

func (c *Client) acquire(ctx context.Context) (func(), error) {
	select {
	case c.sem <- struct{}{}:
	default:
		t := time.NewTimer(c.cfg.Wait)
		defer t.Stop()
		select {
		case c.sem <- struct{}{}:
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-t.C:
			return nil, fmt.Errorf("%w (%d busy on %s): close some streams and retry", ErrBusy, c.cfg.MaxConcurrent, c.cfg.Host)
		}
	}
	var once sync.Once
	return func() { once.Do(func() { <-c.sem }) }, nil
}

// Close releases resources. Running processes are closed by their own Close.
func (c *Client) Close() error {
	c.mu.Lock()
	c.shared = nil
	c.mu.Unlock()
	return nil
}

// Prelude is prepended to every script: stop on errors, UTF-8 output without BOM.
const prelude = "$ErrorActionPreference='Stop';$ProgressPreference='SilentlyContinue';" +
	"try{[Console]::OutputEncoding=New-Object Text.UTF8Encoding $false}catch{};"

func wrapScript(script string) string {
	return prelude + "try{\n" + script + "\n}catch{[Console]::Error.WriteLine($_.Exception.Message);exit 1}"
}

func encode(script string) string {
	u := utf16.Encode([]rune(script))
	b := make([]byte, len(u)*2)
	for i, v := range u {
		b[2*i] = byte(v)
		b[2*i+1] = byte(v >> 8)
	}
	return base64.StdEncoding.EncodeToString(b)
}

const psExe = "powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -EncodedCommand "

// maxCmdLine keeps the command under cmd.exe's 8191 character limit.
const maxCmdLine = 8000

// commandLine returns the command and, for long scripts, the stdin payload that carries it.
func commandLine(script string) (cmd string, stdin string) {
	full := wrapScript(script)
	cmd = psExe + encode(full)
	if len(cmd) <= maxCmdLine {
		return cmd, ""
	}
	boot := "$s=[Text.Encoding]::UTF8.GetString([Convert]::FromBase64String([Console]::In.ReadToEnd().Trim()));Invoke-Expression $s"
	return psExe + encode(boot), base64.StdEncoding.EncodeToString([]byte(full)) + "\r\n"
}

// Process is a running script.
type Process struct {
	// Stdout delivers the script's stdout. It returns an error after Close.
	Stdout io.Reader

	pr      *io.PipeReader
	pw      *io.PipeWriter
	cmd     *winrm.Command
	shell   *winrm.Shell
	release func()
	stop    func() bool
	once    sync.Once
	done    chan struct{}
	stderr  limitedBuffer
}

// Start runs script and streams its stdout. Stderr is captured (first 64 KB) for Err.
// The remote process is terminated when ctx ends or Close is called.
func (c *Client) Start(ctx context.Context, script string) (*Process, error) {
	release, err := c.acquire(ctx)
	if err != nil {
		return nil, err
	}
	cl, err := c.client()
	if err != nil {
		release()
		return nil, err
	}
	shell, err := createShell(ctx, cl)
	if err != nil {
		release()
		return nil, err
	}
	line, input := commandLine(script)
	cmd, err := shell.ExecuteWithContext(context.WithoutCancel(ctx), line)
	if err != nil {
		go shell.Close()
		release()
		return nil, classify(fmt.Errorf("winrm execute: %w", err))
	}
	pr, pw := io.Pipe()
	p := &Process{Stdout: pr, pr: pr, pw: pw, cmd: cmd, shell: shell, release: release, done: make(chan struct{})}
	p.stderr.max = 64 << 10
	if input != "" {
		go func() {
			_, _ = cmd.Stdin.Write([]byte(input))
			_ = cmd.Stdin.Close()
		}()
	}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, _ = io.Copy(&p.stderr, cmd.Stderr)
	}()
	go func() {
		defer wg.Done()
		_, err := io.Copy(pw, cmd.Stdout)
		if err != nil {
			pw.CloseWithError(err)
		}
		// Keep draining so the library's receive loop never blocks after Close.
		_, _ = io.Copy(io.Discard, cmd.Stdout)
	}()
	go func() {
		wg.Wait()
		cmd.Wait()
		if code := cmd.ExitCode(); code != 0 {
			pw.CloseWithError(&ExitError{Code: code, Message: CleanStderr(p.stderr.String())})
		} else {
			pw.Close()
		}
		close(p.done)
	}()
	p.stop = context.AfterFunc(ctx, func() { p.Close() })
	return p, nil
}

// createShell opens a WinRM shell, giving up when ctx ends.
func createShell(ctx context.Context, cl *winrm.Client) (*winrm.Shell, error) {
	type res struct {
		s   *winrm.Shell
		err error
	}
	ch := make(chan res, 1)
	go func() {
		s, err := cl.CreateShell()
		ch <- res{s, err}
	}()
	select {
	case r := <-ch:
		if r.err != nil {
			return nil, classify(fmt.Errorf("winrm create shell: %w", r.err))
		}
		return r.s, nil
	case <-ctx.Done():
		go func() {
			if r := <-ch; r.s != nil {
				r.s.Close()
			}
		}()
		return nil, ctx.Err()
	}
}

// Done is closed when the script has exited.
func (p *Process) Done() <-chan struct{} { return p.done }

// Stderr returns the captured (cleaned) stderr so far.
func (p *Process) Stderr() string { return CleanStderr(p.stderr.String()) }

// Close terminates the remote process and releases the slot. Safe to call repeatedly.
func (p *Process) Close() error {
	p.once.Do(func() {
		if p.stop != nil {
			p.stop()
		}
		p.pr.CloseWithError(errors.New("winrm: process closed"))
		go func() {
			_ = p.cmd.Close()
			_ = p.shell.Close()
		}()
		p.release()
	})
	return nil
}

// Result is the output of Run.
type Result struct {
	Stdout   string
	Stderr   string
	ExitCode int
}

// Run executes script and returns its output (stdout capped at 32 MB). A non-zero exit
// returns *ExitError together with the result.
func (c *Client) Run(ctx context.Context, script string) (*Result, error) {
	p, err := c.Start(ctx, script)
	if err != nil {
		return nil, err
	}
	defer p.Close()
	var out strings.Builder
	_, err = io.Copy(&out, io.LimitReader(p.Stdout, 32<<20))
	res := &Result{Stdout: strings.TrimPrefix(out.String(), "\ufeff"), Stderr: p.Stderr()}
	if ctx.Err() != nil {
		return res, ctx.Err()
	}
	var ee *ExitError
	if errors.As(err, &ee) {
		res.ExitCode = ee.Code
		return res, ee
	}
	if err != nil {
		return res, classify(err)
	}
	return res, nil
}

// classify turns common transport failures into readable errors.
func classify(err error) error {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "http error 401"), strings.Contains(msg, "401 Unauthorized"):
		return fmt.Errorf("authentication failed (HTTP 401): check the username, password and auth method: %w", err)
	case strings.Contains(msg, "x509:"), strings.Contains(msg, "certificate"):
		return fmt.Errorf("TLS certificate problem: %w", err)
	}
	return err
}

type limitedBuffer struct {
	mu  sync.Mutex
	b   []byte
	max int
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if room := l.max - len(l.b); room > 0 {
		if len(p) > room {
			l.b = append(l.b, p[:room]...)
		} else {
			l.b = append(l.b, p...)
		}
	}
	return len(p), nil
}

func (l *limitedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return string(l.b)
}

var (
	clixmlErr  = regexp.MustCompile(`(?s)<S S="Error">(.*?)</S>`)
	clixmlEsc  = regexp.MustCompile(`_x([0-9A-Fa-f]{4})_`)
	clixmlHead = "#< CLIXML"
)

// CleanStderr converts PowerShell's CLIXML error stream into plain text.
func CleanStderr(s string) string {
	s = strings.TrimPrefix(s, "\ufeff")
	if !strings.Contains(s, clixmlHead) {
		return strings.TrimSpace(s)
	}
	var b strings.Builder
	for _, m := range clixmlErr.FindAllStringSubmatch(s, -1) {
		b.WriteString(m[1])
	}
	out := clixmlEsc.ReplaceAllStringFunc(b.String(), func(x string) string {
		n, err := strconv.ParseUint(x[2:6], 16, 16)
		if err != nil {
			return x
		}
		return string(rune(n))
	})
	return strings.TrimSpace(html.UnescapeString(out))
}
