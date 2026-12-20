package bridge

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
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

// earlyPublishedOn shapes need as a parent whose Round 1 published head/tree
// cleanly onto an open delivery pull request based on base, with the checks ci
// last read on that head.
func earlyPublishedOn(t *testing.T, s *FactoryStore, need FactoryItem, head, tree, base, ci string, now time.Time) FactoryItem {
	t.Helper()
	saved, err := s.Update(need.ID, "early-start-"+head, need.Version, json.RawMessage(`{"earlyStart":true}`), func(dst *FactoryItem) error {
		dst.State = "checking"
		dst.BaseSHA = base
		dst.PRs = []FactoryPR{{Number: 1, NodeID: "node-" + dst.ID, HeadRef: dst.Branch, BaseRef: "main", HeadSHA: head, BaseSHA: base, State: "open", Mergeable: "clean"}}
		r := FactoryRound{Number: 1, ApprovalRevision: 1, BaseSHA: base, HeadSHA: head, TreeSHA: tree, StartedAt: now}
		switch ci {
		case "green":
			r.CI = &FactoryCI{HeadSHA: head, Complete: true, Checks: []FactoryCheck{{Key: conflictCheck, SHA: head, Status: "completed", Conclusion: "success"}}}
		case "pending":
			r.CI = &FactoryCI{HeadSHA: head, Complete: false, Checks: []FactoryCheck{{Key: conflictCheck, SHA: head, Status: "in_progress"}}}
		}
		dst.Rounds = []FactoryRound{r}
		dst.Effects = []FactoryEffect{
			{ID: "implement-" + dst.ID, Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "implement-" + dst.ID, Confirmed: true}},
			{ID: "publish-" + dst.ID, Kind: "publish", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1,
				Outcome: &FactoryOutcome{EffectID: "publish-" + dst.ID, Confirmed: true, HeadSHA: head, TreeSHA: tree}},
		}
		return nil
	}, now)
	if err != nil {
		t.Fatalf("publish need %s: %v", need.Title, err)
	}
	return saved
}

// earlyRound2 appends the parent's repair Round 2 at head/tree, which moves the
// delivery pull request's head onto it.
func earlyRound2(t *testing.T, s *FactoryStore, need FactoryItem, head, tree string, now time.Time) FactoryItem {
	t.Helper()
	saved, err := s.Update(need.ID, "early-start-round2-"+head, need.Version, json.RawMessage(`{"round2":true}`), func(dst *FactoryItem) error {
		dst.Rounds = append(dst.Rounds, FactoryRound{Number: 2, ApprovalRevision: 1, BaseSHA: dst.BaseSHA, HeadSHA: head, TreeSHA: tree, StartedAt: now})
		dst.PRs[len(dst.PRs)-1].HeadSHA = head
		dst.Effects = append(dst.Effects, FactoryEffect{ID: "publish-2", Kind: "publish", Status: "completed", WorkerRole: "implementer", Round: 2, ApprovalRevision: 1,
			Outcome: &FactoryOutcome{EffectID: "publish-2", Confirmed: true, HeadSHA: head, TreeSHA: tree}})
		return nil
	}, now)
	if err != nil {
		t.Fatalf("publish need Round 2: %v", err)
	}
	return saved
}

// attachEarlyImplementer registers the worker whose checkout the child's restack
// runs in.
func attachEarlyImplementer(t *testing.T, f *restackFixture, item FactoryItem, worker FactoryWorker, project string) {
	t.Helper()
	if err := f.fleet.ws.PutAgent(Agent{ID: worker.AgentID, SessionID: worker.SessionID, Project: project, SourceKind: "git", SourceRef: item.RepoID, FactoryItemID: item.ID, FactoryRole: worker.Role, FactorySpawnEffectID: worker.SpawnEffectID}); err != nil {
		t.Fatal(err)
	}
	child := &Child{Transport: newFakeAgent()}
	f.fleet.runtimes[worker.AgentID] = &agentRuntime{id: worker.AgentID, root: project, reg: NewRegistry(child), sessionID: worker.SessionID, sourceKind: "git"}
	f.fleet.sessionAgent[worker.SessionID] = worker.AgentID
}

