// web/bridge/factory_restack_dirty_did_not_run_test.go — the proof that settles
// a restack which refused over an implementer's unfinished work.
package bridge

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// stuckRestackItem is the incident as the live box holds it: the restack was
// derived over the unfinished round, refused, and is journalled uncertain.
func stuckRestackItem() FactoryItem {
	i, _ := answeredQuestionItem()
	i.Effects = append(i.Effects, FactoryEffect{ID: "restack", Kind: "restack", Status: "uncertain", WorkerRole: "implementer", ApprovalRevision: 1, ExpectedBase: "new-main", Worker: &i.Workers[0]})
	i.Stage = "restack"
	i.State = "checking"
	return i
}

func recoverStuckRestack(t *testing.T, obs FactoryObservation) FactoryItem {
	t.Helper()
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	created, err := s.Create(factoryReq(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	built := stuckRestackItem()
	if _, err := s.Update(created.ID, "stuck-restack", created.Version, json.RawMessage(`{"kind":"prepare"}`), func(dst *FactoryItem) error {
		id, version := dst.ID, dst.Version
		*dst = built
		dst.ID, dst.Version = id, version
		return nil
	}, time.Now()); err != nil {
		t.Fatal(err)
	}
	c := NewFactoryController(s, &recoveryEffects{observation: obs}, time.Now)
	if err := c.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(created.ID)
	return got
}

// TestFactoryRecoverySettlesARestackThatRefusedOverUnfinishedWork settles the
// shape already on disk: the checkout is dirty with the implementer's work, so
// the clean-checkout proof never applied. The restack could not have run — HEAD
// is the recorded head on the item's own branch, with no rebase under way — and
// the person's retry continues the round instead of restacking onto the tree.
func TestFactoryRecoverySettlesARestackThatRefusedOverUnfinishedWork(t *testing.T) {
	built := stuckRestackItem()
	head := built.PRs[len(built.PRs)-1].HeadSHA
	got := recoverStuckRestack(t, FactoryObservation{HeadSHA: head, TreeSHA: "tree", Dirty: true, Branch: built.Branch})

	last := got.Effects[len(got.Effects)-1]
	if last.Kind != "restack" || last.Status != "completed" || last.Outcome == nil || !last.Outcome.Confirmed || !strings.Contains(last.Outcome.Error, "restack did not run") {
		t.Fatalf("the refused restack stayed unsettled: %+v", last)
	}
	if got.Decision == nil || got.Decision.Kind != "worker_failed" {
		t.Fatalf("the settled restack is not actionable: %+v", got.Decision)
	}
	if !factoryHistoryHas(got, "restack_not_run") {
		t.Fatal("the settle was not journalled")
	}

	// The person's retry continues the implement turn, not a second restack.
	if err := factoryApplyCommand(&got, FactoryCommand{Kind: "retry", DecisionID: got.Decision.ID, Reason: "carry on", RequestID: "retry-1"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	next, e, err := advanceFactory(emptyJournalView, got, movedBaseObservation(got), now)
	if err != nil {
		t.Fatal(err)
	}
	if next.Decision != nil || e == nil || e.Kind != "implement" || e.WorkerRole != "implementer" {
		t.Fatalf("the retry derived %+v (decision %+v), want the implement turn that continues the round", e, next.Decision)
	}
	done, err := CompleteFactoryEffect(next, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true, HeadSHA: "head2", TreeSHA: "tree2",
		Report: &FactoryReport{OperationID: e.ID, Outcome: "complete", Summary: "done"}}, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, e, err = advanceFactory(emptyJournalView, done, movedBaseObservation(done), now); err != nil || e == nil || e.Kind != "restack" {
		t.Fatalf("after the round published derived %+v err=%v, want the restack", e, err)
	}
}

// The proof stands only with every part of it: a checkout that is on another
// branch, mid-rebase, or somewhere other than the recorded head is not one the
// refusal explains, so the restack stays uncertain.
func TestFactoryRecoveryLeavesARestackItCannotProveUnrun(t *testing.T) {
	built := stuckRestackItem()
	head := built.PRs[len(built.PRs)-1].HeadSHA
	for name, obs := range map[string]FactoryObservation{
		"other branch":    {HeadSHA: head, TreeSHA: "tree", Dirty: true, Branch: "scratch"},
		"detached head":   {HeadSHA: head, TreeSHA: "tree", Dirty: true},
		"rebase underway": {HeadSHA: head, TreeSHA: "tree", Dirty: true, Branch: built.Branch, InProgress: true},
		"head moved":      {HeadSHA: "rebased-head", TreeSHA: "tree", Dirty: true, Branch: built.Branch},
	} {
		t.Run(name, func(t *testing.T) {
			got := recoverStuckRestack(t, obs)
			if last := got.Effects[len(got.Effects)-1]; last.Status != "uncertain" {
				t.Fatalf("the restack was settled without proof: %+v", last)
			}
		})
	}
}

func TestFactoryRestackDidNotRunReadsADirtyCheckoutOnTheOwnBranch(t *testing.T) {
	item := restackProofItem("recorded")
	for name, tc := range map[string]struct {
		obs  FactoryObservation
		want bool
	}{
		"dirty on the own branch": {FactoryObservation{HeadSHA: "recorded", Dirty: true, Branch: item.Branch}, true},
		"dirty on another branch": {FactoryObservation{HeadSHA: "recorded", Dirty: true, Branch: "other"}, false},
		"dirty and detached":      {FactoryObservation{HeadSHA: "recorded", Dirty: true}, false},
		"dirty during a rebase":   {FactoryObservation{HeadSHA: "recorded", Dirty: true, Branch: item.Branch, InProgress: true}, false},
		"dirty at another head":   {FactoryObservation{HeadSHA: "rebased", Dirty: true, Branch: item.Branch}, false},
		"dirty and unobservable":  {FactoryObservation{HeadSHA: "recorded", Dirty: true, Branch: item.Branch, Error: "boom"}, false},
		"clean without a branch":  {FactoryObservation{HeadSHA: "recorded"}, true},
		"clean at another head":   {FactoryObservation{HeadSHA: "rebased", Branch: item.Branch}, false},
	} {
		t.Run(name, func(t *testing.T) {
			if got := factoryRestackDidNotRun(item, tc.obs); got != tc.want {
				t.Fatalf("factoryRestackDidNotRun = %v, want %v", got, tc.want)
			}
		})
	}
}
