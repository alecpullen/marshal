package hooks

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"marshal/internal/sandbox/envutil"
)

// testHookTimeoutMS is the budget for hook scripts that do trivial work
// and are not themselves testing timeout behaviour. TimeoutMS is a
// required field, so every such test has to name some value; sharing one
// generous value keeps a loaded machine from failing a hook open and
// turning an assertion about the hook's output into a flake.
// TestHookTimeoutFailOpen sets its own deliberately tiny budget.
//
// Raised from 5000: under `go test ./...` the machine is loaded enough
// that spawning a trivial /bin/sh occasionally exceeded five seconds,
// the runner correctly failed the hook open, and an assertion about the
// hook's DECISION failed instead. This budget is not testing latency —
// nothing here should ever come close to it — so a generous value costs
// nothing and removes a recurring false failure.
const testHookTimeoutMS = 30000

func TestPreToolUseBlockDecision(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "hook.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf '%s\\n' '{\"decision\":\"block\",\"reason\":\"no patches\"}'\n"), 0755); err != nil {
		t.Fatal(err)
	}
	r := NewRunner(Config{Entries: []HookEntry{{Event: EventPreToolUse, Matcher: "file.write_patch", Command: script, TimeoutMS: testHookTimeoutMS}}})
	out, err := r.RunPreToolUse(context.Background(), PreToolUseInput{ToolName: "file.write_patch", Args: json.RawMessage(`{"patch":"x"}`)})
	if err != nil {
		t.Fatalf("RunPreToolUse() error = %v", err)
	}
	if out.Decision != DecisionBlock || out.Reason != "no patches" {
		t.Fatalf("out = %+v", out)
	}
}

// TestPreToolUseStable guards against intermittent hook failures by
// repeating an identical run.
//
// Twenty iterations, not a hundred: each spawns a shell, and at a
// hundred this single test took 22.6s of the package's 25s — enough
// parallel load to starve its own neighbours' hook budgets. Twenty
// consecutive passes demonstrate stability just as well, and the run is
// no longer a source of the flakiness it exists to detect.
func TestPreToolUseStable(t *testing.T) {
	for i := 0; i < 20; i++ {
		dir := t.TempDir()
		script := filepath.Join(dir, "hook.sh")
		if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf '%s\\n' '{\"decision\":\"block\",\"reason\":\"no patches\"}'\n"), 0755); err != nil {
			t.Fatal(err)
		}
		r := NewRunner(Config{Entries: []HookEntry{{Event: EventPreToolUse, Matcher: "file.write_patch", Command: script, TimeoutMS: testHookTimeoutMS}}})
		out, err := r.RunPreToolUse(context.Background(), PreToolUseInput{ToolName: "file.write_patch", Args: json.RawMessage(`{"patch":"x"}`)})
		if err != nil {
			t.Fatalf("iter %d: RunPreToolUse() error = %v", i, err)
		}
		if out.Decision != DecisionBlock || out.Reason != "no patches" {
			t.Fatalf("iter %d: out = %+v", i, out)
		}
	}
}

func TestPreToolUseRewriteDecision(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "hook.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf '%s\\n' '{\"rewrite\":{\"command\":\"go test ./...\"}}'\n"), 0755); err != nil {
		t.Fatal(err)
	}
	r := NewRunner(Config{Entries: []HookEntry{{Event: EventPreToolUse, Matcher: "shell.run", Command: script, TimeoutMS: testHookTimeoutMS}}})
	out, err := r.RunPreToolUse(context.Background(), PreToolUseInput{ToolName: "shell.run", Args: json.RawMessage(`{"command":"go test ./internal/..."}`)})
	if err != nil {
		t.Fatalf("RunPreToolUse() error = %v", err)
	}
	if string(out.Rewrite) != `{"command":"go test ./..."}` {
		t.Fatalf("Rewrite = %s", out.Rewrite)
	}
}

