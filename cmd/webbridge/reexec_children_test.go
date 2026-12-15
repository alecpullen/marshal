package main

// A re-exec keeps this process's ID, so the children the previous image started
// are still this process's children afterwards — but the os/exec handles that
// would have waited for them died with that image. Nothing in the new image
// holds their exit status, so every one that exits stays a zombie for as long
// as the daemon lives. On strix a handful of re-execs left 43 `<defunct>`
// marshal children under the daemon.
//
// This test drives that mechanism for real: a helper process starts a child it
// never waits for, re-executes itself, and the image on the other side of the
// exec counts the children nobody has collected. `hand-over` is the production
// path; `no-hand-over` is the same exec without it, which is the defect.

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

const (
	// reexecChildrenRoleEnv selects the helper's half of the test. It is set by
	// this test alone, so no ordinary run of the package reaches the roles
	// below.
	reexecChildrenRoleEnv = "WEBBRIDGE_REEXEC_CHILDREN_ROLE"
	// reexecChildrenSelfEnv is the helper's own path: the exec names it.
	reexecChildrenSelfEnv = "WEBBRIDGE_REEXEC_CHILDREN_SELF"
	// reexecChildrenModeEnv selects whether the helper's first image names the
	// children it hands over.
	reexecChildrenModeEnv = "WEBBRIDGE_REEXEC_CHILDREN_MODE"
)

// reexecChildrenRoles dispatches the helper before TestMain, so a copy started
// for one of these roles never reaches the test framework (the same pattern as
// drain_e2e_child_test.go).
func init() {
	switch os.Getenv(reexecChildrenRoleEnv) {
	case "":
		return
	case "start":
		runReexecChildrenStart()
	case "report":
		runReexecChildrenReport()
	}
}

// runReexecChildrenStart is the image that is about to be replaced: it starts a
// child, never waits for it, and re-executes itself.
func runReexecChildrenStart() {
	child := exec.Command("/bin/sh", "-c", "exit 0")
	if err := child.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "reexec-children: start the child: %v\n", err)
		os.Exit(2)
	}
	// No Start-then-Wait: the child's exit is exactly the status this test is
	// about. Give it time to leave so the image on the other side of the exec
	// finds a child that has already gone, which is what an unwaited exit
	// looks like.
	time.Sleep(300 * time.Millisecond)

	env := os.Environ()
	if os.Getenv(reexecChildrenModeEnv) != "no-hand-over" {
		env = handOverChildren(env)
	}
	env = withReexecChildrenEnv(env, reexecChildrenRoleEnv, "report")
	self := os.Getenv(reexecChildrenSelfEnv)
	if err := syscall.Exec(self, []string{self}, env); err != nil {
		fmt.Fprintf(os.Stderr, "reexec-children: exec %s: %v\n", self, err)
		os.Exit(2)
	}
}

// runReexecChildrenReport is the image on the other side of the exec: it runs
// the production start-up step for what it inherited, then counts whatever is
// still unwaited for.
func runReexecChildrenReport() {
	reaper := startInheritedReaper()
	reaped, complete := reaper.waitFor(20 * time.Second)
	fmt.Printf("handedOver=%d reaped=%d complete=%t zombies=%d\n",
		reaper.handedOver(), reaped, complete, countUnwaitedChildren())
	os.Exit(0)
}

// countUnwaitedChildren collects and counts the children that have exited and
// were never waited for. It is the test's own instrument, so it uses the
// bluntest portable wait there is rather than anything production runs: a child
// that is still running has no status to collect, so only the leftovers count.
func countUnwaitedChildren() int {
	waited := 0
	var status syscall.WaitStatus
	for {
		pid, err := syscall.Wait4(-1, &status, syscall.WNOHANG, nil)
		if pid <= 0 || err != nil {
			return waited
		}
		waited++
	}
}

// withReexecChildrenEnv answers env with key set to value, replacing any value
// already there: a duplicate key is read back as the first copy, not the last,
// so appending would make the role the helper started as stick.
func withReexecChildrenEnv(env []string, key, value string) []string {
	out := make([]string, 0, len(env)+1)
	for _, entry := range env {
		if k, _, ok := strings.Cut(entry, "="); ok && k == key {
			continue
		}
		out = append(out, entry)
	}
	return append(out, key+"="+value)
}

// reexecChildrenReport is what the helper's second image printed.
type reexecChildrenReport struct {
	handedOver int
	reaped     int
	complete   bool
	zombies    int
	raw        string
}

// TestAReExecKeepsTheChildrenItInherited: without the hand-over, the child the
// previous image started is still unwaited for on the other side of an exec.
// That is the defect: the new image never collects it, so it stays a zombie for
// good. This is the control for the test below, and it is what the real daemon
// did before the reaper existed.
func TestAReExecKeepsTheChildrenItInherited(t *testing.T) {
	requireReexecChildren(t)
	report := runReexecChildrenHelper(t, "no-hand-over")
	if report.handedOver != 0 || report.reaped != 0 {
		t.Fatalf("the helper handed over %d children and reaped %d without being asked to: %+v",
			report.handedOver, report.reaped, report)
	}
	if report.zombies != 1 {
		t.Fatalf("the re-executed helper reports %d unwaited children, want 1: %s",
			report.zombies, report.raw)
	}
}

