// Package sshclient is a small SSH client for running commands on log hosts.
//
// One Client holds one SSH connection (optionally through a jump host) and multiplexes
// commands over it as session channels, bounded by Config.MaxSessions. Every command runs
// under a watchdog so that the remote process group is killed as soon as the session's
// stdin closes; cancelling ctx or calling Process.Close therefore never leaves a stray
// `tail -F` or `grep` running on the host.
package sshclient

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/avalokhq/avalok/internal/shellutil"
)

// Config describes how to reach and authenticate to a host.
type Config struct {
	Host string
	Port int // default 22
	User string

	// PrivateKey (PEM/OpenSSH) and optional Passphrase, and/or Password.
	PrivateKey string
	Passphrase string
	Password   string

	// HostKeyFingerprint pins the server key ("SHA256:..."). Several comma separated
	// fingerprints are accepted to allow key rotation.
	HostKeyFingerprint string
	// InsecureIgnoreHostKey accepts any host key. Only for lab setups.
	InsecureIgnoreHostKey bool

	// JumpHost ("host" or "host:port") is an optional bastion; it uses the same credentials
	// unless JumpUser is set.
	JumpHost               string
	JumpUser               string
	JumpHostKeyFingerprint string

	// MaxSessions bounds concurrent commands on the connection (default 8; OpenSSH's
	// MaxSessions default is 10).
	MaxSessions int
	// SessionWait is how long a command waits for a free session before failing
	// (default 20s).
	SessionWait time.Duration
	// DialTimeout bounds TCP connect plus handshake (default 15s).
	DialTimeout time.Duration
	// KeepAlive is the interval between keepalive probes (default 30s).
	KeepAlive time.Duration
}

func (c *Config) defaults() {
	if c.Port == 0 {
		c.Port = 22
	}
	if c.MaxSessions <= 0 {
		c.MaxSessions = 8
	}
	if c.SessionWait <= 0 {
		c.SessionWait = 20 * time.Second
	}
	if c.DialTimeout <= 0 {
		c.DialTimeout = 15 * time.Second
	}
	if c.KeepAlive <= 0 {
		c.KeepAlive = 30 * time.Second
	}
}

// Addr is host:port of the target.
func (c Config) Addr() string {
	return net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
}

// Stages reached by Connect, in order.
const (
	StageAuthConfig    = "auth-config"
	StageJumpDial      = "jump-dial"
	StageJumpHandshake = "jump-handshake"
	StageDial          = "dial"
	StageHandshake     = "handshake"
	StageConnected     = "connected"
)

// ConnInfo describes the last Connect attempt. It is filled in up to the stage that was
// reached, even when Connect fails, and never contains secrets.
type ConnInfo struct {
	Stage              string
	User               string
	Addr               string
	RemoteAddr         string
	AuthMethods        []string
	ServerVersion      string
	HostKeyType        string
	HostKeyFingerprint string
	HostKeyVerified    bool // false when accepted because of InsecureIgnoreHostKey

	JumpAddr               string
	JumpHostKeyType        string
	JumpHostKeyFingerprint string
}

// HostKeyError is returned when the server's key is not the pinned one (or none is pinned).
type HostKeyError struct {
	Host        string
	KeyType     string
	Fingerprint string // what the server presented
	Expected    string // "" when no fingerprint was configured
}

func (e *HostKeyError) Error() string {
	if e.Expected == "" {
		return fmt.Sprintf("host key for %s is not pinned (server presented %s %s)", e.Host, e.KeyType, e.Fingerprint)
	}
	return fmt.Sprintf("host key mismatch for %s: server presented %s %s, expected %s", e.Host, e.KeyType, e.Fingerprint, e.Expected)
}

// ErrSessionsBusy is returned when no session slot frees up within Config.SessionWait.
var ErrSessionsBusy = errors.New("all SSH sessions to this host are in use")

// ExitError is returned by Run when the command exits non-zero.
type ExitError struct {
	Code   int
	Stderr string
}

func (e *ExitError) Error() string {
	msg := strings.TrimSpace(e.Stderr)
	if len(msg) > 500 {
		msg = msg[:500] + "..."
	}
	if msg == "" {
		return fmt.Sprintf("remote command exited with status %d", e.Code)
	}
	return fmt.Sprintf("remote command exited with status %d: %s", e.Code, msg)
}

