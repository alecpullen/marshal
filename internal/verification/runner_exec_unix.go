//go:build linux || darwin

package verification

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// configureVerificationCommand runs the check in its own process group and
// kills the whole group when its time is up or the parent cancels, so what the
// profile started cannot outlive the run. WaitDelay bounds any I/O that
// outlives the group.
func configureVerificationCommand(cmd *exec.Cmd) {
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
	cmd.WaitDelay = RunKillWaitDelay
}
