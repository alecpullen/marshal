package bridge

import (
	"testing"
	"time"
)

// draftForWorkStep is the step a draft derived by the ready-draft rule
// precedes, and fails the test when the draft was not derived by that rule.
func draftForWorkStep(t *testing.T, i FactoryItem, effectID string) string {
	t.Helper()
	step, ok := factoryDraftForWork(i, effectID)
	if !ok {
		t.Fatalf("effect %s did not return a ready pull request to draft: %+v", effectID, i.History)
	}
	return step
}

// draftIsDone completes a set_draft with the forge's answer: the same pull
// request, now a draft.
func draftIsDone(t *testing.T, i FactoryItem, e *FactoryEffect, now time.Time) FactoryItem {
	t.Helper()
	pr := i.PRs[len(i.PRs)-1]
	pr.Draft = true
	done, err := CompleteFactoryEffect(i, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true, PR: &pr}, now)
	if err != nil {
		t.Fatal(err)
	}
	if done.Decision != nil {
		t.Fatalf("the draft raised a %s decision: %+v", done.Decision.Kind, done.Decision)
	}
	return done
}

// TestRefusedMergeDraftsThePullRequestBeforeWork is the first of the three
// items of 14–15 December: the batch merge the forge refused because the pull
// request conflicts with main. The ready pull request went back to work — a
// restack the item owes — while still marked ready, so the restack ran with no
// draft and the ready step could never fire again. The draft is the first step
// of the work, before the restack or the resume of the parked implementer that
// runs it.
func TestRefusedMergeDraftsThePullRequestBeforeWork(t *testing.T) {
	i, published := readyDeliveryItem(5)
	now := published.Add(3 * time.Hour)
	i.History = append(i.History,
		FactoryEvent{At: now.Add(-time.Hour), Kind: "completion_batch_stopped", Message: "#12 failed: pull request #12 conflicts with main, so the forge refused the merge"},
		FactoryEvent{At: now.Add(-time.Hour), Kind: factoryEventMergeConflict, Message: "pull request #12 conflicts with main: the forge refused its merge"},
	)
	// the item went back to work after the refusal: a restack is owed
	i.State = "repairing"
	i.Stack = &FactoryStack{BaseBranch: "main", Kind: factoryStackTarget, State: factoryStackRestacking, Needs: []FactoryStackNeed{}}
	obs := readyConflictObservation(i, "clean", "target")

	got, e, err := AdvanceFactory(i, obs, now)
	if err != nil || e == nil || e.Kind != "set_draft" {
		t.Fatalf("a ready pull request whose merge was refused derived %+v (decision %+v) err=%v, want the draft first", e, got.Decision, err)
	}
	if got.Decision != nil || got.State == "ready" {
		t.Fatalf("state=%s decision=%+v, want the draft in flight and no decision", got.State, got.Decision)
	}
	if step := draftForWorkStep(t, got, e.ID); step != "restack" {
		t.Fatalf("the draft precedes %q, want restack", step)
	}
	// the draft completes: the pull request is a draft, and the restack the
	// parked implementer runs is the next step.
	got = draftIsDone(t, got, e, now)
	got, e, err = AdvanceFactory(got, readyConflictObservation(got, "clean", "target"), now)
	if err != nil || e == nil || e.Kind != "resume" || e.WorkerRole != "implementer" {
		t.Fatalf("after the draft derived %+v (decision %+v) err=%v, want the implementer's resume for the restack", e, got.Decision, err)
	}
}

// TestAnsweredNeedConflictDraftsThePullRequestBeforeWork is the other journal
// of the same week: a need_conflict decision ("need … is not in this factory")
// that was answered and resumed. The item was ready when it got the decision,
// so its delivery pull request was still marked ready; the restack that follows
// the answer returns it to draft first.
func TestAnsweredNeedConflictDraftsThePullRequestBeforeWork(t *testing.T) {
	i, published := readyDeliveryItem(5)
	now := published.Add(3 * time.Hour)
	i.Decision = &FactoryDecision{ID: "decision-item-7", Kind: "need_conflict", Reason: "need item-2 is not in this factory", CreatedAt: now.Add(-time.Hour)}
	i.State = "needs_input"
	i.Needs = []string{"item-2"}
	i.Stack = &FactoryStack{BaseBranch: "main", Kind: factoryStackTarget, State: factoryStackStacked, Needs: []FactoryStackNeed{{ItemID: "item-2", HeadSHA: "need-head"}}}
	if err := factoryApplyCommand(&i, FactoryCommand{RequestID: "retry-1", Kind: "retry", DecisionID: i.Decision.ID, Reason: "the need is back"}, now); err != nil {
		t.Fatal(err)
	}
	if i.Decision != nil || i.State != "repairing" {
		t.Fatalf("the answer left decision=%+v state=%s, want the item repairing", i.Decision, i.State)
	}
	// the need merged since the stack recorded its head, so the restack is owed
	need := FactoryItem{ID: "item-2", State: "closed", Branch: "marshal/factory/item-2", PRs: []FactoryPR{{Number: 2, State: "merged", HeadRef: "marshal/factory/item-2", BaseRef: "main", HeadSHA: "need-head-2"}}}
	view := factoryItemView(func(id string) (FactoryItem, bool) {
		if id == need.ID {
			return need, true
		}
		return FactoryItem{}, false
	})
	obs := readyConflictObservation(i, "clean", "target")

	got, e, err := advanceFactory(view, i, obs, now)
	if err != nil || e == nil || e.Kind != "set_draft" {
		t.Fatalf("an answered need conflict derived %+v (decision %+v) err=%v, want the draft first", e, got.Decision, err)
	}
	if step := draftForWorkStep(t, got, e.ID); step != "restack" {
		t.Fatalf("the draft precedes %q, want restack", step)
	}
	if got.Decision != nil || got.State == "ready" {
		t.Fatalf("state=%s decision=%+v, want no decision and the item off ready", got.State, got.Decision)
	}
}

