// Package agent implements avalok-agent: enrollment, the outbound WebSocket session to the hub
// (internal/agentproto), dispatch of hub requests to local sources and cluster-mode
// Kubernetes access.
package agent

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/avalokhq/avalok/internal/agent/sources"
	"github.com/avalokhq/avalok/internal/agentproto"
	"github.com/avalokhq/avalok/internal/model"
)

const (
	ModeVM      = "vm"
	ModeCluster = "cluster"
)

// Config is the agent's local configuration (agent.yaml).
type Config struct {
	// Server is the Avalok public URL (https://avalok.example.com).
	Server string `yaml:"server"`
	// Token is the one-time enrollment token; only used while the agent is not enrolled.
	Token string `yaml:"token,omitempty"`
	// Name shown in the UI; defaults to the hostname.
	Name string `yaml:"name,omitempty"`
	// Mode is vm (default) or cluster.
	Mode   string            `yaml:"mode,omitempty"`
	Labels map[string]string `yaml:"labels,omitempty"`
	// StateDir holds state.json (agent id and secret).
	StateDir string `yaml:"state_dir,omitempty"`
	// StateSecret, in cluster mode, stores the state in this Kubernetes Secret instead of a file.
	StateSecret string    `yaml:"state_secret,omitempty"`
	TLS         TLSConfig `yaml:"tls,omitempty"`
	// Proxy: "" uses HTTPS_PROXY/NO_PROXY from the environment, "none" connects directly,
	// anything else is a proxy URL.
	Proxy string `yaml:"proxy,omitempty"`
	// CloudFacts probes the AWS/Azure/GCP metadata services at startup (default true).
	CloudFacts *bool `yaml:"cloud_facts,omitempty"`
	// CloudTags also reports instance tags as tag:<Key> facts (default true).
	CloudTags *bool `yaml:"cloud_tags,omitempty"`
	// LogLevel: debug, info (default), warn, error.
	LogLevel string           `yaml:"log_level,omitempty"`
	Allow    sources.Allow    `yaml:"allow"`
	Sources  []DeclaredSource `yaml:"sources,omitempty"`

	// Path is where the config was loaded from ("" when no file was found).
	Path string `yaml:"-"`
}

// TLSConfig customises the connection to the server.
type TLSConfig struct {
	CAFile             string `yaml:"ca_file,omitempty"`
	InsecureSkipVerify bool   `yaml:"insecure_skip_verify,omitempty"`
}

// DeclaredSource is a source declared in agent.yaml and registered in the catalog on connect.
type DeclaredSource struct {
	Name    string            `yaml:"name"`
	Kind    string            `yaml:"kind"`
	Service string            `yaml:"service,omitempty"`
	Config  map[string]any    `yaml:"config"`
	Labels  map[string]string `yaml:"labels,omitempty"`
}

// Overrides are command-line flags; they win over the file and the environment.
type Overrides struct {
	Server      string
	Token       string
	Name        string
	Mode        string
	StateDir    string
	StateSecret string
	Labels      map[string]string
	AllowFiles  []string
}

// DefaultConfigPath is the OS-specific config location.
func DefaultConfigPath() string {
	if runtime.GOOS == "windows" {
		return filepath.Join(programData(), "Avalok", "agent.yaml")
	}
	return "/etc/avalok-agent/agent.yaml"
}

// DefaultStateDir is the OS-specific state directory.
func DefaultStateDir() string {
	if runtime.GOOS == "windows" {
		return filepath.Join(programData(), "Avalok", "state")
	}
	return "/var/lib/avalok-agent"
}

func programData() string {
	if p := os.Getenv("ProgramData"); p != "" {
		return p
	}
	return `C:\ProgramData`
}

