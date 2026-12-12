//go:build !windows

package agent

import (
	"context"
	"os"
	"os/signal"
	"syscall"
)

// WatchReload reloads the configuration on SIGHUP until ctx ends.
func (a *Agent) WatchReload(ctx context.Context) {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGHUP)
	go func() {
		defer signal.Stop(ch)
		for {
			select {
			case <-ctx.Done():
				return
			case <-ch:
				if err := a.Reload(); err != nil {
					a.log.Error("config reload failed, keeping the previous config", "err", err)
				}
			}
		}
	}()
}
