package bridge

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"
)

// turnCollectEffects is the controller's effects for a turn a restart can
// collect: the local host drives the live runtime the fixture holds.
type turnCollectEffects struct {
	fleet   *Fleet
	workers *factoryWorkers
}

func (f *turnCollectEffects) Observe(ctx context.Context, item FactoryItem) (FactoryObservation, error) {
	return f.workers.Observe(ctx, item)
}

func (f *turnCollectEffects) Execute(ctx context.Context, item FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
	return f.workers.Execute(ctx, item, e)
}

func (f *turnCollectEffects) factoryHosts() map[string]factoryHost {
	return map[string]factoryHost{factoryHostLocal: newFactoryLocalHost(f.fleet, f.workers, nil)}
}

// storeItem reloads the journal's item for an item id.
func storeItem(t *testing.T, s *FactoryStore, id string) FactoryItem {
	t.Helper()
	item, err := s.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	return item
}

// awaitStep waits for the item's newest effect to leave the status it was last
// seen in, and returns the item as the journal settled it.
func awaitStep(t *testing.T, s *FactoryStore, id, effectID, from string) FactoryItem {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		item := storeItem(t, s, id)
		last := item.Effects[len(item.Effects)-1]
		if last.ID == effectID && last.Status != from {
			return item
		}
		if time.Now().After(deadline) {
			t.Fatalf("the step %s stayed %q: %+v", effectID, last.Status, last)
		}
		time.Sleep(time.Millisecond)
	}
}

// TestFactoryCollectedTurnCompletesItsStepAcrossARestart: a worker's turn that
// keeps running through a daemon restart is collected by the next image, and its
// outcome completes the step it was dispatched for, as if no restart had
// happened. No person is asked to settle it.
func TestFactoryCollectedTurnCompletesItsStepAcrossARestart(t *testing.T) {
	old := factoryTurnCollectPoll
	factoryTurnCollectPoll = time.Millisecond
	t.Cleanup(func() { factoryTurnCollectPoll = old })

	fx := newTurnFixture(t, "survives-restart")
	fx.item.Approvals = []FactoryApproval{{Plan: "plan", Spec: "spec"}}
	// The dispatcher records the turn it sent, before it awaits the turn's end.
	if err := fx.ctrl.recordWorkerTurn(fx.item.ID, "op1", "turn-1", &FactoryPreTurn{OldFinalID: "final:turn-0", StackIndex: 1}); err != nil {
		t.Fatal(err)
	}
	// The turn is still running when the daemon drains: the shutdown marks the
	// step uncertain, as an image before this one did, while the worker runs on.
	fx.tr.stackResult = turnStack(t, "turn-1", "the report")
	fx.tr.results = map[string]json.RawMessage{
		"session/turn":   json.RawMessage(`{"running":{"turnId":"turn-1"}}`),
		"session/status": json.RawMessage(`{}`),
	}
	effects := &turnCollectEffects{fleet: fx.fleet, workers: fx.workers()}
	first := NewFactoryController(fx.store, effects, time.Now)
	fx.fleet.SetFactoryController(first)
	if err := first.Quiesce(); err != nil {
		t.Fatal(err)
	}

	// The next image opens a new controller over the same journal and runs its
	// recovery pass: the step is still in flight and its worker is live, so the
	// turn's collection starts.
	eight := NewFactoryController(fx.store, effects, time.Now)
	fx.fleet.SetFactoryController(eight)
	eight.admitAfterRecovery()
	var ended atomic.Bool
	var polls atomic.Int32
	fx.tr.onRequest = func(method string) error {
		if method != "session/turn" {
			return nil
		}
		polls.Add(1)
		if ended.Load() {
			// The turn ended after the collection started waiting on it.
			fx.tr.results["session/turn"] = json.RawMessage(`{"last":{"turnId":"turn-1","stopReason":"end_turn"}}`)
		}
		return nil
	}
	reconciled := storeItem(t, fx.store, fx.item.ID)
	if _, err := eight.reconcile(context.Background(), reconciled, false, ""); err != nil {
		t.Fatalf("recovery pass: %v", err)
	}
	// The turn finishes after the restart: its report is the one the turn wrote.
	ended.Store(true)
	item := awaitStep(t, fx.store, fx.item.ID, "op1", reconciled.Effects[len(reconciled.Effects)-1].Status)
	if polls.Load() == 0 {
		t.Fatal("the recovery pass did not collect the turn at all")
	}
	last := item.Effects[len(item.Effects)-1]
	if last.Status != "completed" {
		t.Fatalf("the collected turn's step was left %q: %+v", last.Status, last)
	}
	if last.Outcome == nil || !last.Outcome.Confirmed || last.Outcome.Report == nil || last.Outcome.Report.Outcome != "complete" {
		t.Fatalf("the step did not complete with the turn's outcome: %+v", last.Outcome)
	}
	if item.Decision != nil {
		t.Fatalf("a person is still asked to settle the collected step: %+v", item.Decision)
	}
}
