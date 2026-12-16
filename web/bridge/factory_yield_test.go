package bridge

// The restart drain's yield on the Factory side (fast restart 5, R5).
//
// Only a dispatched worker turn yields: an implement or review effect that a
// dispatch recorded a TurnID for. The journal records the request before the
// hold is sent, a turn that then ends `cancelled` is recorded as `yielded`
// rather than a failure, and the same step resumes in the same round. An
// interactive turn, and a `cancelled` ending nobody asked for, still fail.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// markYield records the operator's yield request on effectID, the write the
// driver makes before it sends session/hold.
func (f *turnFixture) markYield(t *testing.T, effectID string) FactoryItem {
	t.Helper()
	current, err := f.store.Get(f.item.ID)
	if err != nil {
		t.Fatalf("read the item: %v", err)
	}
	item, err := f.store.Update(f.item.ID, "yield-request", current.Version, json.RawMessage(`{}`), func(dst *FactoryItem) error {
		for n := len(dst.Effects) - 1; n >= 0; n-- {
			if dst.Effects[n].ID == effectID {
				dst.Effects[n].YieldRequested = true
				return nil
			}
		}
		return ErrFactoryConflict
	}, time.Now())
	if err != nil {
		t.Fatalf("record the yield on %s: %v", effectID, err)
	}
	return item
}

// factoryTestApproval is one valid approval carrying the item's own draft
// configuration, which is what the journal validates against.
func factoryTestApproval(dst *FactoryItem) FactoryApproval {
	a := FactoryApproval{Revision: uint64(len(dst.Approvals)) + 1, Plan: "plan", Spec: "spec", Config: dst.Draft.Config}
	a.PlanHash = factoryApprovalHash(a.Plan, a.Spec, a.EditSnapshot)
	return a
}

// seedApproval puts an approval on the stored item, so a worker prompt can be
// built from it.
func (f *turnFixture) seedApproval(t *testing.T) {
	t.Helper()
	current, err := f.store.Get(f.item.ID)
	if err != nil {
		t.Fatalf("read the item: %v", err)
	}
	item, err := f.store.Update(f.item.ID, "seed-approval", current.Version, json.RawMessage(`{}`), func(dst *FactoryItem) error {
		dst.Approvals = []FactoryApproval{factoryTestApproval(dst)}
		return nil
	}, time.Now())
	if err != nil {
		t.Fatalf("seed the approval: %v", err)
	}
	f.item = item
}

// settleYielded records a yield the way finishEffect does, under the
// controller's lock.
func (f *turnFixture) settleYielded(e FactoryEffect) error {
	f.ctrl.mu.Lock()
	defer f.ctrl.mu.Unlock()
	item, err := f.store.Get(f.item.ID)
	if err != nil {
		return err
	}
	return f.ctrl.settleYielded(item, e)
}

// methods is every request the fixture's transport saw, in order.
func (f *turnFixture) methods() []string {
	f.tr.mu.Lock()
	defer f.tr.mu.Unlock()
	out := make([]string, 0, len(f.tr.seen))
	for _, fr := range f.tr.seen {
		out = append(out, fr.method)
	}
	return out
}

// methodIndex is the first position of method in methods, or -1.
func methodIndex(methods []string, method string) int {
	for i, m := range methods {
		if m == method {
			return i
		}
	}
	return -1
}

// cancelledTurn scripts a worker turn the yield ends: the prompt answers
// `cancelled`, and session/turn names the turn the prompt started.
func (f *turnFixture) cancelledTurn(t *testing.T) {
	t.Helper()
	f.tr.stackResult = turnStack(t, "turn-0", "the previous turn")
	f.tr.results = map[string]json.RawMessage{
		"session/prompt":   json.RawMessage(`{"stopReason":"cancelled"}`),
		"session/end_work": json.RawMessage(`{"items":[]}`),
		"session/turn":     json.RawMessage(`{"running":{"turnId":"turn-1"}}`),
	}
}

