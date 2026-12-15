//go:build linux || darwin

package bridge

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// configurePrePushCheck runs the check in its own process group and kills the
// whole group when its time is up, so what the script started — test.sh, go
// test and its binaries, flutter — cannot outlive the deadline and hold the
// publish open. WaitDelay bounds the wait after the kill for any I/O that
// outlives the group.
//
// Without this, exec kills only the direct child, which is the script's shell:
// the grandchildren inherit the output pipe and CombinedOutput returns when
// they exit, so a timeout would not bound anything (design C4).
func configurePrePushCheck(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil {
			if errors.Is(err, syscall.ESRCH) {
				return os.ErrProcessDone
			}
			return err
		}
		return nil
	}
	cmd.WaitDelay = factoryPrePushKillWaitDelay
}