// TestAnyDecisionAnsweredOnAReadyItemDraftsBeforeWork proves the rule is not
// one path's: any decision a ready item holds, answered, that leads back to
// work returns the pull request to draft first. The retry replaces the plan, so
// the approval the pull request was marked ready under is superseded and the
// item goes back to work for its implementer.
func TestAnyDecisionAnsweredOnAReadyItemDraftsBeforeWork(t *testing.T) {
	kinds := []string{
		"need_conflict", "conflict", "ci_unavailable", "worker_failed", "question",
		"exhausted", "no_progress", "not_converging", "nothing_to_repair",
		"restack_conflict", "prepush_failed", "invalid_result", "recovery",
		"delivery_decision", "need_failed", "repeated_failure", "retarget_unavailable",
		factoryStalledKind,
	}
	for _, kind := range kinds {
		t.Run(kind, func(t *testing.T) {
			i, published := readyDeliveryItem(5)
			now := published.Add(3 * time.Hour)
			i.Decision = &FactoryDecision{ID: "decision-item-1", Kind: kind, Reason: "why", EffectID: "set-ready", CreatedAt: now.Add(-time.Hour)}
			i.State = "needs_input"
			replacement := factoryReq()
			replacement.RequestID = "replacement"
			replacement.Plan = "replacement plan"
			replacement.Config = i.Approvals[len(i.Approvals)-1].Config
			if err := factoryApplyCommand(&i, FactoryCommand{
				RequestID: "retry-1", Kind: "retry", DecisionID: i.Decision.ID,
				Reason: "a new plan", AdditionalRounds: 1, Replacement: &replacement,
			}, now); err != nil {
				t.Fatal(err)
			}
			got, e, err := AdvanceFactory(i, readyConflictObservation(i, "clean", "target"), now)
			if err != nil || e == nil || e.Kind != "set_draft" {
				t.Fatalf("%s answered derived %+v (decision %+v) err=%v, want the draft first", kind, e, got.Decision, err)
			}
			if step := draftForWorkStep(t, got, e.ID); step != "resume" && step != "implement" {
				t.Fatalf("%s: the draft precedes %q, want the work that continues under the new approval", kind, step)
			}
			// the draft completes: the parked implementer resumes, or a fresh
			// round runs, because the work is next.
			got = draftIsDone(t, got, e, now)
			got, e, err = AdvanceFactory(got, readyConflictObservation(got, "clean", "target"), now)
			if err != nil || e == nil || (e.Kind != "resume" && e.Kind != "implement") {
				t.Fatalf("%s: after the draft derived %+v (decision %+v) err=%v, want the work", kind, e, got.Decision, err)
			}
		})
	}
}

// TestReadyDraftingPathsAreUnchanged proves the two paths that already
// returned a ready pull request to draft — its conflict with its base, and a
// target that moved — still draft as they did, with their own journal entries.
func TestReadyDraftingPathsAreUnchanged(t *testing.T) {
	t.Run("the pull request conflicts with its base", func(t *testing.T) {
		i, published := readyDeliveryItem(5)
		now := published.Add(3 * time.Hour)
		got, e, err := AdvanceFactory(i, readyConflictObservation(i, "conflicting", "target"), now)
		if err != nil || e == nil || e.Kind != "set_draft" {
			t.Fatalf("derived %+v (decision %+v) err=%v, want the conflict's draft", e, got.Decision, err)
		}
		if !factoryHistoryHas(got, factoryEventReadyConflicting) || factoryHistoryHas(got, factoryEventDraftForWork) {
			t.Fatalf("history=%+v, want the conflict draft and no ready draft", got.History)
		}
	})
	t.Run("the target branch moved", func(t *testing.T) {
		i, published := readyDeliveryItem(5)
		now := published.Add(3 * time.Hour)
		i.History = append(i.History, FactoryEvent{At: now.Add(-time.Hour), Kind: factoryEventMergeTargetMoved, Message: "the target moved"})
		got, e, err := AdvanceFactory(i, readyConflictObservation(i, "clean", "target"), now)
		if err != nil || e == nil || e.Kind != "set_draft" {
			t.Fatalf("derived %+v (decision %+v) err=%v, want the update's draft", e, got.Decision, err)
		}
		if !factoryHistoryHas(got, factoryEventReadyTargetMoved) || factoryHistoryHas(got, factoryEventDraftForWork) {
			t.Fatalf("history=%+v, want the target-moved draft and no ready draft", got.History)
		}
	})
}