// TestEarlyStartRestacksCleanlyAfterParentRound2 proves the whole early-start
// flow end to end (D1, D2): the parent's Round 1 publishes, the child starts
// on it, the parent pushes a repair Round 2, and the child restacks cleanly
// onto Round 2 without a conflict decision or a restack loop.
func TestEarlyStartRestacksCleanlyAfterParentRound2(t *testing.T) {
	f := newRestackJournal(t)
	need := f.queue("need")
	dep := f.queueNeeding("dependent", need.ID)

	// The parent's Round 1: one commit on its own branch.
	gitText(t, f.work, "checkout", "-b", need.Branch, "main")
	setLine(t, f.work, "line 12", "line 12 need")
	gitText(t, f.work, "add", "-A")
	gitText(t, f.work, "commit", "-m", "need work")
	gitText(t, f.work, "push", "origin", need.Branch)
	needHead1 := gitText(t, f.work, "rev-parse", "HEAD")
	needTree1 := gitText(t, f.work, "rev-parse", "HEAD^{tree}")
	gitText(t, f.work, "checkout", "main")
	need = earlyPublishedOn(t, f.store, need, needHead1, needTree1, f.base, "pending", f.now)

	// The child starts early on the published Round 1: its base is stacked on
	// the parent's branch at Round 1, then the implementer spawns.
	f.dep = dep
	stacked := f.schedule()
	if len(stacked.Effects) != 1 || stacked.Effects[0].Kind != "stack" || stacked.Effects[0].Status != "completed" || stacked.Stack == nil || stacked.Decision != nil {
		t.Fatalf("the child did not stack on the published Round 1: effects %+v, stack %+v, decision %+v", stacked.Effects, stacked.Stack, stacked.Decision)
	}
	if stacked.BaseSHA != needHead1 {
		t.Fatalf("the child's base is %q, want the parent's Round 1 head %q", stacked.BaseSHA, needHead1)
	}
	started := f.schedule()
	if len(started.Effects) != 2 || started.Effects[1].Kind != "spawn" || started.Effects[1].Status != "completed" {
		t.Fatalf("the child did not start early: effects %+v", started.Effects)
	}
	worker := started.Workers[len(started.Workers)-1]

	// The child's own work: one commit on top of the parent's Round 1, in the
	// checkout its implementer holds.
	depWork := filepath.Join(t.TempDir(), "dependent")
	gitText(t, "", "clone", f.bare, depWork)
	gitText(t, depWork, "config", "user.email", "test@example.com")
	gitText(t, depWork, "config", "user.name", "Test")
	gitText(t, depWork, "checkout", "-B", started.Branch, needHead1)
	setLine(t, depWork, "line 10", "line 10 dependent")
	gitText(t, depWork, "add", "f.txt")
	gitText(t, depWork, "commit", "-m", "the child's work")
	gitText(t, depWork, "push", "origin", started.Branch)
	depHead1 := gitText(t, depWork, "rev-parse", "HEAD")
	depTree1 := gitText(t, depWork, "rev-parse", "HEAD^{tree}")
	attachEarlyImplementer(t, f, started, worker, depWork)

	// The child's Round 1 is published and parked, waiting for its checks.
	stack := *started.Stack
	stack.State = factoryStackStacked
	child, err := f.store.Update(started.ID, "child-published", started.Version, json.RawMessage(`{"published":true}`), func(dst *FactoryItem) error {
		dst.State = "checking"
		dst.Stack = &stack
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: needHead1, HeadSHA: depHead1, TreeSHA: depTree1, StartedAt: f.now}}
		dst.PRs = []FactoryPR{{Number: 2, NodeID: "node-dep", HeadRef: dst.Branch, BaseRef: need.Branch, HeadSHA: depHead1, BaseSHA: needHead1, State: "open", Draft: true}}
		dst.Workers = []FactoryWorker{worker}
		dst.Effects = append(dst.Effects,
			FactoryEffect{ID: "implement-child-1", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "implement-child-1", Confirmed: true}},
			FactoryEffect{ID: "publish-child-1", Kind: "publish", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "publish-child-1", Confirmed: true, HeadSHA: depHead1, TreeSHA: depTree1}},
			FactoryEffect{ID: "park-child-1", Kind: "park", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Worker: &worker, Outcome: &FactoryOutcome{EffectID: "park-child-1", Confirmed: true}},
		)
		return nil
	}, f.now)
	if err != nil {
		t.Fatalf("publish the child's Round 1: %v", err)
	}

	// The parent pushes a repair Round 2: another commit on its branch,
	// cleanly apart from the child's own work.
	gitText(t, f.work, "checkout", need.Branch)
	setLine(t, f.work, "line 14", "line 14 need repaired")
	gitText(t, f.work, "add", "-A")
	gitText(t, f.work, "commit", "-m", "need repair")
	gitText(t, f.work, "push", "origin", need.Branch)
	needHead2 := gitText(t, f.work, "rev-parse", "HEAD")
	needTree2 := gitText(t, f.work, "rev-parse", "HEAD^{tree}")
	gitText(t, f.work, "checkout", "main")
	need = earlyRound2(t, f.store, need, needHead2, needTree2, f.now)
	if !factoryNeedStartSatisfied(need) {
		t.Fatalf("the parent stopped being start-satisfied after Round 2: %+v", need)
	}
	f.effects.observedBase = needHead2
	f.dep = child

	// The child restacks cleanly onto Round 2.
	restacked := f.restacked()
	if restacked.Decision != nil {
		t.Fatalf("restacking onto Round 2 raised %+v, want a clean restack", restacked.Decision)
	}
	last := f.lastEffect(restacked)
	if last.Kind != "restack" || last.Status != "completed" || last.Outcome == nil || last.Outcome.Error != "" {
		t.Fatalf("the child derived %+v, want a completed clean restack onto Round 2", last)
	}
	if restacked.Stack == nil || len(restacked.Stack.Needs) != 1 || restacked.Stack.Needs[0].HeadSHA != needHead2 || restacked.Stack.State != factoryStackStacked {
		t.Fatalf("the stack is %+v, want the need at Round 2 %q and stacked", restacked.Stack, needHead2)
	}
	if restacked.BaseSHA != needHead2 {
		t.Fatalf("the restacked base is %q, want the parent's Round 2 head %q", restacked.BaseSHA, needHead2)
	}
	if len(restacked.PRs) == 0 || restacked.PRs[len(restacked.PRs)-1].BaseSHA != needHead2 {
		t.Fatalf("the child's pull request did not move onto Round 2: %+v", restacked.PRs)
	}
	r := restacked.Rounds[len(restacked.Rounds)-1]
	if parents := strings.Fields(gitText(t, f.bare, "rev-list", "--parents", "-n", "1", r.HeadSHA)); len(parents) != 2 || parents[1] != needHead2 {
		t.Fatalf("the restacked head %s has parents %v, want the parent's Round 2 head %s", r.HeadSHA, parents, needHead2)
	}
	if got := f.pushed(restacked.Branch); got != r.HeadSHA {
		t.Fatalf("the remote branch is at %q, want the restacked head %q", got, r.HeadSHA)
	}
	for _, ev := range restacked.History {
		if ev.Kind == "conflict" || ev.Kind == "restack_conflict" {
			t.Fatalf("a clean restack journalled %+v", ev)
		}
	}

	// No restack is due again: the stack records Round 2, so the next boundary
	// derives no restack loop.
	obs, err := f.effects.Observe(context.Background(), restacked)
	if err != nil {
		t.Fatal(err)
	}
	if factoryRestackDue(f.ctrl.factoryNeedView(), restacked, obs) {
		t.Fatal("a restack is still due after the child restacked onto Round 2")
	}
	next, e, err := AdvanceFactory(restacked, obs, f.now)
	if err != nil {
		t.Fatal(err)
	}
	if next.Decision != nil {
		t.Fatalf("the restacked child raised %+v", next.Decision)
	}
	if e != nil && e.Kind == "restack" {
		t.Fatalf("the child derived a second restack: %+v", e)
	}
}

