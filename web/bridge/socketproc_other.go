//go:build !linux && !darwin

package bridge

import (
	"errors"
	"os"
	"os/exec"
)

// The socket transport is only used where peerPIDSupported is true, so these
// are unreachable in a working build. They exist so the package still compiles
// and so a future caller fails closed rather than running an agent it cannot
// identify.

// setProcessGroup has no portable implementation.
func setProcessGroup(*exec.Cmd) {}

// signalProcessGroup has no portable implementation.
func signalProcessGroup(int, os.Signal) error {
	return errors.New("bridge: process groups are not supported on this system")
}

// killProcessGroup has no portable implementation.
func killProcessGroup(int) error {
	return errors.New("bridge: process groups are not supported on this system")
}

// processAlive cannot tell on this system. It reports false so a record is
// never trusted here; the socket transport is not selected in the first place.
func processAlive(int) bool { return false }

// notListening recognises only a missing socket here: there is no portable way
// to tell a refused connection apart from a busy listener, and the socket
// transport is not selected on this system anyway.
func notListening(err error) bool { return errors.Is(err, os.ErrNotExist) }

// processGroupOf cannot tell on this system.
func processGroupOf(int) int { return -1 }

// waitForProcess cannot tell on this system.
func waitForProcess(int) error { return nil }
