//go:build !windows

package sandbox

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// configureProcessGroup sets the child's process group so that
// terminateProcessTree can kill the entire tree (including
// grandchildren) rather than just the direct child.
func configureProcessGroup(cmd *exec.Cmd) {
	if cmd.Process != nil {
		return // already started
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
}

// terminateProcessTree sends SIGTERM to the process group, polls at
// 50 ms intervals until the grace deadline, and sends SIGKILL if the
// group still exists. After the PGID SIGKILL, it also sends SIGKILL to
// the direct child PID as a fallback against grandchildren (or the child
// itself) that may have escaped the PGID via setpgid. ESRCH (process
// already gone) is treated as success.
func terminateProcessTree(cmd *exec.Cmd, grace time.Duration) error {
	if cmd.Process == nil {
		return nil
	}
	pid := cmd.Process.Pid
	negPID := -pid
	// A child that called setsid escapes the process group, and bubblewrap's
	// sandbox monitor does exactly that. Snapshot the descendants before
	// signalling so the force-kill step can reach them even after their parent
	// exits and they are reparented.
	descendants := descendantPIDs(pid)

	// Step 1: attempt graceful SIGTERM.
	if err := syscall.Kill(negPID, syscall.SIGTERM); err == syscall.ESRCH {
		killPIDs(descendants)
		return nil // already gone
	}

	// Step 2: poll for process-group exit until the grace deadline.
	deadline := time.Now().Add(grace)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(negPID, 0); err == syscall.ESRCH {
			killPIDs(descendants)
			return nil // gone
		}
		time.Sleep(50 * time.Millisecond)
	}

	// Step 3: grace expired — force kill the process group.
	pgidErr := syscall.Kill(negPID, syscall.SIGKILL)

	// Step 4: fallback — force kill the direct child PID and every descendant
	// captured before the graceful signal. This handles grandchildren (or the
	// child itself) that escaped the PGID via setpgid or setsid, and ensures
	// the child process is definitely dead even if the PGID kill failed.
	killPIDs(descendants)
	childErr := killDirectPID(pid)

	// ESRCH on either kill is fine (process already gone).
	if childErr != nil {
		return childErr
	}
	if pgidErr != nil && pgidErr != syscall.ESRCH {
		return pgidErr
	}
	return nil
}

// killDirectPID sends SIGKILL to a single PID. ESRCH (process already
// gone) is treated as success. Returns any other error.
func killDirectPID(pid int) error {
	err := syscall.Kill(pid, syscall.SIGKILL)
	if err == syscall.ESRCH {
		return nil
	}
	return err
}

// killPIDs force-kills each captured descendant, deepest last. Every kill is
// best-effort: a process that already exited is no error.
func killPIDs(pids []int) {
	for i := len(pids) - 1; i >= 0; i-- {
		_ = killDirectPID(pids[i])
	}
}

// descendantPIDs walks /proc for every process descended from pid. It is
// best-effort: an unreadable /proc yields no descendants rather than an error.
func descendantPIDs(pid int) []int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	children := make(map[int][]int)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		child, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		raw, err := os.ReadFile("/proc/" + entry.Name() + "/status")
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(raw), "\n") {
			if !strings.HasPrefix(line, "PPid:") {
				continue
			}
			parent, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "PPid:")))
			if err == nil {
				children[parent] = append(children[parent], child)
			}
			break
		}
	}
	var out []int
	queue := append([]int(nil), children[pid]...)
	for len(queue) > 0 {
		next := queue[0]
		queue = queue[1:]
		out = append(out, next)
		queue = append(queue, children[next]...)
	}
	return out
}