// Client is safe for concurrent use. It connects lazily and reconnects after failures.
type Client struct {
	cfg Config
	sem chan struct{}

	dialMu sync.Mutex // serializes (re)connects

	mu     sync.Mutex
	conn   *ssh.Client
	jump   *ssh.Client
	info   ConnInfo
	closed bool
}

// New returns an unconnected client.
func New(cfg Config) *Client {
	cfg.defaults()
	return &Client{cfg: cfg, sem: make(chan struct{}, cfg.MaxSessions)}
}

// Config returns the effective configuration (with defaults applied).
func (c *Client) Config() Config { return c.cfg }

// Info returns details about the last Connect attempt.
func (c *Client) Info() ConnInfo {
	c.mu.Lock()
	defer c.mu.Unlock()
	info := c.info
	info.AuthMethods = append([]string(nil), c.info.AuthMethods...)
	return info
}

func (c *Client) setInfo(f func(*ConnInfo)) {
	c.mu.Lock()
	f(&c.info)
	c.mu.Unlock()
}

// Connect makes sure the client is connected, dialing when needed.
func (c *Client) Connect(ctx context.Context) error {
	_, err := c.client(ctx)
	return err
}

func (c *Client) current() *ssh.Client {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.conn
}

func (c *Client) client(ctx context.Context) (*ssh.Client, error) {
	if conn := c.current(); conn != nil {
		return conn, nil
	}
	c.dialMu.Lock()
	defer c.dialMu.Unlock()
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, errors.New("ssh: client closed")
	}
	if c.conn != nil {
		conn := c.conn
		c.mu.Unlock()
		return conn, nil
	}
	c.mu.Unlock()

	conn, jump, err := c.dial(ctx)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		conn.Close()
		if jump != nil {
			jump.Close()
		}
		return nil, errors.New("ssh: client closed")
	}
	c.conn, c.jump = conn, jump
	c.mu.Unlock()
	go c.keepAlive(conn)
	return conn, nil
}

func (c *Client) dial(ctx context.Context) (*ssh.Client, *ssh.Client, error) {
	ctx, cancel := context.WithTimeout(ctx, c.cfg.DialTimeout)
	defer cancel()

	addr := c.cfg.Addr()
	c.setInfo(func(i *ConnInfo) { *i = ConnInfo{Stage: StageAuthConfig, User: c.cfg.User, Addr: addr} })
	auth, names, err := c.authMethods()
	if err != nil {
		return nil, nil, err
	}
	c.setInfo(func(i *ConnInfo) { i.AuthMethods = names })

	var jump *ssh.Client
	var netConn net.Conn
	if c.cfg.JumpHost != "" {
		jumpAddr := c.cfg.JumpHost
		if _, _, err := net.SplitHostPort(jumpAddr); err != nil {
			jumpAddr = net.JoinHostPort(jumpAddr, "22")
		}
		jumpUser := c.cfg.JumpUser
		if jumpUser == "" {
			jumpUser = c.cfg.User
		}
		c.setInfo(func(i *ConnInfo) { i.Stage = StageJumpDial; i.JumpAddr = jumpAddr })
		var d net.Dialer
		jc, err := d.DialContext(ctx, "tcp", jumpAddr)
		if err != nil {
			return nil, nil, fmt.Errorf("connect to jump host %s: %w", jumpAddr, err)
		}
		c.setInfo(func(i *ConnInfo) { i.Stage = StageJumpHandshake })
		jcfg := &ssh.ClientConfig{
			User: jumpUser,
			Auth: auth,
			HostKeyCallback: c.hostKeyCallback(jumpAddr, c.cfg.JumpHostKeyFingerprint, func(t, fp string) {
				c.setInfo(func(i *ConnInfo) { i.JumpHostKeyType, i.JumpHostKeyFingerprint = t, fp })
			}),
			Timeout: c.cfg.DialTimeout,
		}
		sc, chans, reqs, err := handshake(ctx, jc, jumpAddr, jcfg)
		if err != nil {
			return nil, nil, fmt.Errorf("jump host %s: %w", jumpAddr, err)
		}
		jump = ssh.NewClient(sc, chans, reqs)
		c.setInfo(func(i *ConnInfo) { i.Stage = StageDial })
		netConn, err = jump.DialContext(ctx, "tcp", addr)
		if err != nil {
			jump.Close()
			return nil, nil, fmt.Errorf("connect to %s through jump host: %w", addr, err)
		}
	} else {
		c.setInfo(func(i *ConnInfo) { i.Stage = StageDial })
		var d net.Dialer
		netConn, err = d.DialContext(ctx, "tcp", addr)
		if err != nil {
			return nil, nil, fmt.Errorf("connect to %s: %w", addr, err)
		}
	}
	c.setInfo(func(i *ConnInfo) { i.Stage = StageHandshake; i.RemoteAddr = netConn.RemoteAddr().String() })

	cfg := &ssh.ClientConfig{
		User: c.cfg.User,
		Auth: auth,
		HostKeyCallback: c.hostKeyCallback(addr, c.cfg.HostKeyFingerprint, func(t, fp string) {
			c.setInfo(func(i *ConnInfo) { i.HostKeyType, i.HostKeyFingerprint = t, fp })
		}),
		Timeout: c.cfg.DialTimeout,
	}
	sc, chans, reqs, err := handshake(ctx, netConn, addr, cfg)
	if err != nil {
		if jump != nil {
			jump.Close()
		}
		return nil, nil, err
	}
	c.setInfo(func(i *ConnInfo) {
		i.Stage = StageConnected
		i.ServerVersion = string(sc.ServerVersion())
		i.HostKeyVerified = !c.cfg.InsecureIgnoreHostKey || matchFingerprint(c.cfg.HostKeyFingerprint, i.HostKeyFingerprint)
	})
	return ssh.NewClient(sc, chans, reqs), jump, nil
}

