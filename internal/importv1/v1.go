package importv1

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"
)

// The v1 types below mirror internal/workspace and internal/store from Avalok v1. They are
// decoded from a key-normalised generic tree (see normalizeKeys), so the same structs read
// avalok.yaml (snake_case), the v1 server's JSON (PascalCase) and its YAML export.

type v1Workspace struct {
	Name         string          `json:"name"`
	Description  string          `json:"description"`
	Services     []v1Service     `json:"services"`
	Environments []v1Environment `json:"environments"`
	// Settings (hierarchy, ssh_timeout) only affected the v1 UI and CLI; nothing to import.
	Settings map[string]any `json:"settings"`
}

type v1Service struct {
	Name         string         `json:"name"`
	Provider     string         `json:"provider"`
	FriendlyName string         `json:"friendly_name"`
	Description  string         `json:"description"`
	Resource     string         `json:"resource"`
	Config       map[string]any `json:"config"`
}

type v1Environment struct {
	Name    string     `json:"name"`
	Targets []v1Target `json:"targets"`
}

type v1Target struct {
	Name              string       `json:"name"`
	Type              string       `json:"type"`
	Host              string       `json:"host"`
	User              string       `json:"user"`
	Port              any          `json:"port"`
	KeyPath           string       `json:"key_path"`
	Password          string       `json:"password"`
	Passphrase        string       `json:"passphrase"`
	Sudo              flexBool     `json:"sudo"`
	UseHTTPS          flexBool     `json:"use_https"`
	Insecure          flexBool     `json:"insecure"`
	Context           string       `json:"context"`
	Namespace         string       `json:"namespace"`
	Kubeconfig        string       `json:"kubeconfig"`
	ProxyURL          string       `json:"proxy_url"`
	APIServerURL      string       `json:"api_server_url"`
	BearerToken       string       `json:"bearer_token"`
	CACert            string       `json:"ca_cert"`
	InsecureSkipTLS   flexBool     `json:"insecure_skip_tls"`
	KubeconfigContent string       `json:"kubeconfig_content"`
	CredentialProfile string       `json:"credential_profile"`
	ServiceNames      []string     `json:"service_names"`
	Services          []v1Override `json:"services"`
}

type v1Override struct {
	Name   string         `json:"name"`
	Config map[string]any `json:"config"`
}

// v1Credential is a v1 server credential profile referenced by targets' credential_profile.
type v1Credential struct {
	Name       string         `json:"name"`
	TargetType string         `json:"target_type"`
	Config     map[string]any `json:"config"`
}

// v1Resource is a v1 server resource (a Kubernetes API endpoint) referenced by services.
type v1Resource struct {
	Name   string         `json:"name"`
	Type   string         `json:"type"`
	Config map[string]any `json:"config"`
}

// v1StandaloneEnv and v1StandaloneService are the v1 server's workspace-less entities.
type v1StandaloneEnv struct {
	Name        string      `json:"name"`
	Description string      `json:"description"`
	Services    []v1Service `json:"services"`
	Targets     []v1Target  `json:"targets"`
}

type v1StandaloneService struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Provider    string         `json:"provider"`
	Config      map[string]any `json:"config"`
	Target      v1Target       `json:"target"`
}

// v1Bundle is a server-side dump: workspaces plus the credential profiles and resources they
// reference. Every key is optional.
type v1Bundle struct {
	Workspaces             []v1Workspace         `json:"workspaces"`
	Credentials            []v1Credential        `json:"credentials"`
	Resources              []v1Resource          `json:"resources"`
	StandaloneEnvironments []v1StandaloneEnv     `json:"standalone_environments"`
	StandaloneServices     []v1StandaloneService `json:"standalone_services"`
}

// document is everything decoded from one file.
type document struct {
	File        string
	Workspaces  []v1Workspace
	Credentials []v1Credential
	Resources   []v1Resource
}

// flexBool accepts true/false as well as "true"/"yes"/"1" strings, which hand-written YAML
// and older v1 JSON both contain.
type flexBool bool

func (b *flexBool) UnmarshalJSON(data []byte) error {
	s := strings.Trim(strings.TrimSpace(string(data)), `"`)
	switch strings.ToLower(s) {
	case "true", "yes", "y", "on", "1":
		*b = true
	case "false", "no", "n", "off", "0", "", "null":
		*b = false
	default:
		return fmt.Errorf("expected true or false, got %s", s)
	}
	return nil
}

