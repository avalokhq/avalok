//go:build !linux

package sources

func newJournald(cfg map[string]any, env Env) (Source, error) {
	return nil, unsupported("journald is only available on Linux")
}
