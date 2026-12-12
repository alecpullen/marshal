//go:build linux || darwin

package bridge

import (
	"errors"
	"os"
	"syscall"
)

// workingDraftOwnerAlive reports whether pid names a live process. Signal 0
// performs the existence and permission check without delivering anything: a
// process owned by somebody else answers EPERM and is still alive.
func workingDraftOwnerAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// acquireWorkingDraftLock takes the store's ownership lock.
//
// The lock is an exclusive advisory flock on owner.lock, taken without waiting.
// The kernel releases it when the holding process exits, however it exits, so a
// store left locked by a crash or a kill reopens on its own — which is what lets
// this store recover what a crash interrupted, without anyone deleting a file
// from the state directory by hand.
//
// The file is never unlinked: not here, and not on close. Unlinking is what made
// the previous lock racy. Between a dead owner's file being removed and its
// replacement being created, two processes could each open a different file at
// the same path and both believe they owned the store, and two writers sharing
// one journal corrupts it. A file that exists with nobody holding its lock now
// means exactly what it looks like: nobody owns the store.
func acquireWorkingDraftLock(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return nil, errWorkingDraftOwned
		}
		return nil, err
	}
	// The file's content is only a note for an operator now: the kernel holds
	// ownership. Truncating it stops a previous owner's note from reading as
	// this owner's.
	if err := f.Truncate(0); err != nil {
		_ = releaseWorkingDraftLock(f, path)
		return nil, err
	}
	if _, err := f.Seek(0, 0); err != nil {
		_ = releaseWorkingDraftLock(f, path)
		return nil, err
	}
	return f, nil
}

// releaseWorkingDraftLock drops the kernel lock and closes the file. The file
// itself stays: an owner.lock with no holder is the unlocked state, and removing
// it is the race acquireWorkingDraftLock exists to avoid.
func releaseWorkingDraftLock(f *os.File, _ string) error {
	err := syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}
