//go:build linux || darwin

package bridge

import (
	"os"
	"syscall"
)

// workerTmpRootOwner reads the user that owns fi. The stat layout behind
// os.FileInfo is per system, and both systems with a unix stat lay it out as
// syscall.Stat_t.
func workerTmpRootOwner(fi os.FileInfo) (int, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return int(st.Uid), true
}
