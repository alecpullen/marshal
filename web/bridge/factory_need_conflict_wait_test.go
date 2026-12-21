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
