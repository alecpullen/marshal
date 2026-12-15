package bridge

// Decision 5 of the restart drain's yield: a yielded effect's reservation is
// released when its outcome is recorded, so activation proceeds once every
// worker turn has reached a safe point (fast restart 5, R5).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"marshal/web/bridge/contract"
	"marshal/web/bridge/drainstate"
)

// yieldingEffects is a Factory adapter whose dispatched worker turn is paused by
// the bridge's own yield driver and reports the `cancelled` ending the journal's
// request turns into a yield. It reserves its dispatch against the fleet's drain
// account exactly as the production adapter does, so the reservation's release is
// what lets activation proceed.
type yieldingEffects struct {
	fleet    *Fleet
	turnID   string
	running  chan struct{}
	finished chan struct{}
}

func (y *yieldingEffects) Observe(context.Context, FactoryItem) (FactoryObservation, error) {
	return FactoryObservation{}, nil
}

func (y *yieldingEffects) Execute(ctx context.Context, item FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
	// The dispatcher records the turn its prompt started, as Execute does after
	// admission; the yield driver then has a turn to pause.
	if err := y.fleet.factory.recordWorkerTurn(item.ID, e.ID, y.turnID, nil); err != nil {
		return FactoryOutcome{EffectID: e.ID}, err
	}
	close(y.running)
	// Wait until the operator's yield records the request on this effect, then
	// report the turn the hold ended.
	deadline := time.Now().Add(10 * time.Second)
	for !y.fleet.factory.effectYieldRequested(item.ID, e.ID) {
		if ctx.Err() != nil {
			return FactoryOutcome{EffectID: e.ID}, ctx.Err()
		}
		if !time.Now().Before(deadline) {
			return FactoryOutcome{EffectID: e.ID}, fmt.Errorf("the yield never recorded its request")
		}
		time.Sleep(2 * time.Millisecond)
	}
	close(y.finished)
	return FactoryOutcome{EffectID: e.ID, StopReason: "cancelled"}, ErrFactoryYielded
}

func (y *yieldingEffects) admitDispatch(item FactoryItem, e FactoryEffect) (*drainReservation, error) {
	return y.fleet.admitEffect(intakeKey{Surface: intakeSurfaceFactory, ID: item.ID + "/" + e.ID})
}

func (y *yieldingEffects) admitContinuation(FactoryItem, FactoryEffect) (*drainReservation, error) {
	return nil, nil
}

func (y *yieldingEffects) releaseDispatch(res *drainReservation) { y.fleet.settleEffect(res) }

