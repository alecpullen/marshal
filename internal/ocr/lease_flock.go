//go:build linux || darwin || freebsd || openbsd || dragonfly || netbsd || illumos

package ocr

import (
	"errors"
	"os"
	"syscall"
)

// leasePlatformSupported reports whether this platform provides the advisory
// file locks the host lease needs. The pilot's OCR runner is already Unix-only
// (see runner_unix.go); solaris is excluded here because its syscall package
// has no Flock, so the lease fails closed there as unsupported_platform.
func leasePlatformSupported() bool { return true }

// openLeaseFile opens the lock file without following a symlink at that path,
// creating it 0600 when missing and tightening an existing file.
func openLeaseFile(path string) (*os.File, error) {
	fd, err := syscall.Open(path, syscall.O_RDWR|syscall.O_CREAT|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Fchmod(fd, 0o600); err != nil {
		_ = syscall.Close(fd)
		return nil, err
	}
	return os.NewFile(uintptr(fd), path), nil
}

// lockLeaseFile claims the advisory lock without blocking. A second claim
// reports errLeaseBusy at once — never a poll or a wait.
func lockLeaseFile(f *os.File) error {
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return errLeaseBusy
		}
		return err
	}
	return nil
}

func unlockLeaseFile(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
}

// leaseFilePrivate reports whether fi is a regular file owned by the current
// user with no group or other access.
func leaseFilePrivate(fi os.FileInfo) bool {
	if fi == nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o077 != 0 {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return false
	}
	return int(st.Uid) == os.Geteuid()
}

// leaseDirPrivate reports whether fi is a real directory owned by the current
// user with no group or other access (callers stat with Lstat, so a symlink is
// never accepted).
func leaseDirPrivate(fi os.FileInfo) bool {
	if fi == nil || fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() || fi.Mode().Perm()&0o077 != 0 {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return false
	}
	return int(st.Uid) == os.Geteuid()
}
