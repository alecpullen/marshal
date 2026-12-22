// web/bridge/factory_stop_collection_test.go — a stop that arrives while the
// factory is collecting a turn stays a stop: the turn the stop cancelled ends
// "cancelled", and the collection reads that as the step staying uncertain
// without raising a recovery decision over the person's stop.
package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// cancelledTurnError is the error a collected turn that ended "cancelled"
// returns: the worker's turn a stop cancelled.
func cancelledTurnError() error {
	return fmt.Errorf("%w: worker turn ended with %q", ErrFactoryWorkerFailed, "cancelled")
}

// stopDuringCollectionFixture journals the turn fixture's item as a stop left
// it: the item is stopping with its implement step dispatched, and the step
// names the turn the journal records.
func stopDuringCollectionFixture(t *testing.T, request string) (*turnFixture, FactoryItem, FactoryEffect) {
	t.Helper()
	fx := newTurnFixture(t, request)
	fx.item.Approvals = []FactoryApproval{{Plan: "plan", Spec: "spec"}}
	if err := fx.ctrl.recordWorkerTurn(fx.item.ID, "op1", "turn-1", &FactoryPreTurn{OldFinalID: "final:turn-0", StackIndex: 1}); err != nil {
		t.Fatal(err)
	}
	latest := storeItem(t, fx.store, fx.item.ID)
	if _, err := fx.store.Update(latest.ID, request+"-stop", latest.Version, json.RawMessage(`{"kind":"stop"}`), func(dst *FactoryItem) error {
		dst.State = "stopping"
		dst.Decision = nil
		return nil
	}, time.Now()); err != nil {
		t.Fatal(err)
	}
	item := storeItem(t, fx.store, fx.item.ID)
	return fx, item, item.Effects[len(item.Effects)-1]
}

// collectionController builds a controller over the fixture's journal whose
// effects are the fixture's own worker turn layer.
func collectionController(fx *turnFixture) *FactoryController {
	effects := &turnCollectEffects{fleet: fx.fleet, workers: fx.workers()}
	c := NewFactoryController(fx.store, effects, time.Now)
	fx.fleet.SetFactoryController(c)
	return c
}

// TestStopDuringCollectionStaysStopping: a stop that arrived while the factory
// was collecting a turn is not undone by the turn's cancellation. The step stays
// uncertain and the failed collection is journalled, but no recovery decision is
// raised and the item stays stopping.
func TestStopDuringCollectionStaysStopping(t *testing.T) {
	fx, item, e := stopDuringCollectionFixture(t, "stop-collect")
	c := collectionController(fx)
	c.applyCollected(item, e, FactoryOutcome{}, cancelledTurnError())

	got := storeItem(t, fx.store, item.ID)
	if got.State != "stopping" {
		t.Fatalf("state = %q, want %q: the stop was undone by the collection it cancelled", got.State, "stopping")
	}
	if got.Decision != nil {
		t.Fatalf("decision = %+v, want none: the cancelled collection raised a decision over the stop", got.Decision)
	}
	last := got.Effects[len(got.Effects)-1]
	if last.ID != e.ID || last.Status != "uncertain" {
		t.Fatalf("effect = %+v, want %s uncertain", last, e.ID)
	}
	if !factoryHistoryHas(got, "turn_collecting_failed") {
		t.Fatalf("the failed collection is not journalled: %+v", got.History)
	}
	for _, h := range got.History {
		if h.Kind == "recovery" {
			t.Fatalf("the collection journalled a recovery event over the stop: %+v", h)
		}
	}
}