// TestYieldedImplementContinuesInTheSameRound: an implement turn the operator
// paused is recorded as `yielded`, not completed and not failed; its round and
// the work in its checkout stay; and the worker is parked to resume the same
// step.
func TestYieldedImplementContinuesInTheSameRound(t *testing.T) {
	fx := newTurnFixture(t, "yielded-implement")
	fx.seedApproval(t)
	item := fx.markYield(t, "op1")
	fx.cancelledTurn(t)

	_, err := fx.workers().Execute(context.Background(), item, fx.effect())
	if !errors.Is(err, ErrFactoryYielded) {
		t.Fatalf("Execute = %v, want ErrFactoryYielded for a request the journal holds", err)
	}
	if err := fx.settleYielded(fx.effect()); err != nil {
		t.Fatalf("settleYielded: %v", err)
	}

	saved, err := fx.store.Get(fx.item.ID)
	if err != nil {
		t.Fatal(err)
	}
	var yielded, park *FactoryEffect
	for n := range saved.Effects {
		switch saved.Effects[n].Status {
		case "yielded":
			yielded = &saved.Effects[n]
		}
		if saved.Effects[n].Kind == "park" {
			park = &saved.Effects[n]
		}
	}
	if yielded == nil || yielded.ID != "op1" {
		t.Fatalf("effects = %+v, want op1 yielded", saved.Effects)
	}
	if park == nil || park.Status != "completed" || park.ResumeTo != "implement" {
		t.Fatalf("park = %+v, want a completed park that resumes implement", park)
	}
	if saved.Decision != nil {
		t.Fatalf("decision = %+v, want none: a yield is not a failure to decide", saved.Decision)
	}
	if len(saved.Rounds) != 1 || saved.Rounds[0].Number != 1 {
		t.Fatalf("rounds = %+v, want the same round kept", saved.Rounds)
	}
	if len(saved.Workers) != 1 || !saved.Workers[0].Parked {
		t.Fatalf("workers = %+v, want the implementer parked to resume", saved.Workers)
	}
	if got := yielded.Outcome; got == nil || got.StopReason != "cancelled" {
		t.Fatalf("outcome = %+v, want the cancelled ending recorded as a yield", got)
	}
}

