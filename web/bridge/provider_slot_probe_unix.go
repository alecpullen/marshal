//go:build linux || darwin || freebsd || openbsd || dragonfly || netbsd || solaris

package bridge

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// providerSlotLockingSupported reports a platform whose request-slot lease can
// be read with the advisory locking the provider transport holds it with.
func providerSlotLockingSupported() bool { return true }

// probeProviderSlot reports whether another holder has the slot leased now:
// the exclusive lease is tried without waiting and, when it is taken,
// released at once, so the probe leaves no reservation of its own.
func probeProviderSlot(path string) (bool, error) {
	f, err := os.OpenFile(path, os.O_RDWR, 0o600)
	if err != nil {
		f, err = os.Open(path)
		if err != nil {
			return false, err
		}
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EINTR) {
			return true, nil
		}
		return false, fmt.Errorf("bridge: probe request slot %s: %w", filepath.Base(path), err)
	}
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return false, nil
}
