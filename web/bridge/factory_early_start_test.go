package bridge

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

// earlyPublishedNeed shapes need as the parent of an early start (D1): Round 1
// published a clean head onto an open delivery pull request, and ci says what
// its checks last read. A state other than "checking" models a need that has not
// published Round 1 yet when ci is nil.
func earlyPublishedNeed(t *testing.T, s *FactoryStore, need FactoryItem, state, ci string, now time.Time) FactoryItem {
	t.Helper()
	head := "head-" + need.ID
	saved, err := s.Update(need.ID, "early-start-"+need.ID+"-"+state+"-"+ci, need.Version, json.RawMessage(`{"earlyStart":true}`), func(dst *FactoryItem) error {
		dst.State = state
		dst.PRs = []FactoryPR{{Number: 1, NodeID: "node-" + dst.ID, HeadRef: dst.Branch, BaseRef: "main", HeadSHA: head, BaseSHA: "base", State: "open", Mergeable: "clean"}}
		if ci != "" {
			r := FactoryRound{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: head, TreeSHA: "tree", StartedAt: now}
			switch ci {
			case "green":
				r.CI = &FactoryCI{HeadSHA: head, Complete: true, Checks: []FactoryCheck{{Key: conflictCheck, SHA: head, Status: "completed", Conclusion: "success"}}}
			case "pending":
				r.CI = &FactoryCI{HeadSHA: head, Complete: false, Checks: []FactoryCheck{{Key: conflictCheck, SHA: head, Status: "in_progress"}}}
			}
			dst.Rounds = []FactoryRound{r}
			dst.Effects = []FactoryEffect{
				{ID: "implement-" + need.ID, Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1},
				{ID: "publish-" + need.ID, Kind: "publish", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1,
					Outcome: &FactoryOutcome{EffectID: "publish-" + need.ID, Confirmed: true, HeadSHA: head, TreeSHA: "tree"}},
			}
		}
		return nil
	}, now)
	if err != nil {
		t.Fatalf("shape need %s early: %v", need.Title, err)
	}
	return saved
}

// earlyStartLoop builds a journal with one need and a dependent that builds on
// it, ready to be scheduled.
func earlyStartLoop(t *testing.T, now time.Time) (*FactoryStore, *FactoryController, FactoryItem, FactoryItem) {
	t.Helper()
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	f := &loopEffects{store: s, observation: FactoryObservation{BaseSHA: "base"}}
	c := NewFactoryController(s, f, func() time.Time { return now })
	t.Cleanup(func() { _ = c.Quiesce() })
	need := queueItem(t, c, s, "need", now)
	dependent := needsDependent(t, c, s, "dependent", need.ID, now.Add(time.Minute))
	c.admitAfterRecovery()
	return s, c, need, dependent
}

// assertEarlyStartStarts proves the dependent starts on the published need: its
// base is stacked first, then it spawns an implementer.
func assertEarlyStartStarts(t *testing.T, c *FactoryController, s *FactoryStore, dependentID string) {
	t.Helper()
	stacked := startScheduled(t, c, s, dependentID)
	if len(stacked.Effects) != 1 || stacked.Effects[0].Kind != "stack" || stacked.Stack == nil || stacked.Decision != nil {
		t.Fatalf("the dependent did not stack on the published need: effects %+v, stack %+v, decision %+v", stacked.Effects, stacked.Stack, stacked.Decision)
	}
	started := startScheduled(t, c, s, dependentID)
	if len(started.Effects) != 2 || started.Effects[1].Kind != "spawn" || started.Decision != nil {
		t.Fatalf("the dependent did not start on the published need: effects %+v, decision %+v", started.Effects, started.Decision)
	}
}

// TestEarlyStartAllowsChildAfterRound1PublishWithPendingCI proves a queued item
// starts once its need published Round 1 cleanly onto an open pull request,
// although its checks are still running (D1).
func TestEarlyStartAllowsChildAfterRound1PublishWithPendingCI(t *testing.T) {
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	s, c, need, dependent := earlyStartLoop(t, now)
	earlyPublishedNeed(t, s, need, "checking", "pending", now)

	assertEarlyStartStarts(t, c, s, dependent.ID)
}

// TestEarlyStartAllowsChildAfterRound1PublishWithGreenCI proves the same start
// once the published Round 1 checks are green (D1).
func TestEarlyStartAllowsChildAfterRound1PublishWithGreenCI(t *testing.T) {
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	s, c, need, dependent := earlyStartLoop(t, now)
	earlyPublishedNeed(t, s, need, "checking", "green", now)

	assertEarlyStartStarts(t, c, s, dependent.ID)
}

// TestEarlyStartBlocksChildBeforeRound1Publish proves a need that has not
// published Round 1 keeps its dependent queued, and that publishing Round 1 is
// what lets the dependent start (D1).
func TestEarlyStartBlocksChildBeforeRound1Publish(t *testing.T) {
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	s, c, need, dependent := earlyStartLoop(t, now)
	unpublished := earlyPublishedNeed(t, s, need, "implementing", "", now)

	waiting := startScheduled(t, c, s, dependent.ID)
	if waiting.State != "queued" || len(waiting.Effects) != 0 || waiting.Stack != nil || waiting.Decision != nil {
		t.Fatalf("the dependent moved before its need published Round 1: state %q, effects %+v, stack %+v, decision %+v", waiting.State, waiting.Effects, waiting.Stack, waiting.Decision)
	}

	earlyPublishedNeed(t, s, unpublished, "checking", "pending", now)
	assertEarlyStartStarts(t, c, s, dependent.ID)
}

