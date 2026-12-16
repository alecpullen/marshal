package bridge

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

var conflictCheck = FactoryCheckKey{Kind: "check_run", Name: "build", AppID: 1}

// parkedDeliveryItem is an item in the state the live problem was in: the
// implementer published round 1 to the delivery PR, parked, and the item waits
// for a required check that has not started. ciWaitSeconds is how long it may
// wait, and the publish happened at the returned time.
func parkedDeliveryItem(ciWaitSeconds int) (FactoryItem, time.Time) {
	published := time.Date(2026, 12, 3, 13, 55, 0, 0, time.UTC)
	i := loopItem()
	i.Approvals[0].Config.ExpectedChecks = []FactoryCheckKey{conflictCheck}
	i.Approvals[0].Config.NoRequiredCIAcknowledged = false
	i.Approvals[0].Config.CIWaitSeconds = ciWaitSeconds
	i.State = "checking"
	i.Stage = "park"
	i.Workers = []FactoryWorker{{AgentID: "agent", SessionID: "session", Role: "implementer", SpawnEffectID: "spawn", Parked: true}}
	i.PRs = []FactoryPR{{Number: 1, NodeID: "node", HeadRef: i.Branch, BaseRef: "main", State: "open", Draft: true, HeadSHA: "head", BaseSHA: "base"}}
	i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head", TreeSHA: "tree", StartedAt: published.Add(-time.Hour)}}
	i.Effects = []FactoryEffect{
		{ID: "implement", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1},
		{ID: "publish", Kind: "publish", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, CreatedAt: published},
		{ID: "park", Kind: "park", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Worker: &i.Workers[0]},
	}
	return i, published
}

// waitingObservation is what the factory sees of a delivery PR whose required
// check has not started: the head carries no check at all.
func waitingObservation(i FactoryItem, mergeable, targetHead string) FactoryObservation {
	pr := i.PRs[len(i.PRs)-1]
	pr.Mergeable = mergeable
	r := i.Rounds[len(i.Rounds)-1]
	return FactoryObservation{
		RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true,
		HeadSHA: r.HeadSHA, RemoteHead: r.HeadSHA, BaseSHA: i.BaseSHA, TargetHead: targetHead,
		PR: &pr, CI: &FactoryCI{HeadSHA: r.HeadSHA, Complete: true},
	}
}

func completeEffect(t *testing.T, i FactoryItem, e *FactoryEffect, now time.Time) FactoryItem {
	t.Helper()
	out, err := CompleteFactoryEffect(i, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true, HeadSHA: "head", TreeSHA: "tree"}, now)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func factoryHistoryHas(i FactoryItem, kind string) bool {
	for _, e := range i.History {
		if e.Kind == kind {
			return true
		}
	}
	return false
}

// TestFactoryConflictingDeliveryPRDerivesRepair is the live problem: GitHub
// starts no workflow on a PR that conflicts with its base, so the checks the
// factory waits for never come. The factory must see the conflict, rather than
// wait for them, and repair it: resume the parked implementer, then a round
// based on the target branch's head so the reviewer reviews from the merged
// target. The conflict is acted on before the wait times out.
func TestFactoryConflictingDeliveryPRDerivesRepair(t *testing.T) {
	i, published := parkedDeliveryItem(60)
	// Long after the wait would have raised ci_wait.
	now := published.Add(time.Hour)
	obs := waitingObservation(i, "conflicting", "target")

	got, e, err := AdvanceFactory(i, obs, now)
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "resume" || e.WorkerRole != "implementer" {
		t.Fatalf("a conflicting delivery PR derived %+v (decision %+v), want a resume of the implementer", e, got.Decision)
	}
	if got.Decision != nil {
		t.Fatalf("the conflict raised a decision: %+v", got.Decision)
	}
	if !factoryHistoryHas(got, "pr_conflicting") {
		t.Fatalf("no pr_conflicting event in %+v", got.History)
	}
	got = completeEffect(t, got, e, now)

	got, e, err = AdvanceFactory(got, obs, now)
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "implement" || e.Round != 2 {
		t.Fatalf("after the resume derived %+v (decision %+v), want implement round 2", e, got.Decision)
	}
	if got.State != "repairing" || len(got.Rounds) != 2 {
		t.Fatalf("state=%s rounds=%d", got.State, len(got.Rounds))
	}
	if r := got.Rounds[1]; r.BaseSHA != "target" {
		t.Fatalf("repair round base = %q, want the target head", r.BaseSHA)
	}
	if e.ExpectedBase != "target" {
		t.Fatalf("repair effect expects base %q, want the target head", e.ExpectedBase)
	}
	if got.Rounds[0].BaseSHA != "base" {
		t.Fatalf("round 1 base moved to %q", got.Rounds[0].BaseSHA)
	}
}

