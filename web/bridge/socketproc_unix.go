//go:build linux || darwin

package bridge

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// processPollInterval bounds how often a process this daemon does not own is
// checked for exit.
var processPollInterval = 250 * time.Millisecond

// notListening reports whether a dial error means nothing is listening on the
// path: the socket file is gone, or it is there and refuses every connection
// because the process that bound it is gone. A dial that timed out is neither —
// something is listening and busy — so it proves nothing about a record.
func notListening(err error) bool {
	return errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED)
}

// setProcessGroup starts cmd in a process group of its own, so a signal to the
// daemon's group — a service manager stopping the unit, a Ctrl-C at a terminal
// — does not reach an agent that is meant to outlive it (fast restart, R1).
func setProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// signalProcessGroup delivers sig to pid's whole group. The agent is its own
// group leader, so the group id is the pid.
func signalProcessGroup(pid int, sig os.Signal) error {
	sysSig, ok := sig.(syscall.Signal)
	if !ok {
		sysSig = syscall.SIGTERM
	}
	if err := syscall.Kill(-pid, sysSig); err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	return nil
}

// killProcessGroup force-terminates pid's whole group.
func killProcessGroup(pid int) error {
	if err := syscall.Kill(-pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	return nil
}

// processAlive reports whether pid names a live process. A process that exists
// but belongs to another user answers EPERM, which is alive: the daemon only
// ever asks about its own agents, so the distinction only matters for a PID the
// record got wrong, and treating it as alive fails closed.
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// processGroupOf is pid's process group id, or -1 when it cannot be read. A
// socket-served agent is its own group leader, which is what lets a kill reach
// everything it started.
func processGroupOf(pid int) int {
	pgid, err := syscall.Getpgid(pid)
	if err != nil {
		return -1
	}
	return pgid
}

// waitForProcess blocks until pid exits.
//
// A process this daemon started — or an earlier image of this same process
// started, which a re-exec keeps — is our child, and wait4 reaps it by id. A
// process another daemon process started (after a service-manager restart) is
// not our child: wait4 answers ECHILD at once, and it is polled instead, since
// there is no status of ours to collect.
func waitForProcess(pid int) error {
	if pid <= 0 {
		return nil
	}
	var status syscall.WaitStatus
	for {
		reaped, err := syscall.Wait4(pid, &status, 0, nil)
		switch {
		case err == nil && reaped == pid:
			return nil
		case errors.Is(err, syscall.EINTR):
			continue
		case errors.Is(err, syscall.ECHILD):
			return pollProcess(pid)
		case errors.Is(err, syscall.ESRCH):
			return nil
		case err != nil:
			return err
		default:
			// Wait4 returned without error and without reaping this pid;
			// treat it as gone rather than spin.
			return nil
		}
	}
}

// pollProcess waits for a process this daemon cannot reap by polling it.
func pollProcess(pid int) error {
	for processAlive(pid) {
		time.Sleep(processPollInterval)
	}
	return nil
}
