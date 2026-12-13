//go:build linux || darwin

package bridge

import "syscall"

// filesystemSpace answers the free and total bytes of the filesystem holding
// path: the free space a user can actually write, which is what a disk floor is
// about, rather than the space the filesystem has left for root.
//
// web/ is standard library only, so this is syscall rather than the
// golang.org/x/sys/unix wrapper the rest of the tree uses. The two figures an
// unprivileged writer cares about are the same on both platforms.
func filesystemSpace(path string) (free, total int64, ok bool) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0, false
	}
	block := int64(st.Bsize)
	return int64(st.Bavail) * block, int64(st.Blocks) * block, true
}
