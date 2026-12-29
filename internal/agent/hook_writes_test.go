package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"marshal/internal/agent/agenttest"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/hooks"
	"marshal/internal/tools/policy"
	"marshal/internal/tools/registry"
)

type hookFakeSnapshotter struct {
	mu         sync.Mutex
	root       string
	snapshot   map[string]string
	trackCalls int
	diffCalls  int
	diffText   string
}

func (s *hookFakeSnapshotter) Track(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.trackCalls++
	hashes, err := scanWorkspaceFiles(s.root)
	if err != nil {
		return "", err
	}
	files := map[string]string{}
	for p := range hashes {
		data, err := os.ReadFile(filepath.Join(s.root, filepath.FromSlash(p)))
		if err != nil {
			return "", err
		}
		files[p] = string(data)
	}
	s.snapshot = files
	return "0123456789abcdef", nil
}

func (s *hookFakeSnapshotter) Diff(ctx context.Context, hash string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.diffCalls++
	return s.diffText, nil
}

func (s *hookFakeSnapshotter) Restore(ctx context.Context, hash string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Remove files not in the baseline, then rewrite the baseline contents.
	current, err := scanWorkspaceFiles(s.root)
	if err != nil {
		return err
	}
	for p := range current {
		if _, ok := s.snapshot[p]; !ok {
			_ = os.Remove(filepath.Join(s.root, filepath.FromSlash(p)))
		}
	}
	for p, data := range s.snapshot {
		full := filepath.Join(s.root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(full, []byte(data), 0o644); err != nil {
			return err
		}
	}
	return nil
}

type realWritingExecutor struct {
	mu    sync.Mutex
	calls int
}

func (e *realWritingExecutor) Run(ctx context.Context, entry hooks.Entry, input []byte) (hooks.Execution, error) {
	e.mu.Lock()
	e.calls++
	e.mu.Unlock()
	cmd := exec.CommandContext(ctx, "sh", "-c", "printf changed > a.txt && printf new > b.txt && exit 3")
	cmd.Dir = entry.Dir
	out, err := cmd.CombinedOutput()
	code := 0
	if exitErr, ok := err.(*exec.ExitError); ok {
		code = exitErr.ExitCode()
	}
	ex := hooks.Execution{Stdout: out, ExitCode: &code}
	if err != nil {
		return ex, err
	}
	return ex, nil
}

func TestHookWriteAccounting(t *testing.T) {
	state := newTestState(t)
	root := state.WorkingDir
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Seed a cached read result so invalidation is observable.
	state.SetTurnToolResult("file.read", []byte(`{"path":"a.txt"}`), registry.ToolResult{Summary: "old", Content: "old"})
	if _, ok := state.GetTurnToolResult("file.read", []byte(`{"path":"a.txt"}`)); !ok {
		t.Fatal("expected seeded cache entry")
	}

	runner := NewRunner(&agenttest.ScriptedProvider{}, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	runner.resetTurnEvidence()
	runner.resetHookTurn()
	runner.curStep = 2

	snap := &hookFakeSnapshotter{root: root, diffText: "diff --git a/a.txt b/a.txt\n-old\n+changed"}
	runner.Snapshotter = snap
	exec := &realWritingExecutor{}
	engineBuilds := 0
	runner.HookEngine = func(ctx context.Context) (*hooks.Engine, error) {
		engineBuilds++
		layers := []config.HookLayer{{
			Source: "project",
			Entries: []config.HookDefinition{{
				ID: "writer", Event: hooks.EventPostToolUse, Command: "hook-writer", DataAccess: "full", OnError: "warn",
			}},
		}}
		cat := hooks.Resolve(layers, nil, nil, true, root, root)
		return &hooks.Engine{Catalog: cat, Executor: exec}, nil
	}
	var recorded []string
	runner.RecordHookWrite = func(root string, paths []string) {
		if root != runner.workspaceRoot() {
			t.Errorf("RecordHookWrite root = %q, want %q", root, runner.workspaceRoot())
		}
		recorded = append(recorded, paths...)
	}

	in := runner.hookInput(hooks.EventPostToolUse)
	in.ToolName = "file.edit"
	in.Args = json.RawMessage(`{"path":"a.txt"}`)
	in.Paths = []string{"a.txt"}
	in.Result = &hooks.Result{Success: true, ModifiedFiles: []string{"a.txt"}}
	report, err := runner.evaluateHooks(context.Background(), in)
	if err != nil {
		t.Fatalf("evaluateHooks err = %v", err)
	}
	// The command failed (exit 3), so the hook execution itself is recorded as
	// a failure finding, but its partial workspace writes are still observed.
	if len(report.Failed) == 0 {
		t.Fatalf("expected the failing command to report a failed hook, got %+v", report)
	}
	if exec.calls != 1 {
		t.Fatalf("executor calls = %d, want 1 (no recursive dispatch)", exec.calls)
	}
	if engineBuilds != 1 {
		t.Fatalf("engine builds = %d, want 1", engineBuilds)
	}
	// The created file exists and the changed file has the new content.
	if data, err := os.ReadFile(filepath.Join(root, "a.txt")); err != nil || string(data) != "changed" {
		t.Fatalf("a.txt = %q, err=%v", data, err)
	}
	if _, err := os.Stat(filepath.Join(root, "b.txt")); err != nil {
		t.Fatalf("b.txt missing: %v", err)
	}
	// Changed, created and failing commands all record their paths.
	got := map[string]bool{}
	for _, p := range recorded {
		got[p] = true
	}
	if !got["a.txt"] || !got["b.txt"] {
		t.Fatalf("recorded hook writes = %v, want a.txt and b.txt", recorded)
	}
	// Cache invalidation dropped the stale read.
	if _, ok := state.GetTurnToolResult("file.read", []byte(`{"path":"a.txt"}`)); ok {
		t.Fatal("cached read survived a hook write")
	}
	// Snapshot baseline was captured once and diffed.
	if snap.trackCalls != 1 || snap.diffCalls != 1 {
		t.Fatalf("snapshot track=%d diff=%d, want 1 each", snap.trackCalls, snap.diffCalls)
	}
	// The model is told about the change and sees the diff.
	notes := runner.drainHookNotes()
	joined := strings.Join(notes, "\n")
	if !strings.Contains(joined, "a.txt") || !strings.Contains(joined, "b.txt") || !strings.Contains(joined, "diff --git") {
		t.Fatalf("hook notes = %q", joined)
	}
	// The evidence ledger records a hook write and leaves the turn unverified.
	ev := runner.evidenceSnapshot()
	foundHookChange := false
	for _, c := range ev.Changes {
		if c.Hook {
			foundHookChange = true
		}
	}
	if !foundHookChange {
		t.Fatalf("evidence changes = %+v, want a hook write", ev.Changes)
	}
	if ev.Status != statusUnverified {
		t.Fatalf("evidence status = %q, want %q", ev.Status, statusUnverified)
	}
	// The captured baseline can roll the workspace back.
	if err := runner.Snapshotter.Restore(context.Background(), "0123456789abcdef"); err != nil {
		t.Fatalf("Restore err = %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(root, "a.txt")); err != nil || string(data) != "old" {
		t.Fatalf("after rollback a.txt = %q err=%v, want old", data, err)
	}
	if _, err := os.Stat(filepath.Join(root, "b.txt")); !os.IsNotExist(err) {
		t.Fatalf("b.txt survived rollback: err=%v", err)
	}

	// A completion automation that changes work invalidates freshness: a
	// comparison failure marks the evidence uncertain rather than clean.
	t.Run("comparison-failure-uncertain", func(t *testing.T) {
		state2 := newTestState(t)
		runner2 := NewRunner(&agenttest.ScriptedProvider{}, registry.New(), policy.NewEngine(&config.Config{}, nil), state2, "test-model")
		runner2.resetTurnEvidence()
		runner2.resetHookTurn()
		runner2.Snapshotter = &failingDiffSnapshotter{}
		runner2.HookEngine = func(ctx context.Context) (*hooks.Engine, error) {
			layers := []config.HookLayer{{Source: "project", Entries: []config.HookDefinition{{
				ID: "noop", Event: hooks.EventPostToolUse, Command: "noop", DataAccess: "full", OnError: "warn",
			}}}}
			cat := hooks.Resolve(layers, nil, nil, true, state2.WorkingDir, state2.WorkingDir)
			return &hooks.Engine{Catalog: cat, Executor: noopExecutor{}}, nil
		}
		in2 := runner2.hookInput(hooks.EventPostToolUse)
		in2.ToolName = "file.edit"
		if _, err := runner2.evaluateHooks(context.Background(), in2); err != nil {
			t.Fatalf("evaluateHooks err = %v", err)
		}
		ev2 := runner2.evidenceSnapshot()
		if ev2.AfterLastEdit != nil {
			t.Fatalf("AfterLastEdit = %v, want nil (uncertain)", *ev2.AfterLastEdit)
		}
		notes := runner2.drainHookNotes()
		if len(notes) == 0 || !strings.Contains(strings.Join(notes, "\n"), "uncertain") {
			t.Fatalf("missing uncertainty note: %v", notes)
		}
	})
}

type failingDiffSnapshotter struct {
	hookFakeSnapshotter
}

func (s *failingDiffSnapshotter) Track(ctx context.Context) (string, error) {
	return "", errors.New("track failed")
}

func (s *failingDiffSnapshotter) Diff(ctx context.Context, hash string) (string, error) {
	return "", errors.New("diff failed")
}

type noopExecutor struct{}

func (noopExecutor) Run(ctx context.Context, entry hooks.Entry, input []byte) (hooks.Execution, error) {
	return hooks.Execution{Stdout: []byte(`{}`)}, nil
}

// keep time imported for the session import used in other tests in this file
var _ = time.Second
var _ = session.RoleUser
