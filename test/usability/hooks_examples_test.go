package usability

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"marshal/internal/acpwire"
	"marshal/internal/agent"
	"marshal/internal/app"
	"marshal/internal/trust"
)

// hookExampleNames are the six documented example scripts.
var hookExampleNames = []string{
	"format", "generated", "protected", "diagnostics", "contract", "notify",
}

// hookExampleCLI runs the built binary's hooks subcommand in dir with a
// test-owned environment.
func hookExampleCLI(t *testing.T, bin, dir string, env []string, args ...string) ([]byte, string, int) {
	t.Helper()
	cmd := exec.Command(bin, append([]string{"hooks"}, args...)...)
	cmd.Dir = dir
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			t.Fatalf("run marshal hooks %v: %v", args, err)
		}
	}
	return stdout.Bytes(), stderr.String(), code
}

// hookExampleReply runs a hooks command and decodes its single JSON reply.
func hookExampleReply(t *testing.T, bin, dir string, env []string, args ...string) (acpwire.HooksReply, int, string) {
	t.Helper()
	stdout, stderr, code := hookExampleCLI(t, bin, dir, env, args...)
	var reply acpwire.HooksReply
	if len(bytes.TrimSpace(stdout)) > 0 {
		if err := json.Unmarshal(stdout, &reply); err != nil {
			t.Fatalf("decode reply for %v: %v\nstdout: %s\nstderr: %s", args, err, stdout, stderr)
		}
	}
	return reply, code, stderr
}

func writeHookExampleEvent(t *testing.T, dir, name string, event map[string]any) string {
	t.Helper()
	event["version"] = 1
	data, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name+".json")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestHookExamples is the executable contract for docs/hooks: it installs the
