//go:build !linux

package sources

import "context"

func newJournald(cfg map[string]any, env Env) (Source, error) {
	return nil, unsupported("journald is only available on Linux")
}

func journalUnits(context.Context) ([]string, error) {
	return nil, unsupported("journald is only available on Linux")
}
