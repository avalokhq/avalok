//go:build !windows

package sources

import (
	"context"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

// dockerHTTPClient talks HTTP over the Docker unix socket ($DOCKER_HOST=unix://... or
// /var/run/docker.sock). TCP DOCKER_HOST values are ignored on purpose: the agent only reads
// the local engine.
func dockerHTTPClient() (*http.Client, error) {
	sock := "/var/run/docker.sock"
	if h := os.Getenv("DOCKER_HOST"); strings.HasPrefix(h, "unix://") {
		sock = strings.TrimPrefix(h, "unix://")
	}
	d := &net.Dialer{Timeout: 5 * time.Second}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return d.DialContext(ctx, "unix", sock)
		},
		MaxIdleConns:    4,
		IdleConnTimeout: 30 * time.Second,
		Proxy:           nil,
	}
	return &http.Client{Transport: tr}, nil
}