// TestEarlyStartRespectsHostToggle proves the host's stackedEarlyStart setting
// governs early start for its items (D3): an explicit false keeps a dependent
// queued until its need merges, and the absent default enables it again.
func TestEarlyStartRespectsHostToggle(t *testing.T) {
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	t.Run("host off blocks early start", func(t *testing.T) {
		s, c, need, dependent := earlyStartLoop(t, now)
		off := false
		if _, _, err := s.PutHostSettings(FactoryHostSettings{Lanes: 1, StackedEarlyStart: &off}, ""); err != nil {
			t.Fatalf("host early start off: %v", err)
		}
		earlyPublishedNeed(t, s, need, "checking", "pending", now)

		waiting := startScheduled(t, c, s, dependent.ID)
		if waiting.State != "queued" || len(waiting.Effects) != 0 || waiting.Stack != nil || waiting.Decision != nil {
			t.Fatalf("a dependent started with the host toggle off: state %q, effects %+v, stack %+v, decision %+v", waiting.State, waiting.Effects, waiting.Stack, waiting.Decision)
		}

		if _, _, err := s.PutHostSettings(FactoryHostSettings{Lanes: 1}, ""); err != nil {
			t.Fatalf("host early start default: %v", err)
		}
		assertEarlyStartStarts(t, c, s, dependent.ID)
	})

	t.Run("host default allows early start", func(t *testing.T) {
		s, c, need, dependent := earlyStartLoop(t, now)
		if _, _, err := s.PutHostSettings(FactoryHostSettings{Lanes: 1}, ""); err != nil {
			t.Fatalf("host early start default: %v", err)
		}
		earlyPublishedNeed(t, s, need, "checking", "green", now)

		assertEarlyStartStarts(t, c, s, dependent.ID)
	})

	t.Run("host on allows early start", func(t *testing.T) {
		s, c, need, dependent := earlyStartLoop(t, now)
		on := true
		if _, _, err := s.PutHostSettings(FactoryHostSettings{Lanes: 1, StackedEarlyStart: &on}, ""); err != nil {
			t.Fatalf("host early start on: %v", err)
		}
		earlyPublishedNeed(t, s, need, "checking", "pending", now)

		assertEarlyStartStarts(t, c, s, dependent.ID)
	})
}

