//go:build !linux && !darwin && !freebsd && !openbsd && !dragonfly && !netbsd && !solaris

package bridge

import "errors"

// providerSlotLockingSupported reports a platform with no verified advisory
// locking binding to read the shared request-slot lease state with, so the
// count of requests in flight is unknown here rather than zero.
func providerSlotLockingSupported() bool { return false }

var errProviderSlotLocking = errors.New("bridge: request slot leases cannot be read on this platform")

func probeProviderSlot(string) (bool, error) { return false, errProviderSlotLocking }
