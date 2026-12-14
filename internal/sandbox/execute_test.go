package sandbox

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"

	"marshal/internal/tools/native"
	"marshal/internal/tools/registry"
)

func TestExecuteCommandBoundedOutput(t *testing.T) {
	// Emit 64 bytes per stream with an 8-byte limit.
	var stdoutObs, stderrObs bytes.Buffer

	cmd := exec.Command("/bin/sh", "-lc",
		`echo 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa' && `+
			`echo 'bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb' >&2`)

	ctx := context.Background()
	req := native.CommandRequest{
		MaxOutputBytes: 8,
		Stdout:         &stdoutObs,
		Stderr:         &stderrObs,
	}

	result, err := executeCommand(ctx, cmd, req, registry.SandboxMeta{})
	if err != nil {
		t.Fatalf("executeCommand: %v", err)
	}
	if len(result.Stdout) > 8 {
		t.Fatalf("stdout len = %d, want <= 8", len(result.Stdout))
	}
	if len(result.Stderr) > 8 {
		t.Fatalf("stderr len = %d, want <= 8", len(result.Stderr))
	}
	if !result.Meta.OutputTruncated {
		t.Fatal("OutputTruncated should be true")
	}
	// Observers must also be bounded to 8 bytes.
	if stdoutObs.Len() > 8 {
		t.Fatalf("stdout observer len = %d, want <= 8", stdoutObs.Len())
	}
	if stderrObs.Len() > 8 {
		t.Fatalf("stderr observer len = %d, want <= 8", stderrObs.Len())
	}
}

func TestExecuteCommandCallsOnStartOnce(t *testing.T) {
	cmd := exec.Command("/bin/sh", "-lc", "echo hello")

	var calls int
	var calledPid int

	ctx := context.Background()
	req := native.CommandRequest{
		OnStart: func(pid int) {
			calls++
			calledPid = pid
		},
	}

	_, err := executeCommand(ctx, cmd, req, registry.SandboxMeta{})
	if err != nil {
		t.Fatalf("executeCommand: %v", err)
	}
	if calls != 1 {
		t.Fatalf("OnStart called %d times, want 1", calls)
	}
	if calledPid <= 0 {
		t.Fatalf("OnStart called with invalid pid %d", calledPid)
	}
}

func TestExecuteCommandDurationSet(t *testing.T) {
	// DurationMS truncates to whole milliseconds, so the command sleeps to
	// keep a sub-millisecond run from reporting 0 and failing on machine speed.
	cmd := exec.Command("/bin/sh", "-lc", "sleep 0.05; echo hello")

	ctx := context.Background()
	req := native.CommandRequest{}

	result, err := executeCommand(ctx, cmd, req, registry.SandboxMeta{})
	if err != nil {
		t.Fatalf("executeCommand: %v", err)
	}
	if result.Meta.DurationMS <= 0 {
		t.Fatalf("DurationMS = %d, want > 0", result.Meta.DurationMS)
	}
}

func TestExecuteCommandExitCode(t *testing.T) {
	cmd := exec.Command("/bin/sh", "-lc", "exit 42")
	ctx := context.Background()
	result, err := executeCommand(ctx, cmd, native.CommandRequest{}, registry.SandboxMeta{})
	// err is non-nil for non-zero exit code from Wait.
	if err == nil {
		t.Fatal("expected error for exit 42")
	}
	if result.ExitCode != 42 {
		t.Fatalf("ExitCode = %d, want 42", result.ExitCode)
	}
}