// TestFactoryConflictingDeliveryPRRepairSurvivesAnUnknownReread proves the
// repair is carried by the journal and not by the next observation: GitHub
// recomputes mergeability when a branch moves, so the read taken after the
// resume may say "unknown", and the round must still merge the target.
func TestFactoryConflictingDeliveryPRRepairSurvivesAnUnknownReread(t *testing.T) {
	i, published := parkedDeliveryItem(60)
	now := published.Add(time.Hour)
	got, e, err := AdvanceFactory(i, waitingObservation(i, "conflicting", "target"), now)
	if err != nil || e == nil || e.Kind != "resume" {
		t.Fatalf("%+v %v", e, err)
	}
	got = completeEffect(t, got, e, now)
	got, e, err = AdvanceFactory(got, waitingObservation(got, "unknown", ""), now)
	if err != nil || e == nil || e.Kind != "implement" {
		t.Fatalf("derived %+v (decision %+v) err=%v, want the repair implement", e, got.Decision, err)
	}
	if got.Rounds[1].BaseSHA != "target" {
		t.Fatalf("repair round base = %q, want the target head", got.Rounds[1].BaseSHA)
	}
}

// TestFactoryConflictingDeliveryPRRetryOfCIWait proves a Retry of a ci_wait or
// ci_unavailable decision raised before the conflict was seen leads to the
// repair, not to another wait.
func TestFactoryConflictingDeliveryPRRetryOfCIWait(t *testing.T) {
	for _, kind := range []string{"ci_wait", "ci_unavailable"} {
		t.Run(kind, func(t *testing.T) {
			i, published := parkedDeliveryItem(60)
			now := published.Add(time.Hour)
			factoryDecision(&i, kind, "required checks are still pending", now)
			if i.Decision == nil {
				t.Fatal("no decision")
			}
			if err := factoryApplyCommand(&i, FactoryCommand{RequestID: "retry-1", Kind: "retry", DecisionID: i.Decision.ID, AdditionalRounds: 1, Reason: "the PR conflicts"}, now); err != nil {
				t.Fatal(err)
			}
			if i.Decision != nil || i.State != "repairing" {
				t.Fatalf("retry left state=%s decision=%+v", i.State, i.Decision)
			}
			got, e, err := AdvanceFactory(i, waitingObservation(i, "conflicting", "target"), now)
			if err != nil {
				t.Fatal(err)
			}
			if e == nil || e.Kind != "resume" || got.Decision != nil {
				t.Fatalf("retry derived %+v (decision %+v), want the repair's resume", e, got.Decision)
			}
			got = completeEffect(t, got, e, now)
			got, e, err = AdvanceFactory(got, waitingObservation(got, "conflicting", "target"), now)
			if err != nil || e == nil || e.Kind != "implement" || got.Rounds[len(got.Rounds)-1].BaseSHA != "target" {
				t.Fatalf("after the resume: %+v %+v %v", e, got.Rounds, err)
			}
		})
	}
}

// TestFactoryUnconflictedDeliveryPRStartsTheReviewer proves the change is
// limited to a PR GitHub says conflicts: a clean one, one whose mergeability is
// unknown or not yet computed, and one whose target head could not be read all
// start the reviewer on the pushed head as before, without asking a person and
// without starting a conflict repair.
func TestFactoryUnconflictedDeliveryPRStartsTheReviewer(t *testing.T) {
	for _, tc := range []struct{ name, mergeable, target string }{
		{"clean", "clean", "target"},
		{"unknown", "unknown", "target"},
		{"not reported", "", "target"},
		{"conflicting but no target head", "conflicting", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			i, published := parkedDeliveryItem(60)
			obs := waitingObservation(i, tc.mergeable, tc.target)

			got, e, err := AdvanceFactory(i, obs, published.Add(10*time.Second))
			if err != nil || e == nil || e.Kind != "spawn" || e.WorkerRole != "reviewer" || got.Decision != nil {
				t.Fatalf("while the checks run: effect=%+v decision=%+v err=%v, want the reviewer started on the pushed head", e, got.Decision, err)
			}
			// The checks are still running when the reviewer starts, and the
			// item's wait on them is the factory's own: once the review has
			// reported it is said in the journal, without asking a person
			// (design C3, decision 2).
			reviewed, reviewedAt := parkedDeliveryItem(60)
			reviewParked(t, &reviewed, reviewedAt)
			waited, e, err := AdvanceFactory(reviewed, obs, published.Add(time.Hour))
			if err != nil || e != nil || waited.Decision != nil || waited.State != "checking" || !factoryHistoryHas(waited, factoryEventCIWait) {
				t.Fatalf("after the wait: effect=%+v decision=%+v state=%s err=%v, want a wait the factory keeps, said in the journal", e, waited.Decision, waited.State, err)
			}
		})
	}
}

