package agentregistry

import (
	"fmt"
	"os"
	"path/filepath"
)

// installLockName is the one lock file an installer's directory holds. The lock
// is the machine's, not the process's: a second daemon, a restarted child, or a
// second press in another window must not stage an install beside one that is
// downloading.
const installLockName = "install.lock"

// installLock is a held install lock. Releasing it more than once is safe.
type installLock struct {
	file *os.File
}

// lockInstall takes the install lock in dir, at once: a lock held elsewhere is
// ErrBusy rather than a wait, because a download can take minutes and the
// person who pressed the second time needs their answer now.
func lockInstall(dir string) (*installLock, error) {
	path := filepath.Join(dir, installLockName)
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("agent registry: open the install lock: %w", err)
	}
	held, err := tryInstallLock(file)
	if err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("agent registry: take the install lock: %w", err)
	}
	if !held {
		_ = file.Close()
		return nil, ErrBusy
	}
	return &installLock{file: file}, nil
}

// release drops the lock and closes the file. The file itself is never deleted:
// another installer may already have it open, and a lock on a deleted file is
// no exclusion at all.
func (l *installLock) release() {
	if l == nil || l.file == nil {
		return
	}
	file := l.file
	l.file = nil
	_ = releaseInstallLock(file)
	_ = file.Close()
}