// LoadConfig reads the config file, then applies AVALOK_AGENT_* environment variables and the
// overrides, then defaults. A missing file is fine unless explicit is set (the user passed
// --config), so cluster-mode agents can be configured purely through the environment.
func LoadConfig(path string, explicit bool, ov Overrides) (*Config, error) {
	if path == "" {
		path = DefaultConfigPath()
	}
	cfg := &Config{}
	b, err := os.ReadFile(path)
	switch {
	case err == nil:
		dec := yaml.NewDecoder(bytes.NewReader(b))
		dec.KnownFields(true)
		if err := dec.Decode(cfg); err != nil && !errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		cfg.Path = path
	case errors.Is(err, fs.ErrNotExist) && !explicit:
	default:
		return nil, fmt.Errorf("reading config: %w", err)
	}
	if err := cfg.applyEnv(); err != nil {
		return nil, err
	}
	cfg.apply(ov)
	cfg.defaults()
	return cfg, nil
}

func (c *Config) applyEnv() error {
	str := map[string]*string{
		"SERVER":       &c.Server,
		"TOKEN":        &c.Token,
		"NAME":         &c.Name,
		"MODE":         &c.Mode,
		"STATE_DIR":    &c.StateDir,
		"STATE_SECRET": &c.StateSecret,
		"PROXY":        &c.Proxy,
		"LOG_LEVEL":    &c.LogLevel,
		"TLS_CA_FILE":  &c.TLS.CAFile,
	}
	for k, p := range str {
		if v, ok := os.LookupEnv("AVALOK_AGENT_" + k); ok {
			*p = v
		}
	}
	boolean := map[string]**bool{"CLOUD_FACTS": &c.CloudFacts, "CLOUD_TAGS": &c.CloudTags}
	for k, p := range boolean {
		if v, ok := os.LookupEnv("AVALOK_AGENT_" + k); ok {
			b, err := strconv.ParseBool(v)
			if err != nil {
				return fmt.Errorf("AVALOK_AGENT_%s: %w", k, err)
			}
			*p = &b
		}
	}
	if v, ok := os.LookupEnv("AVALOK_AGENT_TLS_INSECURE_SKIP_VERIFY"); ok {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("AVALOK_AGENT_TLS_INSECURE_SKIP_VERIFY: %w", err)
		}
		c.TLS.InsecureSkipVerify = b
	}
	if v, ok := os.LookupEnv("AVALOK_AGENT_LABELS"); ok {
		l, err := ParseLabels(v)
		if err != nil {
			return fmt.Errorf("AVALOK_AGENT_LABELS: %w", err)
		}
		c.Labels = model.Labels(c.Labels).Merge(l)
	}
	if v, ok := os.LookupEnv("AVALOK_AGENT_ALLOW_FILES"); ok {
		c.Allow.Files = splitList(v)
	}
	return nil
}

func (c *Config) apply(ov Overrides) {
	set := func(dst *string, v string) {
		if v != "" {
			*dst = v
		}
	}
	set(&c.Server, ov.Server)
	set(&c.Token, ov.Token)
	set(&c.Name, ov.Name)
	set(&c.Mode, ov.Mode)
	set(&c.StateDir, ov.StateDir)
	set(&c.StateSecret, ov.StateSecret)
	if len(ov.Labels) > 0 {
		c.Labels = model.Labels(c.Labels).Merge(ov.Labels)
	}
	if len(ov.AllowFiles) > 0 {
		c.Allow.Files = ov.AllowFiles
	}
}

func (c *Config) defaults() {
	c.Server = strings.TrimRight(strings.TrimSpace(c.Server), "/")
	c.Mode = strings.ToLower(strings.TrimSpace(c.Mode))
	if c.Mode == "" {
		c.Mode = ModeVM
	}
	if c.Name == "" {
		c.Name = Hostname()
	}
	if c.StateDir == "" {
		c.StateDir = DefaultStateDir()
	}
	if c.Labels == nil {
		c.Labels = map[string]string{}
	}
	c.Allow.Normalize()
}

