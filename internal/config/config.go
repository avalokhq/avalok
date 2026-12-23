// Package config loads Avalok's server configuration.
//
// Precedence (highest first): environment variables (AVALOK_*), the YAML file given by
// --config / AVALOK_CONFIG, then defaults. Every setting has an env var so containers never
// need a config file. Values ending in _FILE (e.g. AVALOK_DATABASE_PASSWORD_FILE) are read from
// that file, which is how Kubernetes/Docker secrets are mounted.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Role selects which components a process runs.
type Role string

const (
	RoleAll    Role = "all"    // api + hub + worker in one process (Docker/Podman, small clusters)
	RoleAPI    Role = "api"    // REST, UI, auth, WebSocket gateway
	RoleHub    Role = "hub"    // upstream connectors, ring buffers, agent gateway
	RoleWorker Role = "worker" // discovery, health checks, retention (leader-elected)
)

// Config is the full server configuration. The `env` tag is the variable suffix after AVALOK_.
type Config struct {
	Role Role `yaml:"role" env:"ROLE"`

	Server   ServerConfig   `yaml:"server"`
	Database DatabaseConfig `yaml:"database"`
	Broker   BrokerConfig   `yaml:"broker"`
	Secrets  SecretsConfig  `yaml:"secrets"`
	Auth     AuthConfig     `yaml:"auth"`
	Hub      HubConfig      `yaml:"hub"`
	Worker   WorkerConfig   `yaml:"worker"`
	Log      LogConfig      `yaml:"log"`
	Limits   LimitsConfig   `yaml:"limits"`
}

type ServerConfig struct {
	// Addr is the HTTP listen address for UI/API/WebSocket.
	Addr string `yaml:"addr" env:"SERVER_ADDR"`
	// InternalAddr serves /metrics, /livez, /readyz and hub-to-hub RPC. Never expose publicly.
	InternalAddr string `yaml:"internal_addr" env:"SERVER_INTERNAL_ADDR"`
	// PublicURL is the URL users open (https://avalok.example.com). Used for SSO redirects,
	// cookie security and agent enrollment commands. Required for SSO.
	PublicURL string `yaml:"public_url" env:"PUBLIC_URL"`
	// TLSCert/TLSKey enable TLS on Addr. Usually TLS terminates at the ingress instead.
	TLSCert string `yaml:"tls_cert" env:"SERVER_TLS_CERT"`
	TLSKey  string `yaml:"tls_key" env:"SERVER_TLS_KEY"`
	// TrustedProxies are CIDRs whose X-Forwarded-For is trusted for client IPs.
	TrustedProxies []string `yaml:"trusted_proxies" env:"SERVER_TRUSTED_PROXIES"`
	// ShutdownGrace is how long to drain WebSocket clients on SIGTERM.
	ShutdownGrace time.Duration `yaml:"shutdown_grace" env:"SERVER_SHUTDOWN_GRACE"`
}

type DatabaseConfig struct {
	// URL is a full postgres:// URL. When set, the discrete fields below are ignored.
	URL      string `yaml:"url" env:"DATABASE_URL"`
	Host     string `yaml:"host" env:"DATABASE_HOST"`
	Port     int    `yaml:"port" env:"DATABASE_PORT"`
	Name     string `yaml:"name" env:"DATABASE_NAME"`
	User     string `yaml:"user" env:"DATABASE_USER"`
	Password string `yaml:"password" env:"DATABASE_PASSWORD"`
	// SSLMode: disable | require | verify-ca | verify-full.
	SSLMode     string `yaml:"sslmode" env:"DATABASE_SSLMODE"`
	SSLRootCert string `yaml:"sslrootcert" env:"DATABASE_SSLROOTCERT"`
	MaxConns    int    `yaml:"max_conns" env:"DATABASE_MAX_CONNS"`
	// ConnectTimeout bounds how long startup waits for the database before failing with
	// a diagnostic message (the process keeps retrying with backoff within this window).
	ConnectTimeout time.Duration `yaml:"connect_timeout" env:"DATABASE_CONNECT_TIMEOUT"`
	// AutoMigrate runs migrations on startup (role all only). Helm uses a migrate Job instead.
	AutoMigrate bool `yaml:"auto_migrate" env:"DATABASE_AUTO_MIGRATE"`
}

