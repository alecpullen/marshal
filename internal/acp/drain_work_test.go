package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"marshal/internal/acpclient/rpc"
	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/tools/native"
)

// drainWorkCommand is a command runner that runs until the test releases it, so
// a detached command can outlive the turn that launched it — the window the
// drain has to stay blocked across.
type drainWorkCommand struct {
	started  chan struct{}
	released chan struct{}
	once     sync.Once
}

func newDrainWorkCommand() *drainWorkCommand {
	return &drainWorkCommand{started: make(chan struct{}), released: make(chan struct{})}
}

func (r *drainWorkCommand) Run(ctx context.Context, req native.CommandRequest) (native.CommandResult, error) {
	r.once.Do(func() { close(r.started) })
	select {
	case <-r.released:
		return native.CommandResult{ExitCode: 0}, nil
	case <-ctx.Done():
		return native.CommandResult{}, ctx.Err()
	}
}

// workGateRoots are the independent roots a drain must refuse once its gate is
// installed, and the parameters each submission needs. A slash or pipeline run
// is session/sdd_start (the root a /plan, /sdd or /review slash command starts),
// and session/new is both a new conversation and a replacement.
func workGateRoots() []struct {
	name   string
	method string
	params map[string]any
} {
	return []struct {
		name   string
		method string
		params map[string]any
	}{
		{"prompt", acpwire.MethodPrompt, drainTestPrompt("sess_a")},
		{"slash or pipeline", acpwire.MethodSDDStart, map[string]any{"sessionId": "sess_a", "planPath": "docs/plans/p.md"}},
		{"swarm", acpwire.MethodSwarmStart, map[string]any{"sessionId": "sess_a", "goal": "ship it"}},
		{"agent run", acpwire.MethodAgentRun, map[string]any{"sessionId": "sess_a", "agent": "reviewer", "goal": "look"}},
		{"review", acpwire.MethodReview, map[string]any{"sessionId": "sess_a"}},
		{"session creation", "session/new", map[string]any{"cwd": "/tmp"}},
		{"session replacement", "session/new", map[string]any{"replaces": "sess_a", "name": "next"}},
		// A slash command is a root too: its handler runs effectful work, so it
		// is fenced by name after the browser handlers install it.
		{"command", acpwire.MethodCommand, map[string]any{"sessionId": "sess_a", "name": "status"}},
	}
}

