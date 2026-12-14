//go:build linux

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// childrenOfSelf answers this process's children — the ones it started and has
// not waited for, live or already exited — from /proc. Every thread lists the
// children it started in /proc/self/task/<tid>/children, so a child started on a
// thread that has since gone is still named here, and a child that has exited
// but not been waited for is named too: it stays a child until it is reaped.
func childrenOfSelf() ([]int, error) {
	tasks, err := filepath.Glob("/proc/self/task/*/children")
	if err != nil {
		return nil, err
	}
	if len(tasks) == 0 {
		// A kernel built without CONFIG_PROC_CHILDREN has no such file.
		return childrenOfSelfByScan()
	}
	seen := make(map[int]bool)
	var pids []int
	read := 0
	for _, path := range tasks {
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			// The thread exited between the glob and the read.
			continue
		}
		read++
		for _, field := range strings.Fields(string(data)) {
			pid, perr := strconv.Atoi(field)
			if perr != nil || pid <= 0 || seen[pid] {
				continue
			}
			seen[pid] = true
			pids = append(pids, pid)
		}
	}
	if read == 0 {
		return childrenOfSelfByScan()
	}
	return pids, nil
}

// childrenOfSelfByScan answers the same question by reading every process's
// parent out of /proc/<pid>/stat: the fallback for a kernel without the children
// file.
func childrenOfSelfByScan() ([]int, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, fmt.Errorf("read /proc: %w", err)
	}
	self := os.Getpid()
	var pids []int
	for _, entry := range entries {
		pid, perr := strconv.Atoi(entry.Name())
		if perr != nil || pid <= 0 || pid == self {
			continue
		}
		if ppid, ok := childPPid(pid); ok && ppid == self {
			pids = append(pids, pid)
		}
	}
	return pids, nil
}

// childPPid answers pid's parent from /proc/<pid>/stat, and false when pid does
// not exist. The command name can hold spaces and parentheses, so the fields
// after the last ')' are the ones counted: the first is the state, the second
// the parent.
func childPPid(pid int) (int, bool) {
	data, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return 0, false
	}
	line := string(data)
	end := strings.LastIndexByte(line, ')')
	if end < 0 {
		return 0, false
	}
	fields := strings.Fields(line[end+1:])
	if len(fields) < 2 {
		return 0, false
	}
	ppid, perr := strconv.Atoi(fields[1])
	if perr != nil {
		return 0, false
	}
	return ppid, true
}
