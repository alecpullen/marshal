//go:build !linux && !darwin

package verification

import "os/exec"

// configureVerificationCommand cannot reach a process group on this system, so
// it bounds the wait after the kill with WaitDelay alone.
func configureVerificationCommand(cmd *exec.Cmd) {
	cmd.WaitDelay = RunKillWaitDelay
}
