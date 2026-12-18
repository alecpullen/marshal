package bridge

import (
	"strings"
	"testing"
	"time"
)

// ciObservation is the waiting observation of a delivery PR whose required
// check has reported: "passed" and "failed" are the two conclusions the forge
// sends, and anything else stays waiting.
func ciObservation(i FactoryItem, state string) FactoryObservation {
	obs := waitingObservation(i, "clean", "")
	r := i.Rounds[len(i.Rounds)-1]
	check := FactoryCheck{Key: conflictCheck, SHA: r.HeadSHA, Status: "completed"}
	switch state {
	case "passed":
		check.Conclusion = "success"
	case "failed":
		check.Conclusion = "failure"
		check.LogTail = "the suite failed"
	}
	obs.CI = &FactoryCI{HeadSHA: r.HeadSHA, Complete: true, Checks: []FactoryCheck{check}}
	return obs
}

// TestCarriedReviewStillWaitsForCI: a restack that replayed the reviewed
// patches carries the review onto the new head, so nothing is reviewed again
// and readiness waits on the checks alone (design C3, decision 1; spec §4.3).
func TestCarriedReviewStillWaitsForCI(t *testing.T) {
	i, published := parkedDeliveryItem(60)
	r := &i.Rounds[len(i.Rounds)-1]
	r.Review = &FactoryReport{Outcome: "complete", InputsAccessible: true, BaseSHA: "oldbase", HeadSHA: "oldhead", Findings: []ReviewFinding{}}
	r.CarriedReviewFrom = "oldhead"

	got, e, err := AdvanceFactory(i, waitingObservation(i, "clean", ""), published.Add(time.Minute))
	if err != nil || e != nil || got.Decision != nil || got.State != "checking" {
		t.Fatalf("while the carried review's checks run: effect=%+v decision=%+v state=%s err=%v, want the item waiting in checking", e, got.Decision, got.State, err)
	}
	if got, e, err = AdvanceFactory(got, ciObservation(got, "passed"), published.Add(2*time.Minute)); err != nil || e == nil || e.Kind != "set_ready" || got.Decision != nil {
		t.Fatalf("carried review and passed checks: effect=%+v decision=%+v err=%v, want the ready step", e, got.Decision, err)
	}
}

// TestClearReviewWaitsForCIThenReady: the reviewer reported a clean review
// while the checks of that head were still running. The item waits for them,
// and both clearing moves it to ready (design C3, decision 2).
func TestClearReviewWaitsForCIThenReady(t *testing.T) {
	i, published := parkedDeliveryItem(60)
	reviewParked(t, &i, published)

	got, e, err := AdvanceFactory(i, waitingObservation(i, "clean", ""), published.Add(time.Minute))
	if err != nil || e != nil || got.Decision != nil || got.State != "checking" {
		t.Fatalf("a clear review with checks still running: effect=%+v decision=%+v state=%s err=%v, want the item waiting in checking", e, got.Decision, got.State, err)
	}
	next, e, err := AdvanceFactory(got, ciObservation(got, "passed"), published.Add(2*time.Minute))
	if err != nil || e == nil || e.Kind != "set_ready" || next.Decision != nil {
		t.Fatalf("a clear review whose checks passed: effect=%+v decision=%+v err=%v, want the ready step", e, next.Decision, err)
	}
}

// TestFailedCIAfterAClearReviewRepairs: the checks of the reviewed head
// failed, so the one repair answers them, carrying the review's findings with
// them (design C3, decision 2).
func TestFailedCIAfterAClearReviewRepairs(t *testing.T) {
	i, published := parkedDeliveryItem(60)
	reviewParked(t, &i, published)

	got, e, err := AdvanceFactory(i, ciObservation(i, "failed"), published.Add(time.Minute))
	if err != nil || e == nil || e.Kind != "resume" || e.WorkerRole != "implementer" || got.Decision != nil {
		t.Fatalf("a clear review whose checks failed: effect=%+v decision=%+v err=%v, want one implementer repair", e, got.Decision, err)
	}
	if ci := got.Rounds[len(got.Rounds)-1].CI; ci == nil || ci.Checks[0].Conclusion != "failure" {
		t.Fatalf("the round does not hold the failing checks the repair answers: %+v", ci)
	}
}

// TestCIFailureBeforeReviewWaitsForTheReviewAndRepairsOnce: checks that failed
// before the reviewer reported do not start a repair on their own. The factory
// waits for the review, and the single repair that follows carries both
// (design C3, decision 3).
func TestCIFailureBeforeReviewWaitsForTheReviewAndRepairsOnce(t *testing.T) {
	i, published := parkedDeliveryItem(60)

	// The implementer parked and the checks had already failed: the reviewer
	// starts rather than the implementer repairing on CI alone.
	spawning, e, err := AdvanceFactory(i, ciObservation(i, "failed"), published.Add(time.Minute))
	if err != nil || e == nil || e.Kind != "spawn" || e.WorkerRole != "reviewer" || spawning.Decision != nil {
		t.Fatalf("failed checks before the review: effect=%+v decision=%+v err=%v, want the reviewer started", e, spawning.Decision, err)
	}
	for _, effect := range spawning.Effects {
		if effect.Kind == "resume" && effect.WorkerRole == "implementer" {
			t.Fatalf("a repair started on the failed checks alone: %+v", effect)
		}
	}

	// The reviewer reported and parked; the checks are still the failed ones.
	// The spawn's own effect has to settle first: a prepared effect is in
	// flight, and the gate derives nothing while one is.
	spawning.Effects[len(spawning.Effects)-1].Status = "completed"
	reviewParked(t, &spawning, published.Add(2*time.Minute))
	got, e, err := AdvanceFactory(spawning, ciObservation(spawning, "failed"), published.Add(3*time.Minute))
	if err != nil || e == nil || e.Kind != "resume" || e.WorkerRole != "implementer" || got.Decision != nil {
		t.Fatalf("after the review of failed checks: effect=%+v decision=%+v err=%v, want one implementer repair", e, got.Decision, err)
	}
	repairs := 0
	for _, effect := range got.Effects {
		if effect.Kind == "resume" && effect.WorkerRole == "implementer" {
			repairs++
		}
	}
	if repairs != 1 {
		t.Fatalf("the item derived %d implementer repairs, want exactly one", repairs)
	}
}

