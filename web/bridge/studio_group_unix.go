//go:build linux || darwin

package bridge

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// studioKillWait bounds the wait after the group kill, for any I/O that
// outlives the group.
const studioKillWait = 10 * time.Second

// studioRunInOwnGroup runs the live suite in its own process group and kills
// the whole group when the suite's time is up, so the `flutter_tester` child
// the wrapper starts is not left behind holding the pipe open.
func studioRunInOwnGroup(cmd *exec.Cmd) {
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
	cmd.WaitDelay = studioKillWait
}
