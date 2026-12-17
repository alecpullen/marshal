//go:build !linux && !darwin

package bridge

import "os"

// acquireFactoryLock takes the factory store's ownership lock by creating
// owner.lock exclusively. This platform has no advisory lock and no liveness
// probe, so the file itself is the ownership: a lock a live process holds
// refuses with ErrFactoryLocked, and a lock left behind by a process that
// crashed or was killed blocks the next start until it is removed by hand.
func acquireFactoryLock(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		if os.IsExist(err) {
			return nil, ErrFactoryLocked
		}
		return nil, err
	}
	return f, nil
}

// releaseFactoryLock removes the lock file if it is still the one this store
// created, then closes it. This platform has no advisory lock to release, so the
// file's removal is the release.
func releaseFactoryLock(f *os.File, path string) error {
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