// TestRepairPromptCarriesBothReviewAndCI: the one repair that answers a review
// and failed checks is told both, in the shape a repair round already reads
// (design C3, decision 2).
func TestRepairPromptCarriesBothReviewAndCI(t *testing.T) {
	i := loopItem()
	i.Rounds = []FactoryRound{{Number: 1, HeadSHA: "prior-head",
		CI: &FactoryCI{HeadSHA: "prior-head", Complete: true, Checks: []FactoryCheck{{
			Key:        FactoryCheckKey{Kind: "check_run", Name: "build", AppID: 1},
			Conclusion: "failure",
			LogTail:    "compile failed",
		}}},
		Review: &FactoryReport{Findings: []ReviewFinding{{
			Title: "broken API", Severity: "blocking", Path: "web/bridge/x.go", Line: 4, Body: "a body",
		}}},
	}}
	e := factoryNext(&i, "implement", "implementer", 2, time.Now())
	prompt, err := BuildFactoryRepairPrompt(i, *e, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"CI failure build", "compile failed", "Review finding [blocking] broken API web/bridge/x.go:4: a body"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("the repair prompt does not carry %q:\n%s", want, prompt)
		}
	}
}

// TestReviewOfAnOlderHeadDoesNotClearTheNewHead: the reviewer read a head the
// item has since left, and no restack carried the review across. It neither
// marks the new head ready nor is repaired: the head the round stands on is
// reviewed instead (design C3, decision 4).
func TestReviewOfAnOlderHeadDoesNotClearTheNewHead(t *testing.T) {
	i, published := parkedDeliveryItem(60)
	reviewParked(t, &i, published)
	// The reviewer was spawned at the head it read (D9): its retained checkout
	// stands on the old head, not the one the round has since moved onto.
	i.Workers = append(i.Workers, FactoryWorker{AgentID: "reviewer-agent", SessionID: "reviewer-session", Role: "reviewer", SpawnEffectID: "spawn-reviewer", Parked: true})
	i.Effects = append(i.Effects, FactoryEffect{ID: "spawn-reviewer", Kind: "spawn", Status: "completed", WorkerRole: "reviewer", ExpectedHead: "oldhead", CreatedAt: published})
	r := &i.Rounds[len(i.Rounds)-1]
	r.Review = &FactoryReport{Outcome: "complete", InputsAccessible: true, BaseSHA: r.BaseSHA, HeadSHA: "oldhead", Findings: []ReviewFinding{}}
	r.CarriedReviewFrom = ""
	r.HeadSHA = "newhead"
	r.CI = nil
	// The PR and the round agree on the head the item now stands on: a PR whose
	// record still named the old head would be a change outside the factory's
	// ownership before the review was ever read.
	i.PRs[len(i.PRs)-1].HeadSHA = "newhead"

	passing := waitingObservation(i, "clean", "")
	passing.CI = &FactoryCI{HeadSHA: "newhead", Complete: true, Checks: []FactoryCheck{{Key: conflictCheck, SHA: "newhead", Status: "completed", Conclusion: "success"}}}

	got, e, err := AdvanceFactory(i, passing, published.Add(time.Minute))
	if err != nil || e == nil || got.Decision != nil {
		t.Fatalf("a review of the head the item left: effect=%+v decision=%+v err=%v, want the new head reviewed", e, got.Decision, err)
	}
	if e.Kind == "set_ready" {
		t.Fatalf("a review of an older head cleared the new one: %+v", e)
	}
	if e.Kind != "spawn" || e.WorkerRole != "reviewer" || e.ExpectedHead != "newhead" {
		t.Fatalf("a review of an older head derived %+v, want a fresh reviewer on the head the round stands on", e)
	}
	if got.State == "ready" {
		t.Fatalf("the item went ready on a review of the head it left: %+v", got)
	}
}

// TestConflictingPRWhileTheReviewRunsDerivesTheRepair: a delivery PR that
// starts conflicting after the reviewer was spawned gets no workflow run from
// the forge, so the checks the join waits for would never come. The conflict
// repair is derived instead, and it carries the review's findings (design C3,
// decisions 2 and 3).
func TestConflictingPRWhileTheReviewRunsDerivesTheRepair(t *testing.T) {
	i, published := parkedDeliveryItem(60)
	reviewParked(t, &i, published)

	got, e, err := AdvanceFactory(i, waitingObservation(i, "conflicting", "target"), published.Add(time.Minute))
	if err != nil || e == nil || e.Kind != "resume" || e.WorkerRole != "implementer" || got.Decision != nil {
		t.Fatalf("a conflicting PR after the review: effect=%+v decision=%+v err=%v, want the conflict repair", e, got.Decision, err)
	}
	if e.ExpectedBase != "target" {
		t.Fatalf("the repair stands on %q, want the target head it merges", e.ExpectedBase)
	}
	if !factoryHistoryHas(got, "pr_conflicting") {
		t.Fatalf("the journal does not say the PR conflicts: %+v", got.History)
	}
}
