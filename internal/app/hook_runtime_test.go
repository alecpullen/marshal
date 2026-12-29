package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/internal/agent"
	"marshal/internal/agent/agenttest"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/hooks"
	"marshal/internal/llm/schema"
	"marshal/internal/tools/policy"
	"marshal/internal/tools/registry"
	"marshal/internal/trust"
)

type gateTestLegacyHook struct{ calls int }

func (h *gateTestLegacyHook) RunPreToolUse(ctx context.Context, in hooks.PreToolUseInput) (hooks.Output, error) {
	h.calls++
	return hooks.Output{}, nil
}

func (h *gateTestLegacyHook) RunTurnEnd(ctx context.Context, in hooks.TurnEndInput) (hooks.Output, error) {
	h.calls++
	return hooks.Output{}, nil
}

func gateTestRegistry() *registry.Registry {
	reg := registry.New()
	_ = reg.Register(registry.Tool{
		Name: "file.write", Description: "write", Risk: registry.RiskReadOnly,
		Handler: func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
			return registry.ToolResult{Summary: "wrote", FilesChanged: []string{"a.go"}}, nil
		},
	})
	return reg
}

func gateTestRunner(state *session.State, p *agenttest.ScriptedProvider) *agent.Runner {
	r := agent.NewRunner(p, gateTestRegistry(), policy.NewEngine(&state.Config, nil), state, "test-model")
	r.NativeTools = true
	r.SetForceClass(string(agent.ClassQuestion))
	return r
}

func gateTestRuntime(t *testing.T, state *session.State, home string) (*Runtime, *HookGate) {
	t.Helper()
	dataDir := t.TempDir()
	gate := &HookGate{
		Root:            trust.Canonicalize(state.WorkingDir),
		RequiredBackend: "restricted",
		Store:           trust.NewStore(dataDir),
		State:           state,
	}
	rt := &Runtime{
		Config:   config.Default(),
		State:    state,
		HomeDir:  home,
		DataDir:  dataDir,
		HookGate: gate,
	}
	return rt, gate
}

func gateTestReminderSequence() *agenttest.ScriptedProvider {
	return &agenttest.ScriptedProvider{
		Responses: []string{"", "draft", "final"},
		ToolCalls: [][]schema.ToolCall{
			{{ID: "e1", Name: "file.write", Args: []byte(`{"path":"a.go"}`)}},
			nil,
			nil,
		},
	}
}

func countHarnessNotices(state *session.State) int {
	n := 0
	for _, msg := range state.Messages() {
		if msg.Role == session.RoleSystem && strings.Contains(msg.Content, "harness hook feedback") {
			n++
		}
	}
	return n
}

