//go:build windows

package sources

import (
	"os"
	"path/filepath"
)

func newIIS(cfg map[string]any, env Env) (Source, error) {
	windir := os.Getenv("windir")
	if windir == "" {
		windir = `C:\Windows`
	}
	return newIISAt(filepath.Join(windir, "System32", "inetsrv", "config", "applicationHost.config"), cfg, env)
}
