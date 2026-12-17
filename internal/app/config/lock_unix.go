//go:build linux || darwin || freebsd || dragonfly

package config

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// lockUserConfigFile takes the cross-process lock every user-config writer
// shares, so a create-only check and its write are one step across marshal
// processes, and no writer can read-modify-write over another's section. The
// lock is an exclusive flock on <path>.lock, released by the returned func.
//
// In-process writers already serialize on saveUserConfigValueMu; this closes
// the window between two processes writing the same file.
func lockUserConfigFile(path string) (func(), error) {
	lockPath := path + ".lock"
	if err := os.MkdirAll(filepath.Dir(lockPath), userConfigDirMode); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, userConfigFileMode)
	if err != nil {
		return nil, err
	}
	for {
		err = unix.Flock(int(f.Fd()), unix.LOCK_EX)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			f.Close()
			return nil, err
		}
		break
	}
	return func() {
		if err := unix.Flock(int(f.Fd()), unix.LOCK_UN); err != nil && !errors.Is(err, unix.EBADF) {
			_ = err
		}
		_ = f.Close()
	}, nil
}
