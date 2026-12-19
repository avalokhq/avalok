//go:build !windows

package sources

import "github.com/avalokhq/avalok/internal/connector"

func newIIS(cfg map[string]any, env Env) (Source, error) {
	return nil, unsupported("iis is only available on Windows")
}

func exploreIIS() ([]connector.ExploreItem, error) {
	return nil, unsupported("iis is only available on Windows")
}
