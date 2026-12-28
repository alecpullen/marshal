package ocr

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// runLeaseHelper is the child-process mode of TestOCRLease: it acquires the
// host lease in one private state directory and reports whether it got it.
// The "hold" mode keeps the lease until the parent kills the process, which is
// the abrupt owner exit a fresh claim must recover from.
func runLeaseHelper(args []string) int {
	if len(args) < 3 {
		return 2
	}
	mode, dir, out := args[0], args[1], args[2]
	lease, err := AcquireLease(context.Background(), dir, 1)
	if err != nil {
		code := string(CodeOf(err))
		if code == "" {
			code = "error"
		}
		_ = os.WriteFile(out, []byte("error:"+code), 0o600)
		return 3
	}
	if mode == "claim" {
		_ = lease.Release()
		_ = os.WriteFile(out, []byte("ok"), 0o600)
		return 0
	}
	_ = os.WriteFile(out, []byte("ready"), 0o600)
	time.Sleep(30 * time.Second)
	_ = lease.Release()
	return 0
}

func TestTheHostHasTwoSlots(t *testing.T) {
	if !platformSupported() {
		t.Skip("advisory file locks are unsupported on this platform")
	}
	state := filepath.Join(t.TempDir(), "ocr-state")
	first, err := AcquireLease(context.Background(), state, 2)
	if err != nil {
		t.Fatalf("first claim: %v", err)
	}
	second, err := AcquireLease(context.Background(), state, 2)
	if err != nil {
		t.Fatalf("second claim: %v", err)
	}
	if _, err := AcquireLease(context.Background(), state, 2); CodeOf(err) != CodeBusy {
		t.Fatalf("third claim = %v (code %q), want %q", err, CodeOf(err), CodeBusy)
	}
	if err := first.Release(); err != nil {
		t.Fatalf("release first: %v", err)
	}
	third, err := AcquireLease(context.Background(), state, 2)
	if err != nil {
		t.Fatalf("claim after releasing the first: %v", err)
	}
	if err := third.Release(); err != nil {
		t.Fatalf("release third: %v", err)
	}
	if err := second.Release(); err != nil {
		t.Fatalf("release second: %v", err)
	}
	fourth, err := AcquireLease(context.Background(), state, 2)
	if err != nil {
		t.Fatalf("claim after releasing the second: %v", err)
	}
	if err := fourth.Release(); err != nil {
		t.Fatalf("release fourth: %v", err)
	}
}

func TestTheFirstSlotKeepsItsFile(t *testing.T) {
	if !platformSupported() {
		t.Skip("advisory file locks are unsupported on this platform")
	}
	state := filepath.Join(t.TempDir(), "ocr-state")
	lease, err := AcquireLease(context.Background(), state, 2)
	if err != nil {
		t.Fatalf("first claim: %v", err)
	}
	defer lease.Release()
	if _, err := os.Lstat(filepath.Join(state, "ocr-host.lock")); err != nil {
		t.Fatalf("first slot did not use %s: %v", leaseFileName, err)
	}
	if _, err := os.Lstat(filepath.Join(state, "ocr-host-2.lock")); err == nil {
		t.Fatal("first claim created the second slot's file")
	}
}

func TestWaitLeaseTakesTheSlotWhenItIsFree(t *testing.T) {
	if !platformSupported() {
		t.Skip("advisory file locks are unsupported on this platform")
	}
	state := filepath.Join(t.TempDir(), "ocr-state")
	lease, err := WaitLease(context.Background(), state, 1, time.Second)
	if err != nil {
		t.Fatalf("WaitLease on a free slot: %v", err)
	}
	if err := lease.Release(); err != nil {
		t.Fatalf("release: %v", err)
	}
}

func TestWaitLeaseGivesUpAfterItsWait(t *testing.T) {
	if !platformSupported() {
		t.Skip("advisory file locks are unsupported on this platform")
	}
	state := filepath.Join(t.TempDir(), "ocr-state")
	held, err := AcquireLease(context.Background(), state, 1)
	if err != nil {
		t.Fatalf("AcquireLease: %v", err)
	}
	defer held.Release()
	const wait = 60 * time.Millisecond
	start := time.Now()
	_, err = WaitLease(context.Background(), state, 1, wait)
	if CodeOf(err) != CodeBusy {
		t.Fatalf("WaitLease while held = %v (code %q), want %q", err, CodeOf(err), CodeBusy)
	}
	if elapsed := time.Since(start); elapsed < wait {
		t.Fatalf("WaitLease gave up after %s, want at least %s", elapsed, wait)
	}
}