type BrokerConfig struct {
	// Mode: memory (single process, default for role=all) | nats.
	Mode string `yaml:"mode" env:"BROKER_MODE"`
	// NATSURL e.g. nats://avalok-nats:4222.
	NATSURL string `yaml:"nats_url" env:"BROKER_NATS_URL"`
}

type SecretsConfig struct {
	// KEK is the base64 32-byte key-encryption key protecting stored credentials.
	// Generate: openssl rand -base64 32. Losing it makes stored credentials unreadable.
	KEK string `yaml:"kek" env:"SECRETS_KEK"`
	// PreviousKEKs allow decryption during rotation (comma-separated).
	PreviousKEKs []string `yaml:"previous_keks" env:"SECRETS_PREVIOUS_KEKS"`
}

type AuthConfig struct {
	// SessionTTL is the absolute session lifetime; IdleTimeout logs out inactive sessions.
	SessionTTL  time.Duration `yaml:"session_ttl" env:"AUTH_SESSION_TTL"`
	IdleTimeout time.Duration `yaml:"idle_timeout" env:"AUTH_IDLE_TIMEOUT"`
	// Local enables username/password sign-in: the built-in admin (username "admin") and the
	// local users admins create. On first start a random admin password is generated and
	// printed to the log unless BootstrapPassword is set. `avalok admin reset-password`
	// re-enables access in emergencies.
	Local             bool   `yaml:"local" env:"AUTH_LOCAL"`
	BootstrapPassword string `yaml:"bootstrap_password" env:"AUTH_BOOTSTRAP_PASSWORD"`
	// AdminGroups: IdP groups whose members become Avalok admins.
	AdminGroups []string `yaml:"admin_groups" env:"AUTH_ADMIN_GROUPS"`
	// AdminEmails: emails that become admins on SSO login (useful before groups are mapped).
	AdminEmails []string `yaml:"admin_emails" env:"AUTH_ADMIN_EMAILS"`
	// AuditorGroups: IdP groups whose members become auditors.
	AuditorGroups []string `yaml:"auditor_groups" env:"AUTH_AUDITOR_GROUPS"`
	// AutoCreateUsers creates users on first SSO login (JIT). With no team match they see nothing.
	AutoCreateUsers bool `yaml:"auto_create_users" env:"AUTH_AUTO_CREATE_USERS"`

	// Providers declared here are "managed": shown read-only in the UI.
	OIDC []OIDCProvider `yaml:"oidc"`
	SAML []SAMLProvider `yaml:"saml"`

	// Quick setup: one OIDC and/or one SAML provider from environment variables (ids "oidc"
	// and "saml"), for installs without a config file.
	Quick QuickSSO `yaml:"-"`
}

// QuickSSO is a single-provider shortcut configured purely through env.
type QuickSSO struct {
	OIDCIssuer       string `env:"AUTH_OIDC_ISSUER"`
	OIDCClientID     string `env:"AUTH_OIDC_CLIENT_ID"`
	OIDCClientSecret string `env:"AUTH_OIDC_CLIENT_SECRET"`
	OIDCDisplayName  string `env:"AUTH_OIDC_DISPLAY_NAME"`
	OIDCGroupsClaim  string `env:"AUTH_OIDC_GROUPS_CLAIM"`
	SAMLMetadataURL  string `env:"AUTH_SAML_METADATA_URL"`
	SAMLDisplayName  string `env:"AUTH_SAML_DISPLAY_NAME"`
	SAMLGroupsAttr   string `env:"AUTH_SAML_GROUPS_ATTRIBUTE"`
}

