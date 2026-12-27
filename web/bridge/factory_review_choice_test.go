package bridge

import (
	"errors"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

func setReviewCommand(requestID string, skip bool) FactoryCommand {
	return FactoryCommand{
		Kind: "set_review", RequestID: requestID,
		Review: &FactoryReviewCommand{SkipIfClean: skip},
	}
}

func TestSetReviewRecordsThePersonsChoice(t *testing.T) {
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	item := FactoryItem{ID: "item", Title: "the item", State: "queued"}
	p := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "sam"}}

	i := item
	if err := factoryApplyCommandFrom(&i, setReviewCommand("r1", true), p, false, nil, nil, nil, now); err != nil {
		t.Fatalf("set_review: %v", err)
	}
	if i.ReviewChoice == nil || !i.ReviewChoice.SkipIfClean {
		t.Fatalf("review choice = %+v, want skip if clean", i.ReviewChoice)
	}
	if i.ReviewChoice.By == nil || i.ReviewChoice.By.Name != "sam" {
		t.Fatalf("review choice by = %+v, want the person who chose", i.ReviewChoice.By)
	}
	if !i.ReviewChoice.At.Equal(now) {
		t.Fatalf("review choice at = %v, want %v", i.ReviewChoice.At, now)
	}
	last := i.History[len(i.History)-1]
	if last.Kind != "review_choice" {
		t.Fatalf("history kind = %q, want review_choice", last.Kind)
	}
}

func TestSetReviewRefusesAnAgent(t *testing.T) {
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		p    *factoryPrincipal
	}{
		{"a client", &factoryPrincipal{ClientID: "c1", Action: "operate"}},
		{"a session", &factoryPrincipal{SessionID: "s1", Action: "operate"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			i := FactoryItem{ID: "item", Title: "the item", State: "queued"}
			err := factoryApplyCommandFrom(&i, setReviewCommand("r", true), tc.p, false, nil, nil, nil, now)
			if !errors.Is(err, ErrFactoryConflict) {
				t.Fatalf("set_review by %s = %v, want a conflict", tc.name, err)
			}
			if i.ReviewChoice != nil {
				t.Fatalf("the refused command changed the item: %+v", i.ReviewChoice)
			}
		})
	}
}

func TestSetReviewRefusesAReadyItem(t *testing.T) {
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	i := FactoryItem{ID: "item", Title: "the item", State: "ready"}
	p := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "sam"}}
	err := factoryApplyCommandFrom(&i, setReviewCommand("r", true), p, false, nil, nil, nil, now)
	if !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("set_review on a ready item = %v, want a conflict", err)
	}
	if i.ReviewChoice != nil {
		t.Fatalf("the refused command changed the item: %+v", i.ReviewChoice)
	}
}

func TestSetReviewSurvivesAPlanChange(t *testing.T) {
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	i := FactoryItem{ID: "item", Title: "the item", State: "draft"}
	p := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "sam"}}
	if err := factoryApplyCommandFrom(&i, setReviewCommand("r1", true), p, false, nil, nil, nil, now); err != nil {
		t.Fatalf("set_review: %v", err)
	}
	if err := factoryApplyCommandFrom(&i, FactoryCommand{RequestID: "approve", Kind: "approve", ExpectedVersion: i.Version}, p, false, nil, nil, nil, now); err != nil {
		t.Fatalf("approve: %v", err)
	}
	if len(i.Approvals) != 1 {
		t.Fatalf("approvals = %d, want one", len(i.Approvals))
	}
	if i.ReviewChoice == nil || !i.ReviewChoice.SkipIfClean {
		t.Fatalf("review choice after the new approval = %+v, want it kept", i.ReviewChoice)
	}
}

// reviewSkipItem is an item whose reviewer is about to be derived with every
// condition the review option asks for holding, unless the test breaks one.
func reviewSkipItem(t *testing.T, ciPassed bool) (FactoryItem, FactoryObservation, time.Time) {
	t.Helper()
	i, published := parkedDeliveryItem(60)
	i.Approvals[0].Plan = "# Plan\n\n## Task 1: one\n\n**Files:** `a.go`\n"
	i.Rounds[0].Implementation = &FactoryReport{Outcome: "complete", Summary: "done",
		Steps:     []FactoryStepReport{{Number: 1, State: "done"}},
		PlanMatch: &FactoryPlanMatch{Differences: []string{}}}
	i.Rounds[0].StepCommits = []FactoryStepCommit{{Number: 1, At: published}}
	i.Rounds[0].PlanEvidence = &FactoryPlanEvidence{BaseSHA: "base", HeadSHA: "head", Checked: ciPassed}
	i.ReviewChoice = &FactoryReviewChoice{SkipIfClean: true, At: published}
	obs := waitingObservation(i, "clean", "target")
	if ciPassed {
		obs.CI = &FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{{Key: conflictCheck, SHA: "head", Status: "completed", Conclusion: "success"}}}
	}
	return i, obs, published.Add(10 * time.Second)
}