// TestEarlyStartStillBlocksSetReadyUntilParentMerges proves early start does not
// loosen the ready gate (D2): a dependent whose need has only published Round 1
// derives no set_ready, and the parent merging is what lets it go ready.
func TestEarlyStartStillBlocksSetReadyUntilParentMerges(t *testing.T) {
	f := newRestackFixture(t)
	atReadyBoundary(t, f)
	head := f.needAt
	published, err := f.store.Update(f.need.ID, "early-start-"+head, f.need.Version, json.RawMessage(`{"earlyStart":true}`), func(dst *FactoryItem) error {
		dst.State = "checking"
		dst.PRs = []FactoryPR{{Number: 1, NodeID: "node-need", HeadRef: dst.Branch, BaseRef: "main", HeadSHA: head, BaseSHA: f.base, State: "open", Mergeable: "clean"}}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: f.base, HeadSHA: head, TreeSHA: "tree", StartedAt: f.now}}
		dst.Effects = append(dst.Effects, FactoryEffect{ID: "publish-need", Kind: "publish", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1,
			Outcome: &FactoryOutcome{EffectID: "publish-need", Confirmed: true, HeadSHA: head, TreeSHA: "tree"}})
		return nil
	}, f.now)
	if err != nil {
		t.Fatalf("shape the need early start: %v", err)
	}
	f.need = published
	if !factoryNeedStartSatisfied(published) {
		t.Fatalf("the need is not start-satisfied: %+v", published)
	}
	if factoryReadyNeedsMet(f.ctrl.factoryNeedView(), f.dep) {
		t.Fatal("a ready dependent's needs read as met before the parent merged")
	}

	waiting := f.schedule()
	if waiting.State == "ready" {
		t.Fatalf("a dependent became ready while its parent was only early-started: %+v", waiting)
	}
	for _, e := range waiting.Effects {
		if e.Kind == "set_ready" {
			t.Fatalf("a dependent derived set_ready before its parent merged: %+v", waiting.Effects)
		}
	}

	needMergedIntoMain(t, f)
	f.dep = waiting
	// The controller's retarget moves the dependent onto the target branch once
	// its need merges; the stack records the need as merged, so no restack is
	// owed and set_ready is the next step.
	mergedDep, err := f.store.Update(waiting.ID, "early-start-parent-merged", waiting.Version, json.RawMessage(`{"merged":true}`), func(dst *FactoryItem) error {
		dst.Stack = &FactoryStack{BaseBranch: "main", Kind: factoryStackTarget, State: factoryStackStacked, Needs: []FactoryStackNeed{{ItemID: f.need.ID, Merged: true}}}
		dst.PRs[len(dst.PRs)-1].BaseRef = "main"
		return nil
	}, f.now)
	if err != nil {
		t.Fatalf("retarget the dependent after the parent merged: %v", err)
	}
	f.dep = mergedDep
	if !factoryReadyNeedsMet(f.ctrl.factoryNeedView(), mergedDep) {
		t.Fatal("the needs are still not met after the parent merged")
	}
	ready := f.schedule()
	if e := f.lastEffect(ready); e.Kind != "set_ready" {
		t.Fatalf("the dependent derived %+v after its parent merged, want set_ready", e)
	}
}

// earlyStartDependentWith creates and approves one dependent on needID whose
// configuration states earlyStart as early (nil leaves it enabled) and records
// its edge.
func earlyStartDependentWith(t *testing.T, c *FactoryController, s *FactoryStore, name, needID string, early *bool, now time.Time) FactoryItem {
	t.Helper()
	req := factoryReq()
	req.RequestID = "create-" + name
	req.Title = name
	req.Config.TargetBranch = "main"
	req.Config.EarlyStart = early
	draft, err := s.Create(req, now)
	if err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	approved, err := c.Command(context.Background(), draft.ID, FactoryCommand{RequestID: "approve-" + name, Kind: "approve", ExpectedVersion: draft.Version})
	if err != nil {
		t.Fatalf("approve %s: %v", name, err)
	}
	if _, err := factoryEdgesOf(t, c, s, approved.ID, "edges-"+name, []string{needID}, nil); err != nil {
		t.Fatalf("give %s its need: %v", name, err)
	}
	saved, err := s.Get(approved.ID)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

// TestEarlyStartRespectsOptOutFlag proves earlyStart: false keeps the old gate: a
// dependent with the flag off waits until its need is met, while one with it on
// starts on the published Round 1 (D3).
func TestEarlyStartRespectsOptOutFlag(t *testing.T) {
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	f := &loopEffects{store: s, observation: FactoryObservation{BaseSHA: "base"}}
	c := NewFactoryController(s, f, func() time.Time { return now })
	defer c.Quiesce()
	need := queueItem(t, c, s, "need", now)
	off := false
	optedOut := earlyStartDependentWith(t, c, s, "opted-out", need.ID, &off, now.Add(time.Minute))
	enabled := earlyStartDependentWith(t, c, s, "enabled", need.ID, nil, now.Add(2*time.Minute))
	c.admitAfterRecovery()
	earlyPublishedNeed(t, s, need, "checking", "pending", now)

	waiting := startScheduled(t, c, s, optedOut.ID)
	if waiting.State != "queued" || len(waiting.Effects) != 0 || waiting.Stack != nil || waiting.Decision != nil {
		t.Fatalf("an opted-out dependent moved before its need was met: state %q, effects %+v, stack %+v, decision %+v", waiting.State, waiting.Effects, waiting.Stack, waiting.Decision)
	}
	assertEarlyStartStarts(t, c, s, enabled.ID)
}
