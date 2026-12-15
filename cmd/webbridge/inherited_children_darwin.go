//go:build darwin

package main

import (
	"os"

	"golang.org/x/sys/unix"
)

// childrenOfSelf answers this process's children — the ones it started and has
// not waited for, live or already exited — from the kernel's process table:
// macOS has no /proc, and a kinfo_proc carries the parent of every process.
func childrenOfSelf() ([]int, error) {
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil, err
	}
	self := int32(os.Getpid())
	var pids []int
	for _, proc := range procs {
		if proc.Eproc.Ppid == self && proc.Proc.P_pid != self {
			pids = append(pids, int(proc.Proc.P_pid))
		}
	}
	return pids, nil
}

// childPPid answers pid's parent, and false when pid does not exist.
func childPPid(pid int) (int, bool) {
	proc, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || proc.Proc.P_pid != int32(pid) {
		return 0, false
	}
	return int(proc.Eproc.Ppid), true
}
