package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

// perItemRecoveryEffects scripts a different observation for each journal item,
// so a test can make one item's recovery impossible and prove another's still
// runs.
type perItemRecoveryEffects struct {
	observations map[string]FactoryObservation
	observeErrs  map[string]error
	observed     []string
}

func (f *perItemRecoveryEffects) Observe(_ context.Context, item FactoryItem) (FactoryObservation, error) {
	f.observed = append(f.observed, item.ID)
	if err := f.observeErrs[item.ID]; err != nil {
		return FactoryObservation{}, err
	}
	return f.observations[item.ID], nil
}

func (f *perItemRecoveryEffects) Execute(context.Context, FactoryItem, FactoryEffect) (FactoryOutcome, error) {
	return FactoryOutcome{}, nil
}

// TestRecoverAdmitsFactoryDespiteOneFailingItem: one item whose recovery cannot
// be journalled does not stop the pass from reconciling every other item, nor
// from admitting the factory, and the failed item's error is still returned.
func TestRecoverAdmitsFactoryDespiteOneFailingItem(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now().UTC()
	// Item A: a dispatched spawn whose observation fails, so its recovery
	// writes the recovery decision — a write the closed store refuses.
	aReq := factoryReqNamed("a", "a")
	a, err := s.Create(aReq, now)
	if err != nil {
		t.Fatal(err)
	}
	a, err = s.Update(a.ID, "a-shape", a.Version, json.RawMessage(`{"a":true}`), func(dst *FactoryItem) error {
		dst.State = "implementing"
		dst.Effects = []FactoryEffect{{ID: "spawn-1", Kind: "spawn", Status: "dispatched", WorkerRole: "implementer"}}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	// Item B: a healthy queued item with nothing in flight to recover.
	b, err := s.Create(factoryReqNamed("b", "b"), now)
	if err != nil {
		t.Fatal(err)
	}
	b, err = s.Update(b.ID, "b-queue", b.Version, json.RawMessage(`{"queued":true}`), func(dst *FactoryItem) error {
		dst.State = "queued"
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	fx := &perItemRecoveryEffects{
		observations: map[string]FactoryObservation{},
		observeErrs:  map[string]error{a.ID: errors.New("observe failed")},
	}
	c := NewFactoryController(s, fx, time.Now)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	err = c.Recover(context.Background())
	if !errors.Is(err, ErrFactoryUnavailable) {
		t.Fatalf("Recover = %v, want the item's store failure joined", err)
	}
	if !c.isReady() {
		t.Fatal("the factory did not admit after one item failed")
	}
	observedB := false
	for _, id := range fx.observed {
		if id == b.ID {
			observedB = true
		}
	}
	if !observedB {
		t.Fatalf("the healthy item was not reconciled: %v", fx.observed)
	}
}

// TestRecoverCancelledContextLeavesFactoryClosed: a cancelled recovery returns
// context.Canceled and never admits the factory.
func TestRecoverCancelledContextLeavesFactoryClosed(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now().UTC()
	item, err := s.Create(factoryReqNamed("a", "a"), now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(item.ID, "a-queue", item.Version, json.RawMessage(`{"queued":true}`), func(dst *FactoryItem) error {
		dst.State = "queued"
		return nil
	}, now); err != nil {
		t.Fatal(err)
	}
	fx := &perItemRecoveryEffects{observations: map[string]FactoryObservation{}, observeErrs: map[string]error{}}
	c := NewFactoryController(s, fx, time.Now)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := c.Recover(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Recover = %v, want context.Canceled", err)
	}
	if c.isReady() {
		t.Fatal("a cancelled recovery admitted the factory")
	}
	if len(fx.observed) != 0 {
		t.Fatalf("a cancelled recovery observed items: %v", fx.observed)
	}
}

// drainFactoryWake empties the buffered wake signal so a later assertion reads
// only the wake the action under test sent.
func drainFactoryWake(c *FactoryController) {
	for {
		select {
		case <-c.wake:
		default:
			return
		}
	}
}

// awaitFactoryWake reports whether the controller signalled its wake channel within
// the deadline.
func awaitFactoryWake(c *FactoryController) bool {
	select {
	case <-c.wake:
		return true
	case <-time.After(5 * time.Second):
		return false
	}
}

// TestApplyCollectedJournalsUncertainOnCompleteErrorAndWakes: a rejected outcome
// leaves the effect uncertain with a recovery decision and wakes the scheduler,
// and a successful collection wakes it too.
func TestApplyCollectedJournalsUncertainOnCompleteErrorAndWakes(t *testing.T) {
	s, c, _, item, e := noReportFixture(t)
	drainFactoryWake(c)
	// CompleteFactoryEffect rejects a confirmed outcome that carries no proof
	// that the step itself completed the operation.
	c.applyCollected(item, e, FactoryOutcome{EffectID: e.ID, Confirmed: true}, nil)

	got, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	last := got.Effects[len(got.Effects)-1]
	if last.Status != "uncertain" {
		t.Fatalf("the rejected outcome left the step %q: %+v", last.Status, last)
	}
	if !factoryHistoryHas(got, "turn_collecting_failed") {
		t.Fatalf("no turn_collecting_failed event: %+v", got.History)
	}
	if got.Decision == nil || got.Decision.Kind != "recovery" {
		t.Fatalf("decision = %+v, want a recovery decision", got.Decision)
	}
	if !awaitFactoryWake(c) {
		t.Fatal("the rejected outcome did not wake the scheduler")
	}

	s2, c2, _, item2, e2 := noReportFixture(t)
	drainFactoryWake(c2)
	c2.applyCollected(item2, e2, FactoryOutcome{EffectID: e2.ID, Confirmed: true,
		Report:  &FactoryReport{OperationID: e2.ID, Outcome: "complete", Summary: "implemented"},
		HeadSHA: "head", TreeSHA: "tree"}, nil)
	got2, err := s2.Get(item2.ID)
	if err != nil {
		t.Fatal(err)
	}
	if last2 := got2.Effects[len(got2.Effects)-1]; last2.Status != "completed" {
		t.Fatalf("the collected step was left %q: %+v", last2.Status, last2)
	}
	if !awaitFactoryWake(c2) {
		t.Fatal("the successful collection did not wake the scheduler")
	}
}

// delegatedContinuationItem shapes the fixture's item as one whose implement
// effect handed back delegated work and whose continuation turn ran on through
// the restart.
func delegatedContinuationItem(t *testing.T, fx *turnFixture) FactoryItem {
	t.Helper()
	w := fx.worker
	item, err := fx.store.Update(fx.item.ID, "delegated", fx.item.Version, json.RawMessage(`{"delegated":true}`), func(dst *FactoryItem) error {
		last := &dst.Effects[len(dst.Effects)-1]
		last.TurnID = "turn-1"
		last.PreTurn = &FactoryPreTurn{OldFinalID: "final:turn-0", StackIndex: 1}
		last.Delegated = &FactoryDelegatedTurn{
			EffectID: last.ID, WorkerID: w.AgentID, SessionID: w.SessionID,
			ParentTurnID: "turn:1", ContinuationID: "cont-1", ChildIDs: []int64{7},
			State: factoryDelegatedDispatched,
		}
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return item
}

// TestCollectDelegatedContinuationAcrossRestart: a continuation whose turn kept
// running through a restart is collected from that turn when its worker's runtime
// is live, and completes the effect as that iteration's outcome. When the
// worker's runtime is absent, the same journal still raises the recovery
// decision.
func TestCollectDelegatedContinuationAcrossRestart(t *testing.T) {
	old := factoryTurnCollectPoll
	factoryTurnCollectPoll = time.Millisecond
	t.Cleanup(func() { factoryTurnCollectPoll = old })

	t.Run("live worker collects the continuation", func(t *testing.T) {
		fx := newTurnFixture(t, "delegated-collect")
		delegatedContinuationItem(t, fx)
		fx.tr.stackResult = turnStack(t, "turn-1", "the report")
		fx.tr.results = map[string]json.RawMessage{
			"session/turn":     json.RawMessage(`{"last":{"turnId":"turn-1","stopReason":"end_turn"}}`),
			"session/status":   json.RawMessage(`{}`),
			"session/end_work": json.RawMessage(`{"items":[]}`),
		}
		effects := &turnCollectEffects{fleet: fx.fleet, workers: fx.workers()}
		c := NewFactoryController(fx.store, effects, time.Now)
		fx.fleet.SetFactoryController(c)
		current := storeItem(t, fx.store, fx.item.ID)
		// Collect itself answers for the continuation iteration: the carrier is
		// bridge-internal and never journaled, so it is read from the returned
		// outcome rather than from the JSON-round-tripped store.
		out, err := fx.workers().Collect(context.Background(), current, current.Effects[len(current.Effects)-1])
		if err != nil {
			t.Fatalf("Collect: %v", err)
		}
		if out.Continuation != "cont-1" || out.Report == nil {
			t.Fatalf("the outcome is not the continuation's iteration: %+v", out)
		}
		if _, err := c.reconcile(context.Background(), current, false, ""); err != nil {
			t.Fatalf("recovery pass: %v", err)
		}
		awaitCollector(t, c, "op1")
		item := awaitStep(t, fx.store, fx.item.ID, "op1", current.Effects[len(current.Effects)-1].Status)
		last := item.Effects[len(item.Effects)-1]
		if last.Status != "completed" || last.Outcome == nil || last.Outcome.Report == nil {
			t.Fatalf("the delegated continuation was not collected: %+v", last)
		}
		if item.Decision != nil {
			t.Fatalf("the collected continuation still asks the person: %+v", item.Decision)
		}
	})

	t.Run("absent worker journals delegated uncertain", func(t *testing.T) {
		fx := newTurnFixture(t, "delegated-absent")
		delegatedContinuationItem(t, fx)
		delete(fx.fleet.runtimes, fx.worker.AgentID)
		effects := &turnCollectEffects{fleet: fx.fleet, workers: fx.workers()}
		c := NewFactoryController(fx.store, effects, time.Now)
		fx.fleet.SetFactoryController(c)
		current := storeItem(t, fx.store, fx.item.ID)
		if _, err := c.reconcile(context.Background(), current, false, ""); err != nil {
			t.Fatalf("recovery pass: %v", err)
		}
		got := storeItem(t, fx.store, fx.item.ID)
		last := got.Effects[len(got.Effects)-1]
		if last.Status != "uncertain" || last.Delegated == nil || last.Delegated.State != factoryDelegatedUncertain {
			t.Fatalf("the absent worker's continuation was not left uncertain: %+v", last)
		}
		if got.Decision == nil || got.Decision.Kind != "recovery" {
			t.Fatalf("decision = %+v, want a recovery decision", got.Decision)
		}
	})
}

// TestCollectDelegatedContinuationWithoutWorkerRow: a journal that records the
// continuation's worker only on the continuation — no worker row on the effect —
// is collected from the worker the item's own rows name, and raises the recovery
// decision, never a nil read, when no row names it.
func TestCollectDelegatedContinuationWithoutWorkerRow(t *testing.T) {
	old := factoryTurnCollectPoll
	factoryTurnCollectPoll = time.Millisecond
	t.Cleanup(func() { factoryTurnCollectPoll = old })

	for _, tc := range []struct {
		name   string
		drop   bool
		status string
	}{
		{"the item's row names the worker", false, "completed"},
		{"no row names the worker", true, "uncertain"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newTurnFixture(t, "delegated-no-worker-row")
			worker := fx.worker
			item, err := fx.store.Update(fx.item.ID, "delegated", fx.item.Version, json.RawMessage(`{"delegated":true}`), func(dst *FactoryItem) error {
				if tc.drop {
					dst.Workers = nil
				}
				last := &dst.Effects[len(dst.Effects)-1]
				last.TurnID = "turn-1"
				last.PreTurn = &FactoryPreTurn{OldFinalID: "final:turn-0", StackIndex: 1}
				last.Worker = nil
				last.Delegated = &FactoryDelegatedTurn{
					EffectID: last.ID, WorkerID: worker.AgentID, SessionID: worker.SessionID,
					ParentTurnID: "turn:1", ContinuationID: "cont-1", ChildIDs: []int64{7},
					State: factoryDelegatedDispatched,
				}
				return nil
			}, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			fx.tr.stackResult = turnStack(t, "turn-1", "the report")
			fx.tr.results = map[string]json.RawMessage{
				"session/turn":     json.RawMessage(`{"last":{"turnId":"turn-1","stopReason":"end_turn"}}`),
				"session/status":   json.RawMessage(`{}`),
				"session/end_work": json.RawMessage(`{"items":[]}`),
			}
			effects := &turnCollectEffects{fleet: fx.fleet, workers: fx.workers()}
			c := NewFactoryController(fx.store, effects, time.Now)
			fx.fleet.SetFactoryController(c)
			if _, err := c.reconcile(context.Background(), item, false, ""); err != nil {
				t.Fatalf("recovery pass: %v", err)
			}
			awaitCollector(t, c, "op1")
			got := storeItem(t, fx.store, fx.item.ID)
			last := got.Effects[len(got.Effects)-1]
			if last.Status != tc.status {
				t.Fatalf("the continuation's step was left %q, want %q: %+v", last.Status, tc.status, last)
			}
			if tc.status == "uncertain" && (got.Decision == nil || got.Decision.Kind != "recovery") {
				t.Fatalf("decision = %+v, want a recovery decision", got.Decision)
			}
		})
	}
}
