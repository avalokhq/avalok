package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// State is the agent's identity after enrollment plus connection diagnostics for `status`.
type State struct {
	AgentID    string    `json:"agent_id"`
	Secret     string    `json:"secret"`
	Server     string    `json:"server"`
	Name       string    `json:"name,omitempty"`
	EnrolledAt time.Time `json:"enrolled_at"`

	LastConnectedAt *time.Time `json:"last_connected_at,omitempty"`
	LastError       string     `json:"last_error,omitempty"`
	LastErrorAt     *time.Time `json:"last_error_at,omitempty"`
}

// Enrolled reports whether the state holds credentials.
func (s *State) Enrolled() bool { return s != nil && s.AgentID != "" && s.Secret != "" }

// StateStore persists State.
type StateStore interface {
	// Load returns nil, nil when nothing was stored yet.
	Load(ctx context.Context) (*State, error)
	Save(ctx context.Context, s *State) error
	Describe() string
}

// NewStateStore picks the Kubernetes Secret store when state_secret is set (cluster mode),
// else the file store.
func NewStateStore(cfg *Config) (StateStore, error) {
	if cfg.StateSecret != "" {
		return newSecretStore(cfg.StateSecret)
	}
	return &fileStore{path: filepath.Join(cfg.StateDir, "state.json")}, nil
}

type fileStore struct{ path string }

func (f *fileStore) Describe() string { return f.path }

func (f *fileStore) Load(context.Context) (*State, error) {
	b, err := os.ReadFile(f.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading state: %w", err)
	}
	var s State
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, fmt.Errorf("%s is corrupt: %w", f.path, err)
	}
	return &s, nil
}

// Save writes atomically (temp file + rename) with mode 0600.
func (f *fileStore) Save(_ context.Context, s *State) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(f.path, b, 0o600)
}

// WriteFileAtomic writes data to path via a temp file and rename (used for agent.yaml too).
func WriteFileAtomic(path string, data []byte, mode os.FileMode) error {
	return writeFileAtomic(path, data, mode)
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name) // no-op after a successful rename
	if err := tmp.Chmod(mode); err != nil && !isWindows() {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}