var yamlLineRe = regexp.MustCompile(`line (\d+)`)

// decode detects the format of data and decodes it.
func decode(name string, data []byte) (string, *document, error) {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return "", nil, &ParseError{File: name, Msg: "the file is empty"}
	}

	var tree any
	format := FormatWorkspace
	if trimmed[0] == '{' || trimmed[0] == '[' {
		format = FormatServerExport
		if err := json.Unmarshal(trimmed, &tree); err != nil {
			pe := &ParseError{File: name, Msg: "this is not valid JSON (" + err.Error() + ")"}
			var se *json.SyntaxError
			if errors.As(err, &se) {
				pe.Line = 1 + bytes.Count(trimmed[:min(int(se.Offset), len(trimmed))], []byte("\n"))
				pe.Msg = "this is not valid JSON: " + se.Error()
			}
			return "", nil, pe
		}
	} else if err := yaml.Unmarshal(data, &tree); err != nil {
		pe := &ParseError{File: name, Msg: "this is not valid YAML"}
		msg := strings.TrimPrefix(err.Error(), "yaml: ")
		if m := yamlLineRe.FindStringSubmatch(msg); m != nil {
			pe.Line, _ = strconv.Atoi(m[1])
			msg = strings.TrimSpace(strings.TrimPrefix(yamlLineRe.ReplaceAllString(msg, ""), ":"))
		}
		if msg != "" {
			pe.Msg += ": " + msg
		}
		return "", nil, pe
	}

	doc := &document{File: name}
	tree = normalizeKeys(tree, false)
	switch root := tree.(type) {
	case []any:
		// A JSON list of workspaces, as returned by the v1 server's workspace API.
		var ws []v1Workspace
		if err := remarshal(root, &ws); err != nil {
			return "", nil, fieldError(name, err)
		}
		doc.Workspaces = ws
	case map[string]any:
		if v, ok := root["version"].(string); ok && strings.HasPrefix(v, "avalok/v2") {
			return "", nil, &ParseError{File: name, Msg: "this is an Avalok v2 export, not a v1 config"}
		}
		switch {
		case hasAny(root, "workspaces", "credentials", "resources", "standalone_environments", "standalone_services"):
			var b v1Bundle
			if err := remarshal(root, &b); err != nil {
				return "", nil, fieldError(name, err)
			}
			doc.Workspaces = b.Workspaces
			doc.Credentials = b.Credentials
			doc.Resources = b.Resources
			for _, se := range b.StandaloneEnvironments {
				doc.Workspaces = append(doc.Workspaces, v1Workspace{Name: se.Name, Description: se.Description,
					Services: se.Services, Environments: []v1Environment{{Name: se.Name, Targets: se.Targets}}})
			}
			for _, ss := range b.StandaloneServices {
				t := ss.Target
				t.ServiceNames = []string{ss.Name}
				if t.Name == "" {
					t.Name = firstNonEmpty(t.Host, ss.Name)
				}
				if t.Type == "" {
					t.Type = "local"
				}
				doc.Workspaces = append(doc.Workspaces, v1Workspace{
					Services:     []v1Service{{Name: ss.Name, Provider: ss.Provider, Description: ss.Description, Config: ss.Config}},
					Environments: []v1Environment{{Targets: []v1Target{t}}},
				})
			}
			format = FormatServerExport
		case hasAny(root, "services", "environments"):
			var ws v1Workspace
			if err := remarshal(root, &ws); err != nil {
				return "", nil, fieldError(name, err)
			}
			// The v1 file format nests name/description under "workspace:".
			if meta, ok := root["workspace"].(map[string]any); ok {
				if n, ok := meta["name"].(string); ok && ws.Name == "" {
					ws.Name = n
				}
				if d, ok := meta["description"].(string); ok && ws.Description == "" {
					ws.Description = d
				}
			}
			doc.Workspaces = []v1Workspace{ws}
		default:
			return "", nil, &ParseError{File: name, Msg: "this does not look like a v1 avalok.yaml or v1 server export (no services or environments found)"}
		}
	default:
		return "", nil, &ParseError{File: name, Msg: "this does not look like a v1 avalok.yaml or v1 server export"}
	}
	if err := validateDocument(doc); err != nil {
		return "", nil, err
	}
	return format, doc, nil
}

