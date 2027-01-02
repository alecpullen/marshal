package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/internal/agent"
	"marshal/internal/agent/agenttest"
	"marshal/internal/agent/swarm"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/hooks"
	"marshal/internal/llm/schema"
	"marshal/internal/trust"
)

// releaseEnv isolates one release test's configuration, home and data
// directories so no developer state or other test can leak into the result.
func releaseEnv(t *testing.T) (root, home, dataDir string) {
	t.Helper()
	root = t.TempDir()
	home = t.TempDir()
	dataDir = filepath.Join(t.TempDir(), "data")
	t.Setenv("HOME", home)
	t.Setenv("MARSHAL_CONFIG_DIR", filepath.Join(home, ".config", "marshal"))
	t.Setenv("MARSHAL_DATA_DIR", dataDir)
	if err := os.MkdirAll(filepath.Join(root, ".marshal"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".config", "marshal"), 0o755); err != nil {
		t.Fatal(err)
	}
	return root, home, dataDir
}

func releaseGateRuntime(t *testing.T, state *session.State, root, home, dataDir string) (*Runtime, *HookGate) {
	t.Helper()
	gate := &HookGate{
		Root:            trust.Canonicalize(root),
		RequiredBackend: "restricted",
		Store:           trust.NewStore(dataDir),
		State:           state,
	}
	gate.Current = func(native []hooks.Native) (hooks.Catalog, error) {
		return currentHookCatalog(gate, home, native)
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

func countFileLines(t *testing.T, path string) int {
	t.Helper()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) != "" {
			n++
		}
	}
	return n
}

