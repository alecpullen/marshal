package bridge

import (
	"strings"
	"testing"
	"time"
)

// passedObservation is a delivery PR observation whose required check passed on
// the round's head, with the mergeability and target head a conflict is seen on.
func passedObservation(i FactoryItem, mergeable, targetHead string) FactoryObservation {
	pr := i.PRs[len(i.PRs)-1]
	pr.Mergeable = mergeable
	head := pr.HeadSHA
	return FactoryObservation{
		RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true,
		HeadSHA: head, RemoteHead: head, BaseSHA: i.BaseSHA, TargetHead: targetHead, PR: &pr,
		CI: &FactoryCI{HeadSHA: head, Complete: true, Checks: []FactoryCheck{{Key: conflictCheck, SHA: head, Status: "completed", Conclusion: "success"}}},
	}
}

// pendingChecksObservation is the same pull request while its required check is
// still running: a CI result for the current head is already in flight.
func pendingChecksObservation(i FactoryItem, mergeable, targetHead string) FactoryObservation {
	obs := passedObservation(i, mergeable, targetHead)
	head := obs.CI.HeadSHA
	obs.CI.Checks = []FactoryCheck{{Key: conflictCheck, SHA: head, Status: "in_progress"}}
	return obs
}

// runReviewThroughPark drives the review the factory derives on obs from the
// spawn effect to the reviewer's park, recording findings (nil for a clean
// review).
func runReviewThroughPark(t *testing.T, i FactoryItem, obs FactoryObservation, findings []ReviewFinding, now time.Time) (FactoryItem, *FactoryEffect) {
	t.Helper()
	spawned := factoryLastEffect(i)
	if spawned == nil || spawned.Kind != "spawn" || spawned.WorkerRole != "reviewer" {
		t.Fatalf("expected the reviewer spawn to have been derived, got %+v", spawned)
	}
	worker := FactoryWorker{AgentID: "reviewer-1", SessionID: "review-session", Role: "reviewer", SpawnEffectID: spawned.ID, ApprovalRevision: 1}
	var err error
	i, err = CompleteFactoryEffect(i, spawned.ID, FactoryOutcome{EffectID: spawned.ID, Confirmed: true, Worker: &worker}, now)
	if err != nil {
		t.Fatal(err)
	}
	reviewed, e, err := AdvanceFactory(i, obs, now)
	if err != nil || e == nil || e.Kind != "review" {
		t.Fatalf("derived %+v (decision %+v) err=%v, want the review", e, reviewed.Decision, err)
	}
	r := reviewed.Rounds[len(reviewed.Rounds)-1]
	report := &FactoryReport{OperationID: e.ID, Outcome: "complete", Summary: "reviewed", InputsAccessible: true, BaseSHA: r.BaseSHA, HeadSHA: r.HeadSHA, Findings: findings}
	reviewed, err = CompleteFactoryEffect(reviewed, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true, Report: report}, now)
	if err != nil {
		t.Fatal(err)
	}
	parked, e, err := AdvanceFactory(reviewed, obs, now)
	if err != nil || e == nil || e.Kind != "park" || e.WorkerRole != "reviewer" {
		t.Fatalf("derived %+v (decision %+v) err=%v, want the reviewer's park", e, parked.Decision, err)
	}
	parked, err = CompleteFactoryEffect(parked, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true}, now)
	if err != nil {
		t.Fatal(err)
	}
	return parked, e
}

