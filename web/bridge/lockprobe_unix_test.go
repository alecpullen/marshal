//go:build linux || darwin

package bridge

import (
	"os"
	"syscall"
	"testing"
)

// lockHeld reports whether the store's ownership lock at path is held by any
// process. It asks the kernel, which is where ownership lives on this platform;
// the file's own existence says nothing.
func lockHeld(t *testing.T, path string) bool {
	t.Helper()
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		if os.IsNotExist(err) {
			return false
		}
		t.Fatalf("open %s: %v", path, err)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return true
	}
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return false
}
