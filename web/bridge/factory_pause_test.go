package bridge

// The admission gate: while the host is paused no effect crosses from prepared
// to dispatched, work already in flight settles, and a resume dispatches the
// same item on the next pass. The gate is one consultation at the only
// prepared→dispatched seam, so a pause is "not now" and never a failed step.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// pauseEffects is a FactoryEffects that records the effects it is asked to run.
// A nil release runs at once; a closed one blocks until it is closed, so a test
// can hold an effect in flight.
type pauseEffects struct {
	entered chan FactoryEffect
	ran     chan FactoryEffect
	release chan struct{}
}

func newPauseEffects() *pauseEffects {
	return &pauseEffects{entered: make(chan FactoryEffect, 8), ran: make(chan FactoryEffect, 8)}
}

func (p *pauseEffects) Execute(ctx context.Context, _ FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
	if p.entered != nil {
		p.entered <- e
	}
	if p.release != nil {
		select {
		case <-p.release:
		case <-ctx.Done():
		}
	}
	if p.ran != nil {
		p.ran <- e
	}
	return FactoryOutcome{EffectID: e.ID, Confirmed: true, HeadSHA: "head", TreeSHA: "tree"}, nil
}

func (p *pauseEffects) Observe(context.Context, FactoryItem) (FactoryObservation, error) {
	return FactoryObservation{}, nil
}

// pauseStoreItem journals one item in state whose newest effect is effect.
func pauseStoreItem(t *testing.T, s *FactoryStore, state string, effect FactoryEffect) FactoryItem {
	t.Helper()
	created, err := s.Create(factoryReq(), time.Now())
	if err != nil {
		t.Fatalf("create the item: %v", err)
	}
	req := factoryReq()
	req.Config.TargetBranch = "main"
	item, err := s.Update(created.ID, "seed", created.Version, json.RawMessage(`{"seed":true}`), func(dst *FactoryItem) error {
		dst.State = state
		dst.Branch = "marshal/factory/" + created.ID
		dst.BaseSHA = "base"
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: time.Now()}}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base"}}
		dst.Effects = []FactoryEffect{effect}
		return nil
	}, time.Now())
	if err != nil {
		t.Fatalf("seed the item: %v", err)
	}
	return item
}

// pauseNeverRan fails when the adapter was reached at all.
func pauseNeverRan(t *testing.T, p *pauseEffects, what string) {
	t.Helper()
	select {
	case e := <-p.ran:
		t.Fatalf("%s: effect %s reached the adapter", what, e.ID)
	case <-time.After(100 * time.Millisecond):
	}
}

// TestFactoryPauseLeavesAnEffectPrepared: a would-be dispatchable step keeps its
// prepared effect, the item does not move, and the adapter is never called.
func TestFactoryPauseLeavesAnEffectPrepared(t *testing.T) {
	ctx := ctlContext(t)
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	effects := newPauseEffects()
	controller := NewFactoryController(s, effects, time.Now)

	item := pauseStoreItem(t, s, "implementing", FactoryEffect{ID: "op1", Kind: "publish", Status: "prepared", Round: 1, ApprovalRevision: 1, ExpectedBase: "base"})
	if _, err := controller.SetFactoryPause(true, "alec", "holding the line"); err != nil {
		t.Fatalf("pause: %v", err)
	}

	if err := controller.dispatchIfLaneFree(ctx, item, item.Effects[0]); err != nil {
		t.Fatalf("a refused dispatch must report nothing was started, got %v", err)
	}
	pauseNeverRan(t, effects, "a paused step")

	saved, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := saved.Effects[len(saved.Effects)-1]; got.Status != "prepared" {
		t.Fatalf("the held effect is %q, want it left prepared", got.Status)
	}
	if saved.Version != item.Version || saved.State != item.State {
		t.Fatalf("the item moved while paused: version %d→%d state %q→%q", item.Version, saved.Version, item.State, saved.State)
	}
	if len(saved.History) != len(item.History) {
		t.Fatalf("a pause journaled a step: history %d→%d", len(item.History), len(saved.History))
	}
}

