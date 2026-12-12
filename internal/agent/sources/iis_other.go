//go:build !windows

package sources

func newIIS(cfg map[string]any, env Env) (Source, error) {
	return nil, unsupported("iis is only available on Windows")
}