// handshake runs the SSH handshake, aborting it when ctx ends.
func handshake(ctx context.Context, nc net.Conn, addr string, cfg *ssh.ClientConfig) (ssh.Conn, <-chan ssh.NewChannel, <-chan *ssh.Request, error) {
	stop := context.AfterFunc(ctx, func() { _ = nc.SetDeadline(time.Now()) })
	defer stop()
	if dl, ok := ctx.Deadline(); ok {
		_ = nc.SetDeadline(dl)
	}
	sc, chans, reqs, err := ssh.NewClientConn(nc, addr, cfg)
	if err != nil {
		nc.Close()
		if ctx.Err() != nil && !isHostKeyErr(err) {
			return nil, nil, nil, fmt.Errorf("ssh handshake with %s: %w", addr, ctx.Err())
		}
		return nil, nil, nil, fmt.Errorf("ssh handshake with %s: %w", addr, err)
	}
	_ = nc.SetDeadline(time.Time{})
	return sc, chans, reqs, nil
}

func isHostKeyErr(err error) bool {
	var hk *HostKeyError
	return errors.As(err, &hk)
}

func (c *Client) hostKeyCallback(addr, pinned string, record func(keyType, fp string)) ssh.HostKeyCallback {
	return func(_ string, _ net.Addr, key ssh.PublicKey) error {
		fp := ssh.FingerprintSHA256(key)
		record(key.Type(), fp)
		if matchFingerprint(pinned, fp) {
			return nil
		}
		if c.cfg.InsecureIgnoreHostKey {
			return nil
		}
		return &HostKeyError{Host: addr, KeyType: key.Type(), Fingerprint: fp, Expected: strings.TrimSpace(pinned)}
	}
}

// NormalizeFingerprint canonicalizes "SHA256:abc=" / "abc" to "SHA256:abc".
func NormalizeFingerprint(fp string) string {
	fp = strings.TrimSpace(fp)
	if fp == "" {
		return ""
	}
	if i := strings.IndexByte(fp, ':'); i >= 0 && strings.EqualFold(fp[:i], "sha256") {
		fp = fp[i+1:]
	}
	return "SHA256:" + strings.TrimRight(fp, "=")
}

func matchFingerprint(pinned, actual string) bool {
	actual = NormalizeFingerprint(actual)
	for _, p := range strings.FieldsFunc(pinned, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' }) {
		if NormalizeFingerprint(p) == actual && actual != "" {
			return true
		}
	}
	return false
}

