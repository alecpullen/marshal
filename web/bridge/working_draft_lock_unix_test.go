//go:build linux || darwin

package bridge

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestWorkingDraftStoreReopensOverADeadOwnersLockFile proves a store left locked
// by a process that is gone reopens. Recovering what a crash interrupted is this
// store's reason to exist, and refusing to start would silently disable that
// recovery until somebody deleted a file from the state directory by hand. The
// kernel released the flock when that process exited, so nothing has to reclaim
// anything.
func TestWorkingDraftStoreReopensOverADeadOwnersLockFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "working-drafts")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	owner := workingDraftLockContent(exitedProcessPID(t), []byte(strings.Repeat("a", 32)))
	if err := os.WriteFile(filepath.Join(dir, workingDraftLockName), []byte(owner), 0600); err != nil {
		t.Fatal(err)
	}

	s, err := OpenWorkingDraftStore(dir, workingDraftTestClock())
	if err != nil {
		t.Fatalf("open over a dead owner's lock file: %v", err)
	}
	defer s.Close()
	if _, err := s.Create("/projects/alpha", "req-1", WorkingDraftContent{Title: "t", Plan: "p"}); err != nil {
		t.Fatalf("create after reopening: %v", err)
	}
}

// TestFlockConcurrentAcquireRejectsSecondOwner is the invariant the lock exists
// for: one owner at a time, and the refusal is the kernel's, not a guess about
// whether a file's contents name a live process. Closing the first owner
// releases the lock, and the second then opens.
func TestFlockConcurrentAcquireRejectsSecondOwner(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "working-drafts")
	first, err := OpenWorkingDraftStore(dir, workingDraftTestClock())
	if err != nil {
		t.Fatalf("first open: %v", err)
	}
	second, err := OpenWorkingDraftStore(dir, workingDraftTestClock())
	if err == nil {
		_ = second.Close()
		_ = first.Close()
		t.Fatal("a second store opened while the first held the lock")
	}
	if !errors.Is(err, ErrWorkingDraftUnavailable) {
		t.Fatalf("second open: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("close first: %v", err)
	}
	second, err = OpenWorkingDraftStore(dir, workingDraftTestClock())
	if err != nil {
		t.Fatalf("open after the first released: %v", err)
	}
	defer second.Close()
	// The backlog store shares the helper, and shares the refusal.
	s, err := OpenBacklogStore(filepath.Join(t.TempDir(), "factory"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if other, err := OpenBacklogStore(filepath.Dir(s.lockPath), nil); err == nil {
		_ = other.Close()
		t.Fatal("a second backlog store opened while the first held the lock")
	}
}

// TestFlockIgnoresLeftoverLockContent: ownership is the kernel's flock, so the
// bytes in the file decide nothing. A file carrying an opaque token from an
// older bridge, a half-written note, or a live process's note without a holder
// is an unlocked file, and the store opens over it. (Before the flock, each of
// these was a reason to refuse, and the reclaim path that followed was the race
// this test replaces.)
func TestFlockIgnoresLeftoverLockContent(t *testing.T) {
	for name, content := range map[string]string{
		"live pid":         workingDraftLockContent(os.Getpid(), []byte(strings.Repeat("b", 32))),
		"opaque token":     strings.Repeat("c", 32),
		"half written":     workingDraftLockPIDPrefix + "1\n",
		"unparsable owner": workingDraftLockPIDPrefix + "not-a-pid\n" + strings.Repeat("d", workingDraftLockTokenLength) + "\n",
	} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "working-drafts")
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			lockPath := filepath.Join(dir, workingDraftLockName)
			if err := os.WriteFile(lockPath, []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
			s, err := OpenWorkingDraftStore(dir, workingDraftTestClock())
			if err != nil {
				t.Fatalf("open over an unlocked lock file: %v", err)
			}
			// The note is rewritten by this owner, so a stale note never reads
			// as the current owner's.
			raw, err := os.ReadFile(lockPath)
			if err != nil {
				t.Fatal(err)
			}
			if want := workingDraftLockPIDPrefix + strconv.Itoa(os.Getpid()) + "\n"; !strings.HasPrefix(string(raw), want) {
				t.Fatalf("the lock note does not name this owner: %q", raw)
			}
			if err := s.Close(); err != nil {
				t.Fatalf("close: %v", err)
			}
			// Closing releases the kernel lock and leaves the file, so the
			// next opener is neither blocked nor forced to unlink anything.
			if lockHeld(t, lockPath) {
				t.Fatal("close left the lock held")
			}
			if _, err := os.Stat(lockPath); err != nil {
				t.Fatalf("close removed the lock file: %v", err)
			}
		})
	}
}

// exitedProcessPID starts a process, waits for it, and returns its PID, so a
// test can present a lock note whose writer is provably gone.
func exitedProcessPID(t *testing.T) int {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start helper process: %v", err)
	}
	pid := cmd.Process.Pid
	if err := cmd.Wait(); err != nil {
		t.Fatalf("wait for helper process: %v", err)
	}
	return pid
}
