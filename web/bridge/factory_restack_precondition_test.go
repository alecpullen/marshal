// web/bridge/factory_restack_precondition_test.go — a restack that refused on
// its own precondition: the implementer's checkout was not clean on the item's
// own branch.
package bridge

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// restackUncleanRefusal is the journalled text of a restack that refused on its
// own precondition and changed nothing.
const restackUncleanRefusal = "factory effect outcome uncertain: restack: factory: " + factoryRestackRequiresClean

// restackUncleanItem journals an item whose newest effect is a restack refused
// on its own precondition, journalled uncertain with the refusal text and a
// recovery decision a person was handed.
func restackUncleanItem(t *testing.T, s *FactoryStore) FactoryItem {
	t.Helper()
	created, err := s.Create(factoryReq(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 12, 7, 24, 19, 0, time.UTC)
	w := FactoryWorker{AgentID: "2f744f9d92fbb10f", SessionID: "session", Role: "implementer", SpawnEffectID: "spawn"}
	item, err := s.Update(created.ID, "wedge-unclean", created.Version, json.RawMessage(`{"unclean":true}`), func(dst *FactoryItem) error {
		dst.State = "needs_input"
		dst.Branch = "marshal/factory/" + created.ID
		dst.Stack = &FactoryStack{Kind: factoryStackNeed, State: factoryStackRestacking, BaseBranch: "main",
			Needs: []FactoryStackNeed{{ItemID: "need", HeadSHA: "need-head"}}}
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: created.Draft.Plan, Spec: created.Draft.Spec,
			PlanHash: FactoryPlanHash(created.Draft.Plan, created.Draft.Spec), Config: created.Draft.Config, ApprovedAt: at}}
		dst.Workers = []FactoryWorker{w}
		dst.PRs = []FactoryPR{{Number: 1, HeadRef: dst.Branch, BaseRef: "main", State: "open", Draft: true, HeadSHA: "head", BaseSHA: "base"}}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", ImplementEffectID: "implement", StartedAt: at}}
		dst.Effects = []FactoryEffect{
			{ID: "spawn", Kind: "spawn", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Worker: &w, CreatedAt: at,
				Outcome: &FactoryOutcome{EffectID: "spawn", Worker: &w, Confirmed: true}},
			{ID: "implement", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, ExpectedBase: "base", Worker: &w, CreatedAt: at,
				Outcome: &FactoryOutcome{EffectID: "implement", Confirmed: true, Error: "the turn ended before it reported: the implementer's work stands uncommitted in its checkout"}},
			{ID: "restack", Kind: "restack", Status: "uncertain", WorkerRole: "implementer", ApprovalRevision: 1, Worker: &w, ExpectedBase: "new-main", CreatedAt: at},
		}
		dst.History = append(dst.History, FactoryEvent{At: at.Add(time.Second), Kind: "recovery", Message: restackUncleanRefusal})
		factoryDecision(dst, "recovery", restackUncleanRefusal, at.Add(time.Second))
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return item
}

// assertRestackRefusedUncleanSettled checks that the refused restack was
// settled as the definite outcome it is, with the recovery decision cleared and
// the item back in the state its step runs in.
func assertRestackRefusedUncleanSettled(t *testing.T, got FactoryItem) {
	t.Helper()
	last := got.Effects[len(got.Effects)-1]
	if last.ID != "restack" || last.Status != "completed" || last.Outcome == nil || !last.Outcome.Confirmed {
		t.Fatalf("the refused restack is %+v outcome %+v, want a definite completed refusal", last, last.Outcome)
	}
	if !strings.Contains(last.Outcome.Error, factoryRestackRequiresClean) {
		t.Fatalf("outcome error = %q, want the refusal text", last.Outcome.Error)
	}
	if got.Decision != nil {
		t.Fatalf("a decision still waits for a person: %+v", got.Decision)
	}
	want := factoryStateAfterRecovery(last)
	if got.State != want || got.State == "recovering" {
		t.Fatalf("state = %q, want %q: the step's own state", got.State, want)
	}
	if !factoryHistoryHas(got, "restack_refused_cleared") {
		t.Fatalf("no restack_refused_cleared event: %+v", got.History)
	}
	if factoryHistoryHas(got, "restack_not_run") {
		t.Fatal("the restack was settled as one that did not run")
	}
	if got.Stack == nil || got.Stack.State != factoryStackRestacking {
		t.Fatalf("stack = %+v, want the restack still owed after the refusal", got.Stack)
	}
}

// restackUncleanView is the journal as the derivation reads it: the need the
// item's base was made from stands at the head the stack recorded, so only the
// stack state says a restack is still owed.
func restackUncleanView() factoryItemView {
	need := FactoryItem{ID: "need", Title: "need", Branch: "marshal/factory/need", State: "ready",
		PRs: []FactoryPR{{Number: 2, HeadRef: "marshal/factory/need", BaseRef: "main", State: "open", HeadSHA: "need-head", BaseSHA: "main"}}}
	return func(id string) (FactoryItem, bool) {
		if id == need.ID {
			return need, true
		}
		return FactoryItem{}, false
	}
}

// restackUncleanObservation is what the forge reports for the item's open
// delivery pull request: on the item's own branch, at the base the journal
// recorded.
func restackUncleanObservation(item FactoryItem, head string) FactoryObservation {
	pr := item.PRs[len(item.PRs)-1]
	pr.Mergeable = "clean"
	return FactoryObservation{
		HeadSHA: head, TreeSHA: "tree", Branch: item.Branch, Dirty: true,
		RuntimeKnown: true, ActiveWorkKnown: true, TurnIdle: true, WorkIdle: true,
		PR: &pr, RemoteHead: pr.HeadSHA, BaseSHA: item.BaseSHA, TargetHead: "head2",
	}
}

// assertRestackUncleanHandsToTheImplementer checks that the next derivation
// after the refusal was settled is the implementer's round, never a second
// restack over the same uncommitted checkout, and that the restack the stack
// still owes is derived once that round has published.
func assertRestackUncleanHandsToTheImplementer(t *testing.T, got FactoryItem) {
	t.Helper()
	view := restackUncleanView()
	now := time.Now()
	next, e, err := advanceFactory(view, got, restackUncleanObservation(got, "head"), now)
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "implement" || e.WorkerRole != "implementer" {
		t.Fatalf("derived %+v (decision %+v), want the implementer's round before the next restack", e, next.Decision)
	}
	if next.Decision != nil {
		t.Fatalf("the implementer's round raised %q: %s", next.Decision.Kind, next.Decision.Reason)
	}
	if e.Round != 1 || len(next.Rounds) != 1 {
		t.Fatalf("derived %s round %d over %d rounds, want the unfinished round continued without charging one", e.Kind, e.Round, len(next.Rounds))
	}
	if next.Stack == nil || next.Stack.State != factoryStackRestacking {
		t.Fatalf("stack = %+v, want the restack still owed after the round", next.Stack)
	}
	done, err := CompleteFactoryEffect(next, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true, HeadSHA: "head2", TreeSHA: "tree2",
		Report: &FactoryReport{OperationID: e.ID, Outcome: "complete", Summary: "done"}}, now)
	if err != nil {
		t.Fatal(err)
	}
	after, restack, err := advanceFactory(view, done, restackUncleanObservation(done, "head2"), now)
	if err != nil {
		t.Fatal(err)
	}
	if restack == nil || restack.Kind != "restack" || restack.WorkerRole != "implementer" {
		t.Fatalf("after the implementer's round published derived %+v (decision %+v), want the restack still owed", restack, after.Decision)
	}
	if after.Decision != nil {
		t.Fatalf("the restack raised %q: %s", after.Decision.Kind, after.Decision.Reason)
	}
}

