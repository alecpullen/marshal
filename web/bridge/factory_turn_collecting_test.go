package bridge

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// collectedReport is a finished implementer turn's final message: the report the
// collection completes the step with, fenced as the parser reads it.
const collectedReport = "```json\n" +
	`{"operationId":"op1","outcome":"complete","summary":"implemented the change","narration":{"issue":"the issue","approach":"the approach"}}` +
	"\n```"

// restartingTurnFixture is a journal a restart left with a live worker's turn:
// the item stopped on a recovery decision, the implement effect uncertain, and
// the turn the journal named still running in the worker's session.
func restartingTurnFixture(t *testing.T, request string, turnLast json.RawMessage, stack json.RawMessage) (*turnFixture, *FactoryController) {
	t.Helper()
	fx := newTurnFixture(t, request)
	worker := fx.worker
	now := time.Date(2026, 12, 17, 13, 38, 0, 0, time.UTC)
	item, err := fx.store.Update(fx.item.ID, request+"-restart", fx.item.Version, json.RawMessage(`{"restart":true}`), func(dst *FactoryItem) error {
		dst.State = "needs_input"
		factoryDecision(dst, "recovery", "factory effect outcome uncertain: context canceled", now)
		dst.Effects = []FactoryEffect{{
			ID: "op1", Kind: "implement", Status: "uncertain", WorkerRole: "implementer",
			Round: 1, ApprovalRevision: 1, Worker: &worker,
			TurnID:  "turn-1",
			PreTurn: &FactoryPreTurn{OldFinalID: "final:turn-0", StackIndex: 1},
		}}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	fx.item = item
	fx.tr.results = map[string]json.RawMessage{
		"session/end_work": json.RawMessage(`{"items":[]}`),
		"session/turn":     turnLast,
	}
	fx.tr.stackResult = stack
	c := NewFactoryController(fx.store, NewFactoryEffects(fx.fleet), func() time.Time { return now })
	fx.fleet.SetFactoryController(c)
	return fx, c
}

// TestFactoryRestartCollectingALiveTurnCarriesNoPersonDecision proves a turn
// that kept running through a restart is collected without ever becoming the
// person's decision: the item reads as waiting on its worker with the reason
// the collection is in flight, it is not counted in Needs you, recover and stop
// worker are not offered, stop still is, and the turn's end completes the step.
func TestFactoryRestartCollectingALiveTurnCarriesNoPersonDecision(t *testing.T) {
	now := time.Date(2026, 12, 17, 13, 38, 0, 0, time.UTC)
	fx, c := restartingTurnFixture(t, "collect-live",
		json.RawMessage(`{"last":{"turnId":"turn-1","stopReason":"end_turn"}}`),
		turnStack(t, "turn-1", collectedReport))

	if err := c.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	saved, err := fx.store.Get(fx.item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Decision != nil {
		t.Fatalf("the restart left a person's decision on an item whose turn is being collected: %+v", saved.Decision)
	}
	if saved.State != "implementing" {
		t.Fatalf("state = %q, want %q: the step is running in the factory's hands, not the person's", saved.State, "implementing")
	}
	api := &factoryAPI{store: fx.store, controller: c, fleet: fx.fleet}
	st, err := api.Status(context.Background(), fx.item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if st.WaitingOn != contract.FactoryWaitingWorker {
		t.Fatalf("waitingOn = %q, want %q: the turn kept running and the factory is collecting it", st.WaitingOn, contract.FactoryWaitingWorker)
	}
	if st.WaitingReason != factoryTurnCollectingReason {
		t.Fatalf("waitingReason = %q, want %q", st.WaitingReason, factoryTurnCollectingReason)
	}
	for _, kind := range []string{"recover", "stop_worker"} {
		if hasAction(st.Actions, kind) {
			t.Fatalf("actions = %v, want no %q: no decision asks the person anything", st.Actions, kind)
		}
	}
	if !hasAction(st.Actions, "stop") {
		t.Fatalf("actions = %v, want stop offered", st.Actions)
	}
	if on, _ := c.factoryWaitingOn(saved, now); on != contract.FactoryWaitingWorker {
		t.Fatalf("the controller's own waitingOn = %q, want %q", on, contract.FactoryWaitingWorker)
	}

	got := waitForEffect(t, fx.store, fx.item.ID, func(e FactoryEffect) bool {
		return e.Status == "completed" || e.Status == "uncertain"
	})
	if got.Status != "completed" {
		after, _ := fx.store.Get(fx.item.ID)
		t.Fatalf("the collected turn's effect = %+v, want completed: decision=%+v history=%+v", got, after.Decision, after.History[len(after.History)-2:])
	}
	if got.Outcome == nil || got.Outcome.Report == nil || got.Outcome.Report.Outcome != "complete" {
		t.Fatalf("the collected outcome = %+v, want the report the turn wrote", got.Outcome)
	}
	final, err := fx.store.Get(fx.item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if final.Decision != nil {
		t.Fatalf("the collected turn raised a decision: %+v", final.Decision)
	}
}

// TestFactoryCollectionFailureReturnsToRecovery proves a collection the agent no
// longer names returns the item to a recovery decision with that reason, as an
// unreadable step always has.
func TestFactoryCollectionFailureReturnsToRecovery(t *testing.T) {
	now := time.Date(2026, 12, 17, 13, 38, 0, 0, time.UTC)
	fx, c := restartingTurnFixture(t, "collect-failed",
		json.RawMessage(`{"last":{"turnId":"turn-0","stopReason":"end_turn"}}`),
		turnStack(t, "turn-0", ""))

	if err := c.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := waitForItemDecision(t, fx.store, fx.item.ID)
	if got.Decision == nil || got.Decision.Kind != "recovery" {
		t.Fatalf("decision = %+v, want a recovery decision", got.Decision)
	}
	if !strings.Contains(got.Decision.Reason, "the recorded turn is no longer the session's") {
		t.Fatalf("decision reason = %q, want the collection's failure", got.Decision.Reason)
	}
	if last := got.Effects[len(got.Effects)-1]; last.Status != "uncertain" {
		t.Fatalf("effect = %+v, want uncertain", last)
	}
	if got.State != "needs_input" {
		t.Fatalf("state = %q, want %q: the person is asked again", got.State, "needs_input")
	}
	if on, _ := c.factoryWaitingOn(got, now); on != contract.FactoryWaitingPerson {
		t.Fatalf("waitingOn = %q, want %q", on, contract.FactoryWaitingPerson)
	}
}

// TestFactoryFailedCollectionIsNotCollectedAgain proves a collection that
// failed is not collected again on the next recovery pass: the item keeps its
// recovery decision and the failed reason, the effect stays uncertain, and no
// second turn_collecting history event is journalled.
func TestFactoryFailedCollectionIsNotCollectedAgain(t *testing.T) {
	fx, c := restartingTurnFixture(t, "collect-failed-again",
		json.RawMessage(`{"last":{"turnId":"turn-0","stopReason":"end_turn"}}`),
		turnStack(t, "turn-0", ""))

	if err := c.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := waitForItemDecision(t, fx.store, fx.item.ID)
	if got.Decision == nil || got.Decision.Kind != "recovery" {
		t.Fatalf("decision = %+v, want a recovery decision", got.Decision)
	}
	turnCollecting := func(i FactoryItem) int {
		n := 0
		for _, h := range i.History {
			if h.Kind == "turn_collecting" {
				n++
			}
		}
		return n
	}
	if n := turnCollecting(got); n != 1 {
		t.Fatalf("turn_collecting events = %d, want 1", n)
	}

	if err := c.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	after, err := fx.store.Get(fx.item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if n := turnCollecting(after); n != 1 {
		t.Fatalf("turn_collecting events after a second pass = %d, want 1: %+v", n, after.History)
	}
	if after.Decision == nil || after.Decision.Kind != "recovery" || !strings.Contains(after.Decision.Reason, "the recorded turn is no longer the session's") {
		t.Fatalf("decision after a second pass = %+v, want the collection's failure kept", after.Decision)
	}
	if last := after.Effects[len(after.Effects)-1]; last.Status != "uncertain" {
		t.Fatalf("effect after a second pass = %+v, want uncertain", last)
	}
}

// TestFactoryCollectionWithNoRuntimeReturnsToRecovery proves a turn whose
// worker's runtime is gone is not collected at all: the item keeps its recovery
// decision and asks the person, as it did before the collection existed.
func TestFactoryCollectionWithNoRuntimeReturnsToRecovery(t *testing.T) {
	now := time.Date(2026, 12, 17, 13, 38, 0, 0, time.UTC)
	fx, c := restartingTurnFixture(t, "collect-gone",
		json.RawMessage(`{"last":{"turnId":"turn-1","stopReason":"end_turn"}}`),
		turnStack(t, "turn-1", collectedReport))
	fx.fleet.mu.Lock()
	delete(fx.fleet.runtimes, fx.worker.AgentID)
	fx.fleet.mu.Unlock()

	if err := c.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, err := fx.store.Get(fx.item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision == nil || got.Decision.Kind != "recovery" {
		t.Fatalf("decision = %+v, want the recovery decision kept", got.Decision)
	}
	if !strings.Contains(got.Decision.Reason, "implement outcome or worker ownership unconfirmed") {
		t.Fatalf("decision reason = %q, want the recovery decision as it was", got.Decision.Reason)
	}
	if last := got.Effects[len(got.Effects)-1]; last.Status != "uncertain" {
		t.Fatalf("effect = %+v, want uncertain", last)
	}
	if on, _ := c.factoryWaitingOn(got, now); on != contract.FactoryWaitingPerson {
		t.Fatalf("waitingOn = %q, want %q", on, contract.FactoryWaitingPerson)
	}
}

// TestFactoryStatusNamesTheRunningImplementer proves the status names the
// worker the current step runs on: a parked reviewer listed after the running
// implementer is not the status's worker.
func TestFactoryStatusNamesTheRunningImplementer(t *testing.T) {
	f := &Fleet{}
	impl := FactoryWorker{AgentID: "impl", SessionID: "s1", Role: "implementer"}
	rev := FactoryWorker{AgentID: "rev", SessionID: "s2", Role: "reviewer", Parked: true}
	item := FactoryItem{
		Workers: []FactoryWorker{impl, rev},
		Effects: []FactoryEffect{{ID: "op1", Kind: "implement", Status: "dispatched", WorkerRole: "implementer", Worker: &impl}},
	}

	worker, _, _, _ := f.factoryWorkerFacts(context.Background(), item)
	if worker == nil || worker.AgentID != "impl" || worker.Role != "implementer" {
		t.Fatalf("worker = %+v, want the running implementer, not the parked reviewer", worker)
	}
	item.Effects[0].Status = "uncertain"
	worker, _, _, _ = f.factoryWorkerFacts(context.Background(), item)
	if worker == nil || worker.AgentID != "impl" {
		t.Fatalf("worker = %+v, want the implementer of the uncertain step", worker)
	}
	item.Effects[0].Status = "completed"
	worker, _, _, _ = f.factoryWorkerFacts(context.Background(), item)
	if worker == nil || worker.AgentID != "rev" || worker.State != factoryWorkerParked {
		t.Fatalf("worker = %+v, want the last listed worker when no step is in flight", worker)
	}
}

func hasAction(actions []string, want string) bool {
	for _, kind := range actions {
		if kind == want {
			return true
		}
	}
	return false
}

// waitForEffect polls the journal until the newest effect matches want, or the
// test's five-second deadline passes.
func waitForEffect(t *testing.T, s *FactoryStore, itemID string, want func(FactoryEffect) bool) FactoryEffect {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		item, err := s.Get(itemID)
		if err == nil && len(item.Effects) > 0 {
			if e := item.Effects[len(item.Effects)-1]; want(e) {
				return e
			}
		}
		if !time.Now().Before(deadline) {
			t.Fatalf("the effect never matched in time: %+v", item.Effects)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// waitForItemDecision polls the journal until the item carries a decision.
func waitForItemDecision(t *testing.T, s *FactoryStore, itemID string) FactoryItem {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		item, err := s.Get(itemID)
		if err != nil {
			t.Fatal(err)
		}
		if item.Decision != nil {
			return item
		}
		if !time.Now().Before(deadline) {
			t.Fatalf("no decision was recorded in time: %+v", item)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
