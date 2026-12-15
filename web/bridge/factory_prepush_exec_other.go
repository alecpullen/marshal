//go:build !linux && !darwin

package bridge

import "os/exec"

// configurePrePushCheck cannot reach a process group on this system, so it
// bounds the wait after the kill with WaitDelay alone: a descendant that keeps
// the output pipe open delays the result by at most that much (design C4).
func configurePrePushCheck(cmd *exec.Cmd) {
	cmd.WaitDelay = factoryPrePushKillWaitDelay
}