// Validate checks the config. requireServer is false for commands that do not connect.
func (c *Config) Validate(requireServer bool) error {
	var errs []string
	if c.Server == "" {
		if requireServer {
			errs = append(errs, "server is required (the Avalok URL, e.g. https://avalok.example.com)")
		}
	} else if u, err := url.Parse(c.Server); err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		errs = append(errs, fmt.Sprintf("server %q must be an https:// URL", c.Server))
	}
	if c.Mode != ModeVM && c.Mode != ModeCluster {
		errs = append(errs, fmt.Sprintf("mode %q must be vm or cluster", c.Mode))
	}
	if c.StateSecret != "" && c.Mode != ModeCluster {
		errs = append(errs, "state_secret is only supported in cluster mode")
	}
	if c.Proxy != "" && c.Proxy != "none" {
		if u, err := url.Parse(c.Proxy); err != nil || u.Host == "" {
			errs = append(errs, fmt.Sprintf("proxy %q must be a URL or \"none\"", c.Proxy))
		}
	}
	if c.TLS.CAFile != "" {
		if _, err := os.Stat(c.TLS.CAFile); err != nil {
			errs = append(errs, fmt.Sprintf("tls.ca_file: %v", err))
		}
	}
	switch strings.ToLower(c.LogLevel) {
	case "", "debug", "info", "warn", "warning", "error":
	default:
		errs = append(errs, fmt.Sprintf("log_level %q must be debug, info, warn or error", c.LogLevel))
	}
	if err := c.Allow.Validate(); err != nil {
		errs = append(errs, err.Error())
	}
	seen := map[string]bool{}
	for i, s := range c.Sources {
		switch {
		case s.Name == "":
			errs = append(errs, fmt.Sprintf("sources[%d]: name is required", i))
		case seen[s.Name]:
			errs = append(errs, fmt.Sprintf("sources[%d]: duplicate name %q", i, s.Name))
		}
		seen[s.Name] = true
		if !validKind(s.Kind) {
			errs = append(errs, fmt.Sprintf("sources[%d] (%s): unknown kind %q", i, s.Name, s.Kind))
		}
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

func validKind(k string) bool {
	for _, v := range model.AllSourceKinds {
		if string(v) == k {
			return true
		}
	}
	return false
}

// Declared converts the declared sources for Hello/TypeSources.
func (c *Config) Declared() []agentproto.DeclaredSource {
	out := make([]agentproto.DeclaredSource, 0, len(c.Sources))
	for _, s := range c.Sources {
		cfg := s.Config
		if cfg == nil {
			cfg = map[string]any{}
		}
		out = append(out, agentproto.DeclaredSource{
			Name: s.Name, Kind: s.Kind, Service: s.Service, Config: cfg, Labels: s.Labels,
		})
	}
	return out
}

// ClusterMode reports whether the agent serves Kubernetes workloads.
func (c *Config) ClusterMode() bool { return c.Mode == ModeCluster }

// FlagBool reads an optional bool with a default.
func flagBool(p *bool, def bool) bool {
	if p == nil {
		return def
	}
	return *p
}

// ParseLabels parses "k=v,k2=v2".
func ParseLabels(s string) (map[string]string, error) {
	out := map[string]string{}
	for _, kv := range splitList(s) {
		k, v, ok := strings.Cut(kv, "=")
		k = strings.TrimSpace(k)
		if !ok || k == "" {
			return nil, fmt.Errorf("label %q must be key=value", kv)
		}
		out[k] = strings.TrimSpace(v)
	}
	return out, nil
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == '\n' }) {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// Hostname returns the short host name.
func Hostname() string {
	h, err := os.Hostname()
	if err != nil || h == "" {
		return "unknown"
	}
	return h
}

// AllowedSummary is the sorted Hello.Allowed list.
func (c *Config) AllowedSummary() []string {
	s := c.Allow.Summary(c.ClusterMode())
	sort.Strings(s)
	return s
}
