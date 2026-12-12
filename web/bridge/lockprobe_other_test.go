//go:build !linux && !darwin

package bridge

import (
	"os"
	"testing"
)

// lockHeld reports whether the store's ownership lock at path is held. This
// platform has no advisory lock to ask about, so the file is the ownership:
// release removes it, and an existing file is an owner.
func lockHeld(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Stat(path)
	return err == nil
}
