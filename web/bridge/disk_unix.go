//go:build linux || darwin

package bridge

import (
	"os"
	"syscall"
)

// factoryTmpUse is the used percentage of the filesystem holding the system
// temp directory: 100 - Bavail*100/Blocks.
func factoryTmpUse() factoryDiskUse {
	var st syscall.Statfs_t
	if err := syscall.Statfs(os.TempDir(), &st); err != nil {
		return factoryDiskUse{}
	}
	if st.Blocks == 0 {
		return factoryDiskUse{}
	}
	used := 100 - int(uint64(st.Bavail)*100/uint64(st.Blocks))
	if used < 0 {
		used = 0
	}
	if used > 100 {
		used = 100
	}
	return factoryDiskUse{UsedPercent: used, OK: true}
}