// TestStopDuringCollectionSettles: the item a stop left stopping after a
// cancelled collection settles through the ordinary stop path — the worker is
// observed idle, parked, and the item ends stopped with no decision.
func TestStopDuringCollectionSettles(t *testing.T) {
	fx, item, e := stopDuringCollectionFixture(t, "stop-collect-settles")
	c := collectionController(fx)
	c.applyCollected(item, e, FactoryOutcome{}, cancelledTurnError())
	if got := storeItem(t, fx.store, item.ID); got.State != "stopping" || got.Decision != nil {
		t.Fatalf("after the cancelled collection: state=%q decision=%+v, want stopping and no decision", got.State, got.Decision)
	}

	loop := &loopEffects{store: fx.store, observation: FactoryObservation{
		BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true,
	}}
	stop := NewFactoryController(fx.store, loop, time.Now)
	stop.admitAfterRecovery()
	if _, err := stop.reconcile(context.Background(), storeItem(t, fx.store, item.ID), false, ""); err != nil {
		t.Fatalf("recovery pass: %v", err)
	}
	done := tickUntil(t, stop, fx.store, item.ID, func(i FactoryItem) bool { return i.State == "stopped" })
	if done.Decision != nil {
		t.Fatalf("the settled stop raised a decision: %+v", done.Decision)
	}
	if len(done.Workers) != 1 || !done.Workers[0].Parked {
		t.Fatalf("the settled stop did not park its worker: %+v", done.Workers)
	}
	if last := done.Effects[len(done.Effects)-1]; last.Status == "dispatched" || last.Status == "uncertain" {
		t.Fatalf("the settled stop kept an effect in flight: %+v", last)
	}
}

// TestStopDuringRejectedCollection: a collection whose outcome the journal
// rejects does not undo the stop either: the step stays uncertain, the rejected
// collection is journalled, and the item stays stopping with no decision.
func TestStopDuringRejectedCollection(t *testing.T) {
	fx, item, e := stopDuringCollectionFixture(t, "stop-reject")
	c := collectionController(fx)
	c.applyCollected(item, e, FactoryOutcome{EffectID: e.ID, Confirmed: false}, nil)

	got := storeItem(t, fx.store, item.ID)
	if got.State != "stopping" {
		t.Fatalf("state = %q, want %q: the rejected outcome undid the stop", got.State, "stopping")
	}
	if got.Decision != nil {
		t.Fatalf("decision = %+v, want none: the rejected collection raised a decision over the stop", got.Decision)
	}
	last := got.Effects[len(got.Effects)-1]
	if last.ID != e.ID || last.Status != "uncertain" {
		t.Fatalf("effect = %+v, want %s uncertain", last, e.ID)
	}
	if !factoryHistoryHas(got, "turn_collecting_failed") {
		t.Fatalf("the rejected collection is not journalled: %+v", got.History)
	}
	for _, h := range got.History {
		if h.Kind == "recovery" {
			t.Fatalf("the rejected collection journalled a recovery event over the stop: %+v", h)
		}
	}
}

// TestCancelledCollectionStillAsks: a cancelled or failed collected turn on an
// item that is not stopping still leaves the step uncertain and asks for the
// recovery decision, as every unreadable step does.
func TestCancelledCollectionStillAsks(t *testing.T) {
	fx := newTurnFixture(t, "cancel-collect")
	fx.item.Approvals = []FactoryApproval{{Plan: "plan", Spec: "spec"}}
	if err := fx.ctrl.recordWorkerTurn(fx.item.ID, "op1", "turn-1", &FactoryPreTurn{OldFinalID: "final:turn-0", StackIndex: 1}); err != nil {
		t.Fatal(err)
	}
	item := storeItem(t, fx.store, fx.item.ID)
	e := item.Effects[len(item.Effects)-1]
	c := collectionController(fx)
	c.applyCollected(item, e, FactoryOutcome{}, cancelledTurnError())

	got := storeItem(t, fx.store, item.ID)
	if got.Decision == nil || got.Decision.Kind != "recovery" {
		t.Fatalf("decision = %+v, want a recovery decision", got.Decision)
	}
	if got.State != "needs_input" {
		t.Fatalf("state = %q, want %q: the cancelled collection still asks", got.State, "needs_input")
	}
	if !strings.Contains(got.Decision.Reason, "cancelled") {
		t.Fatalf("decision reason = %q, want the collection's failure", got.Decision.Reason)
	}
	if last := got.Effects[len(got.Effects)-1]; last.Status != "uncertain" {
		t.Fatalf("effect = %+v, want uncertain", last)
	}
}
