//go:build windows

package agent

import "context"

// WatchReload is a no-op on Windows (no SIGHUP); restart the service to apply changes.
func (a *Agent) WatchReload(context.Context) {}
