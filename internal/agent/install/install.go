// Package install holds the agent's install assets: the one-line install scripts served by the
// hub, the systemd unit template and the example configuration.
package install

import (
	"bytes"
	_ "embed"
	"fmt"
	"strings"
	"text/template"
)

var (
	//go:embed install.sh
	installSh []byte
	//go:embed install.ps1
	installPs1 []byte
	//go:embed agent.example.yaml
	exampleConfig []byte
	//go:embed avalok-agent.service
	unitTemplate string
)

// Script returns install.sh or install.ps1 with {{SERVER_URL}} and {{VERSION}} filled in. The
// hub serves it at e.g. /agent/install.sh so users can run
//
//	curl -fsSL https://avalok.example.com/agent/install.sh | sudo sh -s -- --token <TOKEN>
//
// version is the agent release to download without a leading "v" (e.g. "2.0.0"); "" or "dev"
// makes the script resolve the latest GitHub release.
func Script(name, serverURL, version string) ([]byte, error) {
	var src []byte
	switch name {
	case "install.sh":
		src = installSh
	case "install.ps1":
		src = installPs1
	default:
		return nil, fmt.Errorf("unknown install script %q", name)
	}
	serverURL = strings.TrimRight(strings.TrimSpace(serverURL), "/")
	if strings.ContainsAny(serverURL, "\"'`$\\ \r\n;&|<>()") {
		return nil, fmt.Errorf("server URL %q contains characters that are unsafe in a script", serverURL)
	}
	version = strings.TrimPrefix(strings.TrimSpace(version), "v")
	if version == "dev" {
		version = ""
	}
	for _, r := range version {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '.' || r == '-' || r == '+') {
			return nil, fmt.Errorf("version %q contains unexpected characters", version)
		}
	}
	out := bytes.ReplaceAll(src, []byte("{{SERVER_URL}}"), []byte(serverURL))
	out = bytes.ReplaceAll(out, []byte("{{VERSION}}"), []byte(version))
	return out, nil
}

// ExampleConfig returns the commented example agent.yaml.
func ExampleConfig() []byte { return append([]byte(nil), exampleConfig...) }

// UnitParams fill the systemd unit template.
type UnitParams struct {
	Binary     string
	ConfigPath string
	EnvFile    string
	StateDir   string
	User       string
	Group      string
	// Groups is the space-separated SupplementaryGroups list (only groups that exist).
	Groups string
	// Root runs the service as root restricted to CAP_DAC_READ_SEARCH.
	Root bool
}

var unitTmpl = template.Must(template.New("unit").Parse(unitTemplate))

// Unit renders the systemd unit.
func Unit(p UnitParams) ([]byte, error) {
	var b bytes.Buffer
	if err := unitTmpl.Execute(&b, p); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}
