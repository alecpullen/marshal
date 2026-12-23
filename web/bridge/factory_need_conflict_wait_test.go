package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func needConflictWaitView(f *stackFixture) factoryItemView {
	return func(id string) (FactoryItem, bool) {
		for _, item := range f.store.ListAll() {
			if item.ID == id {
				return item, true
			}
		}
		return FactoryItem{}, false
	}
}

func needConflictWaitState(t *testing.T, f *stackFixture, item FactoryItem, state string) FactoryItem {
	t.Helper()
	tag := fmt.Sprintf("state-%s-%d", state, item.Version)
	saved, err := f.store.Update(item.ID, tag, item.Version, json.RawMessage(`{"state":"`+state+`"}`), func(dst *FactoryItem) error {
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

// needConflictMadeStackItem shapes dependent as an item that already stood on
// a base of its own and waited on a need conflict: its stack names the needs'
// heads, its newest round recorded depHead, and its push is either still
// unpublished (published false) or already on the pull request.
func needConflictMadeStackItem(t *testing.T, f *stackFixture, dependent FactoryItem, needs []FactoryItem, heads []string, depHead, oldBase string, published bool) FactoryItem {
	t.Helper()
	worker := FactoryWorker{AgentID: "agent-dep", SessionID: "session-dep", Role: "implementer", SpawnEffectID: "spawn-dep"}
	stackNeeds := make([]FactoryStackNeed, 0, len(needs))
	ids := make([]string, 0, len(needs))
	for n, need := range needs {
		stackNeeds = append(stackNeeds, FactoryStackNeed{ItemID: need.ID, HeadSHA: heads[n]})
		ids = append(ids, need.ID)
	}
	kind, baseBranch := factoryStackNeed, needs[0].Branch
	if len(needs) > 1 {
		kind, baseBranch = factoryStackIntegration, factoryIntegrationBranch(dependent.ID)
	}
	prHead := "seed-head"
	if published {
		prHead = depHead
	}
	saved, err := f.store.Update(dependent.ID, "made-stack", dependent.Version, json.RawMessage(`{"made_stack":true}`), func(dst *FactoryItem) error {
		dst.State = "queued"
		dst.BaseSHA = oldBase
		dst.Needs = ids
		dst.Stack = &FactoryStack{BaseBranch: baseBranch, Kind: kind, State: factoryStackWaiting, Needs: stackNeeds}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: oldBase, HeadSHA: depHead, TreeSHA: "tree", StartedAt: f.now}}
		dst.PRs = []FactoryPR{{Number: 2, NodeID: "node-dep", HeadRef: dst.Branch, BaseRef: baseBranch, HeadSHA: prHead, BaseSHA: oldBase, State: "open", Draft: true}}
		dst.Workers = []FactoryWorker{worker}
		dst.Effects = []FactoryEffect{
			{ID: "stack-1", Kind: "stack", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "stack-1", Confirmed: true, BaseSHA: oldBase}},
			{ID: "spawn-dep", Kind: "spawn", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "spawn-dep", Confirmed: true, Worker: &worker}},
			{ID: "implement-1", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "implement-1", Confirmed: true, Report: &FactoryReport{OperationID: "implement-1", Outcome: "complete", BaseSHA: oldBase, HeadSHA: depHead, InputsAccessible: true}}},
		}
		dst.History = []FactoryEvent{{At: f.now, Kind: "need_conflict_waiting", Auto: true}}
		return nil
	}, f.now)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

// needConflictMoveNeed adds a commit to a need's branch, pushes it, and marks
// the need ready on the new head.
func needConflictMoveNeed(t *testing.T, f *stackFixture, need FactoryItem, path, content string) (FactoryItem, string) {
	t.Helper()
	gitText(t, f.work, "checkout", need.Branch)
	dir := filepath.Join(f.work, path)
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	gitText(t, f.work, "add", "--", path)
	gitText(t, f.work, "commit", "-m", "move "+need.Title)
	gitText(t, f.work, "push", "origin", need.Branch)
	head := gitText(t, f.work, "rev-parse", "HEAD")
	gitText(t, f.work, "checkout", "main")
	saved, err := f.store.Update(need.ID, "move-ready-"+head, need.Version, json.RawMessage(`{"ready":true}`), func(dst *FactoryItem) error {
		dst.State = "ready"
		dst.BaseSHA = f.base
		dst.PRs = []FactoryPR{{Number: 1, NodeID: "node-" + dst.ID, HeadRef: dst.Branch, BaseRef: "main", HeadSHA: head, BaseSHA: f.base, State: "open"}}
		return nil
	}, f.now)
	if err != nil {
		t.Fatal(err)
	}
	return saved, head
}