func TestReviewSkippedWhenEverythingPasses(t *testing.T) {
	i, obs, now := reviewSkipItem(t, true)
	got, e, err := AdvanceFactory(i, obs, now)
	if err != nil {
		t.Fatal(err)
	}
	r := got.Rounds[0]
	if r.ReviewSkip == nil || r.ReviewSkip.HeadSHA != "head" {
		t.Fatalf("review skip = %+v, want it at head", r.ReviewSkip)
	}
	if !factoryHistoryHas(got, "review_skipped") {
		t.Fatalf("history lacks review_skipped: %+v", got.History)
	}
	if e == nil || e.Kind != "set_ready" || e.WorkerRole != "" {
		t.Fatalf("derived %+v (decision %+v), want set_ready and no reviewer", e, got.Decision)
	}
	if !factoryRoundReviewed(got, r) {
		t.Fatal("factoryRoundReviewed = false after a skip at this head")
	}
}

func TestReviewSkippedOnlyAtThatHead(t *testing.T) {
	i, obs, now := reviewSkipItem(t, true)
	got, _, err := AdvanceFactory(i, obs, now)
	if err != nil {
		t.Fatal(err)
	}
	r := got.Rounds[0]
	if !factoryRoundReviewed(got, r) {
		t.Fatal("factoryRoundReviewed = false at the skipped head")
	}
	r.HeadSHA = "another-head"
	if factoryRoundReviewed(got, r) {
		t.Fatal("the skip covered a different head")
	}
	r.HeadSHA = "head"
	r.ApprovalRevision = 99
	if factoryRoundReviewed(got, r) {
		t.Fatal("the skip covered another approval revision")
	}
}

func reviewRunsWhen(t *testing.T, mutate func(*FactoryItem, *FactoryObservation)) {
	t.Helper()
	i, obs, now := reviewSkipItem(t, true)
	mutate(&i, &obs)
	got, e, err := AdvanceFactory(i, obs, now)
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "spawn" || e.WorkerRole != "reviewer" {
		t.Fatalf("derived %+v (decision %+v), want the reviewer spawned", e, got.Decision)
	}
	if got.Rounds[0].ReviewSkip != nil {
		t.Fatalf("review skip = %+v, want none when the review runs", got.Rounds[0].ReviewSkip)
	}
	if !factoryHistoryHas(got, "review_not_skipped") {
		t.Fatalf("history lacks review_not_skipped: %+v", got.History)
	}
}

func TestReviewRunsWhenAStepIsLeft(t *testing.T) {
	reviewRunsWhen(t, func(i *FactoryItem, _ *FactoryObservation) {
		i.Rounds[0].Implementation.Steps = []FactoryStepReport{{Number: 1, State: "left"}}
	})
}

func TestReviewRunsWhenAFileIsUnplanned(t *testing.T) {
	reviewRunsWhen(t, func(i *FactoryItem, _ *FactoryObservation) {
		i.Rounds[0].PlanEvidence.Unplanned = []string{"extra.go"}
		i.Rounds[0].PlanEvidence.UnplannedCount = 1
	})
}

func TestReviewRunsWhenTheBuilderDiffered(t *testing.T) {
	reviewRunsWhen(t, func(i *FactoryItem, _ *FactoryObservation) {
		i.Rounds[0].Implementation.PlanMatch.Differences = []string{"added a helper"}
	})
}

func TestReviewRunsWhenTheReportDoesNotSay(t *testing.T) {
	reviewRunsWhen(t, func(i *FactoryItem, _ *FactoryObservation) {
		i.Rounds[0].Implementation.PlanMatch = nil
	})
}

func TestReviewRunsWhenSomethingIsLeftForAPerson(t *testing.T) {
	reviewRunsWhen(t, func(i *FactoryItem, _ *FactoryObservation) {
		i.LeftForPerson = []string{"push the tag"}
	})
}

func TestReviewRunsWhenNoCheckRan(t *testing.T) {
	reviewRunsWhen(t, func(i *FactoryItem, obs *FactoryObservation) {
		i.Rounds[0].PlanEvidence.Checked = false
		i.Approvals[0].Config.ExpectedChecks = nil
		i.Approvals[0].Config.NoRequiredCIAcknowledged = true
		obs.CI = &FactoryCI{HeadSHA: "head", Complete: true}
	})
}