// TestDrainWorkContinuations pins the work-ownership half of the drain (durable
// restart, plan 2 task 2): every root operation a process admits keeps its
// admission across the continuations it starts, so a drain stays blocked until
// the last of them crosses a safe boundary — including a detached command that
// outlives the turn that launched it. Work submitted on a closed gate is
// refused with the typed retryable code, and no caller-supplied session or
// parent field can mint membership.
func TestDrainWorkContinuations(t *testing.T) {
	h := drainTestHost(t, false)
	control := drainTestConn(t, h, false)
	viewer := drainTestConn(t, h, true)
	drainTestInitialize(t, control)
	drainTestInitialize(t, viewer)

	// The conversation the admitted work belongs to. Its command service is the
	// production one: every command is admitted through the conversation's end
	// gate, which is what a continuation registers itself with.
	state := session.New(config.Default(), t.TempDir(), time.Unix(100, 0), session.Persistence{SessionID: "sess_a"})
	command := newDrainWorkCommand()
	jobs := native.NewJobManager(context.Background(), command, t.TempDir(), 8, time.Hour, 1<<20)
	jobs.SetWorkAdmission(state.WorkAdmission())
	t.Cleanup(func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = jobs.Shutdown(shutdownCtx)
	})

	// A prompt admitted BEFORE the fence, on a connection of its own, is the root
	// the drain has to let finish.
	root, err := h.drain.admit("a turn", "sess_a")
	if err != nil {
		t.Fatalf("admit a turn before the fence: %v", err)
	}
	// The turn's registration adopts the admission, exactly as the runtime's
	// BeginWork does with the reservation the transport carried on the context.
	workCtx := session.WithWorkReservation(context.Background(), root)
	if err := state.BeginRootWorkCancelable(session.WorkReservationFromContext(workCtx), nil); err != nil {
		t.Fatalf("register the admitted turn: %v", err)
	}
	// A subagent and a detached command are the turn's continuations: they are
	// registered while the turn holds its admission, and each holds one of its
	// own, so finishing the turn does not release them.
	childID, err := state.EnterSubagentWork()
	if err != nil {
		t.Fatalf("register a subagent: %v", err)
	}
	detached, err := jobs.Launch(context.Background(), native.LaunchSpec{
		Command:  "sleep 60",
		Dir:      t.TempDir(),
		Detached: true,
		Runner:   command,
		Origin:   native.CommandOrigin{ConversationID: "sess_a"},
	})
	if err != nil {
		t.Fatalf("launch a detached command: %v", err)
	}
	admitted := state.WorkMembership()
	if len(admitted.Items) != 3 {
		t.Fatalf("work membership = %+v, want the turn, its subagent and its command", admitted.Items)
	}

	// The fence goes in. Everything admitted above is in the drain's membership;
	// nothing submitted after it is admitted at all.
	drainID := "drain-work"
	if installed := callDrainInstall(t, control, drainID); len(installed.Members) < 3 {
		t.Fatalf("drain_install reported %+v, want the three admitted operations", installed)
	}
	for _, root := range workGateRoots() {
		if err := viewer.Call(context.Background(), root.method, root.params, nil); !drainRefusal(err) {
			t.Fatalf("a %s submitted on a closed gate = %v, want the typed daemon_draining refusal", root.name, err)
		}
	}

	// A viewer cannot mint membership by naming a session or a parent: the
	// identity is the owner's, so a forged field changes nothing.
	forged := drainTestPrompt("sess_a")
	forged["parentId"] = "work-parent-1"
	forged["reservation"] = drainID
	if err := viewer.Call(context.Background(), acpwire.MethodPrompt, forged, nil); !drainRefusal(err) {
		t.Fatalf("a prompt with forged session/parent fields = %v, want the typed refusal", err)
	}

	// Answers and steering are operations on existing work, so they stay
	// available: the drain must let an admitted turn be answered and steered.
	for _, request := range []struct {
		name   string
		method string
		params map[string]any
	}{
		{"a permission response", acpwire.MethodAnswerApproval, map[string]any{"sessionId": "sess_a", "requestId": "r1", "decision": "allow"}},
		{"steering", acpwire.MethodSteer, map[string]any{"sessionId": "sess_a", "text": "also fix the lint"}},
	} {
		if err := viewer.Call(context.Background(), request.method, request.params, nil); drainRefusal(err) {
			t.Fatalf("%s during the drain = %v, want it still available", request.name, err)
		}
	}

	// The turn finishes while the command runs: PAUSE here. The turn's own
	// admission is released, but the process must stay blocked on the command the
	// turn left running until its exit is recorded.
	state.EndWork()
	paused := callDrainState(t, control)
	if paused.Empty || paused.Gate != acpwire.DrainGateDraining {
		t.Fatalf("drain_state after the turn finished = %+v, want the drain still blocked", paused)
	}
	if !drainStateNames(paused, "a command in sess_a") {
		t.Fatalf("drain_state blockers after the turn finished = %v, want the detached command", paused.Blockers)
	}
	if drainStateNames(paused, "a turn in sess_a") {
		t.Fatalf("drain_state blockers = %v, want the finished turn released", paused.Blockers)
	}

	// The subagent's exit releases its own admission and nothing else.
	state.ExitSubagentWork(childID)
	if blocked := callDrainState(t, control); !drainStateNames(blocked, "a command in sess_a") {
		t.Fatalf("drain_state after the subagent exited = %v, want the command still blocking", blocked.Blockers)
	}

	// Only now does the command exit. The lease is released after the completion
	// has been reported, so the drain's final acknowledgement follows the exit
	// being recorded.
	close(command.released)
	waitCtx, waitCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer waitCancel()
	if _, err := jobs.Wait(waitCtx, detached.ID); err != nil {
		t.Fatalf("wait for the detached command: %v", err)
	}
	final := waitForDrainEmpty(t, h, control)
	if final.DrainID != drainID {
		t.Fatalf("drain_state DrainID = %q after the last continuation finished, want %q still installed", final.DrainID, drainID)
	}

	// The gate stays closed: a submission after the final acknowledgement is
	// still refused until the drain is withdrawn.
	if err := viewer.Call(context.Background(), acpwire.MethodPrompt, drainTestPrompt("sess_a"), nil); !drainRefusal(err) {
		t.Fatalf("a prompt after the final acknowledgement = %v, want the typed refusal", err)
	}
	thawed := callDrainThaw(t, control, drainID)
	if !thawed.Thawed || thawed.State.Gate != acpwire.DrainGateOpen {
		t.Fatalf("daemon/drain_thaw answered %+v, want the gate open", thawed)
	}
}