func (c *Client) authMethods() ([]ssh.AuthMethod, []string, error) {
	var methods []ssh.AuthMethod
	var names []string
	if c.cfg.PrivateKey != "" {
		var signer ssh.Signer
		var err error
		if c.cfg.Passphrase != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase([]byte(c.cfg.PrivateKey), []byte(c.cfg.Passphrase))
		} else {
			signer, err = ssh.ParsePrivateKey([]byte(c.cfg.PrivateKey))
		}
		if err != nil {
			var missing *ssh.PassphraseMissingError
			if errors.As(err, &missing) {
				return nil, nil, errors.New("the private key is encrypted: set its passphrase")
			}
			return nil, nil, fmt.Errorf("parse private key: %w", err)
		}
		methods = append(methods, ssh.PublicKeys(signer))
		names = append(names, "private key ("+signer.PublicKey().Type()+")")
	}
	if c.cfg.Password != "" {
		pw := c.cfg.Password
		methods = append(methods, ssh.Password(pw),
			ssh.KeyboardInteractive(func(_, _ string, questions []string, _ []bool) ([]string, error) {
				answers := make([]string, len(questions))
				for i := range answers {
					answers[i] = pw
				}
				return answers, nil
			}))
		names = append(names, "password")
	}
	if len(methods) == 0 {
		return nil, nil, errors.New("no SSH credentials: set a private key or a password")
	}
	return methods, names, nil
}

func (c *Client) keepAlive(conn *ssh.Client) {
	t := time.NewTicker(c.cfg.KeepAlive)
	defer t.Stop()
	done := make(chan struct{})
	go func() {
		_ = conn.Wait()
		close(done)
	}()
	for {
		select {
		case <-done:
			c.drop(conn)
			return
		case <-t.C:
			res := make(chan error, 1)
			go func() {
				_, _, err := conn.SendRequest("keepalive@openssh.com", true, nil)
				res <- err
			}()
			var err error
			select {
			case err = <-res:
			case <-time.After(15 * time.Second):
				err = errors.New("keepalive timeout")
			case <-done:
				c.drop(conn)
				return
			}
			if err != nil {
				c.drop(conn)
				return
			}
		}
	}
}

// drop forgets conn (if it is still current) and closes it so the next call reconnects.
func (c *Client) drop(conn *ssh.Client) {
	c.mu.Lock()
	var jump *ssh.Client
	if c.conn == conn {
		c.conn = nil
		jump, c.jump = c.jump, nil
	}
	c.mu.Unlock()
	conn.Close()
	if jump != nil {
		jump.Close()
	}
}

// Close closes the connection. Running processes are terminated.
func (c *Client) Close() error {
	c.mu.Lock()
	c.closed = true
	conn, jump := c.conn, c.jump
	c.conn, c.jump = nil, nil
	c.mu.Unlock()
	var err error
	if conn != nil {
		err = conn.Close()
	}
	if jump != nil {
		jump.Close()
	}
	return err
}

func (c *Client) acquire(ctx context.Context) (func(), error) {
	select {
	case c.sem <- struct{}{}:
	default:
		t := time.NewTimer(c.cfg.SessionWait)
		defer t.Stop()
		select {
		case c.sem <- struct{}{}:
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-t.C:
			return nil, fmt.Errorf("%w (%d of %d busy on %s): close some streams or raise the session limit", ErrSessionsBusy, c.cfg.MaxSessions, c.cfg.MaxSessions, c.cfg.Host)
		}
	}
	var once sync.Once
	return func() { once.Do(func() { <-c.sem }) }, nil
}

func (c *Client) newSession(ctx context.Context) (*ssh.Session, error) {
	for attempt := 0; ; attempt++ {
		conn, err := c.client(ctx)
		if err != nil {
			return nil, err
		}
		sess, err := conn.NewSession()
		if err == nil {
			return sess, nil
		}
		var open *ssh.OpenChannelError
		if errors.As(err, &open) {
			return nil, fmt.Errorf("the SSH server refused a new session (%s); lower the session limit or raise MaxSessions in sshd_config", open.Message)
		}
		// The connection is dead; reconnect once.
		c.drop(conn)
		if attempt >= 1 {
			return nil, fmt.Errorf("open ssh session: %w", err)
		}
	}
}

// Wrap returns the remote command line for script: a POSIX sh watchdog that kills the whole
// process group when stdin reaches EOF (session closed), optionally under `sudo -n`.
func Wrap(script string, sudo bool) string {
	w := "exec 3<&0 </dev/null\n" +
		"(read -r x <&3; kill -TERM 0) >/dev/null 2>&1 &\n" +
		"w=$!\n" +
		"exec 3<&-\n" +
		"(\n" + script + "\n)\n" +
		"s=$?\n" +
		"kill $w 2>/dev/null\n" +
		"exit $s"
	cmd := "sh -c " + shellutil.Quote(w)
	if sudo {
		cmd = "sudo -n " + cmd
	}
	return cmd
}

