package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"marshal/internal/agent/agenttest"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/hooks"
	"marshal/internal/llm/routing"
	"marshal/internal/llm/schema"
	"marshal/internal/tools/policy"
	"marshal/internal/tools/registry"
)

// regPatchAndTest registers the tools the gate tests need. test.run is
// declared RiskCommand to mirror its production classification, so the tests
// exercise the real policy-approval path (gatePolicy auto-approves) rather
// than bypassing it with RiskReadOnly. unverifiedMutation is name-based
// (categorize), so the declared risk of the other tools is irrelevant to it.
func regPatchAndTest(t *testing.T) *registry.Registry {
	t.Helper()
	reg := registry.New()
	for _, name := range []string{"file.read", "file.write_patch"} {
		if err := reg.Register(registry.Tool{Name: name, Risk: registry.RiskReadOnly, Handler: nopHandler}); err != nil {
			t.Fatalf("register %s: %v", name, err)
		}
	}
	if err := reg.Register(registry.Tool{Name: "test.run", Risk: registry.RiskCommand, Handler: nopHandler}); err != nil {
		t.Fatalf("register test.run: %v", err)
	}
	return reg
}

// gatePolicy returns a policy engine for the gate tests. The shared test
// state is Act + Auto, so test.run is preauthorized.
func gatePolicy() *policy.PolicyEngine {
	return policy.NewEngine(&config.Config{}, nil)
}

func transcriptContains(state interface{ Messages() []session.Message }, needle string) bool {
	for _, m := range state.Messages() {
		if strings.Contains(m.Content, needle) {
			return true
		}
	}
	return false
}

func transcriptCount(state interface{ Messages() []session.Message }, needle string) int {
	n := 0
	for _, m := range state.Messages() {
		n += strings.Count(m.Content, needle)
	}
	return n
}

// disableBuiltinHooks opts a direct runner out through explicit hook settings,
// rather than relying on the old absent verification_gate default.
func disableBuiltinHooks(t *testing.T, r *Runner) {
	t.Helper()
	r.HookEngine = func(ctx context.Context) (*hooks.Engine, error) {
		root := "."
		if r.State != nil && r.State.WorkingDir != "" {
			root = r.State.WorkingDir
		}
		layer := config.HookLayer{
			Source: "global",
			Builtin: map[string]bool{
				"verification-reminder":            false,
				"unresolved-verification-failures": false,
			},
		}
		cat := hooks.Resolve([]config.HookLayer{layer}, BuiltinHooks(), nil, true, root, root)
		return &hooks.Engine{Catalog: cat, Native: BuiltinHooks()}, nil
	}
}

// A final answer after a patch with no verification run is nudged once;
// if the model finals again without verifying, the answer is accepted as a
// NORMAL completion — the nudge is the whole enforcement. Salvaging the
// final punished models that used the nudge's escape hatch and added
// transcript noise without changing behavior.
func TestNativeFinalAfterUnverifiedPatchGetsNudgeThenAccepted(t *testing.T) {
	state := gateState(t)
	p := &agenttest.ScriptedProvider{
		Responses: []string{"patched", "Done.", "Still done."},
		ToolCalls: [][]schema.ToolCall{
			{{ID: "c1", Name: "file.write_patch", Args: json.RawMessage(`{"patch":"File: a.go\n<<<<<<< SEARCH\nx\n=======\ny\n>>>>>>> REPLACE"}`)}},
			nil, // first final attempt: unverified — nudge
			nil, // second final attempt: accepted normally
		},
	}
	r := NewRunner(p, regPatchAndTest(t), gatePolicy(), state, "test-model")
	r.NativeTools = true
	r.SetForceClass(string(ClassEdit))
	r.VerificationGate = true

	task, err := r.RunTask(context.Background(), "fix the bug in a.go")
	if err != nil {
		t.Fatalf("RunTask err = %v", err)
	}
	if p.Calls != 3 {
		t.Fatalf("Calls = %d, want 3 (patch, nudge, accept)", p.Calls)
	}
	if task.Summary != "Still done." {
		t.Fatalf("Summary = %q, want the third response", task.Summary)
	}
	if task.SalvagedReason != "" {
		t.Fatalf("SalvagedReason = %q, want empty (unverified-after-nudge is accepted, not salvaged)", task.SalvagedReason)
	}
	if !transcriptContains(state, "have not completed a relevant check") {
		t.Fatal("expected a verification-nudge system message in the transcript")
	}
}

