//go:build !linux && !darwin

package bridge

// defaultDiskSpace is the measurement a host this build runs on has: none.
// web/ is standard library only, so the unix syscall is not available here and
// the controller reports unknown, which holds nothing back (factory_disk.go).
func defaultDiskSpace() func(path string) (free, total int64, ok bool) {
	return func(string) (int64, int64, bool) { return 0, 0, false }
}