func TestReviewRunsWhenChecksFailed(t *testing.T) {
	reviewRunsWhen(t, func(i *FactoryItem, obs *FactoryObservation) {
		i.Rounds[0].PlanEvidence.Checked = false
		obs.CI = &FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{{Key: conflictCheck, SHA: "head", Status: "completed", Conclusion: "failure"}}}
	})
}

func TestReviewRunsWhenAnEarlierRoundWasReviewed(t *testing.T) {
	reviewRunsWhen(t, func(i *FactoryItem, _ *FactoryObservation) {
		i.Rounds = append([]FactoryRound{{Number: 0, ApprovalRevision: 1, HeadSHA: "old", Review: &FactoryReport{Outcome: "complete", InputsAccessible: true, Findings: []ReviewFinding{}}}}, i.Rounds...)
	})
}

func TestReviewRunsWhenTheApprovalChanged(t *testing.T) {
	// The round's approval is no longer the newest one: its plan match and
	// evidence were taken against the plan that stood before, so the skip is
	// not recorded and the round goes to the normal review.
	reviewRunsWhen(t, func(i *FactoryItem, _ *FactoryObservation) {
		last := i.Approvals[len(i.Approvals)-1]
		last.Revision++
		i.Approvals = append(i.Approvals, last)
	})
}

func TestReviewSkipNotedOncePerHead(t *testing.T) {
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	i := FactoryItem{}
	factoryNoteReviewSkipped(&i, "head", now)
	factoryNoteReviewSkipped(&i, "head", now)
	i.History = append(i.History, FactoryEvent{Kind: "review_skipped", Message: "not reviewed at another-head, by your choice"})
	factoryNoteReviewSkipped(&i, "head", now)
	n := 0
	for _, ev := range i.History {
		if ev.Kind == "review_skipped" && strings.Contains(ev.Message, "head") {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("review_skipped entries naming heads = %d, want one per head", n)
	}
}

func TestReviewRunsWhenChecksFailAfterASkip(t *testing.T) {
	// A skip recorded earlier at this head is cleared when the same head goes
	// to the review anyway, so the page cannot say both.
	reviewRunsWhen(t, func(i *FactoryItem, obs *FactoryObservation) {
		i.Rounds[0].ReviewSkip = &FactoryReviewSkip{HeadSHA: "head"}
		i.Rounds[0].PlanEvidence.Checked = false
		obs.CI = &FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{{Key: conflictCheck, SHA: "head", Status: "completed", Conclusion: "failure"}}}
	})
}

func TestReviewRunsWhenTheBranchConflicts(t *testing.T) {
	reviewRunsWhen(t, func(_ *FactoryItem, obs *FactoryObservation) {
		obs.PR.Mergeable = "conflicting"
		obs.TargetHead = "target"
	})
}

func TestReviewWaitsForChecksWithTheChoice(t *testing.T) {
	i, obs, now := reviewSkipItem(t, false)
	got, e, err := AdvanceFactory(i, obs, now)
	if err != nil {
		t.Fatal(err)
	}
	if e != nil {
		t.Fatalf("derived %+v, want no step while the checks run", e)
	}
	if got.State != "checking" {
		t.Fatalf("state = %q, want checking", got.State)
	}
	if got.Rounds[0].ReviewSkip != nil {
		t.Fatal("the review was skipped before the checks passed")
	}
}

func TestReviewStartsBesideChecksWhenAlreadyBlocked(t *testing.T) {
	i, obs, now := reviewSkipItem(t, false)
	i.Rounds[0].PlanEvidence.Unplanned = []string{"extra.go"}
	i.Rounds[0].PlanEvidence.UnplannedCount = 1
	got, e, err := AdvanceFactory(i, obs, now)
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "spawn" || e.WorkerRole != "reviewer" {
		t.Fatalf("derived %+v (decision %+v), want the reviewer started beside the checks", e, got.Decision)
	}
	if got.Rounds[0].ReviewSkip != nil {
		t.Fatal("a blocked item recorded a skipped review")
	}
	if !factoryHistoryHas(got, "review_not_skipped") {
		t.Fatalf("history lacks review_not_skipped: %+v", got.History)
	}
}

func TestNoChoiceDerivesTheReviewerAsBefore(t *testing.T) {
	i, obs, now := reviewSkipItem(t, false)
	i.ReviewChoice = nil
	got, e, err := AdvanceFactory(i, obs, now)
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "spawn" || e.WorkerRole != "reviewer" {
		t.Fatalf("derived %+v, want the reviewer spawned as before", e)
	}
	if factoryHistoryHas(got, "review_skipped") || factoryHistoryHas(got, "review_not_skipped") {
		t.Fatalf("the item took a review-option branch with no choice: %+v", got.History)
	}
}