func needConflictObservation(item FactoryItem) FactoryObservation {
	obs := FactoryObservation{BaseSHA: "old-base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}
	if len(item.PRs) > 0 {
		pr := item.PRs[len(item.PRs)-1]
		obs.PR = &pr
		obs.HeadSHA = pr.HeadSHA
		obs.RemoteHead = pr.HeadSHA
	}
	return obs
}

// needConflictRetry restacks an item that already made a base instead of
// stacking it as a first run is (spec D1): after the wait's need moves, the
// retry records need_conflict_retry, returns the item to checking with its
// stack stacked, and derives a restack from the implementer's head.
func TestNeedConflictRetryRestacksUnpublishedRound(t *testing.T) {
	f := newStackFixture(t)
	need := f.queue("need")
	oldHead := f.branch(need, "docs/need.md", "the old need\n")
	need = f.ready(need, oldHead)
	first := needConflictWaitState(t, f, need, "implementing")
	dependent := f.queue("dependent", first.ID)
	dependent = needConflictMadeStackItem(t, f, dependent, []FactoryItem{first}, []string{oldHead}, "dep-head", oldHead, false)

	var newHead string
	first, newHead = needConflictMoveNeed(t, f, first, "docs/need.md", "the new need\n")

	retried := f.schedule(dependent)
	if retried.State != "checking" {
		t.Fatalf("the retried item is state %q, want checking", retried.State)
	}
	if !historyHas(retried, "need_conflict_retry") {
		t.Fatalf("no need_conflict_retry event was journalled: %+v", retried.History)
	}
	if len(retried.Effects) != 3 || retried.Stack == nil || retried.Stack.State != factoryStackRestacking {
		t.Fatalf("the retry started a stack of its own: effects %+v, stack %+v", retried.Effects, retried.Stack)
	}

	next, derived, err := advanceFactory(needConflictWaitView(f), retried, needConflictObservation(retried), f.now)
	if err != nil {
		t.Fatal(err)
	}
	if derived == nil || derived.Kind != "restack" {
		t.Fatalf("derived %+v, want a restack", derived)
	}
	if derived.ExpectedHead != "dep-head" || derived.ExpectedBase != oldHead {
		t.Fatalf("the restack expects %s..%s, want %s..%s", derived.ExpectedBase, derived.ExpectedHead, oldHead, "dep-head")
	}
	completed, err := completeFactoryEffectWithView(next, derived.ID, FactoryOutcome{
		EffectID: derived.ID, Confirmed: true, BaseSHA: newHead, HeadSHA: "restacked-head", TreeSHA: "restacked-tree",
	}, f.now, needConflictWaitView(f))
	if err != nil {
		t.Fatal(err)
	}
	pr := completed.PRs[len(completed.PRs)-1]
	if pr.HeadSHA != "restacked-head" || pr.BaseSHA != newHead {
		t.Fatalf("the pull request stands on %s..%s, want %s..restacked-head", pr.BaseSHA, pr.HeadSHA, newHead)
	}
	for _, e := range completed.Effects {
		if e.Kind == "spawn" && e.ID != "spawn-dep" {
			t.Fatalf("a spawn was made after the conflict: %+v", completed.Effects)
		}
	}
}

// TestNeedConflictRetryRestacksPublishedRound: the same restack follows an item
// whose round was already published; its own head is what the restack carries.
func TestNeedConflictRetryRestacksPublishedRound(t *testing.T) {
	f := newStackFixture(t)
	need := f.queue("need")
	oldHead := f.branch(need, "docs/need.md", "the old need\n")
	need = f.ready(need, oldHead)
	first := needConflictWaitState(t, f, need, "implementing")
	dependent := f.queue("dependent", first.ID)
	dependent = needConflictMadeStackItem(t, f, dependent, []FactoryItem{first}, []string{oldHead}, "pub-head", oldHead, true)

	first, _ = needConflictMoveNeed(t, f, first, "docs/need.md", "the new need\n")

	retried := f.schedule(dependent)
	if retried.State != "checking" || retried.Stack == nil || retried.Stack.State != factoryStackRestacking {
		t.Fatalf("the retried item is state %q stack %+v, want checking restacking", retried.State, retried.Stack)
	}
	_, derived, err := advanceFactory(needConflictWaitView(f), retried, needConflictObservation(retried), f.now)
	if err != nil {
		t.Fatal(err)
	}
	if derived == nil || derived.Kind != "restack" || derived.ExpectedHead != "pub-head" {
		t.Fatalf("derived %+v, want a restack of pub-head", derived)
	}
}

// TestNeedConflictRetryDraftsReadyItem: a ready pull request returns to draft
// before the restack that follows the ended conflict.
func TestNeedConflictRetryDraftsReadyItem(t *testing.T) {
	f := newStackFixture(t)
	need := f.queue("need")
	oldHead := f.branch(need, "docs/need.md", "the old need\n")
	need = f.ready(need, oldHead)
	first := needConflictWaitState(t, f, need, "implementing")
	dependent := f.queue("dependent", first.ID)
	dependent = needConflictMadeStackItem(t, f, dependent, []FactoryItem{first}, []string{oldHead}, "pub-head", oldHead, true)
	saved, err := f.store.Update(dependent.ID, "ready", dependent.Version, json.RawMessage(`{"ready":true}`), func(dst *FactoryItem) error {
		dst.State = "ready"
		dst.PRs[len(dst.PRs)-1].Draft = false
		return nil
	}, f.now)
	if err != nil {
		t.Fatal(err)
	}
	first, _ = needConflictMoveNeed(t, f, first, "docs/need.md", "the new need\n")

	retried := f.schedule(saved)
	_, derived, err := advanceFactory(needConflictWaitView(f), retried, needConflictObservation(retried), f.now)
	if err != nil {
		t.Fatal(err)
	}
	if derived == nil || derived.Kind != "set_draft" {
		t.Fatalf("derived %+v, want the ready pull request returned to draft first", derived)
	}
}

// needConflictRetargetEffects gives the stack fixture's effects seam a forge
// the retargeting pass can move the dependent's pull request through.
type needConflictRetargetEffects struct {
	*stackEffects
	target *retargetForge
}

func (e *needConflictRetargetEffects) forge(context.Context, FactoryItem) (Repo, Forge, FactoryForge, Credential, error) {
	return Repo{ID: "repo"}, e.target, e.target, Credential{}, nil
}

// TestNeedConflictRetryRetargetsFirst: a need merging moves the item's base to
// the target branch; the retarget comes first and the restack follows it.
func TestNeedConflictRetryRetargetsFirst(t *testing.T) {
	f := newStackFixture(t)
	need := f.queue("need")
	needHead := f.branch(need, "docs/need.md", "the need\n")
	need = f.ready(need, needHead)
	dependent := f.queue("dependent", need.ID)
	dependent = needConflictMadeStackItem(t, f, dependent, []FactoryItem{need}, []string{needHead}, "dep-head", needHead, false)
	forge := &retargetForge{}
	base, ok := f.ctrl.effects.(*stackEffects)
	if !ok {
		t.Fatal("the fixture's effects seam is not the stack one")
	}
	f.ctrl.effects = &needConflictRetargetEffects{stackEffects: base, target: forge}

	// The need merges, so the base becomes the target branch.
	need = f.merged(need, needHead)
	if !factoryNeedConflictWaitingChanged(needConflictWaitView(f), dependent) {
		t.Fatal("a merged need did not change the wait")
	}
	retried := f.schedule(dependent)
	if retried.Stack == nil || retried.Stack.BaseBranch != need.Branch {
		t.Fatalf("the retry moved the stack before the retarget: %+v", retried.Stack)
	}
	if _, derived, err := advanceFactory(needConflictWaitView(f), retried, needConflictObservation(retried), f.now); err != nil {
		t.Fatal(err)
	} else if derived != nil {
		t.Fatalf("derived %+v before the retarget, want nothing derived yet", derived)
	}
	if err := f.ctrl.retargetMergedNeeds(context.Background()); err != nil {
		t.Fatal(err)
	}
	moved, err := f.store.Get(retried.ID)
	if err != nil {
		t.Fatal(err)
	}
	if moved.Stack == nil || moved.Stack.BaseBranch != "main" {
		t.Fatalf("the retarget left the stack at %+v, want the target branch", moved.Stack)
	}
	if moved.PRs[len(moved.PRs)-1].BaseRef != "main" {
		t.Fatalf("the pull request base is %q, want main", moved.PRs[len(moved.PRs)-1].BaseRef)
	}
	if len(forge.moved()) != 1 {
		t.Fatalf("the forge was asked for %+v, want the pull request retargeted", forge.moved())
	}
	_, derived, err := advanceFactory(needConflictWaitView(f), moved, needConflictObservation(moved), f.now)
	if err != nil {
		t.Fatal(err)
	}
	if derived == nil || derived.Kind != "restack" {
		t.Fatalf("derived %+v after the retarget, want a restack", derived)
	}
}

// TestNeedConflictRetryWithoutBaseStacksFirst: an item that never had a base is
// stacked as a first run is, and spawns after its stack.
func TestNeedConflictRetryWithoutBaseStacksFirst(t *testing.T) {
	f := newStackFixture(t)
	need := f.queue("need")
	oldHead := f.branch(need, "docs/need.md", "the old need\n")
	need = f.ready(need, oldHead)
	dependent := f.queue("dependent", need.ID)
	saved, err := f.store.Update(dependent.ID, "never-made", dependent.Version, json.RawMessage(`{"never_made":true}`), func(dst *FactoryItem) error {
		dst.State = "queued"
		dst.BaseSHA = "old-base"
		dst.Needs = []string{need.ID}
		dst.Stack = &FactoryStack{BaseBranch: factoryIntegrationBranch(dst.ID), Kind: factoryStackIntegration, State: factoryStackWaiting, Needs: []FactoryStackNeed{{ItemID: need.ID, HeadSHA: oldHead}}}
		dst.Effects = []FactoryEffect{{ID: "stack-1", Kind: "stack", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "stack-1", Confirmed: true, Error: "conflict", StackConflict: []string{oldHead}}}}
		dst.History = []FactoryEvent{{At: f.now, Kind: "need_conflict_waiting", Auto: true}}
		return nil
	}, f.now)
	if err != nil {
		t.Fatal(err)
	}
	need, _ = needConflictMoveNeed(t, f, need, "docs/need.md", "the new need\n")
	if factoryStackMade(saved) {
		t.Fatal("an item whose only stack made no base reads as having made one")
	}
	stacked := f.schedule(saved)
	if last := stacked.Effects[len(stacked.Effects)-1]; last.Kind != "stack" || last.Status != "completed" {
		t.Fatalf("the retry's last effect is %+v, want a completed stack", last)
	}
	spawned := f.schedule(stacked)
	if last := spawned.Effects[len(spawned.Effects)-1]; last.Kind != "spawn" {
		t.Fatalf("the step after the stack is %+v, want a spawn", last)
	}
}

