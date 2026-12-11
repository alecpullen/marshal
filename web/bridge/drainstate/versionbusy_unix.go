//go:build linux || darwin

package drainstate

import (
	"errors"
	"syscall"
)

// versionBusy reports whether a --version probe was refused because the kernel
// would not execute a copy that still had an open writer. Two staging attempts
// running at once can fork around each other's write, so it is a transient race
// between them rather than a bad build.
//
// The kernel's refusal is the only reason a probe is retried, and it is not
// portable: systems without it keep the fallback in versionbusy_other.go.
func versionBusy(err error) bool {
	return errors.Is(err, syscall.ETXTBSY)
}