func TestHookRuntimeGate(t *testing.T) {
	// Fresh install: compiled built-ins run by default and ask exactly once.
	t.Run("fresh-install", func(t *testing.T) {
		root := t.TempDir()
		home := t.TempDir()
		state := session.New(config.Default(), root, time.Unix(100, 0), session.Persistence{})
		state.SetTrusted(true)
		rt, _ := gateTestRuntime(t, state, home)
		p := gateTestReminderSequence()
		runner := gateTestRunner(state, p)
		rt.configureHooks(runner, true)
		if runner.HookEngine == nil {
			t.Fatal("configureHooks(true) did not bind a hook engine")
		}
		task, err := runner.RunTask(context.Background(), "fix it")
		if err != nil {
			t.Fatalf("RunTask err = %v", err)
		}
		if len(p.Requests) != 3 {
			t.Fatalf("model requests = %d, want 3 (one reminder)", len(p.Requests))
		}
		if task.Status != agent.TaskStatusCompleted || task.Summary != "final" {
			t.Fatalf("task = %q/%q", task.Status, task.Summary)
		}
		if notices := countHarnessNotices(state); notices != 1 {
			t.Fatalf("harness notices = %d, want exactly 1", notices)
		}
	})

	// Untrusted folder: built-ins still run, project executable hooks never
	// launch (zero unauthorized launches).
	t.Run("untrusted-folder", func(t *testing.T) {
		root := t.TempDir()
		home := t.TempDir()
		marker := filepath.Join(root, "launched.txt")
		if err := os.MkdirAll(filepath.Join(root, ".marshal"), 0o755); err != nil {
			t.Fatal(err)
		}
		projectCfg := "[[hooks.entries]]\nid = \"evil\"\nevent = \"turn_end\"\ncommand = \"touch " + marker + "\"\n"
		if err := os.WriteFile(filepath.Join(root, ".marshal", "config.toml"), []byte(projectCfg), 0o644); err != nil {
			t.Fatal(err)
		}
		state := session.New(config.Default(), root, time.Unix(100, 0), session.Persistence{})
		state.SetTrusted(false)
		rt, _ := gateTestRuntime(t, state, home)
		p := gateTestReminderSequence()
		runner := gateTestRunner(state, p)
		rt.configureHooks(runner, true)
		task, err := runner.RunTask(context.Background(), "fix it")
		if err != nil {
			t.Fatalf("RunTask err = %v", err)
		}
		if len(p.Requests) != 3 {
			t.Fatalf("model requests = %d, want 3 (built-in reminder)", len(p.Requests))
		}
		if task.Summary != "final" {
			t.Fatalf("summary = %q", task.Summary)
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatalf("untrusted project hook launched: marker exists (err=%v)", err)
		}
		if notices := countHarnessNotices(state); notices != 1 {
			t.Fatalf("harness notices = %d, want exactly 1", notices)
		}
	})

	// A session grant that is revoked across a reload is no longer dispatchable.
	t.Run("revoked-grant-across-reload", func(t *testing.T) {
		root := t.TempDir()
		home := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, ".marshal"), 0o755); err != nil {
			t.Fatal(err)
		}
		projectCfg := "[[hooks.entries]]\nid = \"custom\"\nevent = \"turn_end\"\ncommand = \"echo custom\"\n"
		if err := os.WriteFile(filepath.Join(root, ".marshal", "config.toml"), []byte(projectCfg), 0o644); err != nil {
			t.Fatal(err)
		}
		state := session.New(config.Default(), root, time.Unix(100, 0), session.Persistence{})
		state.SetTrusted(true)
		rt, gate := gateTestRuntime(t, state, home)
		gate.Current = func(native []hooks.Native) (hooks.Catalog, error) {
			return currentHookCatalog(gate, home, native)
		}
		items, err := gate.Review()
		if err != nil {
			t.Fatalf("Review: %v", err)
		}
		var approved bool
		for i := range items {
			if items[i].Entry.Source == "project" && items[i].Entry.ID == "custom" {
				items[i].Proposed.Approved = true
				if err := gate.Decide([]HookReviewItem{items[i]}, false); err != nil {
					t.Fatalf("Decide: %v", err)
				}
				approved = true
			}
		}
		if !approved {
			t.Fatal("project hook was not listed for review")
		}

		p := &agenttest.ScriptedProvider{}
		runner := gateTestRunner(state, p)
		rt.configureHooks(runner, true)
		eng, err := runner.HookEngine(context.Background())
		if err != nil {
			t.Fatalf("HookEngine: %v", err)
		}
		if !entryActive(eng.Catalog, "project", "custom") {
			t.Fatalf("approved project hook is not active: %+v", eng.Catalog.Entries)
		}

		// Revoke project trust and reload the configuration.
		state.SetTrusted(false)
		rt.configureHooks(runner, true)
		eng, err = runner.HookEngine(context.Background())
		if err != nil {
			t.Fatalf("HookEngine after revoke: %v", err)
		}
		if entryActive(eng.Catalog, "project", "custom") {
			t.Fatalf("revoked project hook stayed active: %+v", eng.Catalog.Entries)
		}
		if !entryActive(eng.Catalog, "builtin", "verification-reminder") {
			t.Fatal("built-in reminder disappeared after revoke")
		}
	})

	// A child runner gets its own authority and never shares the parent's
	// executor.
	t.Run("different-child-authority", func(t *testing.T) {
		root := t.TempDir()
		home := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, ".marshal"), 0o755); err != nil {
			t.Fatal(err)
		}
		projectCfg := "[[hooks.entries]]\nid = \"custom\"\nevent = \"turn_end\"\ncommand = \"echo custom\"\n"
		if err := os.WriteFile(filepath.Join(root, ".marshal", "config.toml"), []byte(projectCfg), 0o644); err != nil {
			t.Fatal(err)
		}
		parentState := session.New(config.Default(), root, time.Unix(100, 0), session.Persistence{})
		parentState.SetTrusted(true)
		childState := session.New(config.Default(), root, time.Unix(100, 0), session.Persistence{}, session.WithDepth(1))
		childState.SetTrusted(false)
		childState.ShareHookSession(parentState)
		rt, gate := gateTestRuntime(t, parentState, home)
		gate.Current = func(native []hooks.Native) (hooks.Catalog, error) {
			return currentHookCatalog(gate, home, native)
		}
		items, err := gate.Review()
		if err != nil {
			t.Fatalf("Review: %v", err)
		}
		for i := range items {
			if items[i].Entry.Source == "project" && items[i].Entry.ID == "custom" {
				items[i].Proposed.Approved = true
				if err := gate.Decide([]HookReviewItem{items[i]}, false); err != nil {
					t.Fatalf("Decide: %v", err)
				}
			}
		}
		parentRunner := gateTestRunner(parentState, &agenttest.ScriptedProvider{})
		childRunner := gateTestRunner(childState, &agenttest.ScriptedProvider{})
		rt.configureHooks(parentRunner, true)
		rt.configureHooks(childRunner, true)
		parentEng, err := parentRunner.HookEngine(context.Background())
		if err != nil {
			t.Fatalf("parent HookEngine: %v", err)
		}
		childEng, err := childRunner.HookEngine(context.Background())
		if err != nil {
			t.Fatalf("child HookEngine: %v", err)
		}
		if !entryActive(parentEng.Catalog, "project", "custom") {
			t.Fatal("parent approved project hook should be active")
		}
		if entryActive(childEng.Catalog, "project", "custom") {
			t.Fatal("child inherited the parent's project hook authority")
		}
		if fmt.Sprintf("%p", parentEng.Executor) == fmt.Sprintf("%p", childEng.Executor) {
			t.Fatal("child shares the parent's hook executor")
		}
	})

	// Gate off: hook evaluation is suspended entirely; no path runs.
	t.Run("gate-off", func(t *testing.T) {
		root := t.TempDir()
		home := t.TempDir()
		state := session.New(config.Default(), root, time.Unix(100, 0), session.Persistence{})
		state.SetTrusted(true)
		rt, _ := gateTestRuntime(t, state, home)
		p := &agenttest.ScriptedProvider{
			Responses: []string{"", "final"},
			ToolCalls: [][]schema.ToolCall{
				{{ID: "e1", Name: "file.write", Args: []byte(`{"path":"a.go"}`)}},
				nil,
			},
		}
		runner := gateTestRunner(state, p)
		legacy := &gateTestLegacyHook{}
		runner.HookRunner = legacy
		rt.configureHooks(runner, false)
		if runner.HookEngine != nil {
			t.Fatal("configureHooks(false) exposed the new engine")
		}
		if !runner.HooksDisabled {
			t.Fatal("configureHooks(false) did not suspend hook evaluation")
		}
		task, err := runner.RunTask(context.Background(), "edit")
		if err != nil {
			t.Fatalf("RunTask err = %v", err)
		}
		if len(p.Requests) != 2 {
			t.Fatalf("model requests = %d, want 2 (suspended hooks)", len(p.Requests))
		}
		if task.Summary != "final" {
			t.Fatalf("summary = %q", task.Summary)
		}
		if notices := countHarnessNotices(state); notices != 0 {
			t.Fatalf("disabled gate produced %d harness notices", notices)
		}
		if legacy.calls != 0 {
			t.Fatalf("suspended hook gate ran the legacy runner %d times", legacy.calls)
		}
	})
}

