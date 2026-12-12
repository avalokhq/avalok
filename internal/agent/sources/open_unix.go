//go:build !windows

package sources

import (
	"os"
	"syscall"
)

// openShared opens a log file for reading. O_NONBLOCK keeps a FIFO that slipped past the
// regular-file check from blocking the open; it has no effect on regular files.
func openShared(p string) (*os.File, error) {
	return os.OpenFile(p, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
}