// TestFactoryConflictWhileReviewRunsIsRecordedAndWaits: a conflict seen while
// the review is in flight is recorded in the journal and does not resume the
// implementer. The review still runs; if it sends the item back, the one repair
// round carries the findings and the merge together (design D3).
func TestFactoryConflictWhileReviewRunsIsRecordedAndWaits(t *testing.T) {
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	i, published := parkedDeliveryItem(60)
	obs := passedObservation(i, "conflicting", "target")
	now = published.Add(time.Minute)

	got, e, err := AdvanceFactory(i, obs, now)
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "spawn" || e.WorkerRole != "reviewer" {
		t.Fatalf("derived %+v (decision %+v), want the reviewer spawned while the conflict is recorded", e, got.Decision)
	}
	if !factoryHistoryHas(got, "pr_conflicting") {
		t.Fatalf("a conflict seen while the review runs was not recorded: %+v", got.History)
	}
	if target, ok := factoryConflictRepairTarget(got); !ok || target != "target" {
		t.Fatalf("recorded conflict target = %q ok=%v, want target", target, ok)
	}
	if len(got.Rounds) != 1 {
		t.Fatalf("the conflict opened a round while the review ran: %+v", got.Rounds)
	}

	finding := ReviewFinding{Title: "the merged code breaks the gate", Severity: "blocking", Path: "web/bridge/factory_gate.go", Line: 7, Body: "a blocking body"}
	got, _ = runReviewThroughPark(t, got, obs, []ReviewFinding{finding}, now)

	// The forge's lazily computed mergeability no longer says conflicting; the
	// journal's own record carries the merge into the repair round.
	gone := passedObservation(got, "unknown", "target")
	resumed, e, err := AdvanceFactory(got, gone, now)
	if err != nil || e == nil || e.Kind != "resume" || e.ExpectedBase != "target" {
		t.Fatalf("after the review sent the item back derived %+v (decision %+v) err=%v, want the conflict resume on target", e, resumed.Decision, err)
	}
	if resumed.Decision != nil {
		t.Fatalf("decision raised: %+v", resumed.Decision)
	}
	resumed = completeEffect(t, resumed, e, now)

	roundsBefore := len(resumed.Rounds)
	repaired, e, err := AdvanceFactory(resumed, gone, now)
	if err != nil || e == nil || e.Kind != "implement" || e.Round != 2 {
		t.Fatalf("after the conflict resume derived %+v (decision %+v) err=%v, want one repair round", e, repaired.Decision, err)
	}
	if len(repaired.Rounds) != roundsBefore+1 {
		t.Fatalf("the conflict and review findings opened %d rounds, want one", len(repaired.Rounds)-roundsBefore)
	}
	causes := repaired.Rounds[len(repaired.Rounds)-1].Causes
	for _, want := range []string{"review", "conflict"} {
		if !strings.Contains(strings.Join(causes, ","), want) {
			t.Fatalf("the one repair round's causes = %v, want it to carry %q too", causes, want)
		}
	}
	prompt, err := BuildFactoryPrompt(repaired, *e)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{finding.Title, "git merge target"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("the repair round's prompt lacks %q:\n%s", want, prompt)
		}
	}
}

// TestFactoryConflictWhileReviewRunsCleanGivesMergeOnlyRound: when the review
// found nothing, the recorded conflict still holds, and the next round is a
// merge-only round whose review is the delta review after a clean review
// (design D3).
func TestFactoryConflictWhileReviewRunsCleanGivesMergeOnlyRound(t *testing.T) {
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	i, published := parkedDeliveryItem(60)
	obs := passedObservation(i, "conflicting", "target")
	now = published.Add(time.Minute)

	got, e, err := AdvanceFactory(i, obs, now)
	if err != nil || e == nil || e.Kind != "spawn" || e.WorkerRole != "reviewer" {
		t.Fatalf("derived %+v (decision %+v) err=%v, want the reviewer spawned", e, got.Decision, err)
	}
	got, _ = runReviewThroughPark(t, got, obs, nil, now)

	gone := passedObservation(got, "unknown", "target")
	resumed, e, err := AdvanceFactory(got, gone, now)
	if err != nil || e == nil || e.Kind != "resume" || e.ExpectedBase != "target" {
		t.Fatalf("after the clean review derived %+v (decision %+v) err=%v, want the merge resume", e, resumed.Decision, err)
	}
	resumed = completeEffect(t, resumed, e, now)
	merged, e, err := AdvanceFactory(resumed, gone, now)
	if err != nil || e == nil || e.Kind != "implement" || e.Round != 2 {
		t.Fatalf("after the resume derived %+v (decision %+v) err=%v, want the merge-only round", e, merged.Decision, err)
	}
	causes := merged.Rounds[len(merged.Rounds)-1].Causes
	if len(causes) != 1 || causes[0] != "conflict" {
		t.Fatalf("the merge-only round's causes = %v, want exactly [conflict]", causes)
	}
	// The review of the merge-only round is the delta review a clean previous
	// review already earns.
	reviewEffect := FactoryEffect{ID: "review-merge", Kind: "review", WorkerRole: "reviewer", Round: 2, ApprovalRevision: 1, ExpectedBase: "target", ExpectedHead: "head"}
	prompt, err := BuildFactoryPrompt(merged, reviewEffect)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"This is not the first review of this approval",
		"The previous review saw head head, and the candidate head is head.",
		"Review the repair's own range head..head for new defects rather than re-auditing unchanged code",
		"No earlier review of this approval reported a finding.",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("the merge-only round's review prompt lacks %q:\n%s", want, prompt)
		}
	}
}

