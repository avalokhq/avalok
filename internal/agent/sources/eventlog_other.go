//go:build !windows

package sources

func newEventLog(cfg map[string]any, env Env) (Source, error) {
	return nil, unsupported("the Windows Event Log is only available on Windows")
}