// documented configuration and six scripts into an isolated temporary
// repository, provisions explicit trust and hook approvals, and runs every
// example through the real binary and admitted runner.
func TestHookExamples(t *testing.T) {
	bin := requireBinary(t)
	for _, tool := range []string{"python3", "gofmt"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("hook examples need %s on PATH: %v", tool, err)
		}
	}

	root := t.TempDir()
	home := t.TempDir()
	configDir := filepath.Join(home, ".config", "marshal")
	dataDir := filepath.Join(home, ".local", "share", "marshal")
	for _, dir := range []string{
		filepath.Join(root, ".marshal", "hooks"),
		configDir,
		dataDir,
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	examplesDir := filepath.Join("..", "..", "docs", "hooks", "examples")
	configBytes, err := os.ReadFile(filepath.Join(examplesDir, "config.toml"))
	if err != nil {
		t.Fatalf("read example config: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, ".marshal", "config.toml"), configBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range hookExampleNames {
		data, err := os.ReadFile(filepath.Join(examplesDir, name+".py"))
		if err != nil {
			t.Fatalf("read example script %s: %v", name, err)
		}
		if err := os.WriteFile(filepath.Join(root, ".marshal", "hooks", name+".py"), data, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// Isolate the in-process trust provisioning from the developer's state.
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("MARSHAL_CONFIG_DIR", configDir)
	t.Setenv("MARSHAL_DATA_DIR", dataDir)

	env := []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + home,
		"USERPROFILE=" + home,
		"XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
		"XDG_DATA_HOME=" + filepath.Join(home, ".local", "share"),
		"MARSHAL_CONFIG_DIR=" + configDir,
		"MARSHAL_DATA_DIR=" + dataDir,
		"LANG=C.UTF-8",
	}

	// Before approval the project hooks are listed but never launch, and a
	// test call is denied with a nonzero exit and no side effect.
	unformatted := []byte("package main\nfunc  main(){}\n")
	sourcePath := filepath.Join(root, "a.go")
	if err := os.WriteFile(sourcePath, unformatted, 0o644); err != nil {
		t.Fatal(err)
	}
	formatEvent := writeHookExampleEvent(t, t.TempDir(), "format", map[string]any{
		"event": "post_tool_use", "tool_name": "file.edit",
		"args":   map[string]any{"path": "a.go"},
		"result": map[string]any{"success": true, "modified_files": []string{"a.go"}},
	})
	reply, code, _ := hookExampleReply(t, bin, root, env,
		"test", "project:format-go", "--event-file", formatEvent)
	if code == 0 || reply.ErrorCode != "denied" {
		t.Fatalf("unapproved test = code %d reply %+v, want denied nonzero", code, reply)
	}
	if got, _ := os.ReadFile(sourcePath); !bytes.Equal(got, unformatted) {
		t.Fatalf("unapproved hook changed the file: %q", got)
	}

	// Compare the compiled catalogue defaults with what CLI inspection reports.
	list, code, stderr := hookExampleReply(t, bin, root, env, "list")
	if code != 0 || list.ErrorCode != "" {
		t.Fatalf("hooks list failed: code %d reply %+v stderr %s", code, list, stderr)
	}
	byID := map[string]acpwire.HookInfo{}
	for _, item := range list.Items {
		byID[item.Source+":"+item.ID] = item
	}
	for _, native := range agent.BuiltinHooks() {
		got, ok := byID["builtin:"+native.ID]
		if !ok {
			t.Fatalf("CLI list missing builtin %s", native.ID)
		}
		if got.Default != native.Default || !got.Configured || got.Effective != native.Default {
			t.Fatalf("builtin %s CLI state = %+v, want default=%v effective=%v", native.ID, got, native.Default, native.Default)
		}
		if got.Definition.Event != native.Event {
			t.Fatalf("builtin %s event = %q, want %q", native.ID, got.Definition.Event, native.Event)
		}
		inspect, icode, istderr := hookExampleReply(t, bin, root, env, "inspect", "builtin:"+native.ID)
		if icode != 0 || inspect.ErrorCode != "" || len(inspect.Items) != 1 {
			t.Fatalf("inspect builtin %s = code %d reply %+v stderr %s", native.ID, icode, inspect, istderr)
		}
		if inspect.Items[0].Default != native.Default || inspect.Items[0].Definition.Event != native.Event {
			t.Fatalf("inspect builtin %s = %+v, want default=%v event=%q", native.ID, inspect.Items[0], native.Default, native.Event)
		}
	}

	// Provision folder trust and explicit approval for the six project hooks.
	status, err := app.ProjectHookTrustAt(root, dataDir)
	if err != nil {
		t.Fatalf("ProjectHookTrustAt: %v", err)
	}
	var selections []acpwire.HookSelection
	for _, item := range status.Hooks {
		if item.Source != "project" {
			continue
		}
		selections = append(selections, acpwire.HookSelection{
			Source: item.Source, ID: item.ID, Fingerprint: item.Fingerprint, Decision: "approve",
		})
	}
	if len(selections) != len(hookExampleNames) {
		t.Fatalf("status listed %d project hooks, want %d: %+v", len(selections), len(hookExampleNames), status.Hooks)
	}
	accepted, err := app.AcceptProjectHookTrustAt(root, dataDir, status.Fingerprint, trust.DecisionTrustPermanent, selections)
	if err != nil {
		t.Fatalf("AcceptProjectHookTrustAt: %v", err)
	}
	if !accepted.Status.Trusted {
		t.Fatalf("project not trusted after accept: %+v", accepted.Status)
	}
	for _, item := range accepted.Status.Hooks {
		if item.Source == "project" && (item.Approval != "approved" || !item.Effective) {
			t.Fatalf("hook %s not approved: %+v", item.ID, item)
		}
	}

	// 1. format: post_tool_use formats a validated in-workspace Go target.
	reply, code, stderr = hookExampleReply(t, bin, root, env,
		"test", "project:format-go", "--event-file", formatEvent)
	if code != 0 || reply.ErrorCode != "" || reply.Result == nil {
		t.Fatalf("format test = code %d reply %+v stderr %s", code, reply, stderr)
	}
	wantFormatted := []byte("package main\n\nfunc main() {}\n")
	if got, _ := os.ReadFile(sourcePath); !bytes.Equal(got, wantFormatted) {
		t.Fatalf("formatted bytes = %q, want %q", got, wantFormatted)
	}
	if !strings.Contains(reply.Result.Feedback, "Formatted a.go") {
		t.Fatalf("format feedback = %q", reply.Result.Feedback)
	}

	// Preview of format launches nothing.
	if err := os.WriteFile(sourcePath, unformatted, 0o644); err != nil {
		t.Fatal(err)
	}
	reply, code, _ = hookExampleReply(t, bin, root, env,
		"test", "project:format-go", "--event-file", formatEvent, "--preview")
	if code != 0 || reply.ErrorCode != "" || reply.Result == nil || !reply.Result.Matched {
		t.Fatalf("format preview = code %d reply %+v", code, reply)
	}
	if got, _ := os.ReadFile(sourcePath); !bytes.Equal(got, unformatted) {
		t.Fatalf("preview changed the file: %q", got)
	}

	// An absolute path inside the workspace is formatted too: the tools accept
	// contained absolute targets and report them verbatim in modified_files.
	// The path filter drops absolute samples before dispatch, so this exercises
	// the script directly the way the runner invokes it.
	absPayload, _ := json.Marshal(map[string]any{
		"version": 1, "event": "post_tool_use", "work_dir": root,
		"tool_name": "file.edit", "args": map[string]any{"path": sourcePath},
		"result": map[string]any{"success": true, "modified_files": []string{sourcePath}},
	})
	absCmd := exec.Command("python3", filepath.Join(root, ".marshal", "hooks", "format.py"))
	absCmd.Dir = root
	absCmd.Env = env
	absCmd.Stdin = bytes.NewReader(absPayload)
	absOut, err := absCmd.Output()
	if err != nil {
		t.Fatalf("format.py absolute path: %v", err)
	}
	var absReply struct {
		Message string `json:"message"`
	}
	if err := json.Unmarshal(absOut, &absReply); err != nil {
		t.Fatalf("format.py absolute reply: %v (%s)", err, absOut)
	}
	if got, _ := os.ReadFile(sourcePath); !bytes.Equal(got, wantFormatted) {
		t.Fatalf("absolute path was not formatted: %q", got)
	}
	if !strings.Contains(absReply.Message, "Formatted a.go") {
		t.Fatalf("absolute format feedback = %q", absReply.Message)
	}

	// 2. generated: pre_tool_use denies generated-file writes before dispatch.
	generatedEvent := writeHookExampleEvent(t, t.TempDir(), "generated", map[string]any{
		"event": "pre_tool_use", "tool_name": "file.edit",
		"args": map[string]any{"path": "internal/generated/api.go"},
	})
	reply, code, _ = hookExampleReply(t, bin, root, env,
		"test", "project:deny-generated", "--event-file", generatedEvent)
	if code != 0 || reply.ErrorCode != "" || reply.Result == nil || reply.Result.Decision != "block" {
		t.Fatalf("generated test = code %d reply %+v", code, reply)
	}
	if !strings.Contains(reply.Result.Feedback, "Generate this file") {
		t.Fatalf("generated feedback = %q", reply.Result.Feedback)
	}
	normalEvent := writeHookExampleEvent(t, t.TempDir(), "generated-ok", map[string]any{
		"event": "pre_tool_use", "tool_name": "file.edit",
		"args": map[string]any{"path": "internal/app/main.go"},
	})
	reply, code, _ = hookExampleReply(t, bin, root, env,
		"test", "project:deny-generated", "--event-file", normalEvent)
	if code != 0 || reply.ErrorCode != "" || reply.Result == nil || reply.Result.Decision == "block" {
		t.Fatalf("normal path was blocked: code %d reply %+v", code, reply)
	}
	// Envelope patch writes carry their target in the patch body, not in a
	// path argument; the guard must still see it.
	generatedPatchEvent := writeHookExampleEvent(t, t.TempDir(), "generated-patch", map[string]any{
		"event": "pre_tool_use", "tool_name": "file.write_patch",
		"args": map[string]any{"patch": "File: internal/generated/api.go\n<<<<<<< SEARCH\nold\n=======\nnew\n>>>>>>> REPLACE\n"},
	})
	reply, code, _ = hookExampleReply(t, bin, root, env,
		"test", "project:deny-generated", "--event-file", generatedPatchEvent)
	if code != 0 || reply.ErrorCode != "" || reply.Result == nil || reply.Result.Decision != "block" {
		t.Fatalf("generated patch test = code %d reply %+v", code, reply)
	}
	normalPatchEvent := writeHookExampleEvent(t, t.TempDir(), "generated-patch-ok", map[string]any{
		"event": "pre_tool_use", "tool_name": "file.write_patch",
		"args": map[string]any{"patch": "File: internal/app/main.go\n<<<<<<< SEARCH\nold\n=======\nnew\n>>>>>>> REPLACE\n"},
	})
	reply, code, _ = hookExampleReply(t, bin, root, env,
		"test", "project:deny-generated", "--event-file", normalPatchEvent)
	if code != 0 || reply.ErrorCode != "" || reply.Result == nil || reply.Result.Decision == "block" {
		t.Fatalf("normal patch was blocked: code %d reply %+v", code, reply)
	}

	// 3. protected: pre_tool_use denies protected config and symlink escape.
	protectedEvent := writeHookExampleEvent(t, t.TempDir(), "protected", map[string]any{
		"event": "pre_tool_use", "tool_name": "file.write",
		"args": map[string]any{"path": ".marshal/config.toml"},
	})
	reply, code, _ = hookExampleReply(t, bin, root, env,
		"test", "project:protect-config", "--event-file", protectedEvent)
	if code != 0 || reply.ErrorCode != "" || reply.Result == nil || reply.Result.Decision != "block" {
		t.Fatalf("protected test = code %d reply %+v", code, reply)
	}
	// An envelope patch to the protected config is refused too, including a
	// unified-diff patch body.
	protectedPatchEvent := writeHookExampleEvent(t, t.TempDir(), "protected-patch", map[string]any{
		"event": "pre_tool_use", "tool_name": "file.write_patch",
		"args": map[string]any{"patch": "--- a/.marshal/config.toml\n+++ b/.marshal/config.toml\n@@ -1 +1 @@\n-old\n+new\n"},
	})
	reply, code, _ = hookExampleReply(t, bin, root, env,
		"test", "project:protect-config", "--event-file", protectedPatchEvent)
	if code != 0 || reply.ErrorCode != "" || reply.Result == nil || reply.Result.Decision != "block" {
		t.Fatalf("protected patch test = code %d reply %+v", code, reply)
	}
	protectedNormalPatchEvent := writeHookExampleEvent(t, t.TempDir(), "protected-patch-ok", map[string]any{
		"event": "pre_tool_use", "tool_name": "file.write_patch",
		"args": map[string]any{"patch": "File: internal/app/main.go\n<<<<<<< SEARCH\nold\n=======\nnew\n>>>>>>> REPLACE\n"},
	})
	reply, code, _ = hookExampleReply(t, bin, root, env,
		"test", "project:protect-config", "--event-file", protectedNormalPatchEvent)
	if code != 0 || reply.ErrorCode != "" || reply.Result == nil || reply.Result.Decision == "block" {
		t.Fatalf("normal protected patch was blocked: code %d reply %+v", code, reply)
	}
	// A quoted unified-diff header names the same file as the writer edits.
	quotedPatchEvent := writeHookExampleEvent(t, t.TempDir(), "protected-quoted-patch", map[string]any{
		"event": "pre_tool_use", "tool_name": "file.write_patch",
		"args": map[string]any{"patch": "--- \"a/.marshal/config.toml\"\n+++ \"b/.marshal/config.toml\"\n@@ -1 +1 @@\n-old\n+new\n"},
	})
	reply, code, _ = hookExampleReply(t, bin, root, env,
		"test", "project:protect-config", "--event-file", quotedPatchEvent)
	if code != 0 || reply.ErrorCode != "" || reply.Result == nil || reply.Result.Decision != "block" {
		t.Fatalf("quoted protected patch test = code %d reply %+v", code, reply)
	}
	// An absolute path contained in the workspace is accepted and checked;
	// one outside the workspace is refused.
	absProtectedEvent := writeHookExampleEvent(t, t.TempDir(), "protected-abs", map[string]any{
		"event": "pre_tool_use", "tool_name": "file.write",
		"args": map[string]any{"path": filepath.Join(root, ".marshal", "config.toml")},
	})
	reply, code, _ = hookExampleReply(t, bin, root, env,
		"test", "project:protect-config", "--event-file", absProtectedEvent)
	if code != 0 || reply.ErrorCode != "" || reply.Result == nil || reply.Result.Decision != "block" {
		t.Fatalf("absolute protected path test = code %d reply %+v", code, reply)
	}
	absNormalEvent := writeHookExampleEvent(t, t.TempDir(), "generated-abs-ok", map[string]any{
		"event": "pre_tool_use", "tool_name": "file.write",
		"args": map[string]any{"path": filepath.Join(root, "internal", "app", "main.go")},
	})
	reply, code, _ = hookExampleReply(t, bin, root, env,
		"test", "project:deny-generated", "--event-file", absNormalEvent)
	if code != 0 || reply.ErrorCode != "" || reply.Result == nil || reply.Result.Decision == "block" {
		t.Fatalf("absolute in-workspace path was blocked: code %d reply %+v", code, reply)
	}
	// A removed SQL/Lua comment ("-- generated") looks like a "---" header
	// inside a hunk; it is body content, not a target path.
	commentPatchEvent := writeHookExampleEvent(t, t.TempDir(), "generated-comment-patch", map[string]any{
		"event": "pre_tool_use", "tool_name": "file.write_patch",
		"args": map[string]any{"patch": "--- a/internal/app/query.sql\n+++ b/internal/app/query.sql\n@@ -1,2 +1,1 @@\n--- generated\n select 1;\n"},
	})
	reply, code, _ = hookExampleReply(t, bin, root, env,
		"test", "project:deny-generated", "--event-file", commentPatchEvent)
	if code != 0 || reply.ErrorCode != "" || reply.Result == nil || reply.Result.Decision == "block" {
		t.Fatalf("comment body line was treated as a target path: code %d reply %+v", code, reply)
	}
	// A multi-file unified diff whose protected or generated target is in the
	// second file: every hunk body line consumes its side's count, so the
	// later file's header is seen once the first hunk is complete.
	multiFileDiff := "diff --git a/src/a.go b/src/a.go\n" +
		"--- a/src/a.go\n+++ b/src/a.go\n" +
		"@@ -1,2 +1,2 @@\n-old\n+new\n context\n" +
		"diff --git a/internal/generated/api.go b/internal/generated/api.go\n" +
		"--- a/internal/generated/api.go\n+++ b/internal/generated/api.go\n" +
		"@@ -1,2 +1,2 @@\n-x\n+y\n"
	generatedMultiEvent := writeHookExampleEvent(t, t.TempDir(), "generated-multi-patch", map[string]any{
		"event": "pre_tool_use", "tool_name": "file.write_patch",
		"args": map[string]any{"patch": multiFileDiff},
	})
	reply, code, _ = hookExampleReply(t, bin, root, env,
		"test", "project:deny-generated", "--event-file", generatedMultiEvent)
	if code != 0 || reply.ErrorCode != "" || reply.Result == nil || reply.Result.Decision != "block" {
		t.Fatalf("generated multi-file patch test = code %d reply %+v", code, reply)
	}
	protectedMultiDiff := "diff --git a/src/a.go b/src/a.go\n" +
		"--- a/src/a.go\n+++ b/src/a.go\n" +
		"@@ -1,2 +1,2 @@\n-old\n+new\n context\n" +
		"diff --git a/.marshal/config.toml b/.marshal/config.toml\n" +
		"--- a/.marshal/config.toml\n+++ b/.marshal/config.toml\n" +
		"@@ -1,2 +1,2 @@\n-x\n+y\n"
	protectedMultiEvent := writeHookExampleEvent(t, t.TempDir(), "protected-multi-patch", map[string]any{
		"event": "pre_tool_use", "tool_name": "file.write_patch",
		"args": map[string]any{"patch": protectedMultiDiff},
	})
	reply, code, _ = hookExampleReply(t, bin, root, env,
		"test", "project:protect-config", "--event-file", protectedMultiEvent)
	if code != 0 || reply.ErrorCode != "" || reply.Result == nil || reply.Result.Decision != "block" {
		t.Fatalf("protected multi-file patch test = code %d reply %+v", code, reply)
	}
	// The scripts themselves refuse a symlink that resolves outside the
	// workspace, even when the path is otherwise inside it.
	outside := t.TempDir()
	if err := os.Symlink(filepath.Join(outside, "target.go"), filepath.Join(root, "escape-link")); err == nil {
		payload, _ := json.Marshal(map[string]any{
			"version": 1, "event": "pre_tool_use", "work_dir": root,
			"args": map[string]any{"path": "escape-link"},
		})
		for _, script := range []string{"generated.py", "protected.py"} {
			cmd := exec.Command("python3", filepath.Join(root, ".marshal", "hooks", script))
			cmd.Dir = root
			cmd.Stdin = bytes.NewReader(payload)
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("%s symlink check: %v", script, err)
			}
			var direct struct {
				Decision string `json:"decision"`
				Reason   string `json:"reason"`
			}
			if err := json.Unmarshal(out, &direct); err != nil {
				t.Fatalf("%s reply: %v (%s)", script, err, out)
			}
			if direct.Decision != "block" || !strings.Contains(direct.Reason, "outside the workspace") {
				t.Fatalf("%s did not refuse symlink escape: %+v", script, direct)
			}
		}
	}

	// 4. diagnostics: post_tool_use_failure returns concise feedback.
	diagEvent := writeHookExampleEvent(t, t.TempDir(), "diagnostics", map[string]any{
		"event": "post_tool_use_failure", "tool_name": "shell.run",
		"args":   map[string]any{"command": "go test ./..."},
		"result": map[string]any{"success": false, "exit_code": 1, "error": "exit status 1"},
	})
	reply, code, _ = hookExampleReply(t, bin, root, env,
		"test", "project:failure-diagnostics", "--event-file", diagEvent)
	if code != 0 || reply.ErrorCode != "" || reply.Result == nil {
		t.Fatalf("diagnostics test = code %d reply %+v", code, reply)
	}
	if !strings.Contains(reply.Result.Feedback, "shell.run failed (exit 1): exit status 1") {
		t.Fatalf("diagnostics feedback = %q", reply.Result.Feedback)
	}

	// 5. contract: turn_end requests a continuation on stale fixture bindings.
	fixtures := filepath.Join(root, "fixtures")
	if err := os.MkdirAll(fixtures, 0o755); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(fixtures, "bindings.stale")
	contractEvent := writeHookExampleEvent(t, t.TempDir(), "contract", map[string]any{
		"event": "turn_end", "changes": map[string]any{"modified_files": []string{"a.go"}},
	})
	reply, code, _ = hookExampleReply(t, bin, root, env,
		"test", "project:contract-check", "--event-file", contractEvent)
	if code != 0 || reply.ErrorCode != "" || reply.Result == nil {
		t.Fatalf("contract clean test = code %d reply %+v", code, reply)
	}
	if reply.Result.Category == "continue" {
		t.Fatalf("contract unexpectedly continued with fresh bindings: %+v", reply.Result)
	}
	if err := os.WriteFile(stale, []byte("stale\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	reply, code, _ = hookExampleReply(t, bin, root, env,
		"test", "project:contract-check", "--event-file", contractEvent)
	if code != 0 || reply.ErrorCode != "" || reply.Result == nil {
		t.Fatalf("contract stale test = code %d reply %+v", code, reply)
	}
	if reply.Result.Category != "continue" || !strings.Contains(reply.Result.Feedback, "stale") {
		t.Fatalf("contract stale result = %+v", reply.Result)
	}
	os.Remove(stale)

	// 6. notify: turn_end records a local notification marker, no network.
	notifyLog := filepath.Join(home, ".local", "state", "marshal", "hooks-notifications.log")
	notifyEvent := writeHookExampleEvent(t, t.TempDir(), "notify", map[string]any{
		"event": "turn_end", "changes": map[string]any{"modified_files": []string{}},
	})
	for i := 0; i < 2; i++ {
		reply, code, _ = hookExampleReply(t, bin, root, env,
			"test", "project:completion-notify", "--event-file", notifyEvent)
		if code != 0 || reply.ErrorCode != "" {
			t.Fatalf("notify test %d = code %d reply %+v", i, code, reply)
		}
	}
	markers, err := os.ReadFile(notifyLog)
	if err != nil {
		t.Fatalf("notification marker missing: %v", err)
	}
	if n := strings.Count(string(markers), "turn completed"); n != 2 {
		t.Fatalf("notification markers = %d, want 2 (%q)", n, markers)
	}

	// A rejected execution returns nonzero: an unapproved project hook in a
	// second isolated repository never runs and reports denied.
	otherRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(otherRoot, ".marshal", "hooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	markerPath := filepath.Join(otherRoot, "ran.txt")
	script := "open(" + jsonQuote(markerPath) + ",'w').write('ran')\nprint('{}')\n"
	if err := os.WriteFile(filepath.Join(otherRoot, ".marshal", "hooks", "mark.py"), []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	otherCfg := "[[hooks.entries]]\nid = \"mark\"\nevent = \"post_tool_use\"\ncommand = \"python3 .marshal/hooks/mark.py\"\n"
	if err := os.WriteFile(filepath.Join(otherRoot, ".marshal", "config.toml"), []byte(otherCfg), 0o644); err != nil {
		t.Fatal(err)
	}
	markEvent := writeHookExampleEvent(t, t.TempDir(), "mark", map[string]any{
		"event": "post_tool_use", "tool_name": "file.edit", "args": map[string]any{"path": "a.go"},
		"result": map[string]any{"success": true},
	})
	reply, code, _ = hookExampleReply(t, bin, otherRoot, env,
		"test", "project:mark", "--event-file", markEvent)
	if code == 0 || reply.ErrorCode != "denied" {
		t.Fatalf("untrusted execution = code %d reply %+v, want nonzero denied", code, reply)
	}
	if _, err := os.Stat(markerPath); !os.IsNotExist(err) {
		t.Fatalf("rejected execution ran the script (marker err=%v)", err)
	}
}

func jsonQuote(s string) string {
	data, _ := json.Marshal(s)
	return string(data)
}
