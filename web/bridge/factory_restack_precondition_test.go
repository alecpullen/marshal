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
		dst.Stack = &FactoryStack{Kind: factoryStackNeed, State: factoryStackRestacking, BaseBranch: "main"}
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
	if got.Stack == nil || got.Stack.State != factoryStackStacked {
		t.Fatalf("stack = %+v, want the restack no longer in flight", got.Stack)
	}
}

// assertRestackUncleanHandsToTheImplementer checks that the next derivation
// after the refusal was settled is the implementer's round, never a second
// restack over the same uncommitted checkout.
func assertRestackUncleanHandsToTheImplementer(t *testing.T, got FactoryItem, obs FactoryObservation) {
	t.Helper()
	now := time.Now()
	next, e, err := advanceFactory(emptyJournalView, got, obs, now)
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
	if next.Stack == nil || next.Stack.State != factoryStackStacked {
		t.Fatalf("stack = %+v, want the restack still owed after the round", next.Stack)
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
	assertRestackUncleanHandsToTheImplementer(t, again, obs)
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
	assertRestackUncleanHandsToTheImplementer(t, again, obs)
}