// AllOIDC returns configured OIDC providers including the env shortcut.
func (a AuthConfig) AllOIDC() []OIDCProvider {
	out := append([]OIDCProvider(nil), a.OIDC...)
	if q := a.Quick; q.OIDCIssuer != "" {
		out = append(out, OIDCProvider{ID: "oidc", DisplayName: q.OIDCDisplayName, Issuer: q.OIDCIssuer,
			ClientID: q.OIDCClientID, ClientSecret: q.OIDCClientSecret, GroupsClaim: q.OIDCGroupsClaim})
	}
	return out
}

// AllSAML returns configured SAML providers including the env shortcut.
func (a AuthConfig) AllSAML() []SAMLProvider {
	out := append([]SAMLProvider(nil), a.SAML...)
	if q := a.Quick; q.SAMLMetadataURL != "" {
		out = append(out, SAMLProvider{ID: "saml", DisplayName: q.SAMLDisplayName, MetadataURL: q.SAMLMetadataURL, GroupsAttr: q.SAMLGroupsAttr})
	}
	return out
}

type OIDCProvider struct {
	ID           string   `yaml:"id"`
	DisplayName  string   `yaml:"display_name"`
	Issuer       string   `yaml:"issuer"`
	ClientID     string   `yaml:"client_id"`
	ClientSecret string   `yaml:"client_secret"`
	Scopes       []string `yaml:"scopes"`
	GroupsClaim  string   `yaml:"groups_claim"`
	EmailClaim   string   `yaml:"email_claim"`
	// TrustEmail: treat emails from this IdP as verified even without email_verified (Entra ID).
	// Only turn on when users can't change their own email at the IdP.
	TrustEmail bool `yaml:"trust_email"`
}

type SAMLProvider struct {
	ID          string `yaml:"id"`
	DisplayName string `yaml:"display_name"`
	// MetadataURL or MetadataXML of the IdP.
	MetadataURL  string `yaml:"metadata_url"`
	MetadataXML  string `yaml:"metadata_xml"`
	EntityID     string `yaml:"entity_id"`
	GroupsAttr   string `yaml:"groups_attribute"`
	EmailAttr    string `yaml:"email_attribute"`
	NameAttr     string `yaml:"name_attribute"`
	SignRequests bool   `yaml:"sign_requests"`
	// TrustEmail: SAML has no email_verified; turn on only when users can't change their email.
	TrustEmail    bool   `yaml:"trust_email"`
	SPCertificate string `yaml:"sp_certificate"`
	SPPrivateKey  string `yaml:"sp_private_key"`
}

type HubConfig struct {
	// ID identifies this hub in membership; defaults to the hostname (pod name).
	ID string `yaml:"id" env:"HUB_ID"`
	// AdvertiseAddr is how other hubs reach this one's internal address (pod IP:port).
	AdvertiseAddr string `yaml:"advertise_addr" env:"HUB_ADVERTISE_ADDR"`
	// BufferLines/BufferBytes size each source's ring buffer for instant history.
	BufferLines int `yaml:"buffer_lines" env:"HUB_BUFFER_LINES"`
	BufferBytes int `yaml:"buffer_bytes" env:"HUB_BUFFER_BYTES"`
	// IdleTimeout stops an upstream after the last viewer leaves.
	IdleTimeout time.Duration `yaml:"idle_timeout" env:"HUB_IDLE_TIMEOUT"`
	// MaxUpstreams caps concurrent upstream tails per hub; beyond it new tails are refused.
	MaxUpstreams int `yaml:"max_upstreams" env:"HUB_MAX_UPSTREAMS"`
}