// TestRestackRefusedOnDirtyCheckoutIsSettled: a restack that refused because
// the implementer's checkout is dirty on the item's own branch is a definite
// outcome, not an uncertain effect left for a person. The recovery reconcile
// settles it once and a second pass changes nothing.
func TestRestackRefusedOnDirtyCheckoutIsSettled(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	item := restackUncleanItem(t, s)
	obs := FactoryObservation{
		HeadSHA: "head", TreeSHA: "tree", Branch: item.Branch, Dirty: true,
		RuntimeKnown: true, ActiveWorkKnown: true, TurnIdle: true, WorkIdle: true,
	}
	c := NewFactoryController(s, &recoveryEffects{observation: obs}, time.Now)
	got, err := c.reconcile(context.Background(), item, false, "")
	if err != nil {
		t.Fatal(err)
	}
	assertRestackRefusedUncleanSettled(t, got)

	again, err := c.reconcile(context.Background(), got, false, "")
	if err != nil {
		t.Fatal(err)
	}
	if last := again.Effects[len(again.Effects)-1]; last.Status != "completed" || last.Outcome == nil || !last.Outcome.Confirmed {
		t.Fatalf("a second pass changed the settled restack: %+v", last)
	}
	if again.Version != got.Version {
		t.Fatalf("a second pass moved the item from version %d to %d", got.Version, again.Version)
	}
	assertRestackUncleanHandsToTheImplementer(t, again)
}

