//go:build windows

package extagent

import (
	"errors"
	"os"
	"os/exec"
)

// setProcessGroup does nothing here: there is no process group to put the
// program in, so it ends alone.
func setProcessGroup(cmd *exec.Cmd) {}

// terminateGroup asks the program to end.
func terminateGroup(cmd *exec.Cmd) error { return killGroup(cmd) }

// killGroup ends the program.
func killGroup(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	if err := cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return err
	}
	return nil
}