// TestFactoryConflictRepairDoesNotSpendTheRoundAllowance proves a merge of the
// target is free work (design D1): with the allowance already spent, the round
// that resolves the conflict still starts, and it stands on the target head.
func TestFactoryConflictRepairDoesNotSpendTheRoundAllowance(t *testing.T) {
	i, published := parkedDeliveryItem(60)
	i.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 1, At: published}}
	now := published.Add(time.Hour)
	obs := waitingObservation(i, "conflicting", "target")

	got, e, err := AdvanceFactory(i, obs, now)
	if err != nil || e == nil || e.Kind != "resume" {
		t.Fatalf("%+v %v", e, err)
	}
	got = completeEffect(t, got, e, now)
	got, e, err = AdvanceFactory(got, obs, now)
	if err != nil || e == nil || e.Kind != "implement" || got.Decision != nil {
		t.Fatalf("spent allowance: effect=%+v decision=%+v rounds=%d err=%v", e, got.Decision, len(got.Rounds), err)
	}
	r := got.Rounds[len(got.Rounds)-1]
	if r.Number != 2 || r.BaseSHA != "target" {
		t.Fatalf("the conflict round = %+v, want round 2 on the target head", r)
	}
	if len(r.Causes) != 1 || r.Causes[0] != contract.FactoryRoundCauseConflict {
		t.Fatalf("the conflict round's causes = %v, want exactly %q", r.Causes, contract.FactoryRoundCauseConflict)
	}
	if got := factoryRepairRounds(got); got != 1 {
		t.Fatalf("repair rounds = %d, want the one the allowance paid for", got)
	}
}

// TestFactoryConflictRepairReachesReady walks the loop through a conflict
// repair to a ready PR. The observations here read the PR back as the journal
// recorded it, so the checks that tie a PR to its round must hold against the
// base the publish recorded (the merged target), and the reviewer must be given
// the target as the base it reviews from. The forge's own report of the base
// after the push is covered by factory_conflict_repair_base_test.go.
func TestFactoryConflictRepairReachesReady(t *testing.T) {
	i, published := parkedDeliveryItem(60)
	now := published.Add(time.Hour)

	step := func(want string, obs FactoryObservation) *FactoryEffect {
		t.Helper()
		got, e, err := AdvanceFactory(i, obs, now)
		if err != nil {
			t.Fatal(err)
		}
		if e == nil || e.Kind != want {
			t.Fatalf("wanted %s, got %+v decision=%+v state=%s", want, e, got.Decision, got.State)
		}
		i = got
		return e
	}
	finish := func(e *FactoryEffect, mutate func(*FactoryOutcome)) {
		t.Helper()
		out := FactoryOutcome{EffectID: e.ID, Confirmed: true, HeadSHA: "merged-head", TreeSHA: "merged-tree"}
		if mutate != nil {
			mutate(&out)
		}
		var err error
		if i, err = CompleteFactoryEffect(i, e.ID, out, now); err != nil {
			t.Fatal(err)
		}
	}
	// The PR as the journal last recorded it.
	observe := func(mergeable string) FactoryObservation {
		pr := i.PRs[len(i.PRs)-1]
		pr.Mergeable = mergeable
		head := pr.HeadSHA
		return FactoryObservation{HeadSHA: head, RemoteHead: head, BaseSHA: i.BaseSHA, TargetHead: "target", PR: &pr,
			CI: &FactoryCI{HeadSHA: head, Complete: true, Checks: []FactoryCheck{{Key: conflictCheck, SHA: head, Status: "completed", Conclusion: "success"}}}}
	}

	step("resume", waitingObservation(i, "conflicting", "target"))
	finish(&i.Effects[len(i.Effects)-1], nil)
	e := step("implement", observe("conflicting"))
	finish(e, func(o *FactoryOutcome) {
		o.Report = &FactoryReport{OperationID: e.ID, Outcome: "complete", Summary: "merged main"}
	})
	e = step("publish", observe("conflicting"))
	finish(e, nil)
	e = step("park", observe("clean"))
	finish(e, nil)
	e = step("spawn", observe("clean"))
	finish(e, func(o *FactoryOutcome) {
		o.Worker = &FactoryWorker{AgentID: "reviewer", SessionID: "reviewer", Role: "reviewer", SpawnEffectID: e.ID}
	})
	e = step("review", observe("clean"))
	if e.ExpectedBase != "target" || e.ExpectedHead != "merged-head" {
		t.Fatalf("the reviewer is asked to review %s..%s, want target..merged-head", e.ExpectedBase, e.ExpectedHead)
	}
	finish(e, func(o *FactoryOutcome) {
		o.Report = &FactoryReport{OperationID: e.ID, Outcome: "complete", Summary: "fine", InputsAccessible: true, BaseSHA: "target", HeadSHA: "merged-head", Findings: []ReviewFinding{}}
	})
	e = step("park", observe("clean"))
	finish(e, nil)
	e = step("set_ready", observe("clean"))
	if e.ExpectedBase != "target" || e.ExpectedHead != "merged-head" {
		t.Fatalf("set_ready expects PR %s..%s, want the merged target and the merged head", e.ExpectedBase, e.ExpectedHead)
	}
	finish(e, func(o *FactoryOutcome) {
		pr := i.PRs[len(i.PRs)-1]
		pr.Draft = false
		pr.HeadSHA = "merged-head"
		o.PR = &pr
	})
	if i.State != "ready" {
		t.Fatalf("state = %s, want ready", i.State)
	}
	if i.Decision != nil {
		t.Fatalf("decision: %+v", i.Decision)
	}
}