// A patch followed by a verification run completes cleanly.
func TestNativeFinalAfterVerifiedPatchIsClean(t *testing.T) {
	state := gateState(t)
	p := &agenttest.ScriptedProvider{
		Responses: []string{"patched", "tested", "All done, confirmed."},
		ToolCalls: [][]schema.ToolCall{
			{{ID: "c1", Name: "file.write_patch", Args: json.RawMessage(`{"patch":"p"}`)}},
			{{ID: "c2", Name: "test.run", Args: json.RawMessage(`{"command":"go test ./..."}`)}},
			nil,
		},
	}
	r := NewRunner(p, regPatchAndTest(t), gatePolicy(), state, "test-model")
	r.NativeTools = true
	r.SetForceClass(string(ClassEdit))
	r.VerificationGate = true

	task, err := r.RunTask(context.Background(), "fix the bug in a.go")
	if err != nil {
		t.Fatalf("RunTask err = %v", err)
	}
	if task.Summary != "All done, confirmed." {
		t.Fatalf("Summary = %q", task.Summary)
	}
	if task.SalvagedReason != "" {
		t.Fatalf("SalvagedReason = %q, want empty (verified work must not be flagged)", task.SalvagedReason)
	}
	if transcriptContains(state, "have not completed a relevant check") {
		t.Fatal("verification nudge must not fire when test.run ran after the mutation")
	}
}

// Read-only work never trips the gate.
func TestNativeReadOnlyTurnIsClean(t *testing.T) {
	state := gateState(t)
	p := &agenttest.ScriptedProvider{
		Responses: []string{"looked", "All read, nothing changed."},
		ToolCalls: [][]schema.ToolCall{
			{{ID: "c1", Name: "file.read", Args: json.RawMessage(`{"path":"a.go"}`)}},
			nil,
		},
	}
	r := NewRunner(p, regPatchAndTest(t), gatePolicy(), state, "test-model")
	r.NativeTools = true
	r.SetForceClass(string(ClassEdit))
	r.VerificationGate = true

	task, err := r.RunTask(context.Background(), "fix the bug in a.go")
	if err != nil {
		t.Fatalf("RunTask err = %v", err)
	}
	if task.SalvagedReason != "" {
		t.Fatalf("SalvagedReason = %q, want empty for a read-only turn", task.SalvagedReason)
	}
}

// The JSON-envelope final path applies the same rule: nudge once, then
// accept normally.
func TestJSONFinalAfterUnverifiedPatchGetsNudgeThenAccepted(t *testing.T) {
	state := gateState(t)
	p := &agenttest.ScriptedProvider{
		Responses: []string{
			`{"rationale":"edit","action":{"type":"patch","content":"File: a.go\n<<<<<<< SEARCH\nx\n=======\ny\n>>>>>>> REPLACE"}}`,
			`{"rationale":"done","action":{"type":"final","content":"Done."}}`,
			`{"rationale":"done","action":{"type":"final","content":"Still done."}}`,
		},
	}
	r := NewRunner(p, regPatchAndTest(t), gatePolicy(), state, "test-model")
	r.SetForceClass(string(ClassEdit))
	r.VerificationGate = true

	task, err := r.RunTask(context.Background(), "fix the bug in a.go")
	if err != nil {
		t.Fatalf("RunTask err = %v", err)
	}
	if p.Calls != 3 {
		t.Fatalf("Calls = %d, want 3 (patch, nudge, accept)", p.Calls)
	}
	if task.Summary != "Still done." {
		t.Fatalf("Summary = %q, want the third response", task.Summary)
	}
	if task.SalvagedReason != "" {
		t.Fatalf("SalvagedReason = %q, want empty (unverified-after-nudge is accepted, not salvaged)", task.SalvagedReason)
	}
	if !transcriptContains(state, "have not completed a relevant check") {
		t.Fatal("expected a verification-nudge system message in the transcript")
	}
}

