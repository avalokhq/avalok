//go:build windows

package sources

import "net/http"

// dockerHTTPClient is not implemented on Windows: Docker there listens on a named pipe
// (npipe:////./pipe/docker_engine), which needs overlapped-I/O pipe support the agent does
// not ship yet.
func dockerHTTPClient() (*http.Client, error) {
	return nil, unsupported("docker sources are only supported on Linux agents")
}