// TestFactoryPauseLetsInFlightWorkSettle: an effect that was already dispatched
// still reports while the host is paused, and its outcome is recorded.
func TestFactoryPauseLetsInFlightWorkSettle(t *testing.T) {
	ctx := ctlContext(t)
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	effects := newPauseEffects()
	effects.release = make(chan struct{})
	controller := NewFactoryController(s, effects, time.Now)

	item := pauseStoreItem(t, s, "implementing", FactoryEffect{ID: "op1", Kind: "publish", Status: "prepared", Round: 1, ApprovalRevision: 1, ExpectedBase: "base"})

	done := make(chan error, 1)
	go func() { done <- controller.dispatch(ctx, item, item.Effects[0]) }()
	select {
	case <-effects.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the in-flight effect never reached the adapter")
	}

	// The host pauses while the turn is running: the turn is not aborted, and
	// its outcome is still the journal's.
	if _, err := controller.SetFactoryPause(true, "alec", "after the step started"); err != nil {
		t.Fatalf("pause: %v", err)
	}
	close(effects.release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("the in-flight dispatch reported %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the in-flight effect never settled while paused")
	}

	saved, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	last := saved.Effects[len(saved.Effects)-1]
	if last.Status != "completed" || last.Outcome == nil || !last.Outcome.Confirmed {
		t.Fatalf("the in-flight outcome was not recorded: status %q outcome %+v", last.Status, last.Outcome)
	}
}

