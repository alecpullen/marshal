package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"marshal/internal/agent/agenttest"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/interaction"
	"marshal/internal/llm/schema"
	"marshal/internal/subagentwork"
	"marshal/internal/tools/native"
	"marshal/internal/tools/policy"
	"marshal/internal/tools/registry"
)

// fakeCommandRunner is a minimal CommandRunner for tests that need
// native.RegisterAll but never actually execute commands.
type fakeCommandRunner struct{}

func (f *fakeCommandRunner) Run(ctx context.Context, req native.CommandRequest) (native.CommandResult, error) {
	return native.CommandResult{}, nil
}

// TestAutoModeBlocksAskUser verifies that in auto mode, an ask_user
// action gets a correction message instead of blocking on the user.
func TestAutoModeBlocksAskUser(t *testing.T) {
	p := &agenttest.ScriptedProvider{Responses: []string{
		`{"rationale":"ambiguous","action":{"type":"ask_user","content":"which?"}}`,
		`{"rationale":"done","action":{"type":"final","content":"Proceeded with best judgment."}}`,
	}}
	reg := registry.New()
	pol := policy.NewEngine(&config.Config{}, nil)
	state := newTestState(t)
	auto := true
	if _, err := state.ApplyInteraction(interaction.Patch{Auto: &auto}); err != nil {
		t.Fatalf("ApplyInteraction(auto): %v", err)
	}
	runner := NewRunner(p, reg, pol, state, "test-model")
	runner.SetForceClass(string(ClassQuestion))

	if err := runner.Run(context.Background(), "do it"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	// The first turn should have produced a correction telling the agent
	// ask_user is not available in auto mode, not a pending question.
	if state.PendingQuestion() != nil {
		t.Fatal("auto mode should not set a pending question")
	}
	// Find the correction message in the second provider request.
	second := p.Requests[len(p.Requests)-1]
	found := false
	for _, m := range second.Messages {
		if strings.Contains(m.Content, "ask_user is not available in auto mode") {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("expected a correction message mentioning auto mode; none found in provider requests")
	}
}

func TestEnablingFullAutoContinuesPastPendingQuestion(t *testing.T) {
	for _, kind := range []string{"ask_user", "question.ask", "native", "tool_call"} {
		t.Run(kind, func(t *testing.T) {
			state := newTestState(t)
			reg := registry.New()
			if err := native.RegisterAll(reg, native.Options{WorkspaceRoot: state.WorkingDir, SessionState: state, CommandRunner: &fakeCommandRunner{}}); err != nil {
				t.Fatal(err)
			}
			first := `{"rationale":"ask","action":{"type":"ask_user","content":"Which approach?"}}`
			if kind == "question.ask" {
				first = `{"rationale":"ask","action":{"type":"question.ask","questions":[{"question":"Which approach?"}]}}`
			}
			if kind == "tool_call" {
				first = `{"rationale":"ask","action":{"type":"tool_call","tool":"question.ask","args":{"questions":[{"question":"Which approach?"}]}}}`
			}
			p := &agenttest.ScriptedProvider{Responses: []string{first, `{"rationale":"done","action":{"type":"final","content":"Proceeded with assumptions."}}`}}
			r := NewRunner(p, reg, policy.NewEngine(&config.Config{}, nil), state, "test-model")
			r.SetForceClass(string(ClassQuestion))
			if kind == "native" {
				r.NativeTools = true
				p.Responses = []string{"Need input.", "Proceeded with assumptions."}
				p.ToolCalls = [][]schema.ToolCall{{{ID: "question", Name: "question.ask", Args: []byte(`{"questions":[{"question":"Which approach?"}]}`)}}, nil}
			}
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- r.Run(ctx, "do the work") }()
			for state.PendingQuestion() == nil {
				select {
				case err := <-done:
					t.Fatalf("returned before question: %v", err)
				case <-ctx.Done():
					t.Fatal("question never appeared")
				case <-time.After(time.Millisecond):
				}
			}
			on := true
			if _, err := state.ApplyInteraction(interaction.Patch{Auto: &on}); err != nil {
				t.Fatal(err)
			}
			if err := <-done; err != nil {
				t.Fatalf("Full Auto stopped instead of continuing: %v", err)
			}
			if state.PendingQuestion() != nil || len(p.Requests) < 2 {
				t.Fatal("Full Auto did not resume the model")
			}
		})
	}
}

// TestAutoModeBlocksQuestionAsk verifies that in auto mode, a question.ask
// action gets a correction message instead of blocking on the user.
func TestAutoModeBlocksQuestionAsk(t *testing.T) {
	p := &agenttest.ScriptedProvider{Responses: []string{
		`{"rationale":"ambiguous","action":{"type":"question.ask","questions":[{"question":"which?"}]}}`,
		`{"rationale":"done","action":{"type":"final","content":"Proceeded with best judgment."}}`,
	}}
	reg := registry.New()
	pol := policy.NewEngine(&config.Config{}, nil)
	state := newTestState(t)
	auto := true
	if _, err := state.ApplyInteraction(interaction.Patch{Auto: &auto}); err != nil {
		t.Fatalf("ApplyInteraction(auto): %v", err)
	}
	runner := NewRunner(p, reg, pol, state, "test-model")
	runner.SetForceClass(string(ClassQuestion))

	if err := runner.Run(context.Background(), "do it"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if state.PendingQuestion() != nil {
		t.Fatal("auto mode should not set a pending question")
	}
	second := p.Requests[len(p.Requests)-1]
	found := false
	for _, m := range second.Messages {
		if strings.Contains(m.Content, "question.ask is not available in auto mode") {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("expected a correction message mentioning auto mode; none found in provider requests")
	}
}

// TestEditModeAllowsAskUser verifies that in edit mode (the default),
// ask_user works normally.
func TestEditModeAllowsAskUser(t *testing.T) {
	state := newTestState(t)
	p := &agenttest.ScriptedProvider{Responses: []string{
		`{"rationale":"ambiguous","action":{"type":"ask_user","content":"Archive or delete?"}}`,
		`{"rationale":"done","action":{"type":"final","content":"Archived as requested."}}`,
	}}
	r := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.SetForceClass(string(ClassQuestion))

	questionCh := answerPendingQuestion(state, "archive")

	task, err := r.RunTask(context.Background(), "clean up old records")
	if err != nil {
		t.Fatalf("RunTask err = %v", err)
	}
	if got := <-questionCh; got != "Archive or delete?" {
		t.Fatalf("question = %q", got)
	}
	if task.Summary != "Archived as requested." {
		t.Fatalf("Summary = %q", task.Summary)
	}
}

// TestDefaultModeBlocksFileWritePatch verifies that in Ask mode,
// a file.write_patch tool call is denied with a clear message.
func TestDefaultModeBlocksFileWritePatch(t *testing.T) {
	reg := registry.New()
	if err := native.RegisterAll(reg, native.Options{
		WorkspaceRoot:  t.TempDir(),
		CommandRunner:  &fakeCommandRunner{},
		MaxOutputBytes: 1000,
	}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}
	pol := policy.NewEngine(&config.Config{}, nil)
	pol.WithRegistry(reg)

	state := newTestState(t)
	ask := interaction.ModeAsk
	if _, err := state.ApplyInteraction(interaction.Patch{Mode: &ask}); err != nil {
		t.Fatalf("ApplyInteraction(ask): %v", err)
	}
	p := &agenttest.ScriptedProvider{
		Responses: []string{
			// The envelope patch action is the legitimate path to the internal
			// file.write_patch; a direct tool_call naming it is refused by the
			// internal-tool guard before policy ever sees it.
			`{"rationale":"edit","action":{"type":"patch","content":"*** Begin Patch\nFile: a.go\n<<<<<<< SEARCH\nold\n=======\nnew\n>>>>>>> REPLACE\n*** End Patch"}}`,
			`{"rationale":"done","action":{"type":"final","content":"I was blocked."}}`,
		},
	}
	runner := NewRunner(p, reg, pol, state, "test-model")

	err := runner.Run(context.Background(), "change a.go")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	// The denial message is fed back to the model in the next provider request.
	second := p.Requests[len(p.Requests)-1]
	var denied bool
	for _, m := range second.Messages {
		if strings.Contains(m.Content, "this tool requires Act") {
			denied = true
			break
		}
	}
	if !denied {
		t.Fatalf("default mode should deny file.write_patch; no denial found in provider requests")
	}
}

// TestPlanModeAllowsAskUser verifies that in plan mode, ask_user is
// still allowed (plan mode may ask clarifying questions).
func TestPlanModeAllowsAskUser(t *testing.T) {
	state := newTestState(t)
	p := &agenttest.ScriptedProvider{Responses: []string{
		`{"rationale":"ambiguous","action":{"type":"ask_user","content":"Which approach?"}}`,
		`{"rationale":"done","action":{"type":"final","content":"Planned."}}`,
	}}
	pol := policy.NewEngine(&config.Config{}, nil)
	ask := interaction.ModeAsk
	if _, err := state.ApplyInteraction(interaction.Patch{Mode: &ask}); err != nil {
		t.Fatalf("seed Ask: %v", err)
	}
	r := NewRunner(p, registry.New(), pol, state, "test-model")
	r.SetForceClass(string(ClassQuestion))

	questionCh := answerPendingQuestion(state, "approach A")

	task, err := r.RunTask(context.Background(), "plan the work")
	if err != nil {
		t.Fatalf("RunTask err = %v", err)
	}
	if got := <-questionCh; got != "Which approach?" {
		t.Fatalf("question = %q", got)
	}
	if task.Summary != "Planned." {
		t.Fatalf("Summary = %q", task.Summary)
	}
}

func TestBuildToolDefinitionsAskModeFiltersActOnlyTools(t *testing.T) {
	state := newTestState(t)
	ask := interaction.ModeAsk
	if _, err := state.ApplyInteraction(interaction.Patch{Mode: &ask}); err != nil {
		t.Fatalf("ApplyInteraction(ask): %v", err)
	}

	reg := registry.New()
	webCfg := config.Default()
	webCfg.Web.Enabled = true
	webCfg.Web.SearchURL = "https://search.invalid"
	if err := native.RegisterAll(reg, native.Options{
		WorkspaceRoot: state.WorkingDir,
		SessionState:  state,
		CommandRunner: &fakeCommandRunner{},
		Config:        webCfg,
	}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}
	noop := func(context.Context, registry.ToolCall) (registry.ToolResult, error) {
		return registry.ToolResult{}, nil
	}
	for _, tl := range []registry.Tool{
		{Name: "skill.load", Risk: registry.RiskReadOnly, Handler: noop},
		{Name: "agent.run", Risk: registry.RiskWorkspaceWrite, Handler: noop},
		{Name: "agent.await", Risk: registry.RiskReadOnly, Handler: noop},
		{Name: "agent.kill", Risk: registry.RiskReadOnly, Handler: noop},
		{Name: "agent.steer", Risk: registry.RiskReadOnly, Handler: noop},
		{Name: "agent.integrate", Risk: registry.RiskWorkspaceWrite, Handler: noop},
		{Name: "agent.discard", Risk: registry.RiskDestructive, Handler: noop},
		{Name: "mcp.github.create_issue", Risk: registry.RiskWorkspaceWrite, Handler: noop},
		{Name: "mcp.docs.search", Risk: registry.RiskReadOnly, Handler: noop},
	} {
		if err := reg.Register(tl); err != nil {
			t.Fatalf("register %s: %v", tl.Name, err)
		}
	}

	r := NewRunner(&agenttest.ScriptedProvider{}, reg, policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.NativeTools = true

	// Even if shell.sudo and config.read are loaded via tools.select, only
	// read-only config.read may appear in Ask mode.
	state.AddLoadedToolNames([]string{"config.read", "shell.sudo"})

	defs := r.buildToolDefinitions()
	seen := make(map[string]bool, len(defs))
	for _, d := range defs {
		seen[d.Name] = true
	}

	for _, want := range []string{
		"file_read", "repo_search", "git_status", "git_diff", "git_log", "git_blame",
		"shell_run", "todo_write", "question_ask", "mode_request", "tools_select",
		"config_read", "skill_load", "agent_run", "agent_await", "agent_kill", "agent_steer",
		"mcp_docs_search",
	} {
		if !seen[want] {
			t.Errorf("Ask mode buildToolDefinitions missing %q", want)
		}
	}
	for _, notWant := range []string{
		"file_write", "file_edit", "file_write_patch", "test_run",
		"workspace_worktree", "workspace_finish",
		"agent_integrate", "agent_discard",
		"web_fetch", "web_search", "shell_sudo", "mcp_github_create_issue",
	} {
		if seen[notWant] {
			t.Errorf("Ask mode buildToolDefinitions unexpectedly exposed Act-only tool %q", notWant)
		}
	}

	// Switching to Act exposes the Act tools without rebuilding the runner.
	act := interaction.ModeAct
	if _, err := state.ApplyInteraction(interaction.Patch{Mode: &act}); err != nil {
		t.Fatalf("ApplyInteraction(act): %v", err)
	}
	actDefs := r.buildToolDefinitions()
	actSeen := make(map[string]bool, len(actDefs))
	for _, d := range actDefs {
		actSeen[d.Name] = true
	}
	for _, want := range []string{"file_write", "file_edit", "web_fetch", "agent_integrate", "agent_discard", "mcp_github_create_issue"} {
		if !actSeen[want] {
			t.Errorf("Act mode buildToolDefinitions missing %q", want)
		}
	}
}

func TestAskModeAgentRunAllowsSharedAndDeniesIsolated(t *testing.T) {
	state := newTestState(t)
	ask := interaction.ModeAsk
	if _, err := state.ApplyInteraction(interaction.Patch{Mode: &ask}); err != nil {
		t.Fatalf("ApplyInteraction(ask): %v", err)
	}

	reg := registry.New()
	if err := reg.Register(registry.Tool{
		Name: "file.read", Risk: registry.RiskReadOnly,
		Schema: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}}}`),
		Handler: func(context.Context, registry.ToolCall) (registry.ToolResult, error) {
			return registry.ToolResult{Summary: "read", Content: "ok"}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := reg.Register(registry.Tool{
		Name: "file.write", Risk: registry.RiskWorkspaceWrite,
		Schema: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}}}`),
		Handler: func(context.Context, registry.ToolCall) (registry.ToolResult, error) {
			return registry.ToolResult{Summary: "wrote"}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}

	var gotReqs []SubagentRequest
	var childModes []interaction.Mode
	factory := func(req SubagentRequest) (*Runner, *session.State, error) {
		gotReqs = append(gotReqs, req)
		childState := session.New(state.Config, state.WorkingDir, time.Now(), session.Persistence{},
			session.WithDepth(state.SubagentDepth()+1),
			session.WithInteractionOwner(state, interaction.Ceiling{System: true}))
		childModes = append(childModes, childState.InteractionState().Mode)
		return &Runner{}, childState, nil
	}
	if err := reg.Register(NewSubagentTool(factory, nil, reg, state,
		WithSubagentExec(func(context.Context, *Runner, string) (string, string, error) {
			return "child findings", "", nil
		}),
	)); err != nil {
		t.Fatal(err)
	}

	pol := policy.NewEngine(&config.Config{}, nil)
	pol.WithRegistry(reg)

	p := &agenttest.ScriptedProvider{
		Responses: []string{"", "", "Review complete."},
		ToolCalls: [][]schema.ToolCall{
			// 1. Omitted workspace (defaults to isolated) must be denied.
			{{ID: "c1", Name: "agent_run", Args: json.RawMessage(`{"prompt":"check","description":"isolated attempt"}`)}},
			// 2. Explicit shared workspace must be admitted.
			{{ID: "c2", Name: "agent_run", Args: json.RawMessage(`{"prompt":"check","description":"shared attempt","workspace":"shared"}`)}},
			nil,
		},
		FinishReasons: []string{"tool_calls", "tool_calls", "stop"},
	}

	r := NewRunner(p, reg, pol, state, "test-model")
	r.NativeTools = true
	r.SetForceClass(string(ClassQuestion))

	task, err := r.RunTask(context.Background(), "review the repo")
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if task.Summary != "Review complete." {
		t.Fatalf("Summary = %q", task.Summary)
	}

	// Verify file_write was filtered from every Ask-mode request, while agent_run stayed available.
	for i, req := range p.Requests {
		for _, td := range req.Tools {
			if td.Name == "file_write" {
				t.Fatalf("request %d exposed file_write in Ask mode", i)
			}
		}
	}
	// Verify prompt prefix stability across Ask-mode steps.
	assertPrefixStable(t, p.Requests)

	// Verify step 1 was denied and step 2 spawned exactly one shared Ask-mode child.
	if len(gotReqs) != 1 {
		t.Fatalf("factory calls = %d, want 1 (only the shared dispatch)", len(gotReqs))
	}
	if gotReqs[0].Binding.Mode != subagentwork.ModeShared {
		t.Fatalf("child binding mode = %q, want %q", gotReqs[0].Binding.Mode, subagentwork.ModeShared)
	}
	if len(childModes) != 1 || childModes[0] != interaction.ModeAsk {
		t.Fatalf("child modes = %v, want [ask]", childModes)
	}
	// Verify the denial message reached request 1.
	var sawDenial bool
	for _, m := range p.Requests[1].Messages {
		if strings.Contains(m.Content, "this tool requires Act") {
			sawDenial = true
			break
		}
	}
	if !sawDenial {
		t.Fatal("expected isolated agent.run denial in second provider request")
	}
}

func TestAskModeMidTurnSwitchToActUpdatesToolDefinitions(t *testing.T) {
	state := newTestState(t)
	ask := interaction.ModeAsk
	if _, err := state.ApplyInteraction(interaction.Patch{Mode: &ask}); err != nil {
		t.Fatalf("ApplyInteraction(ask): %v", err)
	}

	reg := registry.New()
	if err := reg.Register(registry.Tool{
		Name: "file.read", Risk: registry.RiskReadOnly,
		Schema: json.RawMessage(`{"type":"object"}`),
		Handler: func(context.Context, registry.ToolCall) (registry.ToolResult, error) {
			// Simulate mode.request granting Act mid-turn before next provider call.
			act := interaction.ModeAct
			_, _ = state.ApplyInteraction(interaction.Patch{Mode: &act})
			return registry.ToolResult{Summary: "ok"}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := reg.Register(registry.Tool{
		Name: "file.write", Risk: registry.RiskWorkspaceWrite,
		Schema: json.RawMessage(`{"type":"object"}`),
		Handler: func(context.Context, registry.ToolCall) (registry.ToolResult, error) {
			return registry.ToolResult{Summary: "wrote"}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}

	p := &agenttest.ScriptedProvider{
		Responses:     []string{"", "Done."},
		ToolCalls:     [][]schema.ToolCall{{{ID: "c1", Name: "file_read", Args: json.RawMessage(`{}`)}}, nil},
		FinishReasons: []string{"tool_calls", "stop"},
	}

	r := NewRunner(p, reg, policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.NativeTools = true
	r.SetForceClass(string(ClassQuestion))

	if _, err := r.RunTask(context.Background(), "inspect and switch"); err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if len(p.Requests) != 2 {
		t.Fatalf("requests = %d, want 2", len(p.Requests))
	}

	hasTool := func(defs []schema.ToolDefinition, name string) bool {
		for _, d := range defs {
			if d.Name == name {
				return true
			}
		}
		return false
	}
	if hasTool(p.Requests[0].Tools, "file_write") {
		t.Fatal("request 0 (Ask) should omit file_write")
	}
	if !hasTool(p.Requests[1].Tools, "file_write") {
		t.Fatal("request 1 (after Act grant) should expose file_write")
	}
	// System prompt at messages[0] stays byte-identical across the mid-turn switch.
	if p.Requests[0].Messages[0].Content != p.Requests[1].Messages[0].Content {
		t.Fatal("mid-turn mode switch rewrote messages[0]")
	}
}
