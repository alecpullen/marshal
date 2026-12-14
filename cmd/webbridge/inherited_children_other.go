//go:build !linux && !darwin

package main

// childrenOfSelf cannot be answered here: this platform has neither /proc nor a
// kinfo_proc table to read a process's children from. A re-exec hands over no
// process IDs, so its inherited children are left unwaited for, exactly as they
// were before this reaper existed.
func childrenOfSelf() ([]int, error) { return nil, nil }

// childPPid cannot be answered here either, so the reaper never waits for a
// process ID it cannot prove is this process's child.
func childPPid(pid int) (int, bool) { return 0, false }
