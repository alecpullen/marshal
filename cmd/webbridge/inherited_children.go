package main

// A re-exec keeps this process's ID, so every child the previous image started
// is still this process's child afterwards — but the os/exec handles that would
// have waited for them died with that image. Nothing new holds their exit
// status, so each one that exits stays a zombie for as long as the daemon
// lives: on strix a handful of re-execs left 43 `<defunct>` marshal children
// under the daemon.
//
// The set cannot be discovered after the exec. By then this image has started
// children of its own, and a wait-for-any-child loop would collect their exits
// before the handles that own them do. So the image that is about to be
// replaced names the children it hands over — in the environment, which the
// existing re-exec already carries across the exec, so the unit gains no flag —
// and the new image waits for exactly those process IDs.
//
// Both images are the same program, so the naming happens in handOverChildren
// on the way into execSelf (main) and the reaping in startInheritedReaper at the
// top of the next start.

import (
	"errors"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// inheritedChildrenEnv carries the process IDs a re-exec hands to the image
// that replaces it, comma separated: the children this image started and never
// waited for.
const inheritedChildrenEnv = "WEBBRIDGE_INHERITED_CHILDREN"

// childrenOfSelf and childPPid, which name this process's children and prove a
// process ID is one of them, are platform-specific: /proc on Linux, the process
// table on macOS, and neither on a platform that has no way to answer.

// handOverChildren is the environment a re-exec passes to the image replacing
// this one: this process's own, plus the children this image started and never
// waited for. Without them the new image has no way to collect their exits.
//
// An error naming the children is not a reason to refuse the restart — the
// image is replaced either way — so it is reported and the restart goes ahead
// with no children named, exactly as it did before this existed.
func handOverChildren(env []string) []string {
	out := withoutEnv(env, inheritedChildrenEnv)
	pids, err := childrenOfSelf()
	if err != nil {
		slog.Default().Warn("webbridge: the re-exec cannot list the children it hands over", "err", err)
		return out
	}
	if len(pids) == 0 {
		return out
	}
	fields := make([]string, 0, len(pids))
	for _, pid := range pids {
		fields = append(fields, strconv.Itoa(pid))
	}
	slog.Default().Debug("webbridge: handing children to the image that replaces this one", "count", len(pids))
	return append(out, inheritedChildrenEnv+"="+strings.Join(fields, ","))
}

// withoutEnv answers env without key, so a hand-over never leaves the previous
// image's value behind it: a duplicate key reads back as its first copy.
func withoutEnv(env []string, key string) []string {
	out := make([]string, 0, len(env))
	for _, entry := range env {
		if k, _, ok := strings.Cut(entry, "="); ok && k == key {
			continue
		}
		out = append(out, entry)
	}
	return out
}

// parseInheritedChildren reads the process IDs a re-exec named, skipping
// anything that is not one: a damaged hand-over reaps what it can name rather
// than nothing at all.
func parseInheritedChildren(value string) []int {
	var pids []int
	for _, field := range strings.Split(value, ",") {
		pid, err := strconv.Atoi(strings.TrimSpace(field))
		if err != nil || pid <= 0 {
			continue
		}
		pids = append(pids, pid)
	}
	return pids
}

// inheritedReaper waits for the children a re-exec handed over. It is the only
// waiter for them: os/exec's handles in this image own their own children, and
// a wait for any child would collect those instead.
type inheritedReaper struct {
	recorded int
	done     chan struct{}
	count    int32
}

// startInheritedReaper starts waiting for the children this image inherited
// across an exec, and returns nil when it inherited none. It is called at the
// top of a start, before this image begins a child of its own, so a recorded
// process ID cannot yet have been reused by one.
//
// The variable is consumed here: a process this image starts must not inherit a
// list of process IDs that are not its to wait for.
func startInheritedReaper() *inheritedReaper {
	pids := parseInheritedChildren(os.Getenv(inheritedChildrenEnv))
	_ = os.Unsetenv(inheritedChildrenEnv)
	if len(pids) == 0 {
		return nil
	}
	r := &inheritedReaper{recorded: len(pids), done: make(chan struct{})}
	go r.run(pids)
	return r
}

// run waits for each handed-over process ID on its own, so a child that is
// still working does not hold up the others' collection, and reports the
// total once every one of them has been accounted for.
func (r *inheritedReaper) run(pids []int) {
	var wg sync.WaitGroup
	for _, pid := range pids {
		wg.Add(1)
		go func(pid int) {
			defer wg.Done()
			if reapChild(pid) {
				atomic.AddInt32(&r.count, 1)
			}
		}(pid)
	}
	wg.Wait()
	slog.Default().Debug("webbridge: reaped the children inherited across a re-exec",
		"reaped", r.reapedCount(), "handedOver", r.recorded)
	close(r.done)
}

// reapChild waits for exactly pid and collects its exit status, reporting
// whether it collected one. A process ID that is gone, or that is no longer
// this process's child, is left alone: waiting on it would fail, and if the ID
// had been reused it would take the exit status of a child another handle owns.
func reapChild(pid int) bool {
	var status syscall.WaitStatus
	for {
		ppid, ok := childPPid(pid)
		if !ok || ppid != os.Getpid() {
			return false
		}
		if _, err := syscall.Wait4(pid, &status, 0, nil); err != nil {
			if errors.Is(err, syscall.EINTR) {
				continue
			}
			return false
		}
		return true
	}
}

// reapedCount answers how many of the handed-over children have been collected
// so far, and is safe on the reaper a start that inherited nothing has (nil).
func (r *inheritedReaper) reapedCount() int {
	if r == nil {
		return 0
	}
	return int(atomic.LoadInt32(&r.count))
}

// handedOver answers how many children the re-exec named, and is safe on nil.
func (r *inheritedReaper) handedOver() int {
	if r == nil {
		return 0
	}
	return r.recorded
}

// waitFor waits up to timeout for the handed-over children to be collected and
// answers how many were collected, and whether every one of them was. It exists
// for the tests: a start never blocks on the reaper.
func (r *inheritedReaper) waitFor(timeout time.Duration) (int, bool) {
	if r == nil {
		return 0, true
	}
	select {
	case <-r.done:
		return r.reapedCount(), true
	case <-time.After(timeout):
		return r.reapedCount(), false
	}
}
