//go:build !linux

package bridge

// workerProcessReader reports nothing on a platform with no /proc: whether the
// daemon runs in a systemd service group cannot be read, so the worker
// leftover sweep does nothing (P4).
func workerProcessReader(proc string, self int) (list func() []workerProcess, read func(int) (workerProcess, bool), ok bool) {
	return nil, nil, false
}

// workerServiceGroup names no service group on a platform with no
// /proc/<pid>/cgroup.
func workerServiceGroup(cgroup string) (string, bool) { return "", false }

// signalWorkerProcess is never reached where workerProcessReader answers
// false.
func signalWorkerProcess(pid int, force bool) error { return nil }
