package native

import (
	"bytes"
	"context"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestExecRunnerBoundsAndObservesOutput(t *testing.T) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	runner := execRunner{}
	req := CommandRequest{
		Command:        "echo 'hello world' && echo 'error message' >&2",
		MaxOutputBytes: 8,
		Stdout:         &stdout,
		Stderr:         &stderr,
	}
	result, err := runner.Run(context.Background(), req)
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if len(result.Stdout) > 8 {
		t.Fatalf("Stdout len = %d, want <= 8", len(result.Stdout))
	}
	if !result.Meta.OutputTruncated {
		t.Fatal("OutputTruncated should be true")
	}
	if stdout.String() != result.Stdout {
		t.Fatalf("observer stdout = %q, want %q", stdout.String(), result.Stdout)
	}
	if stderr.String() != result.Stderr {
		t.Fatalf("observer stderr = %q, want %q", stderr.String(), result.Stderr)
	}
}

func TestExecRunnerCallsOnStartOnce(t *testing.T) {
	var callCount int
	var capturedPID int
	runner := execRunner{}
	req := CommandRequest{
		Command: "echo hello",
		OnStart: func(pid int) {
			callCount++
			capturedPID = pid
		},
	}
	result, err := runner.Run(context.Background(), req)
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if callCount != 1 {
		t.Fatalf("OnStart called %d times, want 1", callCount)
	}
	if capturedPID <= 0 {
		t.Fatalf("captured PID = %d, want > 0", capturedPID)
	}
	_ = result
}

func TestExecRunnerUsesOutputLimitDefault(t *testing.T) {
	runner := execRunner{}
	req := CommandRequest{
		Command: "echo hello",
	}
	result, err := runner.Run(context.Background(), req)
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if len(result.Stdout) == 0 {
		t.Fatal("Stdout should not be empty with default limit")
	}
}

func TestExecRunnerShellFreeCommand(t *testing.T) {
	runner := execRunner{}
	req := CommandRequest{
		Command: "echo hello world",
	}
	result, err := runner.Run(context.Background(), req)
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if result.ExitCode != 0 {
		t.Fatalf("exit code = %d, want 0", result.ExitCode)
	}
	if !strings.Contains(result.Stdout, "hello world") {
		t.Errorf("stdout = %q, want %q", result.Stdout, "hello world")
	}
}

func TestExecRunnerWithShellMetacharacters(t *testing.T) {
	runner := execRunner{}
	req := CommandRequest{
		Command: "echo hello | grep hello",
	}
	result, err := runner.Run(context.Background(), req)
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if result.ExitCode != 0 {
		t.Fatalf("exit code = %d, want 0", result.ExitCode)
	}
	if !strings.Contains(result.Stdout, "hello") {
		t.Errorf("stdout = %q, want %q", result.Stdout, "hello")
	}
}

func TestExecRunnerDestructiveGoesThroughShell(t *testing.T) {
	runner := execRunner{}
	// rm -rf on a non-existent path is harmless but is classified as
	// RiskDestructive and should still be routed through /bin/sh -lc.
	req := CommandRequest{
		Command: "rm -rf /tmp/__marshal_test_nonexistent__",
	}
	result, err := runner.Run(context.Background(), req)
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if result.ExitCode != 0 {
		t.Errorf("exit code = %d, want 0", result.ExitCode)
	}
}

// TestExecRunnerEnforcesTimeout: req.Timeout must bound execution on the
// default runner too, not just the sandbox runners — otherwise shell.run's
// timeout_seconds is silently ignored.
func TestExecRunnerEnforcesTimeout(t *testing.T) {
	runner := execRunner{}
	req := CommandRequest{
		Command: "sleep 30",
		Timeout: 50 * time.Millisecond,
	}
	start := time.Now()
	_, err := runner.Run(context.Background(), req)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("expected a timeout error from a killed sleep, got nil")
	}
	if elapsed > 10*time.Second {
		t.Fatalf("command ran %v — timeout not enforced", elapsed)
	}
}

