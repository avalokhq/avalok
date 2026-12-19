//go:build windows

package sources

import (
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"

	"github.com/avalokhq/avalok/internal/connector"
	"github.com/avalokhq/avalok/internal/model"
)

func iisConfigPath() string {
	windir := os.Getenv("windir")
	if windir == "" {
		windir = `C:\Windows`
	}
	return filepath.Join(windir, "System32", "inetsrv", "config", "applicationHost.config")
}

func newIIS(cfg map[string]any, env Env) (Source, error) {
	return newIISAt(iisConfigPath(), cfg, env)
}

// exploreIIS lists the sites in applicationHost.config.
func exploreIIS() ([]connector.ExploreItem, error) {
	f, err := os.Open(iisConfigPath())
	if err != nil {
		return nil, mapFSErr(iisConfigPath(), err)
	}
	defer f.Close()
	var cfg appHostConfig
	if err := xml.NewDecoder(f).Decode(&cfg); err != nil {
		return nil, fmt.Errorf("parsing applicationHost.config: %w", err)
	}
	out := make([]connector.ExploreItem, 0, len(cfg.Sites.Sites))
	for _, s := range cfg.Sites.Sites {
		it := leaf(s.Name, "iis:"+s.ID, "site", model.SourceIIS, map[string]any{"site": s.Name})
		it.Labels = model.Labels{"site-id": s.ID}
		out = append(out, it)
	}
	return out, nil
}