// The nudge fires at most once per turn. A model that is nudged and then
// edits again is NOT nudged a second time; its next final is accepted
// normally. Re-arming produced repeated transcript noise without changing
// model behavior.
func TestNativeSecondMutationAfterNudgeStaysCapped(t *testing.T) {
	state := gateState(t)
	p := &agenttest.ScriptedProvider{
		Responses: []string{"patched", "Done.", "patched again", "Still done."},
		ToolCalls: [][]schema.ToolCall{
			{{ID: "c1", Name: "file.write_patch", Args: json.RawMessage(`{"patch":"File: a.go\n<<<<<<< SEARCH\nx\n=======\ny\n>>>>>>> REPLACE"}`)}},
			nil, // final attempt 1: unverified — nudge (the only one)
			{{ID: "c2", Name: "file.write_patch", Args: json.RawMessage(`{"patch":"File: b.go\n<<<<<<< SEARCH\na\n=======\nb\n>>>>>>> REPLACE"}`)}},
			nil, // final attempt 2: still unverified — accepted, no second nudge
		},
	}
	r := NewRunner(p, regPatchAndTest(t), gatePolicy(), state, "test-model")
	r.NativeTools = true
	r.SetForceClass(string(ClassEdit))
	r.VerificationGate = true

	task, err := r.RunTask(context.Background(), "fix the bug in a.go")
	if err != nil {
		t.Fatalf("RunTask err = %v", err)
	}
	if task.Summary != "Still done." {
		t.Fatalf("Summary = %q, want the fourth response", task.Summary)
	}
	if task.SalvagedReason != "" {
		t.Fatalf("SalvagedReason = %q, want empty", task.SalvagedReason)
	}
	if n := transcriptCount(state, "have not completed a relevant check"); n != 1 {
		t.Fatalf("verification nudge count = %d, want exactly 1 per turn", n)
	}
}

// The JSON-envelope path also gains zero-tool-call grounding nudge it
// previously lacked.
func TestJSONEditTaskRequiresToolCallBeforeCompletion(t *testing.T) {
	state := gateState(t)
	p := &agenttest.ScriptedProvider{
		Responses: []string{
			`{"rationale":"fabricated","action":{"type":"final","content":"Fixed it."}}`,
			`{"rationale":"r","action":{"type":"tool_call","tool":"file.read","args":{"path":"a.go"}}}`,
			`{"rationale":"done","action":{"type":"final","content":"Confirmed."}}`,
		},
	}
	r := NewRunner(p, regPatchAndTest(t), gatePolicy(), state, "test-model")
	r.SetForceClass(string(ClassEdit))
	r.VerificationGate = true

	task, err := r.RunTask(context.Background(), "fix the bug in a.go")
	if err != nil {
		t.Fatalf("RunTask err = %v", err)
	}
	if p.Calls != 3 {
		t.Fatalf("Calls = %d, want 3 (nudge, tool call, accept)", p.Calls)
	}
	if task.Summary != "Confirmed." {
		t.Fatalf("Summary = %q", task.Summary)
	}
	if task.SalvagedReason != "" {
		t.Fatalf("SalvagedReason = %q, want empty (a real read call grounded the answer)", task.SalvagedReason)
	}
	if !transcriptContains(state, "have not made any tool calls") {
		t.Fatal("expected a grounding-nudge system message in the transcript")
	}
}

// Edit → test.run → git commit → final is clean: the commit is
// housekeeping and must not re-arm the gate after verification.
func TestNativeVerificationThenCommitIsClean(t *testing.T) {
	state := gateState(t)
	reg := regPatchAndTest(t)
	if err := reg.Register(registry.Tool{Name: "shell.run", Risk: registry.RiskCommand, Handler: nopHandler}); err != nil {
		t.Fatalf("register shell.run: %v", err)
	}
	p := &agenttest.ScriptedProvider{
		Responses: []string{"patched", "tested", "committed", "Done."},
		ToolCalls: [][]schema.ToolCall{
			{{ID: "c1", Name: "file.write_patch", Args: json.RawMessage(`{"patch":"p"}`)}},
			{{ID: "c2", Name: "test.run", Args: json.RawMessage(`{"command":"go test ./..."}`)}},
			{{ID: "c3", Name: "shell.run", Args: json.RawMessage(`{"command":"git commit -m done"}`)}},
			nil,
		},
	}
	r := NewRunner(p, reg, gatePolicy(), state, "test-model")
	r.NativeTools = true
	r.SetForceClass(string(ClassEdit))
	r.VerificationGate = true

	task, err := r.RunTask(context.Background(), "fix, test, and commit")
	if err != nil {
		t.Fatalf("RunTask err = %v", err)
	}
	if task.Summary != "Done." {
		t.Fatalf("Summary = %q", task.Summary)
	}
	if task.SalvagedReason != "" {
		t.Fatalf("SalvagedReason = %q, want empty (commit after verification is housekeeping)", task.SalvagedReason)
	}
	if transcriptContains(state, "have not completed a relevant check") {
		t.Fatal("gate must not fire when verification ran before a housekeeping commit")
	}
}

