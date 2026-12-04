//go:build !linux && !darwin && !freebsd && !dragonfly

package agentregistry

import (
	"errors"
	"os"
)

// This platform has neither the advisory lock binding nor the statfs field
// names the two halves above use — OpenBSD and NetBSD spell statfs differently
// and Solaris exposes statvfs — and Marshal's daemon does not run here.
// An install therefore fails closed, rather than running beside a second one it
// cannot see, and the free-space figure is unknown instead of guessed.

// errNoInstallLock is what an install answers here: an install that cannot
// exclude a second one is refused rather than run beside it.
var errNoInstallLock = errors.New("agent registry: this platform has no advisory file lock an install can take")

// tryInstallLock fails closed on a platform with no verified lock binding.
func tryInstallLock(*os.File) (bool, error) { return false, errNoInstallLock }

// releaseInstallLock has nothing to release: no lock was ever taken.
func releaseInstallLock(*os.File) error { return nil }

// freeSpace cannot answer here, so the early free-space refusal is skipped and
// the archive's own bounds still hold.
func freeSpace(string) (int64, bool) { return 0, false }
