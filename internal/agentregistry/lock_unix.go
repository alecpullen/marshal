//go:build linux || darwin || freebsd || dragonfly

package agentregistry

import (
	"errors"
	"math"
	"os"

	"golang.org/x/sys/unix"
)

// tryInstallLock attempts the exclusive, non-blocking lock one install holds. A
// lock another open file description holds is (false, nil), which is the answer
// ErrBusy is made from: nothing waits.
func tryInstallLock(file *os.File) (bool, error) {
	err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, unix.EWOULDBLOCK) || errors.Is(err, unix.EINTR) {
		return false, nil
	}
	return false, err
}

// releaseInstallLock gives the lock back explicitly, so the release does not
// lean on close(2) dropping it.
func releaseInstallLock(file *os.File) error {
	if err := unix.Flock(int(file.Fd()), unix.LOCK_UN); err != nil && !errors.Is(err, unix.EBADF) {
		return err
	}
	return nil
}

// freeSpace is the bytes an unprivileged writer can still use on the filesystem
// holding path, from statfs. It is a snapshot: it can refuse a download that
// does not fit, and never promises that one will.
//
// Bavail, not Bfree, is what an ordinary writer can consume; Bfree counts the
// blocks reserved for root.
func freeSpace(path string) (int64, bool) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return 0, false
	}
	avail, block := int64(st.Bavail), int64(st.Bsize)
	if avail < 0 || block <= 0 {
		return 0, false
	}
	if avail > math.MaxInt64/block {
		return math.MaxInt64, true
	}
	return avail * block, true
}
