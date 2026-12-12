//go:build !linux && !darwin

package bridge

import (
	"bytes"
	"os"
	"strconv"
	"strings"
)

// workingDraftOwnerAlive answers conservatively where this package has no
// liveness probe: an ownership lock is never reclaimed, so a lock left behind by
// an unclean exit still has to be removed by hand before the store reopens.
func workingDraftOwnerAlive(pid int) bool {
	return true
}

// acquireWorkingDraftLock takes the store's ownership lock by creating
// owner.lock exclusively. Where this package has no advisory lock to take, the
// file itself is the ownership: a complete lock written by a process that is
// provably gone is reclaimed, and anything else is refused rather than taken.
func acquireWorkingDraftLock(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err == nil {
		return f, nil
	}
	if !os.IsExist(err) {
		return nil, err
	}
	if !workingDraftLockStale(path) {
		return nil, errWorkingDraftOwned
	}
	if err := os.Remove(path); err != nil {
		return nil, errWorkingDraftOwned
	}
	f, err = os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		// Another opener won the reclaim: it owns the store now.
		if os.IsExist(err) {
			return nil, errWorkingDraftOwned
		}
		return nil, err
	}
	return f, nil
}

// workingDraftLockStale reports whether a lock file names an owner that is
// provably gone. Only a complete lock this version wrote is considered: an
// opaque token left by an older bridge, a partially written file, or anything
// unreadable stays owned, because a live store's lock must never be taken by
// mistake.
func workingDraftLockStale(path string) bool {
	raw, err := os.ReadFile(path)
	if err != nil || !bytes.HasSuffix(raw, []byte("\n")) {
		return false
	}
	lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], workingDraftLockPIDPrefix) || len(lines[1]) != workingDraftLockTokenLength {
		return false
	}
	pid, err := strconv.Atoi(strings.TrimPrefix(lines[0], workingDraftLockPIDPrefix))
	if err != nil || pid <= 0 || pid == os.Getpid() {
		// Our own process holding the lock means this store is open here.
		return false
	}
	return !workingDraftOwnerAlive(pid)
}

// releaseWorkingDraftLock removes the lock file if it is still the one this
// store created, then closes it. This platform has no advisory lock to release,
// so the file's removal is the release.
func releaseWorkingDraftLock(f *os.File, path string) error {
	a, ae := f.Stat()
	b, be := os.Stat(path)
	var err error
	if ae == nil && be == nil && os.SameFile(a, b) {
		err = os.Remove(path)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}
