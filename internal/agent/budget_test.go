package agent

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"marshal/internal/agent/agenttest"
	"marshal/internal/app/config"
	"marshal/internal/llm/schema"
	"marshal/internal/tools/policy"
	"marshal/internal/tools/registry"
)

func TestScaledMaxToolsLeavesPlainTasksAtBase(t *testing.T) {
	b := newTurnBudget(100, ClassEdit, 0)
	if b.maxTools != 100 {
		t.Fatalf("maxTools = %d, want 100 (no known steps)", b.maxTools)
	}
}

func TestScaledMaxToolsGrantsHeadroomPerStep(t *testing.T) {
	b := newTurnBudget(100, ClassEdit, 5)
	if want := 100 + 5*planStepIterations; b.maxTools != want {
		t.Fatalf("maxTools = %d, want %d", b.maxTools, want)
	}
}

func TestScaledMaxToolsCeilingsAtMultiplier(t *testing.T) {
	b := newTurnBudget(100, ClassEdit, 500)
	if want := 100 * maxBudgetMultiplier; b.maxTools != want {
		t.Fatalf("maxTools = %d, want %d (ceiling)", b.maxTools, want)
	}
}

// Questions stay at the base: a deep read-only investigation needs the full
// budget, so shrinking it would trade one premature cutoff for another.
func TestScaledMaxToolsLeavesQuestionsAtBase(t *testing.T) {
	b := newTurnBudget(100, ClassQuestion, 12)
	if b.maxTools != 100 {
		t.Fatalf("maxTools = %d, want 100 (questions are not scaled)", b.maxTools)
	}
}

func TestGrantStepsRaisesCeilingOnlyUpward(t *testing.T) {
	b := newTurnBudget(100, ClassEdit, 0)
	b.grantSteps(4)
	raised := b.maxTools
	if want := 100 + 4*planStepIterations; raised != want {
		t.Fatalf("maxTools after grant = %d, want %d", raised, want)
	}
	b.grantSteps(1) // todo list shrank as items completed
	if b.maxTools != raised {
		t.Fatalf("maxTools = %d, want it to stay at %d (ceiling never shrinks)", b.maxTools, raised)
	}
}

// The regression this whole change exists for: overhead turns must not eat
// the work budget.
func TestOverheadDoesNotConsumeToolBudget(t *testing.T) {
	b := newTurnBudget(4, ClassEdit, 0)
	for range 3 {
		b.overhead++
	}
	if b.exhausted() {
		t.Fatal("exhausted() = true after overhead only, want false")
	}
	for range 4 {
		b.tools++
	}
	if !b.exhausted() {
		t.Fatal("exhausted() = false after the tool budget ran out, want true")
	}
}

// Overhead still needs its own ceiling, or ask→decline→ask loops forever.
func TestOverheadHasItsOwnCeiling(t *testing.T) {
	b := newTurnBudget(1000, ClassEdit, 0)
	for range maxOverheadTurns {
		b.overhead++
	}
	if !b.exhausted() {
		t.Fatalf("exhausted() = false after %d overhead turns, want true", maxOverheadTurns)
	}
}

func TestZeroBaseIsUnbounded(t *testing.T) {
	b := newTurnBudget(0, ClassEdit, 0)
	b.tools = 10000
	if b.exhausted() {
		t.Fatal("exhausted() = true for a zero (unbounded) base, want false")
	}
	if b.remainingTools() <= finalizePressureThreshold {
		t.Fatal("an unbounded budget must never apply finalize pressure")
	}
}

func TestTotalCountsBothKinds(t *testing.T) {
	b := newTurnBudget(100, ClassEdit, 0)
	b.tools, b.overhead = 3, 2
	if b.total() != 5 {
		t.Fatalf("total() = %d, want 5", b.total())
	}
}

func TestReclassifyAsOverheadMovesOneCharge(t *testing.T) {
	b := newTurnBudget(100, ClassEdit, 0)
	b.tools = 3
	b.overhead = 1
	b.reclassifyAsOverhead()
	if b.tools != 2 || b.overhead != 2 {
		t.Fatalf("tools=%d overhead=%d, want 2 and 2", b.tools, b.overhead)
	}
	if b.total() != 4 {
		t.Fatalf("total() = %d, want 4 (reclassifying must not change the total)", b.total())
	}
}

func TestReclassifyAsOverheadIsSafeAtZero(t *testing.T) {
	b := newTurnBudget(100, ClassEdit, 0)
	b.reclassifyAsOverhead()
	if b.tools != 0 || b.overhead != 0 {
		t.Fatalf("tools=%d overhead=%d, want both 0", b.tools, b.overhead)
	}
}

// repeatToolCalls scripts n copies of one native tool call, so a scripted
// provider keeps emitting it every step instead of reverting to prose once its
// tool-call script runs out.
func repeatToolCalls(n int, name string, args string) [][]schema.ToolCall {
	out := make([][]schema.ToolCall, n)
	for i := range out {
		out[i] = []schema.ToolCall{{ID: "c1", Name: name, Args: json.RawMessage(args)}}
	}
	return out
}