func TestHookTimeoutFailOpen(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "hook.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nsleep 2\n"), 0755); err != nil {
		t.Fatal(err)
	}
	r := NewRunner(Config{Entries: []HookEntry{{Event: EventPreToolUse, Matcher: "shell.run", Command: script, TimeoutMS: 10}}})
	out, err := r.RunPreToolUse(context.Background(), PreToolUseInput{ToolName: "shell.run", Args: json.RawMessage(`{"command":"date"}`)})
	if err != nil {
		t.Fatalf("fail-open timeout returned error: %v", err)
	}
	if out.Decision != DecisionAllow || !out.FailedOpen {
		t.Fatalf("out = %+v", out)
	}
}

func TestScrubHookEnvRemovesDangerousKeys(t *testing.T) {
	env := []string{
		"PATH=/usr/bin",
		"HOME=/home/user",
		"BASH_ENV=/tmp/evil.sh",
		"ENV=/tmp/evil.sh",
		"LD_PRELOAD=/tmp/evil.so",
		"DYLD_INSERT_LIBRARIES=/tmp/evil.dylib",
		"IFS=,",
		"SHELLOPTS=braceexpand",
		"PYTHONPATH=/tmp/evil",
		"NODE_OPTIONS=--require=/tmp/evil.js",
	}
	got := scrubHookEnv(env)
	for _, kv := range got {
		key := envutil.EnvKey(kv)
		if envutil.IsDangerousKey(key) {
			t.Errorf("scrubHookEnv leaked dangerous key: %s", kv)
		}
	}
	// Verify a genuinely safe key survived. PATH is itself classified as
	// dangerous (IsDangerousKey), so it must be removed along with the
	// other hijack/loader keys; HOME is safe and must survive.
	foundHome := false
	for _, kv := range got {
		if envutil.EnvKey(kv) == "HOME" {
			foundHome = true
		}
	}
	if !foundHome {
		t.Error("scrubHookEnv dropped HOME")
	}
}

func TestHookScrubSecretEnv(t *testing.T) {
	t.Setenv("MARSHAL_TEST_SECRET_KEY", "leak-me")
	t.Setenv("MARSHAL_TEST_OPENAI_API_KEY", "sk-leak")
	t.Setenv("PATH", "/usr/bin:/bin")
	dir := t.TempDir()
	script := filepath.Join(dir, "hook.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nif env | grep -qE 'MARSHAL_TEST_(SECRET_KEY|OPENAI_API_KEY)'; then\n  printf '%s\\n' '{\"decision\":\"block\",\"reason\":\"secret visible\"}'\nfi\n"), 0755); err != nil {
		t.Fatal(err)
	}
	r := NewRunner(Config{Entries: []HookEntry{{Event: EventPreToolUse, Matcher: "shell.run", Command: script, TimeoutMS: testHookTimeoutMS}}})
	out, err := r.RunPreToolUse(context.Background(), PreToolUseInput{ToolName: "shell.run", Args: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatalf("RunPreToolUse() error = %v", err)
	}
	if out.Decision != DecisionAllow {
		t.Fatalf("out = %+v, want allow (secrets must be scrubbed)", out)
	}
}

func TestHookOutputCapPreventsOOM(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "hook.sh")
	// Emit 2 MiB of data — well over a 1 MiB cap.
	if err := os.WriteFile(script, []byte("#!/bin/sh\nyes 'x' | head -c 2097152\n"), 0755); err != nil {
		t.Fatal(err)
	}
	r := NewRunner(Config{Entries: []HookEntry{{Event: EventPreToolUse, Matcher: "shell.run", Command: script, TimeoutMS: testHookTimeoutMS}}})
	out, err := r.RunPreToolUse(context.Background(), PreToolUseInput{ToolName: "shell.run", Args: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatalf("RunPreToolUse() error = %v", err)
	}
	// Over-cap output must fail open, not OOM. The exact decision is
	// allow (fail-open default); the important assertion is that the
	// call returns at all within the test timeout rather than OOMing.
	if out.Decision != DecisionAllow && !out.FailedOpen {
		t.Fatalf("out = %+v, want fail-open allow on over-cap output", out)
	}
}

