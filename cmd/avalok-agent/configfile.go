package main

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"

	"gopkg.in/yaml.v3"

	"github.com/avalokhq/avalok/internal/agent"
	"github.com/avalokhq/avalok/internal/agent/install"
	"github.com/avalokhq/avalok/internal/agent/sources"
)

// configEdits are the settings `install` writes into agent.yaml. Empty values leave the file
// unchanged. The enrollment token is never written.
type configEdits struct {
	Server      string
	Name        string
	Mode        string
	StateDir    string
	StateSecret string
	Proxy       string
	Labels      map[string]string
	AllowFiles  []string
}

// writeConfig creates agent.yaml from the commented example, or edits the existing file in
// place through yaml.Node so the user's comments and layout survive.
func writeConfig(path string, e configEdits) (created bool, err error) {
	b, err := os.ReadFile(path)
	fresh := errors.Is(err, fs.ErrNotExist)
	switch {
	case fresh:
		b = install.ExampleConfig()
	case err != nil:
		return false, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return false, fmt.Errorf("parsing existing config: %w", err)
	}
	if doc.Kind == 0 || len(doc.Content) == 0 {
		doc = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode}}}
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return false, errors.New("existing config is not a YAML mapping")
	}

	if fresh {
		// The example's placeholder server must not survive.
		setKey(root, "server", strNode(e.Server))
	}
	for _, kv := range []struct{ key, val string }{
		{"server", e.Server}, {"name", e.Name}, {"mode", e.Mode}, {"state_dir", e.StateDir},
		{"state_secret", e.StateSecret}, {"proxy", e.Proxy},
	} {
		if kv.val != "" {
			setKey(root, kv.key, strNode(kv.val))
		}
	}
	if len(e.Labels) > 0 {
		merged := map[string]string{}
		if v := getKey(root, "labels"); v != nil && v.Kind == yaml.MappingNode {
			_ = v.Decode(&merged)
		}
		for k, v := range e.Labels {
			merged[k] = v
		}
		setKey(root, "labels", mapNode(merged))
	}

	allow := getKey(root, "allow")
	if allow == nil || allow.Kind != yaml.MappingNode {
		allow = &yaml.Node{Kind: yaml.MappingNode}
		setKey(root, "allow", allow)
	}
	switch {
	case len(e.AllowFiles) > 0:
		setKey(allow, "files", seqNode(e.AllowFiles))
	case fresh:
		setKey(allow, "files", seqNode(sources.DefaultFiles()))
	}
	if fresh {
		detectAllow(allow)
	}

	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return false, err
	}
	if err := enc.Close(); err != nil {
		return false, err
	}
	// The directory must stay traversable for the unprivileged service user.
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, err
	}
	if err := agent.WriteFileAtomic(path, out.Bytes(), 0o640); err != nil {
		return false, err
	}
	return fresh, nil
}

// detectAllow enables local sources that are present on a fresh install. Docker is never
// enabled automatically: its socket is root-equivalent.
func detectAllow(allow *yaml.Node) {
	switch runtime.GOOS {
	case "linux":
		if _, err := exec.LookPath("journalctl"); err == nil {
			setKey(allow, "journald", boolNode(true))
			fmt.Println("journald found: enabled allow.journald")
		}
		if fi, err := os.Stat("/var/log/pods"); err == nil && fi.IsDir() {
			setKey(allow, "containerd", boolNode(true))
			fmt.Println("/var/log/pods found: enabled allow.containerd")
		}
		if _, err := os.Stat("/var/run/docker.sock"); err == nil {
			fmt.Println("Docker found: to read container logs set allow.docker: true and run `avalok-agent install` again (grants the docker group)")
		}
	case "windows":
		if fi, err := os.Stat(`C:\inetpub`); err == nil && fi.IsDir() {
			setKey(allow, "iis", boolNode(true))
			fmt.Println("IIS found: enabled allow.iis")
		}
		setKey(allow, "eventlog", seqNode([]string{"Application", "System"}))
	}
}

func getKey(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

// setKey replaces the value of key (keeping the key's comments) or appends key: val.
func setKey(m *yaml.Node, key string, val *yaml.Node) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			old := m.Content[i+1]
			val.LineComment = old.LineComment
			if val.Kind != yaml.ScalarNode {
				// Comments that followed the old value (examples) stay below the new block.
				val.FootComment = old.FootComment
			}
			m.Content[i+1] = val
			return
		}
	}
	m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, val)
}

func strNode(v string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v}
}

func boolNode(v bool) *yaml.Node {
	s := "false"
	if v {
		s = "true"
	}
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: s}
}

func seqNode(vals []string) *yaml.Node {
	n := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	for _, v := range vals {
		n.Content = append(n.Content, strNode(v))
	}
	return n
}

func mapNode(m map[string]string) *yaml.Node {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	n := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	for _, k := range keys {
		n.Content = append(n.Content, strNode(k), strNode(m[k]))
	}
	return n
}