// runBounded asserts that a turn whose model never stops emitting a refused
// action still terminates, and that it terminates on the runner's own ceilings
// (the overhead cap plus finalize's attempts) rather than by hanging.
func runBounded(t *testing.T, r *Runner) *Task {
	t.Helper()
	type outcome struct {
		task *Task
		err  error
	}
	done := make(chan outcome, 1)
	go func() {
		task, err := r.RunTask(context.Background(), "keep asking")
		done <- outcome{task: task, err: err}
	}()
	var got outcome
	select {
	case got = <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("RunTask did not terminate: the rejected action loop is unbounded on a remote route")
	}
	if got.task == nil {
		t.Fatalf("RunTask returned no task (err = %v)", got.err)
	}
	switch {
	case got.err == nil:
	case errors.Is(got.err, ErrMaxIterationsExceeded), errors.Is(got.err, ErrModelOutputMalformed):
	default:
		t.Fatalf("RunTask err = %v, want a bounded end (nil, ErrMaxIterationsExceeded or ErrModelOutputMalformed)", got.err)
	}
	if got.task.SalvagedReason == "" && got.err == nil {
		t.Fatalf("SalvagedReason = %q: a turn that never made progress must end salvaged, not as a clean completion", got.task.SalvagedReason)
	}
	return got.task
}

// TestRemoteRouteBoundedWhenQuestionAskRejectedInAutoMode pins the remote-route
// loop bound for a native question.ask the runner refuses before it reaches the
// user. On a remote route the tool ceiling is unlimited (DefaultMaxToolIterations
// is 0), so the work budget never trips. Before the rejection was charged, every
// repetition was free and the turn never ended.
func TestRemoteRouteBoundedWhenQuestionAskRejectedInAutoMode(t *testing.T) {
	state := gateState(t) // Act + Auto: question.ask is refused outright
	args := `{"questions":[{"question":"Which one?"}]}`
	p := &agenttest.ScriptedProvider{
		Responses: []string{"asking"},
		ToolCalls: repeatToolCalls(maxOverheadTurns+maxFinalizeAttempts, "question.ask", args),
	}
	r := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.NativeTools = true
	r.SetForceClass(string(ClassQuestion))
	r.MaxRetries = 0
	// MaxToolIterations is left unset on purpose: this is the remote route.

	runBounded(t, r)

	if p.Calls > maxOverheadTurns+maxFinalizeAttempts+1 {
		t.Fatalf("provider calls = %d, want <= %d (overhead cap + finalize attempts)",
			p.Calls, maxOverheadTurns+maxFinalizeAttempts+1)
	}
}

// TestRemoteRouteBoundedOnEnvelopeUnsupportedActionType pins the remote-route
// bound for an action type the runner does not implement. On a remote route the
// tool ceiling is unlimited, so a refusal that charges nothing leaves the turn
// unbounded.
//
// The model reaches the bound through the parse-failure ladder, not the dispatch
// switch's default: arm: validatePayload rejects an unknown type before an
// action exists (it is ErrUnknownActionType, and ParseActionRepairing returns it
// as an error), so the default: arm is unreachable from a real envelope. The
// user-visible property is the same either way — an invented action type cannot
// loop forever — and this drives the path that actually runs.
func TestRemoteRouteBoundedOnEnvelopeUnsupportedActionType(t *testing.T) {
	p := &agenttest.ScriptedProvider{Responses: []string{
		`{"rationale":"invent","action":{"type":"tool_run","tool":"file.read","args":{"path":"a.go"}}}`,
	}}
	r := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), newTestState(t), "test-model")
	r.SetForceClass(string(ClassQuestion))
	r.MaxRetries = 0
	// MaxToolIterations is left unset on purpose: this is the remote route.

	task := runBounded(t, r)

	if task.Status != TaskStatusFailed {
		t.Fatalf("task status = %q, want failed (an unparseable action can never complete a turn)", task.Status)
	}
	if p.Calls > maxConsecutiveParseFailures+1 {
		t.Fatalf("provider calls = %d, want <= %d (the consecutive-parse-failure ladder)",
			p.Calls, maxConsecutiveParseFailures+1)
	}
}

// TestRemoteRouteBoundedOnEnvelopeAskUserRejectedInAutoMode is the envelope-mode
// twin: the parsed action is charged to the work budget when the envelope
// parses, and a refusal that did not hand that charge back left a remote-route
// turn with no ceiling at all.
func TestRemoteRouteBoundedOnEnvelopeAskUserRejectedInAutoMode(t *testing.T) {
	state := gateState(t) // Act + Auto
	p := &agenttest.ScriptedProvider{Responses: []string{
		`{"rationale":"ask","action":{"type":"ask_user","content":"Which one should I use?"}}`,
	}}
	r := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.SetForceClass(string(ClassQuestion))
	r.MaxRetries = 0

	runBounded(t, r)

	if p.Calls > maxOverheadTurns+maxFinalizeAttempts+1 {
		t.Fatalf("provider calls = %d, want <= %d (overhead cap + finalize attempts)",
			p.Calls, maxOverheadTurns+maxFinalizeAttempts+1)
	}
}