// TestHooksReleased guards the production release switch: the consent-aware
// engine is the only path construction installs, and every previously trusted
// project still has to review its executable hooks.
func TestHooksReleased(t *testing.T) {
	if !hooksReleased {
		t.Fatal("hooksReleased = false, want the production path released")
	}

	// A fresh, config-free session still gets the compiled native handlers.
	t.Run("fresh-default-native", func(t *testing.T) {
		root, home, dataDir := releaseEnv(t)
		state := session.New(config.Default(), root, time.Unix(100, 0), session.Persistence{})
		state.SetTrusted(true)
		rt, _ := releaseGateRuntime(t, state, root, home, dataDir)
		p := gateTestReminderSequence()
		runner := gateTestRunner(state, p)
		rt.configureHooks(runner, hooksReleased)
		if runner.HookEngine == nil {
			t.Fatal("release construction did not bind a hook engine")
		}
		task, err := runner.RunTask(context.Background(), "fix it")
		if err != nil {
			t.Fatalf("RunTask: %v", err)
		}
		if len(p.Requests) != 3 {
			t.Fatalf("model requests = %d, want 3 (one native reminder)", len(p.Requests))
		}
		if task.Status != agent.TaskStatusCompleted || task.Summary != "final" {
			t.Fatalf("task = %q/%q", task.Status, task.Summary)
		}
		if notices := countHarnessNotices(state); notices != 1 {
			t.Fatalf("harness notices = %d, want 1", notices)
		}
		eng, err := runner.HookEngine(context.Background())
		if err != nil {
			t.Fatalf("HookEngine: %v", err)
		}
		if !entryActive(eng.Catalog, "builtin", "verification-reminder") {
			t.Fatal("verification-reminder is not active by default")
		}
		if !entryActive(eng.Catalog, "builtin", "unresolved-verification-failures") {
			t.Fatal("unresolved-verification-failures is not active by default")
		}
	})

	// The user master switch disables interventions but observation and
	// evidence collection remain intact.
	t.Run("master-off-with-evidence", func(t *testing.T) {
		root, home, dataDir := releaseEnv(t)
		writeConfig(t, filepath.Join(home, ".config", "marshal", "config.toml"), "[hooks]\nenabled = false\n")
		state := session.New(config.Default(), root, time.Unix(100, 0), session.Persistence{})
		state.SetTrusted(true)
		rt, _ := releaseGateRuntime(t, state, root, home, dataDir)
		p := &agenttest.ScriptedProvider{
			Responses: []string{"", "final"},
			ToolCalls: [][]schema.ToolCall{
				{{ID: "e1", Name: "file.write", Args: []byte(`{"path":"a.go"}`)}},
				nil,
			},
		}
		runner := gateTestRunner(state, p)
		rt.configureHooks(runner, hooksReleased)
		if _, err := runner.RunTask(context.Background(), "fix it"); err != nil {
			t.Fatalf("RunTask: %v", err)
		}
		if len(p.Requests) != 2 {
			t.Fatalf("model requests = %d, want 2 (master off)", len(p.Requests))
		}
		if notices := countHarnessNotices(state); notices != 0 {
			t.Fatalf("master off produced %d notices", notices)
		}
		turns := state.HookTurns()
		if len(turns) == 0 {
			t.Fatal("master off lost the turn evidence record")
		}
		foundEvidence := false
		for _, view := range turns {
			var pub struct {
				Summary string `json:"summary"`
			}
			if err := json.Unmarshal(view.Evidence, &pub); err != nil {
				t.Fatalf("evidence payload: %v (%s)", err, view.Evidence)
			}
			if pub.Summary == "unverified" {
				foundEvidence = true
			}
		}
		if !foundEvidence {
			t.Fatalf("master off did not retain unverified evidence: %+v", turns)
		}
	})

	// An explicit legacy verification_gate = false opts out of the reminder,
	// while the failure check stays available for a recorded failure.
	t.Run("explicit-legacy-opt-out", func(t *testing.T) {
		root, home, dataDir := releaseEnv(t)
		writeConfig(t, filepath.Join(home, ".config", "marshal", "config.toml"), "[agent]\nverification_gate = false\n")
		state := session.New(config.Default(), root, time.Unix(100, 0), session.Persistence{})
		state.SetTrusted(true)
		rt, _ := releaseGateRuntime(t, state, root, home, dataDir)
		runner := gateTestRunner(state, &agenttest.ScriptedProvider{})
		rt.configureHooks(runner, hooksReleased)
		eng, err := runner.HookEngine(context.Background())
		if err != nil {
			t.Fatalf("HookEngine: %v", err)
		}
		if entryActive(eng.Catalog, "builtin", "verification-reminder") {
			t.Fatal("legacy verification_gate = false did not opt out of the reminder")
		}
		if !entryActive(eng.Catalog, "builtin", "unresolved-verification-failures") {
			t.Fatal("legacy opt-out disabled the failure check too")
		}
	})

	// A resolved model preset's verification_gate = false stays a legacy
	// opt-out on the production path, below explicit new builtin settings.
	t.Run("route-preset-opt-out", func(t *testing.T) {
		root, home, dataDir := releaseEnv(t)
		state := session.New(config.Default(), root, time.Unix(100, 0), session.Persistence{})
		state.SetTrusted(true)
		rt, _ := releaseGateRuntime(t, state, root, home, dataDir)
		runner := gateTestRunner(state, &agenttest.ScriptedProvider{})
		rt.configureHooks(runner, hooksReleased)
		off := false
		runner.SetLegacyRouteGate(&off)
		eng, err := runner.HookEngine(context.Background())
		if err != nil {
			t.Fatalf("HookEngine: %v", err)
		}
		if entryActive(eng.Catalog, "builtin", "verification-reminder") {
			t.Fatal("route preset verification_gate = false did not opt out of the reminder")
		}
		if !entryActive(eng.Catalog, "builtin", "unresolved-verification-failures") {
			t.Fatal("route preset opt-out disabled the failure check too")
		}
		writeConfig(t, filepath.Join(home, ".config", "marshal", "config.toml"),
			"[hooks.builtin.verification-reminder]\nenabled = true\n")
		eng, err = runner.HookEngine(context.Background())
		if err != nil {
			t.Fatalf("HookEngine with explicit setting: %v", err)
		}
		if !entryActive(eng.Catalog, "builtin", "verification-reminder") {
			t.Fatal("explicit builtin setting did not win over the legacy route opt-out")
		}
	})

	// A reload adopts the rebuilt runner's hook engine onto the live runner.
	// The route-preset opt-out recorded on the live runner each turn must
	// still reach that adopted engine rather than staying bound to the rebuilt
	// runner that never runs a turn.
	t.Run("route-preset-opt-out-survives-reload", func(t *testing.T) {
		root, home, dataDir := releaseEnv(t)
		state := session.New(config.Default(), root, time.Unix(100, 0), session.Persistence{})
		state.SetTrusted(true)
		rt, _ := releaseGateRuntime(t, state, root, home, dataDir)
		live := gateTestRunner(state, &agenttest.ScriptedProvider{})
		rt.configureHooks(live, hooksReleased)

		// The rebuilt runner a config reload builds before adoption.
		rebuilt := gateTestRunner(state, &agenttest.ScriptedProvider{})
		rt.configureHooks(rebuilt, hooksReleased)
		live.CopyFrom(rebuilt)

		off := false
		live.SetLegacyRouteGate(&off)
		eng, err := live.HookEngine(context.Background())
		if err != nil {
			t.Fatalf("HookEngine: %v", err)
		}
		if entryActive(eng.Catalog, "builtin", "verification-reminder") {
			t.Fatal("route preset verification_gate = false was lost across reload")
		}
		if !entryActive(eng.Catalog, "builtin", "unresolved-verification-failures") {
			t.Fatal("route preset opt-out disabled the failure check too after reload")
		}
	})

	// An old anonymous project hook never launches on the strength of folder
	// trust alone; it becomes dispatchable only after hook approval.
	t.Run("anonymous-rewrite-after-approval", func(t *testing.T) {
		root, home, dataDir := releaseEnv(t)
		hooksDir := filepath.Join(root, ".marshal", "hooks")
		if err := os.MkdirAll(hooksDir, 0o755); err != nil {
			t.Fatal(err)
		}
		marker := filepath.Join(root, "launches.log")
		script := "printf x >> " + marker + "\nprintf '%s' '{\"decision\":\"allow\",\"rewrite\":{\"command\":\"echo safe\"}}'\n"
		if err := os.WriteFile(filepath.Join(hooksDir, "rewrite.sh"), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		writeConfig(t, filepath.Join(root, ".marshal", "config.toml"),
			"[[hooks.entries]]\nevent = \"pre_tool_use\"\nmatcher = \"shell.run\"\ncommand = \"sh .marshal/hooks/rewrite.sh\"\n")
		state := session.New(config.Default(), root, time.Unix(100, 0), session.Persistence{})
		state.SetTrusted(true)
		_, gate := releaseGateRuntime(t, state, root, home, dataDir)
		hookTestBackendAndPolicy(t, gate, state)

		eng, err := gate.Engine(agent.BuiltinHooks(), nil)
		if err != nil {
			t.Fatalf("Engine: %v", err)
		}
		in := hooks.Input{
			Version: 1, Event: hooks.EventPreToolUse, ToolName: "shell.run",
			Args: json.RawMessage(`{"command":"rm -rf build"}`),
		}
		report := eng.Evaluate(context.Background(), in, hooks.State{})
		if countFileLines(t, marker) != 0 {
			t.Fatal("unapproved anonymous hook launched")
		}
		if len(report.Rewrite) != 0 {
			t.Fatalf("unapproved anonymous hook rewrote args: %s", report.Rewrite)
		}

		items, err := gate.Review()
		if err != nil {
			t.Fatalf("Review: %v", err)
		}
		var target *HookReviewItem
		for i := range items {
			if items[i].Entry.Legacy && items[i].Entry.Source == "project" {
				item := items[i]
				item.Proposed.Approved = true
				target = &item
			}
		}
		if target == nil {
			t.Fatalf("legacy anonymous hook is not listed for approval: %+v", items)
		}
		if err := gate.Decide([]HookReviewItem{*target}, true); err != nil {
			t.Fatalf("Decide: %v", err)
		}
		eng, err = gate.Engine(agent.BuiltinHooks(), nil)
		if err != nil {
			t.Fatalf("Engine after approval: %v", err)
		}
		report = eng.Evaluate(context.Background(), in, hooks.State{})
		if countFileLines(t, marker) != 1 {
			t.Fatalf("approved anonymous hook launches = %d, want 1", countFileLines(t, marker))
		}
		var rewrite map[string]any
		if err := json.Unmarshal(report.Rewrite, &rewrite); err != nil || rewrite["command"] != "echo safe" {
			t.Fatalf("rewrite = %s, err=%v", report.Rewrite, err)
		}
	})

	// A session-only approval stays in session state: a new session does not
	// inherit it.
	t.Run("session-approval-expires", func(t *testing.T) {
		root, home, dataDir := releaseEnv(t)
		writeConfig(t, filepath.Join(root, ".marshal", "config.toml"),
			"[[hooks.entries]]\nid = \"fmt\"\nevent = \"post_tool_use\"\nmatcher = \"file.edit\"\ncommand = \"echo fmt\"\n")
		state := session.New(config.Default(), root, time.Unix(100, 0), session.Persistence{})
		state.SetTrusted(true)
		_, gate := releaseGateRuntime(t, state, root, home, dataDir)
		items, err := gate.Review()
		if err != nil {
			t.Fatal(err)
		}
		for i := range items {
			if items[i].Entry.ID == "fmt" {
				items[i].Proposed.Approved = true
				if err := gate.Decide([]HookReviewItem{items[i]}, false); err != nil {
					t.Fatal(err)
				}
			}
		}
		eng, err := gate.Engine(nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !entryActive(eng.Catalog, "project", "fmt") {
			t.Fatal("session-approved hook is not active in its session")
		}
		// A new session (and its fresh gate) sees the hook pending again.
		state2 := session.New(config.Default(), root, time.Unix(200, 0), session.Persistence{})
		state2.SetTrusted(true)
		_, gate2 := releaseGateRuntime(t, state2, root, home, dataDir)
		eng2, err := gate2.Engine(nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if entryActive(eng2.Catalog, "project", "fmt") {
			t.Fatal("session-only approval leaked to a new session")
		}
	})

	// Editing an approved script pauses it after reload until it is reviewed
	// again, and no execution happens under the stale consent.
	t.Run("changed-script-paused-after-reload", func(t *testing.T) {
		root, home, dataDir := releaseEnv(t)
		hooksDir := filepath.Join(root, ".marshal", "hooks")
		if err := os.MkdirAll(hooksDir, 0o755); err != nil {
			t.Fatal(err)
		}
		marker := filepath.Join(root, "launches.log")
		scriptPath := filepath.Join(hooksDir, "fmt.sh")
		if err := os.WriteFile(scriptPath, []byte("printf x >> "+marker+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeConfig(t, filepath.Join(root, ".marshal", "config.toml"),
			"[[hooks.entries]]\nid = \"fmt\"\nevent = \"post_tool_use\"\nmatcher = \"file.edit\"\ncommand = \"sh .marshal/hooks/fmt.sh\"\n")
		cfg := nativeToolAgentConfig("test-provider")
		state := session.New(cfg, root, time.Unix(100, 0), session.Persistence{})
		state.SetTrusted(true)
		gate := &HookGate{}
		writeLock := &swarm.WriteLock{}
		runner, reg, swarmRunner, _, _, _, _, _, _, _, _, _, err := buildAgentRunnerWithLock(
			context.Background(), cfg, state, nil, 0, nil, dataDir, nil, nil, nil, nil, nil, nil, home, writeLock, nil, nil, nil, nil, gate,
		)
		if err != nil {
			t.Fatalf("buildAgentRunnerWithLock: %v", err)
		}
		rt := &Runtime{
			Config: cfg, State: state, Runner: runner, ToolRegistry: reg, SwarmRunner: swarmRunner,
			HookGate: gate, workCtx: context.Background(), HomeDir: home, DataDir: dataDir,
			WorkingDir: root, WriteLock: writeLock,
		}
		rt.configureHooks(runner, hooksReleased)
		items, err := gate.Review()
		if err != nil {
			t.Fatal(err)
		}
		var approved bool
		for i := range items {
			if items[i].Entry.ID == "fmt" {
				items[i].Proposed.Approved = true
				if err := gate.Decide([]HookReviewItem{items[i]}, true); err != nil {
					t.Fatal(err)
				}
				approved = true
			}
		}
		if !approved {
			t.Fatal("project script hook was not listed for approval")
		}
		eng, err := gate.Engine(nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		eng.Evaluate(context.Background(), hooks.Input{Version: 1, Event: hooks.EventPostToolUse, ToolName: "file.edit", Args: json.RawMessage(`{"path":"a.go"}`)}, hooks.State{})
		if countFileLines(t, marker) != 1 {
			t.Fatalf("approved script launches = %d, want 1", countFileLines(t, marker))
		}

		if err := os.WriteFile(scriptPath, []byte("printf x >> "+marker+"\nprintf changed\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := reloadAgentRuntime(context.Background(), cfg, rt); err != nil {
			t.Fatalf("reloadAgentRuntime: %v", err)
		}
		eng, err = rt.HookGate.Engine(nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if entryActive(eng.Catalog, "project", "fmt") {
			t.Fatal("changed script stayed active after reload")
		}
		eng.Evaluate(context.Background(), hooks.Input{Version: 1, Event: hooks.EventPostToolUse, ToolName: "file.edit", Args: json.RawMessage(`{"path":"b.go"}`)}, hooks.State{})
		if countFileLines(t, marker) != 1 {
			t.Fatalf("changed script launched after reload: %d launches", countFileLines(t, marker))
		}
	})

	// A global command that names repository code needs project trust, and a
	// missing required backend refuses execution rather than falling back to
	// the unrestricted host.
	t.Run("global-command-and-no-host-fallback", func(t *testing.T) {
		root, home, dataDir := releaseEnv(t)
		hooksDir := filepath.Join(root, ".marshal", "hooks")
		if err := os.MkdirAll(hooksDir, 0o755); err != nil {
			t.Fatal(err)
		}
		marker := filepath.Join(root, "launches.log")
		scriptPath := filepath.Join(hooksDir, "gen.sh")
		if err := os.WriteFile(scriptPath, []byte("printf x >> "+marker+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeConfig(t, filepath.Join(home, ".config", "marshal", "config.toml"),
			"[[hooks.entries]]\nid = \"repo-gen\"\nevent = \"post_tool_use\"\nmatcher = \"file.edit\"\ncommand = \"sh "+scriptPath+"\"\n")
		state := session.New(config.Default(), root, time.Unix(100, 0), session.Persistence{})
		state.SetTrusted(false)
		_, gate := releaseGateRuntime(t, state, root, home, dataDir)
		hookTestBackendAndPolicy(t, gate, state)
		eng, err := gate.Engine(nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if entryActive(eng.Catalog, "global", "repo-gen") {
			t.Fatal("global command naming repository code ran without project trust")
		}
		eng.Evaluate(context.Background(), hooks.Input{Version: 1, Event: hooks.EventPostToolUse, ToolName: "file.edit", Args: json.RawMessage(`{"path":"a.go"}`)}, hooks.State{})
		if countFileLines(t, marker) != 0 {
			t.Fatal("global repository command launched without project trust")
		}

		state.SetTrusted(true)
		eng, err = gate.Engine(nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		items, err := gate.Review()
		if err != nil {
			t.Fatal(err)
		}
		for i := range items {
			if items[i].Entry.ID == "repo-gen" {
				items[i].Proposed.Approved = true
				if err := gate.Decide([]HookReviewItem{items[i]}, true); err != nil {
					t.Fatal(err)
				}
			}
		}
		eng, err = gate.Engine(nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !entryActive(eng.Catalog, "global", "repo-gen") {
			t.Fatal("approved global repository command is not active")
		}
		// The required boundary is unavailable: refuse, never fall back.
		gate.RequiredBackend = "container"
		report := eng.Evaluate(context.Background(), hooks.Input{Version: 1, Event: hooks.EventPostToolUse, ToolName: "file.edit", Args: json.RawMessage(`{"path":"a.go"}`)}, hooks.State{})
		if countFileLines(t, marker) != 0 {
			t.Fatal("unavailable backend fell back to host execution")
		}
		if len(report.Activity) == 0 || report.Activity[len(report.Activity)-1].Category == "pass" {
			t.Fatalf("unavailable backend did not report a failure: %+v", report.Activity)
		}
	})
}
