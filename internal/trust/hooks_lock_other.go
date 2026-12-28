//go:build !unix

package trust

import (
	"os"
	"path/filepath"
)

// lockFile is a no-op where flock is unavailable; the atomic rename in
// saveHooksFile still prevents a half-written file from being observed.
func lockFile(path string) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	return func() { _ = f.Close() }, nil
}