// TestAReExecReapsTheChildrenItInherits: the image that replaces the daemon
// inherits the children the previous one started, and collects their exits, so
// none of them is left a zombie.
func TestAReExecReapsTheChildrenItInherits(t *testing.T) {
	requireReexecChildren(t)
	report := runReexecChildrenHelper(t, "hand-over")
	if report.handedOver != 1 {
		t.Fatalf("the re-exec handed over %d children, want the 1 the helper started: %s",
			report.handedOver, report.raw)
	}
	if !report.complete || report.reaped != 1 {
		t.Fatalf("the new image reaped %d of %d inherited children (complete %t), want 1 of 1: %s",
			report.reaped, report.handedOver, report.complete, report.raw)
	}
	if report.zombies != 0 {
		t.Fatalf("the re-executed helper still has %d unwaited children, want none: %s",
			report.zombies, report.raw)
	}
}

// TestTheReaperLeavesTheImagesOwnChildren: the reaper waits for exactly the
// process IDs a re-exec named. A child this image starts itself keeps its own
// handle, and that handle — not the reaper — collects the exit, with the status
// the child actually exited with.
func TestTheReaperLeavesTheImagesOwnChildren(t *testing.T) {
	requireReexecChildren(t)
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("this test needs a shell to start a short-lived child with")
	}

	// A child of this process that a re-exec would have handed over: started,
	// never waited for, and named in the environment the way the previous
	// image names one.
	inherited := exec.Command("/bin/sh", "-c", "sleep 0.2")
	if err := inherited.Start(); err != nil {
		t.Fatalf("start the inherited child: %v", err)
	}
	t.Cleanup(func() { _ = inherited.Process.Kill() })
	t.Setenv(inheritedChildrenEnv, strconv.Itoa(inherited.Process.Pid))

	reaper := startInheritedReaper()
	if reaper == nil {
		t.Fatal("the reaper ignored the child the environment named")
	}

	// A child this image starts for itself, exiting with a status of its own:
	// a reaper that waited for any child would take it, and the handle below
	// would have nothing left to collect.
	own := exec.Command("/bin/sh", "-c", "exit 7")
	if err := own.Start(); err != nil {
		t.Fatalf("start the image's own child: %v", err)
	}
	if err := own.Wait(); err != nil {
		// A child that exits 7 is a wait error in Go's terms: what matters is
		// that the exit was collected at all, and by this handle.
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("waiting for the image's own child: %v", err)
		}
	}
	if code := own.ProcessState.ExitCode(); code != 7 {
		t.Fatalf("the image's own child exited %d, want 7: another waiter collected its status", code)
	}

	reaped, complete := reaper.waitFor(20 * time.Second)
	if !complete {
		t.Fatal("the reaper never finished with the inherited child")
	}
	if reaped != 1 {
		t.Fatalf("the reaper collected %d children, want only the 1 it was handed", reaped)
	}
}

// requireReexecChildren skips on a platform whose children this code cannot
// list, so the test never fails for a reason it is not about.
func requireReexecChildren(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skipf("this test lists a process's children through /proc or the process table; %s has neither", runtime.GOOS)
	}
	// The reaper reports at debug level, which is off by default. Send this
	// process's logging nowhere so a quiet run stays quiet: the helper's own
	// image prints what the test needs on stdout.
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
}

// runReexecChildrenHelper runs the helper's first image and returns what the
// image a re-exec put in its place reported.
func runReexecChildrenHelper(t *testing.T, mode string) reexecChildrenReport {
	t.Helper()
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("this test needs a shell to start a short-lived child with")
	}
	exe, execErr := os.Executable()
	if execErr != nil {
		t.Fatalf("find this test binary: %v", execErr)
	}
	cmd := exec.Command(exe)
	cmd.Env = append(subprocessEnv(t, os.Environ(), t.TempDir()),
		reexecChildrenRoleEnv+"=start",
		reexecChildrenModeEnv+"="+mode,
		reexecChildrenSelfEnv+"="+exe,
	)
	out, runErr := cmd.CombinedOutput()
	if runErr != nil {
		t.Fatalf("the helper failed: %v\n%s", runErr, out)
	}
	report, perr := parseReexecChildrenReport(string(out))
	if perr != nil {
		t.Fatalf("%v\n%s", perr, out)
	}
	return report
}

// parseReexecChildrenReport reads the key=value pairs the helper's second image
// prints.
func parseReexecChildrenReport(out string) (reexecChildrenReport, error) {
	report := reexecChildrenReport{raw: strings.TrimSpace(out)}
	for _, line := range strings.Split(out, "\n") {
		for _, field := range strings.Fields(line) {
			key, value, ok := strings.Cut(field, "=")
			if !ok {
				continue
			}
			switch key {
			case "handedOver":
				report.handedOver, _ = strconv.Atoi(value)
			case "reaped":
				report.reaped, _ = strconv.Atoi(value)
			case "complete":
				report.complete = value == "true"
			case "zombies":
				report.zombies, _ = strconv.Atoi(value)
			}
		}
	}
	if report.raw == "" {
		return report, fmt.Errorf("the re-executed helper printed nothing")
	}
	return report, nil
}