type WorkerConfig struct {
	HealthInterval    time.Duration `yaml:"health_interval" env:"WORKER_HEALTH_INTERVAL"`
	HealthConcurrency int           `yaml:"health_concurrency" env:"WORKER_HEALTH_CONCURRENCY"`
	DiscoveryInterval time.Duration `yaml:"discovery_interval" env:"WORKER_DISCOVERY_INTERVAL"`
	// MissingGrace: a source whose Kubernetes workload (or namespace) no longer exists is removed
	// once it has been missing this long, with its service if that is left empty.
	MissingGrace time.Duration `yaml:"missing_grace" env:"WORKER_MISSING_GRACE"`
	// AuditRetention deletes audit events older than this (0 keeps forever).
	AuditRetention time.Duration `yaml:"audit_retention" env:"WORKER_AUDIT_RETENTION"`
}

type LogConfig struct {
	Level  string `yaml:"level" env:"LOG_LEVEL"`   // debug | info | warn | error
	Format string `yaml:"format" env:"LOG_FORMAT"` // json | text
}

type LimitsConfig struct {
	// Per-user limits protect upstreams and the hub from one noisy client.
	StreamsPerUser     int `yaml:"streams_per_user" env:"LIMITS_STREAMS_PER_USER"`
	WebSocketsPerUser  int `yaml:"websockets_per_user" env:"LIMITS_WEBSOCKETS_PER_USER"`
	RequestsPerMinute  int `yaml:"requests_per_minute" env:"LIMITS_REQUESTS_PER_MINUTE"`
	MaxDownloadMB      int `yaml:"max_download_mb" env:"LIMITS_MAX_DOWNLOAD_MB"`
	SearchMaxObjectsMB int `yaml:"search_max_objects_mb" env:"LIMITS_SEARCH_MAX_MB"`
}

// Default returns the defaults; they target a single-node install that works out of the box.
func Default() Config {
	return Config{
		Role: RoleAll,
		Server: ServerConfig{
			Addr:          ":8080",
			InternalAddr:  ":9090",
			ShutdownGrace: 25 * time.Second,
		},
		Database: DatabaseConfig{
			Host:           "postgres",
			Port:           5432,
			Name:           "avalok",
			User:           "avalok",
			SSLMode:        "disable",
			MaxConns:       20,
			ConnectTimeout: 2 * time.Minute,
			AutoMigrate:    true,
		},
		Broker: BrokerConfig{Mode: "memory"},
		Auth: AuthConfig{
			SessionTTL:      12 * time.Hour,
			IdleTimeout:     2 * time.Hour,
			Local:           true,
			AutoCreateUsers: true,
		},
		Hub: HubConfig{
			BufferLines:  5000,
			BufferBytes:  5 << 20,
			IdleTimeout:  60 * time.Second,
			MaxUpstreams: 2000,
		},
		Worker: WorkerConfig{
			HealthInterval:    time.Minute,
			HealthConcurrency: 32,
			DiscoveryInterval: 30 * time.Second,
			MissingGrace:      5 * time.Minute,
			AuditRetention:    90 * 24 * time.Hour,
		},
		Log: LogConfig{Level: "info", Format: "json"},
		Limits: LimitsConfig{
			StreamsPerUser:     50,
			WebSocketsPerUser:  10,
			RequestsPerMinute:  600,
			MaxDownloadMB:      2048,
			SearchMaxObjectsMB: 512,
		},
	}
}