// TestNeedConflictRetryWaitsAgainOnSecondConflict: a restack that finds the
// needs conflicting again waits as the first conflict did.
func TestNeedConflictRetryWaitsAgainOnSecondConflict(t *testing.T) {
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
	dependent = needConflictMadeStackItem(t, f, dependent, []FactoryItem{first, second}, []string{firstHead, secondHead}, "dep-head", firstHead, false)

	first, movedFirst := needConflictMoveNeed(t, f, first, "docs/first.md", "the moved first need\n")
	second, movedSecond := needConflictMoveNeed(t, f, second, "docs/second.md", "the moved second need\n")

	retried := f.schedule(dependent)
	next, derived, err := advanceFactory(needConflictWaitView(f), retried, needConflictObservation(retried), f.now)
	if err != nil {
		t.Fatal(err)
	}
	if derived == nil || derived.Kind != "restack" {
		t.Fatalf("derived %+v, want a restack", derived)
	}
	// The needs are still working while the restack conflicts again.
	first = needConflictWaitState(t, f, first, "implementing")
	second = needConflictWaitState(t, f, second, "reviewing")
	waited, err := completeFactoryEffectWithView(next, derived.ID, FactoryOutcome{
		EffectID: derived.ID, Confirmed: true, Error: "conflict", StackConflict: []string{movedFirst, movedSecond},
	}, f.now, needConflictWaitView(f))
	if err != nil {
		t.Fatal(err)
	}
	if waited.Decision != nil {
		t.Fatalf("a second conflict with active needs raised %+v, want a wait", waited.Decision)
	}
	if waited.State != "queued" || waited.Stack == nil || waited.Stack.State != factoryStackWaiting {
		t.Fatalf("the second conflict is state %q stack %+v, want queued waiting", waited.State, waited.Stack)
	}
	if !factoryNeedConflictWaiting(waited) {
		t.Fatal("the item does not read as waiting on the second conflict")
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
