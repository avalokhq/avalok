package sources

import (
	"os"
	"strconv"
)

// openedPath is the path the kernel resolved for an open file, so a symlink swapped in
// between the allow-list check and the open is caught.
func openedPath(f *os.File) (string, bool) {
	p, err := os.Readlink("/proc/self/fd/" + strconv.Itoa(int(f.Fd())))
	return p, err == nil
}
