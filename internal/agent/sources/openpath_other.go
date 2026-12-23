//go:build !linux

package sources

import "os"

// openedPath is not available here; the check before the open is all there is.
func openedPath(*os.File) (string, bool) { return "", false }