// TestRestackRefusedOnForeignBranchIsSettled: the same refusal with the
// checkout standing on another branch at the recorded head — where the
// not-run proof would otherwise read a clean checkout — is settled as the
// refusal it is, never as a restack that did not run.
func TestRestackRefusedOnForeignBranchIsSettled(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	item := restackUncleanItem(t, s)
	obs := FactoryObservation{
		HeadSHA: "head", TreeSHA: "tree", Branch: "scratch",
		RuntimeKnown: true, ActiveWorkKnown: true, TurnIdle: true, WorkIdle: true,
	}
	c := NewFactoryController(s, &recoveryEffects{observation: obs}, time.Now)
	got, err := c.reconcile(context.Background(), item, false, "")
	if err != nil {
		t.Fatal(err)
	}
	assertRestackRefusedUncleanSettled(t, got)

	again, err := c.reconcile(context.Background(), got, false, "")
	if err != nil {
		t.Fatal(err)
	}
	if last := again.Effects[len(again.Effects)-1]; last.Status != "completed" || last.Outcome == nil || !last.Outcome.Confirmed {
		t.Fatalf("a second pass changed the settled restack: %+v", last)
	}
	if again.Version != got.Version {
		t.Fatalf("a second pass moved the item from version %d to %d", got.Version, again.Version)
	}
	assertRestackUncleanHandsToTheImplementer(t, again)
}

// TestRestackUncleanRefusalDefersAcrossParkAndResume reproduces the loop hit by
// 46f1802d and cf5aa1db: after settleRestackRefusedUnclean leaves Stack.State
// at factoryStackRestacking, a park/resume before the implementer finishes
// must not re-derive restack against the same dirty checkout. Only a completed
// publish makes the owed restack due again.
func TestRestackUncleanRefusalDefersAcrossParkAndResume(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	item := restackUncleanItem(t, s)
	obs := FactoryObservation{
		HeadSHA: "head", TreeSHA: "tree", Branch: item.Branch, Dirty: true,
		RuntimeKnown: true, ActiveWorkKnown: true, TurnIdle: true, WorkIdle: true,
	}
	c := NewFactoryController(s, &recoveryEffects{observation: obs}, time.Now)
	got, err := c.reconcile(context.Background(), item, false, "")
	if err != nil {
		t.Fatal(err)
	}
	assertRestackRefusedUncleanSettled(t, got)

	// Simulate worker_restarted -> park -> resume before the implementer runs.
	w := got.Workers[0]
	now := time.Now()
	got.Effects = append(got.Effects,
		FactoryEffect{ID: "park", Kind: "park", Status: "completed", WorkerRole: "implementer", Worker: &w, CreatedAt: now,
			Outcome: &FactoryOutcome{EffectID: "park", Confirmed: true}},
		FactoryEffect{ID: "resume", Kind: "resume", Status: "completed", WorkerRole: "implementer", Worker: &w, CreatedAt: now,
			Outcome: &FactoryOutcome{EffectID: "resume", Confirmed: true}},
	)
	var view factoryItemView
	if factoryRestackDue(view, got, restackUncleanObservation(got, "head")) {
		t.Fatal("factoryRestackDue returned true after park/resume following an unclean restack refusal; must wait for publish")
	}

	// A base branch moving forward while the unclean restack refusal waits for
	// the implementer must not raise an ownership conflict: advanceFactory must
	// hand the item to the implementer instead of stopping on conflict or restack.
	movedObs := restackUncleanObservation(got, "head")
	movedObs.PR.BaseSHA = "moved-main-sha"
	got.State = "repairing"
	afterMoved, derived, err := advanceFactory(view, got, movedObs, now)
	if err != nil {
		t.Fatal(err)
	}
	if afterMoved.Decision != nil {
		t.Fatalf("moved base while unclean restack deferred raised decision %+v", afterMoved.Decision)
	}
	if derived == nil || derived.Kind != "implement" {
		t.Fatalf("moved base while unclean restack deferred derived %+v, want implement", derived)
	}

	// Once the implementer finishes cleanly, the owed restack is due again.
	got.Effects = append(got.Effects,
		FactoryEffect{ID: "impl2", Kind: "implement", Status: "completed", WorkerRole: "implementer", Worker: &w, CreatedAt: now,
			Outcome: &FactoryOutcome{EffectID: "impl2", HeadSHA: "head2", Confirmed: true}},
	)
	if !factoryRestackDue(view, got, restackUncleanObservation(got, "head2")) {
		t.Fatal("factoryRestackDue returned false after a clean implement; the owed restack must run")
	}
}
