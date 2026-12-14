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
// exec counts the children nobody has collected.

import (
	"fmt"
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

	self := os.Getenv(reexecChildrenSelfEnv)
	env := withReexecChildrenEnv(os.Environ(), reexecChildrenRoleEnv, "report")
	if err := syscall.Exec(self, []string{self}, env); err != nil {
		fmt.Fprintf(os.Stderr, "reexec-children: exec %s: %v\n", self, err)
		os.Exit(2)
	}
}

// runReexecChildrenReport is the image on the other side of the exec. It counts
// the exited children nobody has waited for: a non-blocking wait for any child
// collects exactly those, and nothing else, because a child that has not left
// yet has no status to collect.
func runReexecChildrenReport() {
	fmt.Printf("zombies=%d\n", countUnwaitedChildren())
	os.Exit(0)
}

// countUnwaitedChildren collects and counts the children that have exited and
// were never waited for. It is the test's own instrument, so it uses the
// bluntest portable wait there is rather than anything production runs.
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
	zombies int
	raw     string
}

// TestAReExecKeepsTheChildrenItInherited: the child the previous image started
// is still unwaited for on the other side of an exec. That is the defect: the
// new image will never collect it, so it stays a zombie for good.
func TestAReExecKeepsTheChildrenItInherited(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skipf("this test counts children through a process table; %s has none it can read", runtime.GOOS)
	}
	report := runReexecChildrenHelper(t)
	if report.zombies != 1 {
		t.Fatalf("the re-executed helper reports %d unwaited children, want 1: %s",
			report.zombies, report.raw)
	}
}

// runReexecChildrenHelper runs the helper's first image and returns what the
// image a re-exec put in its place reported.
func runReexecChildrenHelper(t *testing.T) reexecChildrenReport {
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
			n, err := strconv.Atoi(value)
			if err != nil {
				continue
			}
			switch key {
			case "zombies":
				report.zombies = n
			}
		}
	}
	if report.raw == "" {
		return report, fmt.Errorf("the re-executed helper printed nothing")
	}
	return report, nil
}