// validateDocument rejects structurally broken workspaces the way v1's parser did.
func validateDocument(d *document) error {
	if len(d.Workspaces) == 0 && len(d.Credentials) == 0 && len(d.Resources) == 0 {
		return &ParseError{File: d.File, Msg: "nothing to import: no workspaces, services or environments found"}
	}
	for wi, ws := range d.Workspaces {
		where := "workspace"
		if ws.Name != "" {
			where = fmt.Sprintf("workspace %q", ws.Name)
		} else if len(d.Workspaces) > 1 {
			where = fmt.Sprintf("workspace #%d", wi+1)
		}
		for i, s := range ws.Services {
			if strings.TrimSpace(s.Name) == "" {
				return &ParseError{File: d.File, Msg: fmt.Sprintf("%s: service #%d has no name", where, i+1)}
			}
		}
		for i, env := range ws.Environments {
			for j, t := range env.Targets {
				if strings.TrimSpace(t.Name) == "" {
					return &ParseError{File: d.File, Msg: fmt.Sprintf("%s: environment %s, target #%d has no name", where, envLabel(env.Name, i), j+1)}
				}
				if strings.TrimSpace(t.Type) == "" {
					return &ParseError{File: d.File, Msg: fmt.Sprintf("%s: environment %s, target %q has no type (ssh, winrm, kubernetes or local)", where, envLabel(env.Name, i), t.Name)}
				}
			}
		}
	}
	return nil
}

func envLabel(name string, i int) string {
	if name == "" {
		return fmt.Sprintf("#%d", i+1)
	}
	return strconv.Quote(name)
}

// fieldError turns a json type error from remarshal into a user-facing ParseError.
func fieldError(file string, err error) error {
	var te *json.UnmarshalTypeError
	if errors.As(err, &te) && te.Field != "" {
		return &ParseError{File: file, Msg: fmt.Sprintf("field %q has the wrong type (got %s)", te.Field, te.Value)}
	}
	return &ParseError{File: file, Msg: "unexpected structure: " + err.Error()}
}

// remarshal converts a generic tree into dst via JSON.
func remarshal(src, dst any) error {
	raw, err := json.Marshal(src)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, dst)
}

func hasAny(m map[string]any, keys ...string) bool {
	for _, k := range keys {
		if _, ok := m[k]; ok {
			return true
		}
	}
	return false
}

// normalizeKeys converts map keys to snake_case (the v1 server serialised some structs with
// Go field names) except inside provider "config" maps, whose keys are provider-defined.
// It also turns yaml's map[any]any into map[string]any so the tree can be JSON-encoded.
func normalizeKeys(v any, inConfig bool) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			nk := k
			if !inConfig {
				nk = snakeCase(k)
			}
			out[nk] = normalizeKeys(val, inConfig || nk == "config")
		}
		return out
	case map[any]any:
		m := make(map[string]any, len(t))
		for k, val := range t {
			m[fmt.Sprint(k)] = val
		}
		return normalizeKeys(m, inConfig)
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = normalizeKeys(val, inConfig)
		}
		return out
	}
	return v
}

// snakeCase converts Go-style names to snake_case, keeping acronyms together:
// APIServerURL -> api_server_url, UseHTTPS -> use_https, CACert -> ca_cert.
func snakeCase(s string) string {
	if strings.IndexFunc(s, unicode.IsUpper) < 0 {
		return s
	}
	r := []rune(s)
	var b strings.Builder
	for i, c := range r {
		if unicode.IsUpper(c) {
			if i > 0 && r[i-1] != '_' {
				prevLower := unicode.IsLower(r[i-1]) || unicode.IsDigit(r[i-1])
				nextLower := i+1 < len(r) && unicode.IsLower(r[i+1])
				if prevLower || (unicode.IsUpper(r[i-1]) && nextLower) {
					b.WriteByte('_')
				}
			}
			b.WriteRune(unicode.ToLower(c))
			continue
		}
		b.WriteRune(c)
	}
	return b.String()
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
