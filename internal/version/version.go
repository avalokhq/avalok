// Package version holds build information set with -ldflags:
//
//	-X github.com/avalokhq/avalok/internal/version.Version=2.0.0
//	-X github.com/avalokhq/avalok/internal/version.Commit=abc123
//	-X github.com/avalokhq/avalok/internal/version.BuildDate=2026-12-12T00:00:00Z
package version

var (
	Version   = "dev"
	Commit    = "unknown"
	BuildDate = "unknown"
)

// Info is returned by /api/v1/version.
type Info struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	BuildDate string `json:"built_at"`
}

// Get returns the build information.
func Get() Info { return Info{Version: Version, Commit: Commit, BuildDate: BuildDate} }