// Load reads the optional YAML file then applies AVALOK_* environment overrides.
func Load(path string) (*Config, error) {
	cfg := Default()
	if path == "" {
		path = os.Getenv("AVALOK_CONFIG")
	}
	if path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read config file %s: %w", path, err)
		}
		// ${VAR} references are expanded so secrets can stay in env vars / Kubernetes Secrets.
		// Bare $VAR is left alone because passwords and regexes legitimately contain "$".
		expanded := envRef.ReplaceAllStringFunc(string(b), func(m string) string {
			return os.Getenv(m[2 : len(m)-1])
		})
		if err := yaml.Unmarshal([]byte(expanded), &cfg); err != nil {
			return nil, fmt.Errorf("parse config file %s: %w", path, err)
		}
	}
	if err := applyEnv(reflect.ValueOf(&cfg).Elem()); err != nil {
		return nil, err
	}
	if cfg.Hub.ID == "" {
		cfg.Hub.ID, _ = os.Hostname()
	}
	for i := range cfg.Auth.SAML {
		p := &cfg.Auth.SAML[i]
		var err error
		if p.SPCertificate, err = pemOrFile(p.SPCertificate); err != nil {
			return nil, fmt.Errorf("saml provider %q sp_certificate: %w", p.ID, err)
		}
		if p.SPPrivateKey, err = pemOrFile(p.SPPrivateKey); err != nil {
			return nil, fmt.Errorf("saml provider %q sp_private_key: %w", p.ID, err)
		}
	}
	return &cfg, nil
}

// Validate returns every problem at once with a hint, so a misconfigured install fails
// with one readable message instead of several restarts.
func (c *Config) Validate() error {
	var errs []string
	add := func(format string, a ...any) { errs = append(errs, fmt.Sprintf(format, a...)) }

	switch c.Role {
	case RoleAll, RoleAPI, RoleHub, RoleWorker:
	default:
		add("AVALOK_ROLE=%q is invalid; use all, api, hub or worker", c.Role)
	}
	if c.Secrets.KEK == "" {
		add("AVALOK_SECRETS_KEK is not set; generate one with: openssl rand -base64 32")
	}
	if c.Database.URL == "" && c.Database.Host == "" {
		add("database is not configured; set AVALOK_DATABASE_URL or AVALOK_DATABASE_HOST")
	}
	if c.Broker.Mode == "nats" && c.Broker.NATSURL == "" {
		add("AVALOK_BROKER_MODE=nats needs AVALOK_BROKER_NATS_URL")
	}
	if c.Broker.Mode != "memory" && c.Broker.Mode != "nats" {
		add("AVALOK_BROKER_MODE=%q is invalid; use memory or nats", c.Broker.Mode)
	}
	if c.Role != RoleAll && c.Broker.Mode == "memory" {
		add("role %q runs in a multi-process deployment and needs AVALOK_BROKER_MODE=nats", c.Role)
	}
	if c.Server.PublicURL != "" {
		u, err := url.Parse(c.Server.PublicURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			add("AVALOK_PUBLIC_URL=%q must look like https://avalok.example.com", c.Server.PublicURL)
		}
	} else if len(c.Auth.AllOIDC())+len(c.Auth.AllSAML()) > 0 {
		add("SSO providers are configured but AVALOK_PUBLIC_URL is empty; SSO redirects need it")
	}
	if (c.Server.TLSCert == "") != (c.Server.TLSKey == "") {
		add("set both AVALOK_SERVER_TLS_CERT and AVALOK_SERVER_TLS_KEY, or neither")
	}
	for _, p := range c.Auth.AllOIDC() {
		if p.ID == "" || p.Issuer == "" || p.ClientID == "" {
			add("OIDC provider %q needs id, issuer and client_id", p.ID)
		}
	}
	for _, p := range c.Auth.AllSAML() {
		if p.ID == "" || (p.MetadataURL == "" && p.MetadataXML == "") {
			add("SAML provider %q needs id and metadata_url or metadata_xml", p.ID)
		}
	}
	if len(errs) == 0 {
		return nil
	}
	return errors.New("configuration problems:\n  - " + strings.Join(errs, "\n  - "))
}

// SecureCookies reports whether cookies must be Secure (public URL is https or TLS is on).
func (c *Config) SecureCookies() bool {
	return strings.HasPrefix(c.Server.PublicURL, "https://") || c.Server.TLSCert != ""
}