// TestFactoryConflictAwaitsCIInFlightAndRidesTheRepair: a conflict seen while
// the required check of the current head is still running is recorded and
// waits for that CI result; the next repair round carries the failed check and
// the merge together. A conflict with nothing in flight still merges at once.
func TestFactoryConflictAwaitsCIInFlightAndRidesTheRepair(t *testing.T) {
	t.Run("checks in flight, then failed", func(t *testing.T) {
		i, published := parkedDeliveryItem(60)
		reviewParked(t, &i, published)
		now := published.Add(time.Minute)
		pending := pendingChecksObservation(i, "conflicting", "target")

		got, e, err := AdvanceFactory(i, pending, now)
		if err != nil {
			t.Fatal(err)
		}
		if e != nil || got.Decision != nil {
			t.Fatalf("a conflict while CI was in flight derived %+v (decision %+v), want the item waiting", e, got.Decision)
		}
		if got.State != "checking" {
			t.Fatalf("state = %q, want checking while the checks run", got.State)
		}
		if !factoryHistoryHas(got, "pr_conflicting") {
			t.Fatalf("the conflict waiting for CI was not recorded: %+v", got.History)
		}

		failed := pending
		failed.CI = &FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{{Key: conflictCheck, SHA: "head", Status: "completed", Conclusion: "failure", LogTail: "the suite failed"}}}
		resumed, e, err := AdvanceFactory(got, failed, now.Add(time.Minute))
		if err != nil || e == nil || e.Kind != "resume" || e.ExpectedBase != "target" {
			t.Fatalf("after the checks failed derived %+v (decision %+v) err=%v, want the conflict resume", e, resumed.Decision, err)
		}
		resumed = completeEffect(t, resumed, e, now.Add(time.Minute))
		repaired, e, err := AdvanceFactory(resumed, failed, now.Add(time.Minute))
		if err != nil || e == nil || e.Kind != "implement" || e.Round != 2 {
			t.Fatalf("after the resume derived %+v (decision %+v) err=%v, want one repair round", e, repaired.Decision, err)
		}
		if len(repaired.Rounds) != 2 {
			t.Fatalf("the failed check and merge opened %d rounds, want one", len(repaired.Rounds)-1)
		}
		causes := repaired.Rounds[len(repaired.Rounds)-1].Causes
		joined := strings.Join(causes, ",")
		if !strings.Contains(joined, "ci") || !strings.Contains(joined, "conflict") {
			t.Fatalf("the repair round's causes = %v, want both ci and conflict", causes)
		}
		prompt, err := BuildFactoryPrompt(repaired, *e)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"CI failure build", "git merge target"} {
			if !strings.Contains(prompt, want) {
				t.Fatalf("the repair round's prompt lacks %q:\n%s", want, prompt)
			}
		}
	})

	t.Run("a conflict recorded while checks run on a head the forge calls clean still waits", func(t *testing.T) {
		i, published := parkedDeliveryItem(60)
		reviewParked(t, &i, published)
		now := published.Add(time.Minute)
		// The conflict was recorded earlier; the forge's current word on the
		// head is clean while its checks are still running.
		i.History = append(i.History, FactoryEvent{At: now, Kind: "pr_conflicting", TargetSHA: "target", Message: "delivery PR #1 conflicts with main; waiting for the checks in flight"})
		cleanPending := pendingChecksObservation(i, "clean", "target")

		got, e, err := AdvanceFactory(i, cleanPending, now)
		if err != nil || e != nil || got.Decision != nil || got.State != "checking" {
			t.Fatalf("derived %+v (decision %+v) state=%s err=%v, want waiting for the CI result", e, got.Decision, got.State, err)
		}
		passed := passedObservation(got, "clean", "target")
		resumed, e, err := AdvanceFactory(got, passed, now.Add(time.Minute))
		if err != nil || e == nil || e.Kind != "resume" || e.ExpectedBase != "target" {
			t.Fatalf("after the checks passed derived %+v (decision %+v) err=%v, want the recorded merge resumed", e, resumed.Decision, err)
		}
	})

	t.Run("nothing in flight merges at once", func(t *testing.T) {
		i, published := parkedDeliveryItem(60)
		// No check has started, so nothing is in flight: GitHub runs no checks
		// on a conflicting pull request and the merge must not wait for them.
		obs := waitingObservation(i, "conflicting", "target")
		got, e, err := AdvanceFactory(i, obs, published.Add(time.Hour))
		if err != nil || e == nil || e.Kind != "resume" || e.ExpectedBase != "target" || got.Decision != nil {
			t.Fatalf("a conflict with nothing in flight derived %+v (decision %+v) err=%v, want the resume at once", e, got.Decision, err)
		}
	})
}