// A mutating shell.run (sed -i) at the runner level must trigger the
// verification nudge — the runner-level gate must not only cover
// file.write_patch (the existing tests) but also shell mutators that
// arm through the allowlist.
func TestNativeMutatingShellRunTriggersNudge(t *testing.T) {
	state := gateState(t)
	reg := regPatchAndTest(t)
	if err := reg.Register(registry.Tool{Name: "shell.run", Risk: registry.RiskCommand, Handler: nopHandler}); err != nil {
		t.Fatalf("register shell.run: %v", err)
	}
	p := &agenttest.ScriptedProvider{
		Responses: []string{"edited file", "Done.", "Still done."},
		ToolCalls: [][]schema.ToolCall{
			{{ID: "c1", Name: "shell.run", Args: json.RawMessage(`{"command":"sed -i 's/a/b/' f.go"}`)}},
			nil, // final attempt 1: unverified — nudge
			nil, // final attempt 2: accepted
		},
	}
	r := NewRunner(p, reg, gatePolicy(), state, "test-model")
	r.NativeTools = true
	r.SetForceClass(string(ClassEdit))
	r.VerificationGate = true

	task, err := r.RunTask(context.Background(), "fix the file with sed")
	if err != nil {
		t.Fatalf("RunTask err = %v", err)
	}
	if p.Calls != 3 {
		t.Fatalf("Calls = %d, want 3 (rm, nudge, accept)", p.Calls)
	}
	if task.Summary != "Still done." {
		t.Fatalf("Summary = %q", task.Summary)
	}
	if !transcriptContains(state, "have not completed a relevant check") {
		t.Fatal("sed -i via shell.run must trigger the verification nudge at runner level")
	}
}

// Explicit opt-out: an unverified mutation followed by a final answer is
// accepted immediately with no nudge when the built-ins are disabled in
// explicit settings.
func TestNativeFinalAfterUnverifiedPatchAcceptedSilentlyWhenGateOff(t *testing.T) {
	state := gateState(t)
	p := &agenttest.ScriptedProvider{
		Responses: []string{"patched", "Done."},
		ToolCalls: [][]schema.ToolCall{
			{{ID: "c1", Name: "file.write_patch", Args: json.RawMessage(`{"patch":"File: a.go\n<<<<<<< SEARCH\nx\n=======\ny\n>>>>>>> REPLACE"}`)}},
			nil, // final: accepted immediately — no nudge
		},
	}
	r := NewRunner(p, regPatchAndTest(t), gatePolicy(), state, "test-model")
	r.NativeTools = true
	r.SetForceClass(string(ClassEdit))
	disableBuiltinHooks(t, r)

	task, err := r.RunTask(context.Background(), "fix the bug in a.go")
	if err != nil {
		t.Fatalf("RunTask err = %v", err)
	}
	if p.Calls != 2 {
		t.Fatalf("Calls = %d, want 2 (patch, accept) — a nudge would add a third", p.Calls)
	}
	if task.Summary != "Done." {
		t.Fatalf("Summary = %q, want the second response", task.Summary)
	}
	if transcriptContains(state, "have not completed a relevant check") {
		t.Fatal("no verification-nudge message expected when the gate is off")
	}
}

// Per-preset override: an explicit verification_gate on the resolved
// preset enables the nudge even when the global fallback is off.
func TestPresetVerificationGateEnablesNudge(t *testing.T) {
	state := gateState(t)
	p := &agenttest.ScriptedProvider{
		Responses: []string{"patched", "Done.", "Still done."},
		ToolCalls: [][]schema.ToolCall{
			{{ID: "c1", Name: "file.write_patch", Args: json.RawMessage(`{"patch":"p"}`)}},
			nil,
			nil,
		},
	}
	r := NewRunner(p, regPatchAndTest(t), gatePolicy(), state, "test-model")
	r.NativeTools = true
	r.SetForceClass(string(ClassEdit))
	gate := true
	r.RouteResolver = &staticResolver{
		route: routing.Route{Preset: routing.ModelSpec{VerificationGate: &gate}},
	}

	task, err := r.RunTask(context.Background(), "fix the bug in a.go")
	if err != nil {
		t.Fatalf("RunTask err = %v", err)
	}
	if p.Calls != 3 {
		t.Fatalf("Calls = %d, want 3 (patch, nudge, accept)", p.Calls)
	}
	if !transcriptContains(state, "have not completed a relevant check") {
		t.Fatal("expected a verification-nudge message when the preset enables the gate")
	}
	if task.Summary != "Still done." {
		t.Fatalf("Summary = %q, want the third response", task.Summary)
	}
}

