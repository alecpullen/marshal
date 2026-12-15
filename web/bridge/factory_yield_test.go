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

// indexOf is the first position of method in methods, or -1.
func indexOf(methods []string, method string) int {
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
	fx.tr.results = map[string]json.RawMessage{
		"session/hold":     json.RawMessage(`{"held":true}`),
		"session/end_work": json.RawMessage(`{"items":[]}`),
		"session/turn":     json.RawMessage(`{"running":{"turnId":"turn-1"}}`),
	}
	fx.tr.onRequest = func(method string) error {
		if method != "session/turn" {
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
	hold, cancel := indexOf(methods, "session/hold"), indexOf(methods, "session/cancel")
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
	if indexOf(methods, "session/cancel") >= 0 {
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
	if methods := fx.methods(); indexOf(methods, "session/hold") >= 0 {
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
	if methods := fx.methods(); indexOf(methods, "session/hold") >= 0 {
		t.Fatalf("methods = %v, want nothing held for a foreign session", methods)
	}
}