func TestExecuteCommandCancellationReason(t *testing.T) {
	cmd := exec.Command("/bin/sh", "-lc", "sleep 30")

	ctx, cancel := context.WithCancel(context.Background())
	req := native.CommandRequest{}

	done := make(chan struct{})
	go func() {
		defer close(done)
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()

	result, err := executeCommand(ctx, cmd, req, registry.SandboxMeta{})
	<-done

	if err == nil {
		t.Fatal("expected error from cancelled command")
	}
	if result.Meta.KilledReason != "cancelled" {
		t.Fatalf("KilledReason = %q, want %q", result.Meta.KilledReason, "cancelled")
	}
}

func TestExecuteCommandTimeoutReason(t *testing.T) {
	cmd := exec.Command("/bin/sh", "-lc", "sleep 30")

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	req := native.CommandRequest{}

	result, err := executeCommand(ctx, cmd, req, registry.SandboxMeta{})
	if err == nil {
		t.Fatal("expected error from timed out command")
	}
	if result.Meta.KilledReason != "timeout" {
		t.Fatalf("KilledReason = %q, want %q", result.Meta.KilledReason, "timeout")
	}
}

func TestExecuteCommandRetainOutputTailKeepsLateMarkers(t *testing.T) {
	const limit = 16
	const filler = "aaaaaaaaaaaaaaaaaaaaaaaa" // 24 bytes, past the cap on its own
	var stdoutObs, stderrObs bytes.Buffer

	cmd := exec.Command("/bin/sh", "-lc",
		`printf '`+filler+`'; printf 'late-marker'; `+
			`printf 'bbbbbbbbbbbbbbbbbbbbbbbb' >&2; printf 'late-stderr' >&2`)

	req := native.CommandRequest{
		MaxOutputBytes:   limit,
		RetainOutputTail: true,
		Stdout:           &stdoutObs,
		Stderr:           &stderrObs,
	}

	result, err := executeCommand(context.Background(), cmd, req, registry.SandboxMeta{})
	if err != nil {
		t.Fatalf("executeCommand: %v", err)
	}
	if len(result.Stdout) != limit {
		t.Fatalf("stdout len = %d, want %d", len(result.Stdout), limit)
	}
	if len(result.Stderr) != limit {
		t.Fatalf("stderr len = %d, want %d", len(result.Stderr), limit)
	}
	if !strings.HasSuffix(result.Stdout, "late-marker") {
		t.Fatalf("stdout = %q, want the late marker retained", result.Stdout)
	}
	if !strings.HasSuffix(result.Stderr, "late-stderr") {
		t.Fatalf("stderr = %q, want the late marker retained", result.Stderr)
	}
	if !result.Meta.OutputTruncated {
		t.Fatal("OutputTruncated should be true")
	}
	// Observers keep receiving bytes after the capture cap.
	if !strings.Contains(stdoutObs.String(), filler+"late-marker") {
		t.Fatalf("stdout observer = %q, want every byte forwarded", stdoutObs.String())
	}
	if !strings.Contains(stderrObs.String(), "bbbbbbbbbbbbbbbbbbbbbbbb"+"late-stderr") {
		t.Fatalf("stderr observer = %q, want every byte forwarded", stderrObs.String())
	}
}

// TestExecuteCommandPrefixModeUnchanged pins the default for callers that do
// not opt into tail mode: observers stay bounded to the prefix.
func TestExecuteCommandPrefixModeUnchanged(t *testing.T) {
	var stdoutObs bytes.Buffer

	cmd := exec.Command("/bin/sh", "-lc", `printf 'aaaa'; printf 'cccclate-marker'`)

	req := native.CommandRequest{
		MaxOutputBytes: 8,
		Stdout:         &stdoutObs,
	}

	result, err := executeCommand(context.Background(), cmd, req, registry.SandboxMeta{})
	if err != nil {
		t.Fatalf("executeCommand: %v", err)
	}
	if strings.Contains(result.Stdout, "late-marker") {
		t.Fatalf("stdout = %q, want prefix-only capture by default", result.Stdout)
	}
	if stdoutObs.Len() > 8 {
		t.Fatalf("stdout observer len = %d, want <= 8", stdoutObs.Len())
	}
}

// TestExecuteCommandWaitDelayWithEscapedGrandchild covers the case that used to
// hang a cancelled tool call forever: the command is killed, but a grandchild
// that escaped the process group (setsid) still holds the captured stdout pipe.
// cmd.WaitDelay bounds that wait, and the resulting exec.ErrWaitDelay is a
// cleanup detail of the cancellation, not a second error to report.
func TestExecuteCommandWaitDelayWithEscapedGrandchild(t *testing.T) {
	if _, err := exec.LookPath("setsid"); err != nil {
		t.Skip("setsid is not available on this platform")
	}

	// The escaped grandchild outlives the cancel below and keeps fd 1 open.
	cmd := exec.Command("/bin/sh", "-c", "setsid sleep 5 & sleep 30")

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(100 * time.Millisecond)
		cancel()
	}()

	start := time.Now()
	result, err := executeCommand(ctx, cmd, native.CommandRequest{}, registry.SandboxMeta{})
	elapsed := time.Since(start)

	if errors.Is(err, exec.ErrWaitDelay) {
		t.Fatalf("cancelled run reported exec.ErrWaitDelay instead of being absorbed: %v", err)
	}
	if result.Meta.KilledReason != "cancelled" {
		t.Fatalf("KilledReason = %q, want %q", result.Meta.KilledReason, "cancelled")
	}
	// Termination grace plus one WaitDelay, with generous slack for a loaded CI
	// machine. Without WaitDelay this would block for the grandchild's 5s.
	if limit := terminationGrace + commandWaitDelay + 4*time.Second; elapsed > limit {
		t.Fatalf("executeCommand took %v, want under %v", elapsed, limit)
	}
}
