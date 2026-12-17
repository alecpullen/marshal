package bridge

import (
	"context"
	"encoding/json"
	"strings"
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

// quiesceEffect shapes an item whose newest effect is a dispatched effect of
// the kind and shape given, runs a shutdown's Quiesce over the journal, and
// returns the item as the shutdown left it.
func quiesceEffect(t *testing.T, request, kind string, shape func(*FactoryEffect)) FactoryItem {
	t.Helper()
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	req := factoryReq()
	req.RequestID = request
	created, err := s.Create(req, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	item, err := s.Update(created.ID, request+"-shape", created.Version, json.RawMessage(`{"shape":true}`), func(dst *FactoryItem) error {
		w := FactoryWorker{AgentID: "implementer", SessionID: "session", Role: factoryEffectRole(kind), SpawnEffectID: "spawn"}
		dst.State = "implementing"
		dst.Workers = []FactoryWorker{w}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: "op1", BaseSHA: "base", StartedAt: time.Now()}}
		e := FactoryEffect{ID: "op1", Kind: kind, Status: "dispatched", WorkerRole: w.Role, Round: 1, ApprovalRevision: 1, Worker: &dst.Workers[0]}
		shape(&e)
		dst.Effects = []FactoryEffect{e}
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	c := NewFactoryController(s, &recoveryEffects{}, time.Now)
	if err := c.Quiesce(); err != nil {
		t.Fatal(err)
	}
	return storeItem(t, s, item.ID)
}

// TestFactoryQuiesceLeavesACollectableTurnDispatched: a shutdown leaves an
// implement or review effect that names its turn dispatched for the next image
// to collect, so no person is asked to settle a step the factory can read
// (fast restart, R2 decision 6). Every other effect is still marked uncertain
// with the recovery decision, as before.
func TestFactoryQuiesceLeavesACollectableTurnDispatched(t *testing.T) {
	named := func(e *FactoryEffect) {
		e.TurnID = "turn-1"
		e.PreTurn = &FactoryPreTurn{OldFinalID: "final:turn-0", StackIndex: 1}
	}
	for _, tc := range []struct {
		name   string
		kind   string
		shape  func(*FactoryEffect)
		status string
	}{
		{"implement turn", "implement", named, "dispatched"},
		{"review turn", "review", named, "dispatched"},
		{"implement with no turn", "implement", func(*FactoryEffect) {}, "uncertain"},
		{"implement with no pre-turn", "implement", func(e *FactoryEffect) { e.TurnID = "turn-1" }, "uncertain"},
		{"review with no worker", "review", func(e *FactoryEffect) { named(e); e.Worker = nil }, "uncertain"},
		{"delegated turn", "implement", func(e *FactoryEffect) {
			named(e)
			e.Delegated = &FactoryDelegatedTurn{EffectID: "op1", WorkerID: "implementer", SessionID: "session",
				ParentTurnID: "turn-1", ContinuationID: "cont-1", State: factoryDelegatedDispatched}
		}, "uncertain"},
		{"publish", "publish", named, "uncertain"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item := quiesceEffect(t, "quiesce-"+strings.ReplaceAll(tc.name, " ", "-"), tc.kind, tc.shape)
			last := item.Effects[len(item.Effects)-1]
			if last.Status != tc.status {
				t.Fatalf("the shutdown left the %s effect %q, want %q", last.Kind, last.Status, tc.status)
			}
			if tc.status == "dispatched" {
				if item.Decision != nil {
					t.Fatalf("a collectable turn raised a recovery decision: %+v", item.Decision)
				}
				if last.TurnID != "turn-1" || last.PreTurn == nil {
					t.Fatalf("the shutdown dropped the turn the step names: %+v", last)
				}
				return
			}
			if item.Decision == nil || item.Decision.Kind != "recovery" {
				t.Fatalf("the shutdown did not leave the step for the next image: %+v", last)
			}
		})
	}
}

// shutdownUncertainItem turns the fixture's dispatched turn into a step a
// shutdown already left uncertain, as an image before a collectable turn stayed
// dispatched did: the step is uncertain and a person is asked to settle it,
// while the worker's turn runs on.
func shutdownUncertainItem(t *testing.T, fx *turnFixture) FactoryItem {
	t.Helper()
	if err := fx.ctrl.recordWorkerTurn(fx.item.ID, "op1", "turn-1", &FactoryPreTurn{OldFinalID: "final:turn-0", StackIndex: 1}); err != nil {
		t.Fatal(err)
	}
	latest := storeItem(t, fx.store, fx.item.ID)
	item, err := fx.store.Update(latest.ID, "shutdown", latest.Version, json.RawMessage(`{"shutdown":true}`), func(dst *FactoryItem) error {
		dst.Effects[len(dst.Effects)-1].Status = "uncertain"
		factoryDecision(dst, "recovery", "bridge shut down before effect outcome was confirmed", time.Now())
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return item
}

// finishedTurn scripts the turn the journal names as one that ended with the
// report its stack holds.
func finishedTurn(fx *turnFixture, t *testing.T) {
	t.Helper()
	fx.tr.stackResult = turnStack(t, "turn-1", "the report")
	fx.tr.results = map[string]json.RawMessage{
		"session/turn":   json.RawMessage(`{"last":{"turnId":"turn-1","stopReason":"end_turn"}}`),
		"session/status": json.RawMessage(`{}`),
	}
}

// collectTurn reconciles the item with a controller over the fixture's journal,
// waits for the collected step to settle, and returns the item as the journal
// left it.
func collectTurn(t *testing.T, fx *turnFixture, item FactoryItem, effectID string) FactoryItem {
	t.Helper()
	effects := &turnCollectEffects{fleet: fx.fleet, workers: fx.workers()}
	c := NewFactoryController(fx.store, effects, time.Now)
	fx.fleet.SetFactoryController(c)
	c.admitAfterRecovery()
	if _, err := c.reconcile(context.Background(), item, false, ""); err != nil {
		t.Fatalf("recovery pass: %v", err)
	}
	awaitCollector(t, c, effectID)
	from := item.Effects[len(item.Effects)-1].Status
	return awaitStep(t, fx.store, item.ID, effectID, from)
}

// awaitCollector waits for the controller's collection of effectID to end, so a
// test can read what the collection left in the journal.
func awaitCollector(t *testing.T, c *FactoryController, effectID string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		c.mu.Lock()
		_, running := c.collectCancels[effectID]
		c.mu.Unlock()
		if !running {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the collection of %s never ended", effectID)
		}
		time.Sleep(time.Millisecond)
	}
}

// TestFactoryAFailedCollectionStillAsks: a collection that cannot prove what
// the step did — the agent no longer names the turn, or another turn is
// running — leaves the step uncertain with the recovery decision, as before
// (fast restart, R2 decision 6). Nothing is completed on a guess, and a step
// the shutdown already left uncertain is not settled either.
func TestFactoryAFailedCollectionStillAsks(t *testing.T) {
	old := factoryTurnCollectPoll
	factoryTurnCollectPoll = time.Millisecond
	t.Cleanup(func() { factoryTurnCollectPoll = old })

	for _, tc := range []struct {
		name string
		turn string
		left string
	}{
		{"turn not named", `{"last":{"turnId":"turn-0","stopReason":"end_turn"}}`, "dispatched"},
		{"another turn running", `{"running":{"turnId":"turn-9"}}`, "dispatched"},
		{"uncertain from a shutdown", `{"last":{"turnId":"turn-0","stopReason":"end_turn"}}`, "uncertain"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newTurnFixture(t, "failed-collect-"+strings.ReplaceAll(tc.name, " ", "-"))
			fx.item.Approvals = []FactoryApproval{{Plan: "plan", Spec: "spec"}}
			var item FactoryItem
			if tc.left == "uncertain" {
				item = shutdownUncertainItem(t, fx)
			} else {
				if err := fx.ctrl.recordWorkerTurn(fx.item.ID, "op1", "turn-1", &FactoryPreTurn{OldFinalID: "final:turn-0", StackIndex: 1}); err != nil {
					t.Fatal(err)
				}
				item = storeItem(t, fx.store, fx.item.ID)
			}
			fx.tr.stackResult = turnStack(t, "turn-1", "the report")
			fx.tr.results = map[string]json.RawMessage{
				"session/turn":   json.RawMessage(tc.turn),
				"session/status": json.RawMessage(`{}`),
			}
			effects := &turnCollectEffects{fleet: fx.fleet, workers: fx.workers()}
			c := NewFactoryController(fx.store, effects, time.Now)
			fx.fleet.SetFactoryController(c)
			c.admitAfterRecovery()
			if _, err := c.reconcile(context.Background(), item, false, ""); err != nil {
				t.Fatalf("recovery pass: %v", err)
			}
			awaitCollector(t, c, "op1")

			got := storeItem(t, fx.store, fx.item.ID)
			last := got.Effects[len(got.Effects)-1]
			if last.Status != "uncertain" {
				t.Fatalf("the failed collection left the step %q: %+v", last.Status, last)
			}
			if last.Outcome != nil {
				t.Fatalf("the failed collection completed the step on a guess: %+v", last.Outcome)
			}
			if got.Decision == nil || got.Decision.Kind != "recovery" {
				t.Fatalf("the failed collection left no recovery decision: %+v", got.Decision)
			}
			if got.State != "needs_input" {
				t.Fatalf("state = %q, want the item waiting on the recovery decision", got.State)
			}
		})
	}
}

// TestFactoryCollectedTurnCompletesAStepAHandoverLeftUncertain: a step an
// image before this one left uncertain because the bridge shut down before its
// turn ended is completed by the next image's collection too: the turn the
// journal names is proof of what the step did, and the recovery decision the
// shutdown raised is cleared, journalled as a collection.
func TestFactoryCollectedTurnCompletesAStepAHandoverLeftUncertain(t *testing.T) {
	old := factoryTurnCollectPoll
	factoryTurnCollectPoll = time.Millisecond
	t.Cleanup(func() { factoryTurnCollectPoll = old })

	fx := newTurnFixture(t, "left-uncertain")
	fx.item.Approvals = []FactoryApproval{{Plan: "plan", Spec: "spec"}}
	uncertain := shutdownUncertainItem(t, fx)
	finishedTurn(fx, t)

	item := collectTurn(t, fx, uncertain, "op1")
	last := item.Effects[len(item.Effects)-1]
	if last.Status != "completed" {
		t.Fatalf("the collected turn's step was left %q: %+v", last.Status, last)
	}
	if last.Outcome == nil || !last.Outcome.Confirmed || last.Outcome.Report == nil || last.Outcome.Report.Outcome != "complete" {
		t.Fatalf("the step did not complete with the turn's outcome: %+v", last.Outcome)
	}
	if item.Decision != nil {
		t.Fatalf("the recovery decision the shutdown raised was left in place: %+v", item.Decision)
	}
	if item.State == "needs_input" || item.State == "recovering" {
		t.Fatalf("the item was left waiting for a person after its step completed: %q", item.State)
	}
	found := false
	for _, h := range item.History {
		if h.Kind == "collected" && h.EffectID == "op1" {
			found = true
		}
	}
	if !found {
		t.Fatalf("the journal does not record the collection of the uncertain step: %+v", item.History)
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