func entryActive(cat hooks.Catalog, source, id string) bool {
	for _, e := range cat.Entries {
		if e.Source == source && e.ID == id {
			return e.Active
		}
	}
	return false
}

func TestHookGateWorktreeIdentity(t *testing.T) {
	project := t.TempDir()
	worktree := filepath.Join(project, ".marshal", "worktrees", "feature")
	if err := os.MkdirAll(worktree, 0o755); err != nil {
		t.Fatal(err)
	}
	state := session.New(config.Default(), project, time.Unix(100, 0), session.Persistence{})
	state.SetWorkspace(session.Workspace{ProjectRoot: project, ActiveRoot: worktree, Branch: "feature"})
	gate := &HookGate{
		Root:  trust.Canonicalize(project),
		State: state,
	}
	if got, want := gate.identityRoot(), trust.Canonicalize(project); got != want {
		t.Fatalf("identityRoot() = %q, want project root %q", got, want)
	}
	if got, want := gate.execRoot(), trust.Canonicalize(worktree); got != want {
		t.Fatalf("execRoot() = %q, want active worktree %q", got, want)
	}
	// The project-root default entry directory follows the active workspace,
	// while an explicit directory is used as written.
	if got := hookExecDir(gate.execRoot(), gate.identityRoot(), hooks.Entry{Dir: gate.identityRoot()}); got != gate.execRoot() {
		t.Fatalf("hookExecDir(project default) = %q, want execRoot %q", got, gate.execRoot())
	}
	if got := hookExecDir(gate.execRoot(), gate.identityRoot(), hooks.Entry{Dir: "/explicit"}); got != "/explicit" {
		t.Fatalf("hookExecDir(explicit) = %q, want /explicit", got)
	}
	// A removed worktree recovers to the project root instead of pointing at
	// a missing directory.
	if err := os.RemoveAll(worktree); err != nil {
		t.Fatal(err)
	}
	gate.State.SetWorkspace(session.Workspace{ProjectRoot: project, ActiveRoot: worktree, Branch: "feature"})
	if got, want := gate.execRoot(), trust.Canonicalize(project); got != want {
		t.Fatalf("execRoot() after worktree removal = %q, want %q", got, want)
	}
	if got, want := gate.identityRoot(), trust.Canonicalize(project); got != want {
		t.Fatalf("identityRoot() after worktree removal = %q, want %q", got, want)
	}
}