func TestWaitLeaseStopsWhenCancelled(t *testing.T) {
	if !platformSupported() {
		t.Skip("advisory file locks are unsupported on this platform")
	}
	state := filepath.Join(t.TempDir(), "ocr-state")
	held, err := AcquireLease(context.Background(), state, 1)
	if err != nil {
		t.Fatalf("AcquireLease: %v", err)
	}
	defer held.Release()
	ctx, cancel := context.WithCancel(context.Background())
	start := time.Now()
	go func() {
		time.Sleep(30 * time.Millisecond)
		cancel()
	}()
	_, err = WaitLease(ctx, state, 1, 5*time.Second)
	if CodeOf(err) != CodeCancelled {
		t.Fatalf("cancelled WaitLease = %v (code %q), want %q", err, CodeOf(err), CodeCancelled)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("WaitLease returned %s after cancellation, want prompt", elapsed)
	}
}

func TestOCRLease(t *testing.T) {
	if !platformSupported() {
		t.Skip("advisory file locks are unsupported on this platform")
	}

	t.Run("two processes on one private state directory: the second is busy and abrupt exit frees the slot", func(t *testing.T) {
		root := t.TempDir()
		state := filepath.Join(root, "ocr-state")
		if err := os.MkdirAll(state, 0o700); err != nil {
			t.Fatal(err)
		}
		ready := filepath.Join(root, "ready")
		holder := exec.Command(os.Args[0], "lease-helper", "hold", state, ready)
		if err := holder.Start(); err != nil {
			t.Fatalf("start holder: %v", err)
		}
		t.Cleanup(func() {
			_ = holder.Process.Kill()
			_, _ = holder.Process.Wait()
		})
		waitForFile(t, ready, 10*time.Second)

		// A second process sharing the state directory gets busy at once.
		result := filepath.Join(root, "second")
		second := exec.Command(os.Args[0], "lease-helper", "claim", state, result)
		_ = second.Run() // exit status 3 is the busy outcome; the file names it
		data, err := os.ReadFile(result)
		if err != nil {
			t.Fatal(err)
		}
		if got := string(data); got != "error:"+string(CodeBusy) {
			t.Fatalf("second process = %q, want busy", got)
		}

		// This process gets busy too while the owner lives.
		if _, err := AcquireLease(context.Background(), state, 1); CodeOf(err) != CodeBusy {
			t.Fatalf("in-process claim while held: %v, want busy", err)
		}

		// Abrupt owner exit (SIGKILL): the OS releases the lock, no PID
		// guessing involved, so a fresh claim succeeds.
		if err := holder.Process.Kill(); err != nil {
			t.Fatalf("kill holder: %v", err)
		}
		_, _ = holder.Process.Wait()
		lease, err := AcquireLease(context.Background(), state, 1)
		if err != nil {
			t.Fatalf("fresh claim after abrupt owner exit: %v", err)
		}
		if err := lease.Release(); err != nil {
			t.Fatalf("release: %v", err)
		}
	})

	t.Run("context cancellation propagates and a fresh claim succeeds", func(t *testing.T) {
		state := filepath.Join(t.TempDir(), "ocr-state")
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := AcquireLease(ctx, state, 1); CodeOf(err) != CodeCancelled {
			t.Fatalf("cancelled claim: err = %v (code %q), want %q", err, CodeOf(err), CodeCancelled)
		}
		lease, err := AcquireLease(context.Background(), state, 1)
		if err != nil {
			t.Fatalf("fresh claim: %v", err)
		}
		defer lease.Release()
		if _, err := AcquireLease(context.Background(), state, 1); CodeOf(err) != CodeBusy {
			t.Fatalf("second in-process claim: err = %v (code %q), want %q", err, CodeOf(err), CodeBusy)
		}
	})

	t.Run("no cross-user writable path", func(t *testing.T) {
		unsafe := t.TempDir()
		if err := os.Chmod(unsafe, 0o777); err != nil {
			t.Fatal(err)
		}
		if _, err := AcquireLease(context.Background(), unsafe, 1); err == nil {
			t.Fatal("claimed a lease in a world-writable directory")
		}

		// A symlinked state path is refused too: it is not a real directory
		// the user owns.
		target := t.TempDir()
		link := filepath.Join(t.TempDir(), "state-link")
		if err := os.Symlink(target, link); err != nil {
			t.Skipf("symlink unsupported: %v", err)
		}
		if _, err := AcquireLease(context.Background(), link, 1); err == nil {
			t.Fatal("claimed a lease through a symlinked state directory")
		}

		state := filepath.Join(t.TempDir(), "ocr-state")
		lease, err := AcquireLease(context.Background(), state, 1)
		if err != nil {
			t.Fatalf("AcquireLease: %v", err)
		}
		defer lease.Release()
		if st, err := os.Lstat(state); err != nil || st.Mode().Perm() != 0o700 {
			t.Fatalf("state directory mode = %v, %v; want 0700", st.Mode().Perm(), err)
		}
		lockPath := filepath.Join(state, leaseFileName)
		if st, err := os.Lstat(lockPath); err != nil || st.Mode().Perm() != 0o600 {
			t.Fatalf("lock file mode = %v, %v; want 0600", st.Mode().Perm(), err)
		}
	})
}
