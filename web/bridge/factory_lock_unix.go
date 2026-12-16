//go:build linux || darwin

package bridge

import (
	"errors"
	"log/slog"
	"os"
	"syscall"
)

// acquireFactoryLock takes the factory store's ownership lock.
//
// The lock is an exclusive advisory flock on owner.lock, taken without waiting.
// The kernel releases it when the holding process exits, however it exits, so a
// store left locked by a crash or a kill reopens on its own — which is what
// lets a restart recover what that process interrupted, without anyone deleting
// a file from the state directory by hand.
//
// A lock file nobody holds is taken over, with one log line; a lock a live
// process holds still refuses with ErrFactoryLocked. The file is never unlinked:
// not here, and not on close. Unlinking is what made the previous lock racy:
// between a dead owner's file being removed and its replacement being created,
// two processes could each open a different file at the same path and both
// believe they owned the store, and two writers sharing one journal corrupts it.
// A file that exists with nobody holding its lock now means exactly what it
// looks like: nobody owns the store.
//
// The file's content is only a note: the kernel holds ownership. A clean close
// empties the note, so content found here was left by a process that did not
// close, and the log line names that takeover to the operator.
func acquireFactoryLock(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return nil, ErrFactoryLocked
		}
		return nil, err
	}
	if info, err := f.Stat(); err == nil && info.Size() > 0 {
		slog.Default().Warn("webbridge: took over the factory store lock left by a process that did not close it", "path", path)
	}
	if err := f.Truncate(0); err != nil {
		_ = releaseFactoryLock(f, path)
		return nil, err
	}
	if _, err := f.Seek(0, 0); err != nil {
		_ = releaseFactoryLock(f, path)
		return nil, err
	}
	return f, nil
}

// releaseFactoryLock empties the owner's note, drops the kernel lock and closes
// the file. The file itself stays: an owner.lock with no holder is the unlocked
// state, and removing it is the race acquireFactoryLock exists to avoid.
func releaseFactoryLock(f *os.File, _ string) error {
	err := f.Truncate(0)
	if uerr := syscall.Flock(int(f.Fd()), syscall.LOCK_UN); err == nil {
		err = uerr
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}