// DatabaseURL builds the connection URL from discrete fields when URL is empty.
func (c *Config) DatabaseURL() string {
	d := c.Database
	if d.URL != "" {
		return d.URL
	}
	u := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(d.User, d.Password),
		Host:   fmt.Sprintf("%s:%d", d.Host, d.Port),
		Path:   "/" + d.Name,
	}
	q := url.Values{}
	if d.SSLMode != "" {
		q.Set("sslmode", d.SSLMode)
	}
	if d.SSLRootCert != "" {
		q.Set("sslrootcert", d.SSLRootCert)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// RedactedDatabaseURL is safe to print in logs and diagnostics.
func (c *Config) RedactedDatabaseURL() string {
	u, err := url.Parse(c.DatabaseURL())
	if err != nil {
		return "<invalid database url>"
	}
	if u.User != nil {
		if _, ok := u.User.Password(); ok {
			u.User = url.UserPassword(u.User.Username(), "xxxxx")
		}
	}
	return u.String()
}

// RunsAPI etc. report which components the role includes.
func (c *Config) RunsAPI() bool    { return c.Role == RoleAll || c.Role == RoleAPI }
func (c *Config) RunsHub() bool    { return c.Role == RoleAll || c.Role == RoleHub }
func (c *Config) RunsWorker() bool { return c.Role == RoleAll || c.Role == RoleWorker }

// pemOrFile returns PEM text as-is, or reads it from a file path (Helm mounts SAML keys as files).
func pemOrFile(v string) (string, error) {
	if v == "" || strings.Contains(v, "-----BEGIN") {
		return v, nil
	}
	b, err := os.ReadFile(v)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

var envRef = regexp.MustCompile(`\$\{[A-Za-z_][A-Za-z0-9_]*\}`)

// applyEnv walks the struct and applies AVALOK_<env> and AVALOK_<env>_FILE overrides.
func applyEnv(v reflect.Value) error {
	t := v.Type()
	for i := 0; i < t.NumField(); i++ {
		f, fv := t.Field(i), v.Field(i)
		if f.Type.Kind() == reflect.Struct && f.Type != reflect.TypeOf(time.Duration(0)) {
			if err := applyEnv(fv); err != nil {
				return err
			}
			continue
		}
		key := f.Tag.Get("env")
		if key == "" {
			continue
		}
		name := "AVALOK_" + key
		raw, ok := os.LookupEnv(name)
		if fileName, fok := os.LookupEnv(name + "_FILE"); fok && fileName != "" {
			b, err := os.ReadFile(fileName)
			if err != nil {
				return fmt.Errorf("%s_FILE: %w", name, err)
			}
			raw, ok = strings.TrimRight(string(b), "\r\n"), true
		}
		if !ok {
			continue
		}
		if err := setField(fv, raw); err != nil {
			return fmt.Errorf("%s=%q: %w", name, raw, err)
		}
	}
	return nil
}

func setField(fv reflect.Value, raw string) error {
	switch fv.Kind() {
	case reflect.String:
		fv.SetString(raw)
	case reflect.Bool:
		b, err := strconv.ParseBool(raw)
		if err != nil {
			return errors.New("expected true or false")
		}
		fv.SetBool(b)
	case reflect.Int, reflect.Int64:
		if fv.Type() == reflect.TypeOf(time.Duration(0)) {
			d, err := time.ParseDuration(raw)
			if err != nil {
				return errors.New("expected a duration like 30s, 5m or 2h")
			}
			fv.SetInt(int64(d))
			return nil
		}
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return errors.New("expected a whole number")
		}
		fv.SetInt(n)
	case reflect.Slice:
		var parts []string
		for _, p := range strings.Split(raw, ",") {
			if p = strings.TrimSpace(p); p != "" {
				parts = append(parts, p)
			}
		}
		fv.Set(reflect.ValueOf(parts))
	default:
		return fmt.Errorf("unsupported field kind %s", fv.Kind())
	}
	return nil
}
