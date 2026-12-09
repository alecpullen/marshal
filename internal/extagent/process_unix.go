//go:build !windows

package extagent

import (
	"os/exec"
	"syscall"
)

// setProcessGroup puts the program in a process group of its own, so that what
// it starts can be ended with it. `internal/tools/native/runner_unix.go` does
// the same for Marshal's own shell commands.
func setProcessGroup(cmd *exec.Cmd) {
	if cmd.Process != nil {
		return // already started
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
}

// terminateGroup asks the program and everything it started to end.
func terminateGroup(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	return signalGroup(cmd.Process.Pid, syscall.SIGTERM)
}

// killGroup ends the program and everything it started. The direct program is
// signalled as well as its group, in case it moved itself elsewhere with
// setpgid, so that Close's wait for the exit always ends.
func killGroup(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	pid := cmd.Process.Pid
	groupErr := signalGroup(pid, syscall.SIGKILL)
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil && err != syscall.ESRCH {
		return err
	}
	return groupErr
}

// signalGroup signals pid's process group. A group that is already gone is not
// a failure.
func signalGroup(pid int, sig syscall.Signal) error {
	if err := syscall.Kill(-pid, sig); err != nil && err != syscall.ESRCH {
		return err
	}
	return nil
}