// TestEarlyStartBlocksChildWhenNeedFailedOrAwaitsInput pins the D3 shapes that
// never start a child early: a need in needs_input before Round 1 publishes, a
// published head with no pull request yet, and a stopped, closed or discarded
// need, which asks the person instead of starting the child.
func TestEarlyStartBlocksChildWhenNeedFailedOrAwaitsInput(t *testing.T) {
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)

	t.Run("needs_input before Round 1", func(t *testing.T) {
		s, c, need, dependent := earlyStartLoop(t, now)
		shapeNeed(t, s, need, "needs_input", "", now)

		waiting := startScheduled(t, c, s, dependent.ID)
		if waiting.State != "queued" || len(waiting.Effects) != 0 || waiting.Stack != nil || waiting.Decision != nil {
			t.Fatalf("a dependent moved while its need awaited input before Round 1: state %q, effects %+v, stack %+v, decision %+v", waiting.State, waiting.Effects, waiting.Stack, waiting.Decision)
		}
	})

	t.Run("published head with no pull request", func(t *testing.T) {
		s, c, need, dependent := earlyStartLoop(t, now)
		published := earlyPublishedNeed(t, s, need, "checking", "pending", now)
		saved, err := s.Update(published.ID, "early-start-no-pr", published.Version, json.RawMessage(`{"noPr":true}`), func(dst *FactoryItem) error {
			dst.PRs = nil
			return nil
		}, now)
		if err != nil {
			t.Fatalf("remove the need's pull request: %v", err)
		}
		if factoryNeedStartSatisfied(saved) {
			t.Fatalf("a published head with no pull request read as start-satisfied: %+v", saved)
		}

		waiting := startScheduled(t, c, s, dependent.ID)
		if waiting.State != "queued" || len(waiting.Effects) != 0 || waiting.Stack != nil || waiting.Decision != nil {
			t.Fatalf("a dependent moved before its need had a pull request: state %q, effects %+v, stack %+v, decision %+v", waiting.State, waiting.Effects, waiting.Stack, waiting.Decision)
		}
	})

	for _, state := range []string{"stopped", "closed", "discarded"} {
		t.Run(state+" need with a published Round 1", func(t *testing.T) {
			s, c, need, dependent := earlyStartLoop(t, now)
			failed := earlyPublishedNeed(t, s, need, state, "pending", now)
			if factoryNeedStartSatisfied(failed) {
				t.Fatalf("a %s need read as start-satisfied: %+v", state, failed)
			}

			asked := startScheduled(t, c, s, dependent.ID)
			if asked.Decision == nil || asked.Decision.Kind != "need_failed" || asked.Decision.NeedID != failed.ID {
				t.Fatalf("a %s need raised %+v, want a need_failed decision naming %s", state, asked.Decision, failed.ID)
			}
			if asked.State != "needs_input" || len(asked.Effects) != 0 {
				t.Fatalf("the dependent of a %s need moved: state %q, effects %+v", state, asked.State, asked.Effects)
			}
		})
	}
}