// TestExecRunnerKillsProcessGroup verifies that execRunner kills the
// entire process group on context cancellation, not just the direct child
// (TOOLS-MOD-F8). A grandchild process (sleep 30) should be killed when
// the context is cancelled.
func TestExecRunnerKillsProcessGroup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("process groups are unix-only")
	}
	if testing.Short() {
		t.Skip("process group test requires real process execution")
	}
	runner := execRunner{}
	ctx, cancel := context.WithCancel(context.Background())
	dir := t.TempDir()

	start := time.Now()
	go func() {
		time.Sleep(100 * time.Millisecond)
		cancel()
	}()

	_, _ = runner.Run(ctx, CommandRequest{
		Command: `( sleep 30 ) & echo started; wait`,
		Dir:     dir,
	})

	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("execRunner did not kill process group; elapsed = %v", elapsed)
	}
}

// TestExecRunnerPipelineFailureExitCode: a command failing early in a
// pipeline (e.g. `go vet ./... 2>&1 | head -50`) must surface a non-zero
// exit code — reporting head's success hides real build/vet failures from
// the agent (session postmortem 2026-08-06, finding 2).
func TestExecRunnerPipelineFailureExitCode(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available; pipefail path untestable")
	}
	runner := execRunner{}
	req := CommandRequest{
		Command: "ls /nonexistent_dir_marshal_test 2>&1 | head -1",
	}
	result, _ := runner.Run(context.Background(), req)
	if result.ExitCode == 0 {
		t.Fatal("pipeline with failing first command reported exit code 0")
	}
}

// TestExecRunnerRetainOutputTailKeepsLateMarker proves the managed mode: the
// retained text stays bounded and recent, while the observer keeps receiving
// bytes written after the capture cap. Task 2's contract for the runner.
func TestExecRunnerRetainOutputTailKeepsLateMarker(t *testing.T) {
	const limit = 16
	const filler = "aaaaaaaaaaaaaaaaaaaaaaaa" // 24 bytes, past the cap on its own
	var stdout, stderr bytes.Buffer
	runner := execRunner{}
	req := CommandRequest{
		Command: "printf '" + filler + "'; printf 'late-marker'; " +
			"printf 'bbbbbbbbbbbbbbbbbbbbbbbb' >&2; printf 'late-stderr' >&2",
		MaxOutputBytes:   limit,
		RetainOutputTail: true,
		Stdout:           &stdout,
		Stderr:           &stderr,
	}
	result, err := runner.Run(context.Background(), req)
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if len(result.Stdout) != limit {
		t.Fatalf("Stdout len = %d, want %d", len(result.Stdout), limit)
	}
	if len(result.Stderr) != limit {
		t.Fatalf("Stderr len = %d, want %d", len(result.Stderr), limit)
	}
	if !strings.HasSuffix(result.Stdout, "late-marker") {
		t.Fatalf("Stdout = %q, want the late marker retained", result.Stdout)
	}
	if !strings.HasSuffix(result.Stderr, "late-stderr") {
		t.Fatalf("Stderr = %q, want the late marker retained", result.Stderr)
	}
	if !result.Meta.OutputTruncated {
		t.Fatal("OutputTruncated should be true")
	}
	// The observer sees everything, including the late markers.
	if !strings.Contains(stdout.String(), filler+"late-marker") {
		t.Fatalf("observer stdout = %q, want every byte forwarded", stdout.String())
	}
	if !strings.Contains(stderr.String(), "bbbbbbbbbbbbbbbbbbbbbbbb"+"late-stderr") {
		t.Fatalf("observer stderr = %q, want every byte forwarded", stderr.String())
	}
}

