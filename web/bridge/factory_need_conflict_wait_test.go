package bridge

import (
	"encoding/json"
	"testing"
)

func needConflictWaitView(f *stackFixture) factoryItemView {
	return func(id string) (FactoryItem, bool) {
		for _, item := range f.store.List() {
			if item.ID == id {
				return item, true
			}
		}
		return FactoryItem{}, false
	}
}

func needConflictWaitState(t *testing.T, f *stackFixture, item FactoryItem, state string) FactoryItem {
	t.Helper()
	saved, err := f.store.Update(item.ID, "state-"+state, item.Version, json.RawMessage(`{"state":"`+state+`"}`), func(dst *FactoryItem) error {
		dst.State = state
		return nil
	}, f.now)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

func needConflictWaitItem(t *testing.T, f *stackFixture, dependent FactoryItem, needs []FactoryItem, heads []string) FactoryItem {
	t.Helper()
	worker := FactoryWorker{AgentID: "agent-dep", SessionID: "session-dep", Role: "implementer", SpawnEffectID: "spawn-dep"}
	stackNeeds := make([]FactoryStackNeed, 0, len(needs))
	for n, need := range needs {
		stackNeeds = append(stackNeeds, FactoryStackNeed{ItemID: need.ID, HeadSHA: heads[n]})
	}
	saved, err := f.store.Update(dependent.ID, "stack-dispatched", dependent.Version, json.RawMessage(`{"stack_dispatched":true}`), func(dst *FactoryItem) error {
		dst.State = "checking"
		dst.BaseSHA = "old-base"
		dst.Needs = make([]string, 0, len(needs))
		for _, need := range needs {
			dst.Needs = append(dst.Needs, need.ID)
		}
		dst.Stack = &FactoryStack{BaseBranch: factoryIntegrationBranch(dst.ID), Kind: factoryStackIntegration, State: factoryStackWaiting, Needs: stackNeeds}
		dst.PRs = []FactoryPR{{Number: 2, NodeID: "node-dep", HeadRef: dst.Branch, BaseRef: factoryIntegrationBranch(dst.ID), HeadSHA: "head", BaseSHA: "old-base", State: "open", Draft: true}}
		dst.Workers = []FactoryWorker{worker}
		dst.Effects = []FactoryEffect{
			{ID: "spawn-dep", Kind: "spawn", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "spawn-dep", Confirmed: true, Worker: &worker}},
			{ID: "stack-2", Kind: "stack", Status: "dispatched", WorkerRole: "implementer", ApprovalRevision: 1},
		}
		return nil
	}, f.now)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

// TestNeedConflictWaitsForFactoryOwnedNeed: a stack conflict with a need that
// is still unmerged and owned by the factory does not raise needs_input; the
// item waits in the queue with a journalled wait. When a need's head moves or
// merges, stacking is tried again.
func TestNeedConflictWaitsForFactoryOwnedNeed(t *testing.T) {
	f := newStackFixture(t)
	first := f.queue("first")
	second := f.queue("second")
	firstHead := f.branch(first, "docs/first.md", "the first need\n")
	secondHead := f.branch(second, "docs/second.md", "the second need\n")
	first = f.ready(first, firstHead)
	second = f.ready(second, secondHead)
	first = needConflictWaitState(t, f, first, "implementing")
	second = needConflictWaitState(t, f, second, "reviewing")
	dependent := f.queue("dependent", first.ID, second.ID)
	dependent = needConflictWaitItem(t, f, dependent, []FactoryItem{first, second}, []string{firstHead, secondHead})

	waited, err := completeFactoryEffectWithView(dependent, "stack-2", FactoryOutcome{
		EffectID: "stack-2", Confirmed: true, Error: "conflict", StackConflict: []string{firstHead, secondHead},
	}, f.now, needConflictWaitView(f))
	if err != nil {
		t.Fatal(err)
	}
	if waited.Decision != nil {
		t.Fatalf("a conflict with an active need raised a decision: %+v", waited.Decision)
	}
	if waited.State != "queued" || waited.Stack == nil || waited.Stack.State != factoryStackWaiting {
		t.Fatalf("the waiting item is state %q with stack %+v, want queued waiting", waited.State, waited.Stack)
	}
	if !historyHas(waited, "need_conflict_waiting") {
		t.Fatalf("no need_conflict_waiting event was journalled: %+v", waited.History)
	}
	if !factoryNeedConflictWaiting(waited) {
		t.Fatal("the item does not read as waiting on a need conflict")
	}
	if factoryNeedConflictWaitingChanged(needConflictWaitView(f), waited) {
		t.Fatal("nothing moved yet but the wait reports a change")
	}
	saved, err := f.store.Update(waited.ID, "save-wait", waited.Version, json.RawMessage(`{"saved":true}`), func(dst *FactoryItem) error {
		*dst = waited
		return nil
	}, f.now)
	if err != nil {
		t.Fatal(err)
	}

	// Both needs merge: the wait changes and the item stacks on the target.
	first = f.merged(first, firstHead)
	second = f.merged(second, secondHead)
	if !factoryNeedConflictWaitingChanged(needConflictWaitView(f), saved) {
		t.Fatal("a merged need did not change the wait")
	}
	stacked := f.schedule(saved)
	if stacked.Decision != nil {
		t.Fatalf("stacking after the needs merged raised %+v", stacked.Decision)
	}
	if stacked.Stack == nil || stacked.Stack.Kind != factoryStackTarget || stacked.Stack.BaseBranch != "main" {
		t.Fatalf("the retried stack is %+v, want the target branch", stacked.Stack)
	}
}

// TestNeedConflictAsksOnceNeedsAreSettled: once every conflicting need is
// settled (stopped or closed) and the conflict persists, the existing
// need_conflict question is raised naming the needs for its drop_need offer.
func TestNeedConflictAsksOnceNeedsAreSettled(t *testing.T) {
	f := newStackFixture(t)
	first := f.queue("first")
	second := f.queue("second")
	firstHead := f.branch(first, "docs/first.md", "the first need\n")
	secondHead := f.branch(second, "docs/second.md", "the second need\n")
	first = f.ready(first, firstHead)
	second = f.ready(second, secondHead)
	first = needConflictWaitState(t, f, first, "stopped")
	second = needConflictWaitState(t, f, second, "closed")
	dependent := f.queue("dependent", first.ID, second.ID)
	dependent = needConflictWaitItem(t, f, dependent, []FactoryItem{first, second}, []string{firstHead, secondHead})

	asked, err := completeFactoryEffectWithView(dependent, "stack-2", FactoryOutcome{
		EffectID: "stack-2", Confirmed: true, Error: "conflict", StackConflict: []string{firstHead, secondHead},
	}, f.now, needConflictWaitView(f))
	if err != nil {
		t.Fatal(err)
	}
	if asked.Decision == nil || asked.Decision.Kind != "need_conflict" {
		t.Fatalf("settled conflicting needs raised %+v, want need_conflict", asked.Decision)
	}
	if len(asked.Decision.NeedIDs) != 2 || asked.Decision.NeedID == "" {
		t.Fatalf("the decision does not name both needs: %+v", asked.Decision)
	}
	if historyHas(asked, "need_conflict_waiting") {
		t.Fatal("settled needs waited instead of asking the person")
	}
}

// needConflictRestackItem shapes dependent as an item whose restack is in
// flight: the plan records each need's head and the restack effect is
// dispatched for the outcome to complete with the conflict.
func needConflictRestackItem(t *testing.T, f *stackFixture, dependent FactoryItem, needs []FactoryItem, heads []string) FactoryItem {
	t.Helper()
	worker := FactoryWorker{AgentID: "agent-dep", SessionID: "session-dep", Role: "implementer", SpawnEffectID: "spawn-dep"}
	stackNeeds := make([]FactoryStackNeed, 0, len(needs))
	ids := make([]string, 0, len(needs))
	for n, need := range needs {
		stackNeeds = append(stackNeeds, FactoryStackNeed{ItemID: need.ID, HeadSHA: heads[n]})
		ids = append(ids, need.ID)
	}
	saved, err := f.store.Update(dependent.ID, "restack-dispatched", dependent.Version, json.RawMessage(`{"restack_dispatched":true}`), func(dst *FactoryItem) error {
		dst.State = "checking"
		dst.BaseSHA = "old-base"
		dst.Needs = ids
		dst.Stack = &FactoryStack{BaseBranch: factoryIntegrationBranch(dst.ID), Kind: factoryStackIntegration, State: factoryStackRestacking, Needs: stackNeeds}
		dst.PRs = []FactoryPR{{Number: 2, NodeID: "node-dep", HeadRef: dst.Branch, BaseRef: factoryIntegrationBranch(dst.ID), HeadSHA: "head", BaseSHA: "old-base", State: "open", Draft: true}}
		dst.Workers = []FactoryWorker{worker}
		dst.Effects = []FactoryEffect{
			{ID: "spawn-dep", Kind: "spawn", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "spawn-dep", Confirmed: true, Worker: &worker}},
			{ID: "restack-2", Kind: "restack", Status: "dispatched", WorkerRole: "implementer", ApprovalRevision: 1},
		}
		return nil
	}, f.now)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

// TestRestackFailureWaitsForFactoryOwnedNeed: a restack that could not make
// its new base (an error naming no base) over a conflicting need that is still
// unmerged and owned by the factory does not raise needs_input; the item waits
// in the queue for the need to move or merge, with the wait journalled.
func TestRestackFailureWaitsForFactoryOwnedNeed(t *testing.T) {
	f := newStackFixture(t)
	first := f.queue("first")
	second := f.queue("second")
	firstHead := f.branch(first, "docs/first.md", "the first need\n")
	secondHead := f.branch(second, "docs/second.md", "the second need\n")
	first = f.ready(first, firstHead)
	second = f.ready(second, secondHead)
	first = needConflictWaitState(t, f, first, "implementing")
	second = needConflictWaitState(t, f, second, "reviewing")
	dependent := f.queue("dependent", first.ID, second.ID)
	dependent = needConflictRestackItem(t, f, dependent, []FactoryItem{first, second}, []string{firstHead, secondHead})

	waited, err := completeFactoryEffectWithView(dependent, "restack-2", FactoryOutcome{
		EffectID: "restack-2", Confirmed: true, Error: "conflict", StackConflict: []string{firstHead, secondHead},
	}, f.now, needConflictWaitView(f))
	if err != nil {
		t.Fatal(err)
	}
	if waited.Decision != nil {
		t.Fatalf("a restack over an active need raised a decision: %+v", waited.Decision)
	}
	if waited.State != "queued" || waited.Stack == nil || waited.Stack.State != factoryStackWaiting {
		t.Fatalf("the waiting item is state %q with stack %+v, want queued waiting", waited.State, waited.Stack)
	}
	if !historyHas(waited, "need_conflict_waiting") {
		t.Fatalf("no need_conflict_waiting event was journalled: %+v", waited.History)
	}
	if !factoryNeedConflictWaiting(waited) {
		t.Fatal("the item does not read as waiting on a need conflict")
	}
}

// needConflictEarlyStartNeed shapes item as an active need whose Round 1
// published cleanly onto an open pull request — so a dependent may start on it
// early — while the newest round has no head yet: a plan that needs that head
// is the unpublished-need block, which is not the pending one.
func needConflictEarlyStartNeed(t *testing.T, f *stackFixture, item FactoryItem, state, head string) FactoryItem {
	t.Helper()
	saved, err := f.store.Update(item.ID, "early-start-"+item.ID, item.Version, json.RawMessage(`{"early_start":true}`), func(dst *FactoryItem) error {
		dst.State = state
		dst.BaseSHA = f.base
		dst.Rounds = []FactoryRound{{Number: 1, HeadSHA: head}, {Number: 2}}
		dst.PRs = []FactoryPR{{Number: 1, NodeID: "node-" + dst.ID, HeadRef: dst.Branch, BaseRef: "main", HeadSHA: "", BaseSHA: f.base, State: "open"}}
		dst.Effects = []FactoryEffect{{ID: "publish-1", Kind: "publish", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "publish-1", Confirmed: true, HeadSHA: head, TreeSHA: "tree"}}}
		return nil
	}, f.now)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

// TestDeriveNeedConflictWaitsForFactoryOwnedNeed: a derive-time plan error
// whose need is still unmerged and owned by the factory does not raise
// needs_input; the item waits in the queue with the wait journalled. It covers
// both derive paths: re-planning a restack that could not make its base, and
// restacking after a need's head moved.
func TestDeriveNeedConflictWaitsForFactoryOwnedNeed(t *testing.T) {
	assertWait := func(t *testing.T, waited FactoryItem, e *FactoryEffect, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		if e != nil {
			t.Fatalf("a derive-time plan error over an active need derived %+v, want a wait", e)
		}
		if waited.Decision != nil {
			t.Fatalf("a derive-time plan error over an active need raised a decision: %+v", waited.Decision)
		}
		if waited.State != "queued" || waited.Stack == nil || waited.Stack.State != factoryStackWaiting {
			t.Fatalf("the waiting item is state %q with stack %+v, want queued waiting", waited.State, waited.Stack)
		}
		if !historyHas(waited, "need_conflict_waiting") {
			t.Fatalf("no need_conflict_waiting event was journalled: %+v", waited.History)
		}
		if !factoryNeedConflictWaiting(waited) {
			t.Fatal("the item does not read as waiting on a need conflict")
		}
	}

	t.Run("re-plan owed", func(t *testing.T) {
		f := newStackFixture(t)
		need := f.queue("need")
		needHead := f.branch(need, "docs/need.md", "the need\n")
		need = needConflictEarlyStartNeed(t, f, need, "reviewing", needHead)
		dependent := f.queue("dependent", need.ID)

		owed, err := f.store.Update(dependent.ID, "re-plan", dependent.Version, json.RawMessage(`{"re_plan":true}`), func(dst *FactoryItem) error {
			dst.State = "checking"
			dst.BaseSHA = "old-base"
			dst.Needs = []string{need.ID}
			dst.Stack = &FactoryStack{BaseBranch: factoryIntegrationBranch(dst.ID), Kind: factoryStackIntegration, State: factoryStackRestacking, Needs: []FactoryStackNeed{{ItemID: need.ID, HeadSHA: "old-head"}}}
			dst.Effects = []FactoryEffect{{ID: "restack-2", Kind: "restack", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "restack-2", Confirmed: true, Error: "conflict", BaseSHA: ""}}}
			return nil
		}, f.now)
		if err != nil {
			t.Fatal(err)
		}
		obs := FactoryObservation{BaseSHA: f.base, RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}
		waited, e, err := advanceFactory(needConflictWaitView(f), owed, obs, f.now)
		assertWait(t, waited, e, err)
	})

	t.Run("restack due", func(t *testing.T) {
		f := newStackFixture(t)
		need := f.queue("need")
		needHead := f.branch(need, "docs/need.md", "the need\n")
		need = needConflictEarlyStartNeed(t, f, need, "reviewing", needHead)
		moved := f.queue("moved")
		movedHead := f.branch(moved, "docs/moved.md", "the moved need\n")
		moved = f.ready(moved, movedHead)
		dependent := f.queue("dependent", need.ID, moved.ID)

		stacked, err := f.store.Update(dependent.ID, "stacked", dependent.Version, json.RawMessage(`{"stacked":true}`), func(dst *FactoryItem) error {
			dst.State = "checking"
			dst.BaseSHA = "old-base"
			dst.Needs = []string{need.ID, moved.ID}
			dst.Stack = &FactoryStack{BaseBranch: "main", Kind: factoryStackTarget, State: factoryStackStacked, Needs: []FactoryStackNeed{{ItemID: need.ID, HeadSHA: "old-head"}, {ItemID: moved.ID, HeadSHA: "moved-old"}}}
			dst.Effects = []FactoryEffect{{ID: "spawn-dep", Kind: "spawn", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "spawn-dep", Confirmed: true}}}
			return nil
		}, f.now)
		if err != nil {
			t.Fatal(err)
		}
		pr := FactoryPR{Number: 2, NodeID: "node-dep", HeadRef: stacked.Branch, BaseRef: "main", HeadSHA: "head", BaseSHA: f.base, State: "open", Draft: true}
		obs := FactoryObservation{BaseSHA: f.base, RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true, PR: &pr}
		waited, e, err := advanceFactory(needConflictWaitView(f), stacked, obs, f.now)
		assertWait(t, waited, e, err)
	})
}
