// web/bridge/factory_collect_ended_turn_test.go — a restart-collected turn
// that has ended without a report is settled through the bounded stall
// re-dispatch, never collected forever.
package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// endedTurnNoReport runs a recovery pass over a dispatched implement turn
// whose journal names the turn as ended (it is the session's last turn and
// nothing is running) and whose stack holds no new final report. It returns the
// item as the collection settled it, and the status the collection started
// from.
func endedTurnNoReport(t *testing.T, request string, shape func(*FactoryEffect)) (FactoryItem, string) {
	t.Helper()
	fx := newTurnFixture(t, request)
	fx.item.Approvals = []FactoryApproval{{Plan: "plan", Spec: "spec"}}
	if err := fx.ctrl.recordWorkerTurn(fx.item.ID, "op1", "turn-1", &FactoryPreTurn{OldFinalID: "final:turn-0", StackIndex: 1}); err != nil {
		t.Fatal(err)
	}
	if shape != nil {
		latest := storeItem(t, fx.store, fx.item.ID)
		if _, err := fx.store.Update(latest.ID, request+"-shape-effect", latest.Version, json.RawMessage(`{"shapeEffect":true}`), func(dst *FactoryItem) error {
			shape(&dst.Effects[len(dst.Effects)-1])
			return nil
		}, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	fx.tr.stackResult = turnStack(t, "turn-1", "")
	fx.tr.results = map[string]json.RawMessage{
		"session/turn":   json.RawMessage(`{"last":{"turnId":"turn-1","stopReason":"end_turn"}}`),
		"session/status": json.RawMessage(`{}`),
	}
	effects := &turnCollectEffects{fleet: fx.fleet, workers: fx.workers()}
	c := NewFactoryController(fx.store, effects, time.Now)
	fx.fleet.SetFactoryController(c)
	c.admitAfterRecovery()
	front := storeItem(t, fx.store, fx.item.ID)
	from := front.Effects[len(front.Effects)-1].Status
	if _, err := c.reconcile(context.Background(), front, false, ""); err != nil {
		t.Fatalf("recovery pass: %v", err)
	}
	return awaitStep(t, fx.store, fx.item.ID, "op1", from), from
}

// TestCollectedEndedTurnWithoutReportIsRedispatched: a collection that proves
// the turn ended and found no new final report re-dispatches the same step
// within the bounded stall budget: the effect goes back to prepared with one
// stall retry and its cause journalled, charging no repair round and raising
// no decision.
func TestCollectedEndedTurnWithoutReportIsRedispatched(t *testing.T) {
	item, _ := endedTurnNoReport(t, "ended-no-report", nil)
	last := item.Effects[len(item.Effects)-1]
	if last.Status != "prepared" {
		t.Fatalf("the ended turn left the step %q, want it prepared for retry: %+v", last.Status, last)
	}
	if last.StallRetries != 1 {
		t.Fatalf("the ended turn records %d stall retries, want 1", last.StallRetries)
	}
	if !strings.Contains(last.StallCause, "the turn ended without a report") {
		t.Fatalf("the stall cause %q does not name the ended turn", last.StallCause)
	}
	msg, ok := factoryEventMessage(item, "stall_retry")
	if !ok || !strings.Contains(msg, "the turn ended without a report") {
		t.Fatalf("the stall retry is not journalled with its cause: %q (found %v)", msg, ok)
	}
	if item.Decision != nil {
		t.Fatalf("the ended turn raised a decision for a person: %+v", item.Decision)
	}
	if factoryHistoryHas(item, "turn_collecting_failed") {
		t.Fatalf("the ended turn was journalled as a failed collection: %+v", item.History)
	}
	if len(item.Rounds) != 1 {
		t.Fatalf("the ended turn charged %d rounds, want the round unchanged", len(item.Rounds))
	}
}

// TestCollectedEndedTurnWithoutReportPastBudgetFails: once the stall budget
// is spent, the next ended turn with no report is a confirmed worker failure
// whose reason says the turn ended without a report, and the same step is not
// re-dispatched again.
func TestCollectedEndedTurnWithoutReportPastBudgetFails(t *testing.T) {
	item, _ := endedTurnNoReport(t, "ended-no-report-budget", func(e *FactoryEffect) {
		e.StallRetries = factoryStallRetryLimit
	})
	last := item.Effects[len(item.Effects)-1]
	if last.Status != "completed" || last.Outcome == nil {
		t.Fatalf("past the budget the step is %q with outcome %+v, want it completed", last.Status, last.Outcome)
	}
	if !last.Outcome.Confirmed {
		t.Fatalf("past the budget the worker failure is not confirmed: %+v", last.Outcome)
	}
	if !strings.Contains(last.Outcome.Error, "the turn ended without a report") {
		t.Fatalf("the worker failure reason %q does not say the turn ended without a report", last.Outcome.Error)
	}
	if item.Decision == nil || item.Decision.Kind != "worker_failed" {
		t.Fatalf("past the budget the item has decision %+v, want worker_failed", item.Decision)
	}
	if !strings.Contains(item.Decision.Reason, "the turn ended without a report") {
		t.Fatalf("the worker_failed reason %q does not say the turn ended without a report", item.Decision.Reason)
	}
	if last.StallRetries != factoryStallRetryLimit {
		t.Fatalf("the effect records %d stall retries, want the limit %d", last.StallRetries, factoryStallRetryLimit)
	}
}

// TestCollectedRunningTurnWithoutReportStaysInFlight is the #601 case: a
// no-report collection that does not prove the turn ended keeps its behaviour.
// The plain no-new-report error leaves the effect dispatched and journals
// nothing.
func TestCollectedRunningTurnWithoutReportStaysInFlight(t *testing.T) {
	s, c, _, item, e := noReportFixture(t)
	c.applyCollected(item, e, FactoryOutcome{}, fmt.Errorf("%w: no new final report in turn", ErrFactoryInvalidResult))

	got, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	last := got.Effects[len(got.Effects)-1]
	if last.Status != "dispatched" {
		t.Fatalf("the no-report collection left the step %q, want it dispatched: %+v", last.Status, last)
	}
	if last.StallRetries != 0 || last.StallCause != "" {
		t.Fatalf("the no-report collection journalled a stall retry: %d %q", last.StallRetries, last.StallCause)
	}
	if got.Decision != nil {
		t.Fatalf("the no-report collection raised a decision: %+v", got.Decision)
	}
	if factoryHistoryHas(got, "turn_collecting_failed") {
		t.Fatalf("the no-report collection was journalled as a failed collection: %+v", got.History)
	}
	if factoryHistoryHas(got, "stall_retry") {
		t.Fatalf("the no-report collection journalled a stall retry: %+v", got.History)
	}
}
