//go:build !linux && !darwin && !freebsd && !openbsd && !dragonfly && !netbsd && !solaris

package ocr

import "os/exec"

// platformSupported is false on platforms without the Unix process-group
// isolation this runner requires; Run fails closed instead of launching OCR.
func platformSupported() bool { return false }

func configureProcessGroup(cmd *exec.Cmd) {}

func killProcessGroup(cmd *exec.Cmd) {
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}

func processAlive(pid int) bool { return false }