// TestFactoryResumeDispatchesTheSameItem: the resume clears the gate, and the
// next pass dispatches the step that was held.
func TestFactoryResumeDispatchesTheSameItem(t *testing.T) {
	ctx := ctlContext(t)
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	effects := newPauseEffects()
	controller := NewFactoryController(s, effects, time.Now)

	item := pauseStoreItem(t, s, "implementing", FactoryEffect{ID: "op1", Kind: "publish", Status: "prepared", Round: 1, ApprovalRevision: 1, ExpectedBase: "base"})
	if _, err := controller.SetFactoryPause(true, "alec", "wait"); err != nil {
		t.Fatalf("pause: %v", err)
	}
	if err := controller.dispatchIfLaneFree(ctx, item, item.Effects[0]); err != nil {
		t.Fatalf("held dispatch: %v", err)
	}
	pauseNeverRan(t, effects, "a paused step")

	if _, err := controller.SetFactoryPause(false, "", "resume"); err != nil {
		t.Fatalf("resume: %v", err)
	}
	saved, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := controller.dispatchIfLaneFree(ctx, saved, saved.Effects[len(saved.Effects)-1]); err != nil {
		t.Fatalf("dispatch after resume: %v", err)
	}
	select {
	case e := <-effects.ran:
		if e.ID != "op1" {
			t.Fatalf("dispatched %+v, want the held op1", e)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the held step was never dispatched after the resume")
	}
}

// TestFactoryPauseIsDurableAcrossAController: a replacement controller over the
// same store reads the pause and holds the same step.
func TestFactoryPauseIsDurableAcrossAController(t *testing.T) {
	ctx := ctlContext(t)
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	first := NewFactoryController(s, newPauseEffects(), time.Now)
	if _, err := first.SetFactoryPause(true, "alec", "across a restart"); err != nil {
		t.Fatalf("pause: %v", err)
	}

	effects := newPauseEffects()
	next := NewFactoryController(s, effects, time.Now)
	next.refreshPause()
	if next.factoryPause() == nil {
		t.Fatal("the replacement controller did not read the persisted pause")
	}
	item := pauseStoreItem(t, s, "implementing", FactoryEffect{ID: "op2", Kind: "publish", Status: "prepared", Round: 1, ApprovalRevision: 1, ExpectedBase: "base"})
	if err := next.dispatchIfLaneFree(ctx, item, item.Effects[0]); err != nil {
		t.Fatalf("held dispatch: %v", err)
	}
	pauseNeverRan(t, effects, "a step on the replaced controller")
	if saved, err := s.Get(item.ID); err != nil || saved.Effects[0].Status != "prepared" {
		t.Fatalf("after the replacement = %+v %v, want the step still prepared", saved.Effects, err)
	}
}

// TestFactoryPauseIsVisibleBeforeTheFirstPass: a restart during a pause does
// not report a running factory until the first tick refreshes the mirror.
// Health and the queue read the same mirror the admission gate does, so a
// replacement controller must load the durable pause before either is asked.
func TestFactoryPauseIsVisibleBeforeTheFirstPass(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	first := NewFactoryController(s, newPauseEffects(), time.Now)
	if _, err := first.SetFactoryPause(true, "alec", "across a restart"); err != nil {
		t.Fatalf("pause: %v", err)
	}

	next := NewFactoryController(s, newPauseEffects(), time.Now)
	if next.factoryPause() == nil {
		t.Fatal("the replacement controller did not load the persisted pause")
	}
	health := next.Health()
	if health.Scheduler != factorySchedulerPaused || health.Pause == nil || !health.Pause.Paused {
		t.Fatalf("health = %+v, want the persisted pause before the first pass", health)
	}
	if !next.Queue().Paused {
		t.Fatal("the queue did not report the persisted pause")
	}
}

// TestFactoryPauseHoldsAContinuation: the gate covers the continuation path
// too, so a prepared delegated turn is held and not journaled as sent.
func TestFactoryPauseHoldsAContinuation(t *testing.T) {
	ctx := ctlContext(t)
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	controller := NewFactoryController(s, newPauseEffects(), time.Now)

	effect := FactoryEffect{
		ID: "op1", Kind: "implement", Status: "dispatched", Round: 1, ApprovalRevision: 1, ExpectedBase: "base",
		Delegated: &FactoryDelegatedTurn{
			EffectID: "op1", WorkerID: "w1", SessionID: "s1", ParentTurnID: "t1",
			ContinuationID: "c1", State: factoryDelegatedPrepared,
		},
	}
	item := pauseStoreItem(t, s, "implementing", effect)
	if _, err := controller.SetFactoryPause(true, "alec", "hold the continuation"); err != nil {
		t.Fatalf("pause: %v", err)
	}

	started, err := controller.dispatchContinuation(ctx, item, effect)
	if err != nil {
		t.Fatalf("a paused continuation reported a failure: %v", err)
	}
	if started {
		t.Fatal("a paused continuation was started")
	}
	saved, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	last := saved.Effects[len(saved.Effects)-1]
	if last.Delegated == nil || last.Delegated.State != factoryDelegatedPrepared {
		t.Fatalf("the held continuation = %+v, want it left prepared", last.Delegated)
	}
	for _, event := range saved.History {
		if event.Kind == "continuation_dispatched" {
			t.Fatalf("a paused continuation was journaled as sent: %+v", event)
		}
	}
}

// TestFactoryPauseFailsOpenOnACorruptSettingsFile: a settings record that cannot
// be read is not a pause, so the gate admits.
func TestFactoryPauseFailsOpenOnACorruptSettingsFile(t *testing.T) {
	ctx := ctlContext(t)
	dir := t.TempDir()
	s, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	effects := newPauseEffects()
	controller := NewFactoryController(s, effects, time.Now)

	if err := os.WriteFile(filepath.Join(dir, factoryHostSettingsFile), []byte(`{"lanes":`), 0600); err != nil {
		t.Fatalf("write the corrupt settings: %v", err)
	}
	controller.refreshPause()
	if pause := controller.factoryPause(); pause != nil {
		t.Fatalf("a corrupt settings file became a pause: %+v", pause)
	}
	item := pauseStoreItem(t, s, "implementing", FactoryEffect{ID: "op1", Kind: "publish", Status: "prepared", Round: 1, ApprovalRevision: 1, ExpectedBase: "base"})
	if err := controller.dispatchIfLaneFree(ctx, item, item.Effects[0]); err != nil {
		t.Fatalf("dispatch with a corrupt settings file: %v", err)
	}
	select {
	case e := <-effects.ran:
		if e.ID != "op1" {
			t.Fatalf("dispatched %+v, want op1", e)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a corrupt settings file held the gate shut")
	}
}