// TestFactoryRepairRoundAfterConflictKeepsTheMergedBase proves a later repair,
// started by a review finding, still stands on the target the conflict repair
// merged and does not slip back to the stale base.
func TestFactoryRepairRoundAfterConflictKeepsTheMergedBase(t *testing.T) {
	i, _ := parkedDeliveryItem(60)
	i.Rounds = append(i.Rounds, FactoryRound{Number: 2, ApprovalRevision: 1, BaseSHA: "target", HeadSHA: "merged-head", TreeSHA: "merged-tree"})
	e := factoryNext(&i, "implement", "implementer", 3, time.Now())
	if got := i.Rounds[2].BaseSHA; got != "target" {
		t.Fatalf("round 3 base = %q, want target", got)
	}
	if e.ExpectedBase != "target" {
		t.Fatalf("round 3 expects base %q, want target", e.ExpectedBase)
	}
}

// TestFactoryConflictRepairPrompt proves the implementer is told what to do
// about the conflict, and not to rewrite history.
func TestFactoryConflictRepairPrompt(t *testing.T) {
	i, published := parkedDeliveryItem(60)
	now := published.Add(time.Hour)
	obs := waitingObservation(i, "conflicting", "0123abcd")
	got, e, err := AdvanceFactory(i, obs, now)
	if err != nil || e == nil {
		t.Fatalf("%+v %v", e, err)
	}
	got = completeEffect(t, got, e, now)
	got, e, err = AdvanceFactory(got, obs, now)
	if err != nil || e == nil || e.Kind != "implement" {
		t.Fatalf("%+v %v", e, err)
	}
	prompt, err := BuildFactoryPrompt(got, *e)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"conflicts with",
		"main",
		"0123abcd",
		"git fetch",
		"git merge 0123abcd",
		"never rebase",
		"force-push",
		"both sides",
		"tests",
		"commit",
		"Do not push",
		"plain-markdown engineering report",
		"no JSON block is required",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt lacks %q:\n%s", want, prompt)
		}
	}
}

// TestFactoryOrdinaryRepairPromptSaysNothingOfConflicts proves the merge
// instruction belongs to a conflict repair alone.
func TestFactoryOrdinaryRepairPromptSaysNothingOfConflicts(t *testing.T) {
	i := loopItem()
	i.Rounds = []FactoryRound{{Number: 1, BaseSHA: "base", HeadSHA: "head", Review: &FactoryReport{Outcome: "complete", Findings: []ReviewFinding{{Title: "broken API", Severity: "blocking"}}}}}
	e := factoryNext(&i, "implement", "implementer", 2, time.Now())
	prompt, err := BuildFactoryPrompt(i, *e)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(prompt, "git merge") || strings.Contains(prompt, "conflicts with") {
		t.Fatalf("an ordinary repair prompt mentions a conflict:\n%s", prompt)
	}
}

// TestFactoryPRWithoutMergeableRoundTrips proves a PR journalled before
// mergeability existed marshals to the same bytes, and a PR that has it keeps it.
func TestFactoryPRWithoutMergeableRoundTrips(t *testing.T) {
	legacy := `{"number":7,"url":"u","nodeId":"n","headRef":"h","baseRef":"main","headSha":"a","baseSha":"b","state":"open","draft":true}`
	var pr FactoryPR
	if err := json.Unmarshal([]byte(legacy), &pr); err != nil {
		t.Fatal(err)
	}
	if pr.Mergeable != "" {
		t.Fatalf("Mergeable = %q", pr.Mergeable)
	}
	raw, err := json.Marshal(pr)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != legacy {
		t.Fatalf("legacy PR changed:\n got %s\nwant %s", raw, legacy)
	}
	pr.Mergeable = "conflicting"
	raw, err = json.Marshal(pr)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"mergeable":"conflicting"`) {
		t.Fatalf("mergeable dropped: %s", raw)
	}
}