// TestExecRunnerPrefixModeStillStopsAtCap pins the default for unrelated
// callers: without RetainOutputTail the observer receives the prefix only.
func TestExecRunnerPrefixModeStillStopsAtCap(t *testing.T) {
	var stdout bytes.Buffer
	runner := execRunner{}
	req := CommandRequest{
		Command:        "printf 'aaaa'; printf 'cccclate-marker'",
		MaxOutputBytes: 8,
		Stdout:         &stdout,
	}
	result, err := runner.Run(context.Background(), req)
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if strings.Contains(result.Stdout, "late-marker") {
		t.Fatalf("Stdout = %q, want prefix-only capture by default", result.Stdout)
	}
	if strings.Contains(stdout.String(), "late-marker") {
		t.Fatalf("observer stdout = %q, want prefix-only forwarding by default", stdout.String())
	}
}

// TestExecRunnerRetainOutputTailTimeoutStillApplies: tail mode must not weaken
// the timeout support unrelated explicit internal callers rely on.
func TestExecRunnerRetainOutputTailTimeoutStillApplies(t *testing.T) {
	var stdout bytes.Buffer
	runner := execRunner{}
	// The deadline has to outlast the child's own start, because the
	// observation below needs `printf` to have run before the kill. A login
	// shell reaches its first command in a few milliseconds on an idle
	// machine, but not under load: the same wrapper took p90 79ms and a worst
	// case of 88ms with the four CPUs saturated, so a 50ms deadline fired
	// before the command ran at all and the observer legitimately saw nothing.
	// Two seconds keeps every part of this test's subject — the timeout still
	// kills a 30-second sleep, the kill is still reported as a timeout, and
	// output written before it is still forwarded — while the elapsed
	// assertion below still proves the bound is enforced.
	req := CommandRequest{
		Command:          "printf 'started'; sleep 30",
		MaxOutputBytes:   8,
		RetainOutputTail: true,
		Timeout:          2 * time.Second,
		Stdout:           &stdout,
	}
	start := time.Now()
	result, err := runner.Run(context.Background(), req)
	if err == nil {
		t.Fatal("expected a timeout error from a killed sleep, got nil")
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Fatalf("command ran %v — timeout not enforced in tail mode", elapsed)
	}
	if result.Meta.KilledReason != "timeout" {
		t.Fatalf("KilledReason = %q, want %q", result.Meta.KilledReason, "timeout")
	}
	if !strings.Contains(stdout.String(), "started") {
		t.Fatalf("observer stdout = %q, want bytes written before the kill", stdout.String())
	}
}

// TestRunCmdDoesNotHangWhenGrandchildKeepsStdoutOpen is the regression test for
// a tool call that never returned: the shell exits, but a grandchild that
// escaped the process group (setsid) inherits the captured stdout pipe and
// keeps it open, so cmd.Wait blocked on the pipe reader forever. WaitDelay
// bounds that wait.
func TestRunCmdDoesNotHangWhenGrandchildKeepsStdoutOpen(t *testing.T) {
	if _, err := exec.LookPath("setsid"); err != nil {
		t.Skip("setsid is not available on this platform")
	}

	start := time.Now()
	result, err := execRunner{}.Run(context.Background(), CommandRequest{
		Command: "setsid sleep 5 &",
		Dir:     t.TempDir(),
	})
	elapsed := time.Since(start)

	// The bound is the command's own exit plus one WaitDelay; anything close
	// to the grandchild's 5s lifetime means Wait still drained a dead pipe.
	if limit := commandWaitDelay + 3*time.Second; elapsed > limit {
		t.Fatalf("Run took %v, want under %v", elapsed, limit)
	}
	// The command itself exited 0. WaitDelay force-closing the capture pipes is
	// a cleanup detail, not a command failure: it is reported as a successful
	// result whose output may be truncated, so a command that leaves a daemon
	// behind does not come back as an error carrying exit code 0.
	if err != nil {
		t.Fatalf("Run returned %v, want nil: a detached grandchild is not a command failure", err)
	}
	if result.ExitCode != 0 {
		t.Fatalf("ExitCode = %d, want 0", result.ExitCode)
	}
	if !result.Meta.OutputTruncated {
		t.Fatal("OutputTruncated = false, want true: WaitDelay closed the capture pipes early")
	}
}