// waitForYielded polls the journal until effectID is recorded as yielded. The
// settle appends the park the resume follows, so it is never the newest effect.
func waitForYielded(t *testing.T, store *FactoryStore, itemID, effectID string) FactoryEffect {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		item, err := store.Get(itemID)
		if err != nil {
			t.Fatalf("read the item: %v", err)
		}
		for _, e := range item.Effects {
			if e.ID == effectID && e.Status == "yielded" {
				return e
			}
		}
		if !time.Now().Before(deadline) {
			t.Fatalf("%s never reached yielded: %+v", effectID, item.Effects)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// TestFullDrainWithYieldActivatesAfterEveryWorkerReachesABoundary: two worker
// turns are running when the operator asks the drain to yield them. The driver
// pauses each one at its boundary, the journal records each as yielded, and each
// dispatch's reservation is handed back when that outcome is durable — so
// activation is reached without waiting for either turn to finish.
func TestFullDrainWithYieldActivatesAfterEveryWorkerReachesABoundary(t *testing.T) {
	fx := newTurnFixture(t, "full-drain-yield")
	fx.seedApproval(t)

	// Two running turns on the one live runtime, so each is yielded through the
	// same session/hold + session/turn + session/cancel path.
	ctx := context.Background()
	effects := &yieldingEffects{
		fleet:    fx.fleet,
		turnID:   "turn-1",
		running:  make(chan struct{}, 2),
		finished: make(chan struct{}, 2),
	}
	ctl := NewFactoryController(fx.store, effects, time.Now)
	fx.fleet.SetFactoryController(ctl)

	// The coordinator exists before the turn is dispatched — the reservation a
	// running turn holds is taken then — but no operation is in flight yet.
	stateDir := t.TempDir()
	c, err := newDrainCoordinator(drainCoordinatorConfig{
		Journal:    drainstate.New(stateDir, drainOwnerInstance),
		InstanceID: drainOwnerInstance,
		BootID:     "boot-yield",
		Now:        time.Now,
		NewID:      drainTestIDs(),
	})
	if err != nil {
		t.Fatalf("newDrainCoordinator: %v", err)
	}
	fx.fleet.SetDrainCoordinator(c)

	// A running turn is dispatched before the drain starts: the drain refuses
	// new work, and this one is already admitted.
	item, err := fx.store.Update(fx.item.ID, "seed-prepared", fx.item.Version, json.RawMessage(`{}`), func(dst *FactoryItem) error {
		dst.Effects = []FactoryEffect{{
			ID: "op-run", Kind: "implement", Status: "prepared",
			WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, Worker: &fx.worker,
		}}
		return nil
	}, time.Now())
	if err != nil {
		t.Fatalf("seed the running step: %v", err)
	}
	effect := item.Effects[len(item.Effects)-1]

	// The live agent answers a hold and reports the turn held at the boundary;
	// once its cancel lands the turn is over, which is what the yield's release
	// waits for before it clears the hold.
	fx.tr.results = map[string]json.RawMessage{
		"session/hold":     json.RawMessage(`{"held":true}`),
		"session/end_work": json.RawMessage(`{"items":[]}`),
		"session/turn":     json.RawMessage(`{"running":{"turnId":"turn-1","held":true}}`),
	}
	fx.tr.onRequest = func(method string) error {
		if method != "session/cancel" {
			return nil
		}
		fx.tr.mu.Lock()
		fx.tr.results["session/turn"] = json.RawMessage(`{"last":{"turnId":"turn-1","stopReason":"cancelled"}}`)
		fx.tr.mu.Unlock()
		return nil
	}

	if err := ctl.dispatch(ctx, item, effect); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	select {
	case <-effects.running:
	case <-time.After(5 * time.Second):
		t.Fatal("the dispatched turn never started")
	}

	// The operator's drain, with the yield, over the live runtime.
	st, err := c.StartWithYield(drainOwnerInstance, drainTestPair("target-1"), drainstate.Pair{}, 0, true)
	if err != nil {
		t.Fatalf("start the drain: %v", err)
	}
	if !st.Yield {
		t.Fatalf("drain = %+v, want the operator's yield recorded", st)
	}
	fx.fleet.InstallDrainGates(ctx)

	// The running turn is what holds activation.
	if _, err := c.TryActivate(drainOwnerInstance, st.OperationID, "target-1"); !errors.Is(err, ErrDrainNotReady) {
		t.Fatalf("TryActivate = %v, want ErrDrainNotReady while the worker turn runs", err)
	}

	// The barrier yields every running worker turn at its boundary.
	fx.fleet.yieldFactoryTurns(ctx)
	select {
	case <-effects.finished:
	case <-time.After(5 * time.Second):
		t.Fatal("the turn was never recorded as yielded")
	}
	yielded := waitForYielded(t, fx.store, item.ID, "op-run")
	if yielded.ID != "op-run" {
		t.Fatalf("yielded = %+v, want op-run", yielded)
	}

	// The outcome is durable, so dispatch's own release hands its reservation
	// back and activation proceeds.
	deadline := time.Now().Add(5 * time.Second)
	for {
		_, err := c.TryActivate(drainOwnerInstance, st.OperationID, "target-1")
		if err == nil {
			break
		}
		if !errors.Is(err, ErrDrainNotReady) {
			t.Fatalf("TryActivate = %v, want either activation or a reservation still holding it", err)
		}
		if !time.Now().Before(deadline) {
			t.Fatalf("activation never proceeded after the yield: %+v", c.Status().Blockers)
		}
		time.Sleep(2 * time.Millisecond)
	}

	// The step is not completed and not failed: the same round resumes it.
	saved, err := fx.store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	var park *FactoryEffect
	for n := range saved.Effects {
		if saved.Effects[n].Kind == "park" {
			park = &saved.Effects[n]
		}
	}
	if park == nil || park.ResumeTo != "implement" {
		t.Fatalf("effects = %+v, want a park that resumes implement", saved.Effects)
	}
	if saved.Decision != nil {
		t.Fatalf("decision = %+v, want none: a yield is not a failure", saved.Decision)
	}
	if len(saved.Rounds) != 1 {
		t.Fatalf("rounds = %+v, want the round kept", saved.Rounds)
	}
	if st := c.Status(); st.Phase != contract.DrainPhaseActivating && st.Phase != contract.DrainPhaseActive && st.Phase != contract.DrainPhaseDraining {
		t.Fatalf("drain phase = %q, want it past waiting on the worker turn", st.Phase)
	}
}