// TestYieldedReviewContinuesInTheSameRound is the review half: the reviewer is
// parked and the same review resumes, so a restart never spends the round.
func TestYieldedReviewContinuesInTheSameRound(t *testing.T) {
	fx := newTurnFixture(t, "yielded-review")
	reviewer := FactoryWorker{AgentID: "agent-r", SessionID: "r1", Role: "reviewer", SpawnEffectID: "spawn-r", ApprovalRevision: 1}
	current, err := fx.store.Get(fx.item.ID)
	if err != nil {
		t.Fatal(err)
	}
	item, err := fx.store.Update(fx.item.ID, "seed-review", current.Version, json.RawMessage(`{}`), func(dst *FactoryItem) error {
		dst.Approvals = []FactoryApproval{factoryTestApproval(dst)}
		dst.State = "reviewing"
		dst.Workers = []FactoryWorker{reviewer}
		dst.Effects = []FactoryEffect{{
			ID: "op2", Kind: "review", Status: "dispatched", WorkerRole: "reviewer",
			Round: 1, ApprovalRevision: 1, Worker: &reviewer, TurnID: "turn-7",
		}}
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	effect := item.Effects[len(item.Effects)-1]
	if err := fx.settleYielded(effect); err != nil {
		t.Fatalf("settleYielded: %v", err)
	}

	saved, err := fx.store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	park := saved.Effects[len(saved.Effects)-1]
	if park.Kind != "park" || park.ResumeTo != "review" {
		t.Fatalf("park = %+v, want a park that resumes review", park)
	}
	if len(saved.Rounds) != 1 {
		t.Fatalf("rounds = %+v, want the round kept", saved.Rounds)
	}
	if saved.Decision != nil {
		t.Fatalf("decision = %+v, want none", saved.Decision)
	}
}

// TestYieldWaitsForTheRunningToolCall: the yield holds the session, waits until
// session/turn reports the turn held, and only then ends it — so no tool call is
// cut short.
func TestYieldWaitsForTheRunningToolCall(t *testing.T) {
	fx := newTurnFixture(t, "yield-waits")
	effect := fx.collectEffect(t, "turn-1")

	var turns atomic.Int32
	var cancelled atomic.Bool
	fx.tr.results = map[string]json.RawMessage{
		"session/hold":     json.RawMessage(`{"held":true}`),
		"session/end_work": json.RawMessage(`{"items":[]}`),
		"session/turn":     json.RawMessage(`{"running":{"turnId":"turn-1"}}`),
	}
	fx.tr.onRequest = func(method string) error {
		if method == "session/cancel" {
			// The turn is over once its cancel has been processed, which is
			// what the yield's release waits for.
			cancelled.Store(true)
			fx.tr.mu.Lock()
			fx.tr.results["session/turn"] = json.RawMessage(`{"last":{"turnId":"turn-1","stopReason":"cancelled"}}`)
			fx.tr.mu.Unlock()
			return nil
		}
		if method != "session/turn" || cancelled.Load() {
			return nil
		}
		// The turn is between calls only once it reports itself held; before
		// that it is still running the call it was in.
		if turns.Add(1) >= 3 {
			fx.tr.mu.Lock()
			fx.tr.results["session/turn"] = json.RawMessage(`{"running":{"turnId":"turn-1","held":true}}`)
			fx.tr.mu.Unlock()
		}
		return nil
	}

	if err := fx.workers().yieldTurn(context.Background(), fx.item, effect); err != nil {
		t.Fatalf("yieldTurn: %v", err)
	}
	methods := fx.methods()
	hold, cancel := methodIndex(methods, "session/hold"), methodIndex(methods, "session/cancel")
	if hold < 0 || cancel < 0 {
		t.Fatalf("methods = %v, want a hold and a cancel", methods)
	}
	if hold > cancel {
		t.Fatalf("methods = %v, want the hold before the cancel", methods)
	}
	reads := 0
	for _, m := range methods[hold:cancel] {
		if m == "session/turn" {
			reads++
		}
	}
	if reads < 3 {
		t.Fatalf("methods = %v, want the turn read until it reports itself held before the cancel", methods)
	}

	saved, err := fx.store.Get(fx.item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if last := saved.Effects[len(saved.Effects)-1]; !last.YieldRequested {
		t.Fatalf("effect = %+v, want the request recorded before the hold", last)
	}
}

// TestYieldLeavesATurnThatNeverReachesTheBoundaryRunning: a turn that does not
// report itself held is released and left running, so a drain waits for it as it
// always did rather than cutting a call short.
func TestYieldLeavesATurnThatNeverReachesTheBoundaryRunning(t *testing.T) {
	fx := newTurnFixture(t, "yield-timeout")
	effect := fx.collectEffect(t, "turn-1")
	fx.tr.results = map[string]json.RawMessage{
		"session/hold":     json.RawMessage(`{"held":true}`),
		"session/end_work": json.RawMessage(`{"items":[]}`),
		"session/turn":     json.RawMessage(`{"running":{"turnId":"turn-1"}}`),
	}
	oldTimeout, oldPoll := factoryYieldHeldTimeout, factoryYieldHeldPoll
	factoryYieldHeldTimeout, factoryYieldHeldPoll = 50*time.Millisecond, 5*time.Millisecond
	t.Cleanup(func() { factoryYieldHeldTimeout, factoryYieldHeldPoll = oldTimeout, oldPoll })

	if err := fx.workers().yieldTurn(context.Background(), fx.item, effect); err == nil {
		t.Fatal("yieldTurn = nil, want a turn that never reached a boundary left running")
	}
	methods := fx.methods()
	if methodIndex(methods, "session/cancel") >= 0 {
		t.Fatalf("methods = %v, want no cancel of a turn that never reached a safe point", methods)
	}
	// The hold it did take is released, so the turn keeps running.
	var released bool
	fx.tr.mu.Lock()
	for _, fr := range fx.tr.seen {
		if fr.method == "session/hold" && fr.params == `{"on":false,"sessionId":"s1"}` {
			released = true
		}
	}
	fx.tr.mu.Unlock()
	if !released {
		t.Fatalf("methods = %v, want the hold released", methods)
	}
}

// TestCancelWithoutYieldStillFails: a turn that ends `cancelled` with no request
// recorded still fails its step, exactly as before this existed.
func TestCancelWithoutYieldStillFails(t *testing.T) {
	fx := newTurnFixture(t, "cancel-fails")
	fx.seedApproval(t)
	fx.cancelledTurn(t)

	_, err := fx.workers().Execute(context.Background(), fx.item, fx.effect())
	if !errors.Is(err, ErrFactoryWorkerFailed) {
		t.Fatalf("Execute = %v, want ErrFactoryWorkerFailed without a yield request", err)
	}
	if errors.Is(err, ErrFactoryYielded) {
		t.Fatal("a cancelled turn nobody asked to pause was read as a yield")
	}
}

// TestInteractiveTurnIsNotYielded: only a Factory worker turn with a recorded
// turn yields. An effect that names no turn — an interactive session is not a
// factory effect at all — is refused before anything is held.
func TestInteractiveTurnIsNotYielded(t *testing.T) {
	fx := newTurnFixture(t, "interactive-not-yielded")
	effect := fx.effect()
	effect.TurnID = ""

	if err := fx.workers().yieldTurn(context.Background(), fx.item, effect); err == nil {
		t.Fatal("yieldTurn = nil, want a refusal for an effect that names no turn")
	}
	if methods := fx.methods(); methodIndex(methods, "session/hold") >= 0 {
		t.Fatalf("methods = %v, want nothing held for a turn that is not a worker turn", methods)
	}

	// A session that is not this item's worker is refused by the ownership
	// check, so a person's own turn is never reached.
	foreign := FactoryWorker{AgentID: "someone-else", SessionID: "x1", Role: "implementer", SpawnEffectID: "spawn"}
	withTurn := fx.effect()
	withTurn.Worker = &foreign
	withTurn.TurnID = "turn-5"
	if err := fx.workers().yieldTurn(context.Background(), fx.item, withTurn); err == nil {
		t.Fatal("yieldTurn = nil, want a refusal for a worker this item does not own")
	}
	if methods := fx.methods(); methodIndex(methods, "session/hold") >= 0 {
		t.Fatalf("methods = %v, want nothing held for a foreign session", methods)
	}
}

// yieldFrames is a snapshot of the frames the fixture's transport saw, in order.
func (f *turnFixture) yieldFrames() []capturedFrame {
	f.tr.mu.Lock()
	defer f.tr.mu.Unlock()
	return append([]capturedFrame(nil), f.tr.seen...)
}

// holdFrames finds the first hold-on, hold-off and cancel in frames, as indexes,
// or -1 for one that was never sent.
func holdFrames(frames []capturedFrame) (on, off, cancel int) {
	on, off, cancel = -1, -1, -1
	for n, fr := range frames {
		switch {
		case fr.method == "session/cancel":
			if cancel < 0 {
				cancel = n
			}
		case fr.method != "session/hold":
		case strings.Contains(fr.params, `"on":false`):
			if off < 0 {
				off = n
			}
		default:
			if on < 0 {
				on = n
			}
		}
	}
	return on, off, cancel
}

// TestYieldReleasesTheHoldAfterTheCancel: the hold a yield takes is released once
// the turn it ended has ended.
//
// A hold is per-session state on the agent, and the resumed step prompts that
// same live session — an agent process survives the daemon's re-exec and a
// worker session is reused across steps. A hold left set makes the resumed turn
// admit and then block at its first checkpoint forever, spending no round and
// making none (fast restart 5, R5 decisions 3 and 4).
func TestYieldReleasesTheHoldAfterTheCancel(t *testing.T) {
	fx := newTurnFixture(t, "yield-releases-hold")
	effect := fx.collectEffect(t, "turn-1")
	fx.tr.results = map[string]json.RawMessage{
		"session/hold":     json.RawMessage(`{"held":true}`),
		"session/end_work": json.RawMessage(`{"items":[]}`),
		"session/turn":     json.RawMessage(`{"running":{"turnId":"turn-1","held":true}}`),
	}
	fx.tr.onRequest = func(method string) error {
		if method == "session/cancel" {
			// The turn is over once its cancel has been processed.
			fx.tr.mu.Lock()
			fx.tr.results["session/turn"] = json.RawMessage(`{"last":{"turnId":"turn-1","stopReason":"cancelled"}}`)
			fx.tr.mu.Unlock()
		}
		return nil
	}

	if err := fx.workers().yieldTurn(context.Background(), fx.item, effect); err != nil {
		t.Fatalf("yieldTurn: %v", err)
	}
	frames := fx.yieldFrames()
	on, off, cancel := holdFrames(frames)
	if on < 0 || cancel < 0 {
		t.Fatalf("frames = %v, want a hold and a cancel", frames)
	}
	if off < 0 {
		t.Fatalf("frames = %v, want the hold released: a held session wedges the resumed turn", frames)
	}
	if off < cancel {
		t.Fatalf("frames = %v, want the release after the cancel", frames)
	}
}

// TestYieldReleasesTheHoldWhenNothingIsRunning: the turn can end in the window
// between the request being recorded and the first read. Nothing is then
// cancelled, but the hold that was already sent is released all the same — an
// idle session left held stalls the worker's next effect.
func TestYieldReleasesTheHoldWhenNothingIsRunning(t *testing.T) {
	fx := newTurnFixture(t, "yield-hold-idle")
	effect := fx.collectEffect(t, "turn-1")
	fx.tr.results = map[string]json.RawMessage{
		"session/hold":     json.RawMessage(`{"held":true}`),
		"session/end_work": json.RawMessage(`{"items":[]}`),
		"session/turn":     json.RawMessage(`{"last":{"turnId":"turn-1","stopReason":"end_turn"}}`),
	}

	if err := fx.workers().yieldTurn(context.Background(), fx.item, effect); err != nil {
		t.Fatalf("yieldTurn: %v", err)
	}
	frames := fx.yieldFrames()
	on, off, cancel := holdFrames(frames)
	if on < 0 {
		t.Fatalf("frames = %v, want the hold that was sent", frames)
	}
	if cancel >= 0 {
		t.Fatalf("frames = %v, want no cancel of a turn that is not running", frames)
	}
	if off < 0 {
		t.Fatalf("frames = %v, want the hold released onto an idle session", frames)
	}
}

// TestYieldSkipsADelegatedTurnWaitingOnChildren: an effect whose parent turn has
// ended and whose work is on the worker's child sessions has no turn in the
// worker's own session to pause. Marking and holding it would stall the
// continuation that follows, so it is left to its children.
func TestYieldSkipsADelegatedTurnWaitingOnChildren(t *testing.T) {
	fx := newTurnFixture(t, "yield-skips-delegated")
	current, err := fx.store.Get(fx.item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fx.store.Update(fx.item.ID, "delegated", current.Version, json.RawMessage(`{}`), func(dst *FactoryItem) error {
		e := &dst.Effects[len(dst.Effects)-1]
		e.TurnID = "turn-1"
		e.Delegated = &FactoryDelegatedTurn{
			EffectID: e.ID, WorkerID: fx.worker.AgentID, SessionID: fx.worker.SessionID,
			ParentTurnID: "turn-1", ChildIDs: []int64{7}, State: factoryDelegatedWaiting,
		}
		return nil
	}, time.Now()); err != nil {
		t.Fatalf("seed a delegated turn: %v", err)
	}

	fx.fleet.yieldFactoryTurns(context.Background())
	if methods := fx.methods(); methodIndex(methods, "session/hold") >= 0 {
		t.Fatalf("methods = %v, want nothing held: the work is on the child sessions", methods)
	}
	saved, err := fx.store.Get(fx.item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if last := saved.Effects[len(saved.Effects)-1]; last.YieldRequested {
		t.Fatalf("effect = %+v, want no yield request recorded for a delegated turn", last)
	}
}

// TestYieldedContinuationIsAYield: a delegated continuation is a dispatched
// worker turn like any other, so a cancel the journal asked for settles it as a
// yield — not as a failed step for a person to decide.
func TestYieldedContinuationIsAYield(t *testing.T) {
	fx := newTurnFixture(t, "yielded-continuation")
	worker := fx.worker
	d := &FactoryDelegatedTurn{
		EffectID: "op1", WorkerID: worker.AgentID, SessionID: worker.SessionID,
		ParentTurnID: "turn:1", ContinuationID: "cont-1", State: factoryDelegatedDispatched,
	}
	fx.item.Approvals = []FactoryApproval{{Plan: "plan", Spec: "spec"}}
	fx.liveTurn(t,
		synthTurnStack(t, "turn:1", "do the work", nil, ""),
		synthTurnStack(t, "turn:2", "Continuation ID: cont-1", nil, ""))
	// liveTurn replaces the scripted results, so these are set after it: the
	// children are proven settled, so the continuation is really sent.
	fx.tr.results["session/status"] = delegatedStatus(t, true)
	fx.tr.results["session/prompt"] = json.RawMessage(`{"stopReason":"cancelled"}`)

	effect := fx.effect()
	effect.Delegated = d
	effect.TurnID = "turn:1"
	fx.markYield(t, effect.ID)

	if _, err := fx.workers().Continue(context.Background(), fx.item, effect); !errors.Is(err, ErrFactoryYielded) {
		t.Fatalf("Continue = %v, want ErrFactoryYielded for a continuation the operator paused", err)
	}
	if err := fx.settleYielded(effect); err != nil {
		t.Fatalf("settleYielded: %v", err)
	}
	saved, err := fx.store.Get(fx.item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Decision != nil {
		t.Fatalf("decision = %+v, want none: a yielded continuation is not a failure", saved.Decision)
	}
	var yielded, park *FactoryEffect
	for n := range saved.Effects {
		switch {
		case saved.Effects[n].Status == "yielded":
			yielded = &saved.Effects[n]
		case saved.Effects[n].Kind == "park":
			park = &saved.Effects[n]
		}
	}
	if yielded == nil || yielded.ID != "op1" {
		t.Fatalf("effects = %+v, want op1 yielded", saved.Effects)
	}
	if park == nil || park.ResumeTo != "implement" {
		t.Fatalf("park = %+v, want a park that resumes implement", park)
	}
}

// TestYieldResumesWithTheCarryOnNote: the journal a yield leaves is
// [yielded, park, resume, step], so the resume — not the park — is the effect
// immediately before the step. The step is recognised across that chain, fresh
// resume included, and the prompt it is sent carries the carry-on note.
func TestYieldResumesWithTheCarryOnNote(t *testing.T) {
	worker := FactoryWorker{AgentID: "agent-1", SessionID: "s1", Role: "implementer"}
	item := FactoryItem{
		Approvals: []FactoryApproval{{Revision: 1, Plan: "plan", Spec: "spec"}},
		Effects: []FactoryEffect{
			{ID: "op1", Kind: "implement", Status: "yielded", WorkerRole: "implementer", Round: 1, Worker: &worker},
			{ID: "park1", Kind: "park", Status: "completed", WorkerRole: "implementer", Round: 1, ResumeTo: "implement", Worker: &worker},
			{ID: "resume1", Kind: "resume", Status: "completed", WorkerRole: "implementer", Worker: &worker},
			{ID: "op2", Kind: "implement", Status: "dispatched", WorkerRole: "implementer", Round: 1, Worker: &worker},
		},
	}
	step := item.Effects[3]
	if !factoryResumedFromYield(item, step) {
		t.Fatal("the step after a yield's park and resume was not recognised as a continuation of it")
	}
	prompt, err := buildFactoryPrompt(item, step, nil, nil, factoryResumedFromYield(item, step), "")
	if err != nil {
		t.Fatalf("buildFactoryPrompt: %v", err)
	}
	if !strings.Contains(prompt, "paused for a daemon update") {
		t.Fatalf("prompt does not tell the session to carry on:\n%s", prompt)
	}

	// A fresh resume runs in a new session, which has no memory of the paused
	// turn: the note matters most there, so the chain is accepted across it.
	fresh := item
	fresh.Effects = append([]FactoryEffect(nil), item.Effects...)
	freshWorker := FactoryWorker{AgentID: "agent-2", SessionID: "s2", Role: "implementer"}
	fresh.Effects[3].Worker = &freshWorker
	if !factoryResumedFromYield(fresh, fresh.Effects[3]) {
		t.Fatal("a fresh resume lost the carry-on note: its new session is the one that needs it")
	}

	// An ordinary wait's park has no yielded step behind it, so it is not a
	// yield and gets the ordinary prompt.
	ordinary := item
	ordinary.Effects = append([]FactoryEffect(nil), item.Effects...)
	ordinary.Effects[0].Status = "completed"
	if factoryResumedFromYield(ordinary, ordinary.Effects[3]) {
		t.Fatal("an ordinary park and resume was read as a yield")
	}
}