// drainStateNames reports whether the drain's blockers name want.
func drainStateNames(state acpwire.DrainState, want string) bool {
	for _, blocker := range state.Blockers {
		if strings.Contains(blocker, want) {
			return true
		}
	}
	return false
}

// waitForDrainEmpty polls the gate until it reports its final-empty
// acknowledgement, or fails the test. The acknowledgement is the process's own
// statement that every admitted operation crossed a safe boundary, so it can
// only appear once the last continuation's exit is recorded.
func waitForDrainEmpty(t *testing.T, h *agentHost, control *rpc.Conn) acpwire.DrainState {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		state := callDrainState(t, control)
		if state.Empty {
			return state
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("the drain never reported its final-empty acknowledgement: %+v", h.drain.state())
	return acpwire.DrainState{}
}

// TestDrainRefusalKeepsTheDraft is the pipe-client regression for the normal
// submit path: a submission on a closed gate is answered with the typed,
// retryable daemon_draining error, so the client keeps the user's text instead of
// losing it to an opaque failure — and after the drain is withdrawn the same text
// submits unchanged.
func TestDrainRefusalKeepsTheDraft(t *testing.T) {
	h := drainTestHost(t, false)
	control := drainTestConn(t, h, false)
	client := drainTestConn(t, h, true)
	drainTestInitialize(t, control)
	drainTestInitialize(t, client)

	const draft = "fix the failing build"
	prompt := map[string]any{
		"sessionId": "sess_a",
		"prompt":    []map[string]any{{"type": "text", "text": draft}},
	}

	callDrainInstall(t, control, "drain-draft")
	err := client.Call(context.Background(), acpwire.MethodPrompt, prompt, nil)
	var wired *acpwire.Error
	if !errors.As(err, &wired) || wired.Code != acpwire.CodeDraining {
		t.Fatalf("a submission on a closed gate = %v, want the typed daemon_draining error", err)
	}
	var refusal acpwire.DrainRefusal
	if err := json.Unmarshal(wired.Data, &refusal); err != nil {
		t.Fatalf("decode the refusal's data: %v", err)
	}
	if !refusal.Retryable {
		t.Fatalf("the refusal = %+v, want it marked retryable so the client keeps the draft", refusal)
	}
	if refusal.DrainID != "drain-draft" {
		t.Fatalf("the refusal names drain %q, want %q", refusal.DrainID, "drain-draft")
	}

	callDrainThaw(t, control, "drain-draft")
	if err := client.Call(context.Background(), acpwire.MethodPrompt, prompt, nil); drainRefusal(err) {
		t.Fatalf("the same draft resubmitted after the thaw = %v, want ordinary admission", err)
	}
}

// rpcConn is an alias so the test's helper interface stays readable.
type rpcConn = struct{}

var _ = fmt.Sprintf