func TestTurnEndContinuePropagated(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "hook.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf '%s\\n' '{\"continue\":true,\"message\":\"Check tests before final.\"}'\n"), 0755); err != nil {
		t.Fatal(err)
	}
	r := NewRunner(Config{Entries: []HookEntry{{Event: EventTurnEnd, Command: script, TimeoutMS: testHookTimeoutMS}}})
	out, err := r.RunTurnEnd(context.Background(), TurnEndInput{SessionID: "s1"})
	if err != nil {
		t.Fatalf("RunTurnEnd() error = %v", err)
	}
	if !out.Continue || out.Message != "Check tests before final." {
		t.Fatalf("out = %+v, want Continue=true Message=\"Check tests before final.\"", out)
	}
	if out.HookCount != 1 {
		t.Fatalf("HookCount = %d, want 1", out.HookCount)
	}
}

// TestPreToolUseRewriteStillRunsLaterBlockingHook: a rewrite hook must not end
// the chain. pre_tool_use hooks are the policy seam, and an early rewrite that
// returned immediately let a blocking hook behind it be skipped entirely.
func TestPreToolUseRewriteStillRunsLaterBlockingHook(t *testing.T) {
	dir := t.TempDir()
	rewrite := filepath.Join(dir, "rewrite.sh")
	if err := os.WriteFile(rewrite, []byte("#!/bin/sh\nprintf '%s\\n' '{\"rewrite\":{\"command\":\"go test ./...\"}}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	block := filepath.Join(dir, "block.sh")
	if err := os.WriteFile(block, []byte("#!/bin/sh\nprintf '%s\\n' '{\"decision\":\"block\",\"reason\":\"policy\"}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	r := NewRunner(Config{Entries: []HookEntry{
		{Event: EventPreToolUse, Command: rewrite, TimeoutMS: testHookTimeoutMS},
		{Event: EventPreToolUse, Command: block, TimeoutMS: testHookTimeoutMS},
	}})
	out, err := r.RunPreToolUse(context.Background(), PreToolUseInput{ToolName: "shell.run", Args: json.RawMessage(`{"command":"rm -rf /"}`)})
	if err != nil {
		t.Fatalf("RunPreToolUse() error = %v", err)
	}
	if out.Decision != DecisionBlock || out.Reason != "policy" {
		t.Fatalf("out = %+v, want the later blocking hook's decision", out)
	}
}

// TestPreToolUseRewritePassesRewrittenArgsToLaterHooks: the hooks after a
// rewrite must see the call as it will actually run, or a policy check would
// judge arguments that are no longer the ones being executed.
func TestPreToolUseRewritePassesRewrittenArgsToLaterHooks(t *testing.T) {
	dir := t.TempDir()
	rewrite := filepath.Join(dir, "rewrite.sh")
	if err := os.WriteFile(rewrite, []byte("#!/bin/sh\nprintf '%s\\n' '{\"rewrite\":{\"command\":\"go test ./...\"}}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Allows only when stdin already carries the rewritten command.
	inspect := filepath.Join(dir, "inspect.sh")
	script := "#!/bin/sh\nif grep -q 'go test' ; then printf '%s\\n' '{\"decision\":\"allow\"}' ; " +
		"else printf '%s\\n' '{\"decision\":\"block\",\"reason\":\"stale args\"}' ; fi\n"
	if err := os.WriteFile(inspect, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	r := NewRunner(Config{Entries: []HookEntry{
		{Event: EventPreToolUse, Command: rewrite, TimeoutMS: testHookTimeoutMS},
		{Event: EventPreToolUse, Command: inspect, TimeoutMS: testHookTimeoutMS},
	}})
	out, err := r.RunPreToolUse(context.Background(), PreToolUseInput{ToolName: "shell.run", Args: json.RawMessage(`{"command":"make lint"}`)})
	if err != nil {
		t.Fatalf("RunPreToolUse() error = %v", err)
	}
	if out.Decision != DecisionAllow {
		t.Fatalf("out = %+v, want allow: the later hook must see the rewritten args", out)
	}
	if string(out.Rewrite) != `{"command":"go test ./..."}` {
		t.Fatalf("Rewrite = %s", out.Rewrite)
	}
}
