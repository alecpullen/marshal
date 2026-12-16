//go:build !linux && !darwin && !freebsd && !openbsd && !dragonfly && !netbsd && !solaris

package provider

import "os"

// slotLockingSupported reports a platform with no verified advisory-lock
// binding. A capped profile is refused as a configuration error rather than run
// uncapped.
func slotLockingSupported() bool { return false }

func trySlotFlock(*os.File) (bool, error) { return false, errBudgetLocking }

func releaseSlotFlock(*os.File) error { return nil }