// Process is a running remote command.
type Process struct {
	Stdout io.Reader
	Stderr io.Reader

	sess    *ssh.Session
	stdin   io.WriteCloser
	release func()
	stop    func() bool
	once    sync.Once
	waitErr error
	waited  chan struct{}
}

// Start runs script (a POSIX sh snippet) and returns its output streams. The process is
// terminated when ctx ends or Close is called. Callers must call Close.
func (c *Client) Start(ctx context.Context, script string, sudo bool) (*Process, error) {
	release, err := c.acquire(ctx)
	if err != nil {
		return nil, err
	}
	sess, err := c.newSession(ctx)
	if err != nil {
		release()
		return nil, err
	}
	stdin, err := sess.StdinPipe()
	if err != nil {
		sess.Close()
		release()
		return nil, err
	}
	stdout, err := sess.StdoutPipe()
	if err != nil {
		sess.Close()
		release()
		return nil, err
	}
	stderr, err := sess.StderrPipe()
	if err != nil {
		sess.Close()
		release()
		return nil, err
	}
	if err := sess.Start(Wrap(script, sudo)); err != nil {
		sess.Close()
		release()
		return nil, fmt.Errorf("ssh exec: %w", err)
	}
	p := &Process{Stdout: stdout, Stderr: stderr, sess: sess, stdin: stdin, release: release, waited: make(chan struct{})}
	go func() {
		p.waitErr = sess.Wait()
		close(p.waited)
	}()
	p.stop = context.AfterFunc(ctx, func() { p.Close() })
	return p, nil
}

// Wait waits for the remote command to exit. A non-zero exit yields *ssh.ExitError.
func (p *Process) Wait() error {
	<-p.waited
	return p.waitErr
}

// Done is closed when the remote command has exited or the session is gone.
func (p *Process) Done() <-chan struct{} { return p.waited }

// Close terminates the remote command (the watchdog kills its process group when stdin
// closes) and releases the session slot. It is safe to call more than once.
func (p *Process) Close() error {
	p.once.Do(func() {
		if p.stop != nil {
			p.stop()
		}
		p.stdin.Close() // EOF -> watchdog kills the process group
		_ = p.sess.Signal(ssh.SIGTERM)
		p.sess.Close()
		p.release()
	})
	return nil
}

// Result is the output of Run.
type Result struct {
	Stdout   []byte
	Stderr   []byte
	ExitCode int
}

// DefaultMaxOutput caps Run's captured stdout.
const DefaultMaxOutput = 32 << 20

// Run executes script and captures its output (stdout capped at DefaultMaxOutput). A
// non-zero exit returns *ExitError together with the result.
func (c *Client) Run(ctx context.Context, script string, sudo bool) (*Result, error) {
	return c.RunLimit(ctx, script, sudo, DefaultMaxOutput)
}

// RunLimit is Run with a custom stdout cap; output beyond it is discarded and the command
// is terminated.
func (c *Client) RunLimit(ctx context.Context, script string, sudo bool, maxOut int64) (*Result, error) {
	p, err := c.Start(ctx, script, sudo)
	if err != nil {
		return nil, err
	}
	defer p.Close()
	var out, errb bytes.Buffer
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, _ = io.Copy(&errb, io.LimitReader(p.Stderr, 1<<20))
		_, _ = io.Copy(io.Discard, p.Stderr)
	}()
	_, _ = io.Copy(&out, io.LimitReader(p.Stdout, maxOut))
	truncated := false
	if int64(out.Len()) >= maxOut {
		truncated = true
		p.Close()
	}
	wg.Wait()
	werr := p.Wait()
	res := &Result{Stdout: out.Bytes(), Stderr: errb.Bytes()}
	if ctx.Err() != nil {
		return res, ctx.Err()
	}
	if truncated {
		return res, nil
	}
	if werr != nil {
		var ee *ssh.ExitError
		if errors.As(werr, &ee) {
			res.ExitCode = ee.ExitStatus()
			return res, &ExitError{Code: res.ExitCode, Stderr: string(res.Stderr)}
		}
		return res, fmt.Errorf("ssh: %w", werr)
	}
	return res, nil
}