// Per-preset explicit false beats a globally-enabled gate.
func TestPresetVerificationGateFalseOverridesGlobal(t *testing.T) {
	state := gateState(t)
	p := &agenttest.ScriptedProvider{
		Responses: []string{"patched", "Done."},
		ToolCalls: [][]schema.ToolCall{
			{{ID: "c1", Name: "file.write_patch", Args: json.RawMessage(`{"patch":"p"}`)}},
			nil,
		},
	}
	r := NewRunner(p, regPatchAndTest(t), gatePolicy(), state, "test-model")
	r.NativeTools = true
	r.SetForceClass(string(ClassEdit))
	r.VerificationGate = true // global on…
	gate := false
	r.RouteResolver = &staticResolver{
		route: routing.Route{Preset: routing.ModelSpec{VerificationGate: &gate}},
	}

	if _, err := r.RunTask(context.Background(), "fix the bug in a.go"); err != nil {
		t.Fatalf("RunTask err = %v", err)
	}
	if p.Calls != 2 {
		t.Fatalf("Calls = %d, want 2 — preset false must silence the nudge", p.Calls)
	}
	if transcriptContains(state, "have not completed a relevant check") {
		t.Fatal("preset verification_gate=false must override the global gate")
	}
}

type countingBlockExecutor struct {
	mu    sync.Mutex
	calls int
}

func (e *countingBlockExecutor) Run(ctx context.Context, entry hooks.Entry, input []byte) (hooks.Execution, error) {
	e.mu.Lock()
	e.calls++
	call := e.calls
	e.mu.Unlock()
	if call == 1 {
		return hooks.Execution{Stdout: []byte(`{}`)}, nil
	}
	code := 1
	return hooks.Execution{Stdout: []byte(`{}`), ExitCode: &code}, errors.New("required check failed")
}

func TestRequiredCompletionWins(t *testing.T) {
	state := newTestState(t)
	p := &agenttest.ScriptedProvider{
		Responses: []string{"draft one", "draft two"},
		ToolCalls: [][]schema.ToolCall{nil, nil},
	}
	runner := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	runner.NativeTools = true
	runner.SetForceClass(string(ClassQuestion))
	exec := &countingBlockExecutor{}
	reminder := hooks.Native{
		Metadata: hooks.Metadata{ID: "reminder", Name: "reminder", Event: hooks.EventTurnEnd, Default: true, OnError: "warn", InterventionLimit: 1},
		Handle: func(ctx context.Context, in hooks.Input) (hooks.Output, error) {
			return hooks.Output{Continue: true, Message: "please correct the answer"}, nil
		},
	}
	runner.HookEngine = func(ctx context.Context) (*hooks.Engine, error) {
		layers := []config.HookLayer{
			{Source: "global", MaxContinuations: hookInt(1)},
			{Source: "project", Entries: []config.HookDefinition{{
				ID: "required", Event: hooks.EventTurnEnd, Command: "required", DataAccess: "summary", OnError: "block",
			}}},
		}
		natives := []hooks.Native{reminder}
		cat := hooks.Resolve(layers, natives, nil, true, state.WorkingDir, state.WorkingDir)
		return &hooks.Engine{Catalog: cat, Native: natives, Executor: exec}, nil
	}

	task, err := runner.RunTask(context.Background(), "finish the work")
	if !errors.Is(err, ErrCompletionBlocked) {
		t.Fatalf("RunTask err = %v, want ErrCompletionBlocked", err)
	}
	if task.Status != TaskStatusBlocked {
		t.Fatalf("task status = %q, want blocked", task.Status)
	}
	if task.Summary != "" {
		t.Fatalf("blocked task published summary %q", task.Summary)
	}
	if len(p.Requests) != 2 {
		t.Fatalf("model requests = %d, want 2 (continuation then blocked draft)", len(p.Requests))
	}
	st := runner.hookStateSnapshot()
	if st.Used != 1 {
		t.Fatalf("hook state used = %d, want 1 (blocked draft spends nothing)", st.Used)
	}
	if exec.calls != 2 {
		t.Fatalf("required executor calls = %d, want 2", exec.calls)
	}
	if runner.pendingProposal == nil || runner.pendingProposal.Answer != "draft two" {
		t.Fatalf("pending proposal = %+v, want stashed draft two", runner.pendingProposal)
	}
	report := runner.pendingProposal.Report
	if !report.Blocked || len(report.Findings) < 2 {
		t.Fatalf("blocked report = %+v, want required failure and correction findings", report)
	}
	// The blocked draft is never accepted or published as a final answer, and
	// the correction finding was retained even though the budget was exhausted.
	for _, msg := range state.Messages() {
		if msg.Role != session.RoleAssistant {
			continue
		}
		if msg.Final || strings.Contains(msg.Content, "draft two") {
			t.Fatalf("blocked draft was published as a final assistant message: %+v", msg)
		}
	}
}
