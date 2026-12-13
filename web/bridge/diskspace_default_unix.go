//go:build linux || darwin

package bridge

// defaultDiskSpace is the measurement the controller uses when a test has not
// stated one. web/ is standard library only, so unix hosts answer through
// syscall (diskspace_unix.go) and every other platform reports unknown — a
// host that cannot measure its room holds nothing back (factory_disk.go).
func defaultDiskSpace() func(path string) (free, total int64, ok bool) {
	return filesystemSpace
}
