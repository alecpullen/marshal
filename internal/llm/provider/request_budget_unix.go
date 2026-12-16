//go:build linux || darwin || freebsd || openbsd || dragonfly || netbsd || solaris

package provider

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// slotLockingSupported reports a platform with an advisory-locking binding the
// request-budget gate can trust.
func slotLockingSupported() bool { return true }

// trySlotFlock attempts an exclusive, non-blocking flock on a slot file. It
// returns (false, nil) when another open file description holds it.
func trySlotFlock(f *os.File) (bool, error) {
	err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, unix.EWOULDBLOCK) || errors.Is(err, unix.EINTR) {
		return false, nil
	}
	return false, err
}

// releaseSlotFlock unlocks a slot file. Closing the file would drop the lock
// too; unlocking first keeps the release independent of descriptor lifetime.
func releaseSlotFlock(f *os.File) error {
	if err := unix.Flock(int(f.Fd()), unix.LOCK_UN); err != nil && !errors.Is(err, unix.EBADF) {
		return err
	}
	return nil
}
