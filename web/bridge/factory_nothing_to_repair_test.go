package bridge

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// nothingToRepairItem is an item the factory would send an implementer to with
// nothing to say: the round before it is complete and published, and no finding,
// failed check, conflict, question, interruption or hand-back asks for another
// one. The round was granted for a repair, and the reason for it is gone.
func nothingToRepairItem() FactoryItem {
	i := loopItem()
	i.State = "repairing"
	i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head", TreeSHA: "tree", ImplementEffectID: "implement-1"}}
	i.Effects = []FactoryEffect{
		{ID: "implement-1", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1,
			Outcome: &FactoryOutcome{EffectID: "implement-1", Confirmed: true, HeadSHA: "head", TreeSHA: "tree", Report: &FactoryReport{OperationID: "implement-1", Outcome: "complete"}}},
		{ID: "publish-1", Kind: "publish", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1,
			Outcome: &FactoryOutcome{EffectID: "publish-1", Confirmed: true, HeadSHA: "head", TreeSHA: "tree"}},
		{ID: "park-1", Kind: "park", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, ResumeTo: "implement",
			Outcome: &FactoryOutcome{EffectID: "park-1", Confirmed: true}},
		{ID: "resume-1", Kind: "resume", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1,
			Outcome: &FactoryOutcome{EffectID: "resume-1", Confirmed: true}},
	}
	i.History = []FactoryEvent{
		{At: time.Now(), Kind: "effect_completed", EffectID: "publish-1", Message: "publish"},
		{At: time.Now(), Kind: "parked_waiting", EffectID: "park-1", Message: "implement"},
	}
	return i
}

// repairlessRoundItem is nothingToRepairItem with the round's head published
// to the delivery pull request and its checks read on that head: the round was
// granted for a repair the journal owes nothing for, and the evidence the
// re-read reads is the round's own pull request, checks and review.
func repairlessRoundItem() FactoryItem {
	i := nothingToRepairItem()
	i.PRs = []FactoryPR{{Number: 1, HeadRef: "marshal/factory/item", BaseRef: "main", State: "open", Draft: true, HeadSHA: "head", BaseSHA: "base"}}
	i.Rounds[0].CI = &FactoryCI{HeadSHA: "head", Complete: true}
	return i
}

// TestRepairlessRoundWaitsOnPendingChecks: a granted round with no cause
// recorded, a published head and checks still running is not opened and does
// not ask the person (factory nothing-to-repair D1): the item waits on the
// checks in checking, as it does after a publish.
func TestRepairlessRoundWaitsOnPendingChecks(t *testing.T) {
	i := repairlessRoundItem()
	i.Rounds[0].CI.Checks = []FactoryCheck{{Key: FactoryCheckKey{Name: "test"}, SHA: "head", Status: "in_progress"}}
	got, e, err := AdvanceFactory(i, FactoryObservation{}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if e != nil {
		t.Fatalf("derived %+v, want nothing while the checks run", e)
	}
	if got.Decision != nil {
		t.Fatalf("decision = %+v, want none: the checks are owed, not a question", got.Decision)
	}
	if got.State != "checking" {
		t.Fatalf("state = %q, want checking", got.State)
	}
}

// TestRepairlessRoundWaitExitsWhenChecksFinish: the wait in checking is not
// where the item stays. The checks observed on the round's published head are
// recorded on the round (factory nothing-to-repair D1), so the pass that reads
// them finished derives the step they support instead of landing the item in
// checking again with the checks it was opened with.
func TestRepairlessRoundWaitExitsWhenChecksFinish(t *testing.T) {
	i := repairlessRoundItem()
	now := time.Now()
	pending := &FactoryCI{HeadSHA: "head", Complete: false,
		Checks: []FactoryCheck{{Key: FactoryCheckKey{Name: "test"}, SHA: "head", Status: "in_progress"}}}
	got, e, err := AdvanceFactory(i, FactoryObservation{CI: pending}, now)
	if err != nil {
		t.Fatal(err)
	}
	if e != nil || got.Decision != nil {
		t.Fatalf("derived %+v decision %+v, want a wait", e, got.Decision)
	}
	if got.State != "checking" {
		t.Fatalf("state = %q, want checking", got.State)
	}
	if got.Rounds[0].CI == nil || len(got.Rounds[0].CI.Checks) != 1 {
		t.Fatalf("the round did not record the observed checks: %+v", got.Rounds[0].CI)
	}
	passed := &FactoryCI{HeadSHA: "head", Complete: true}
	next, e, err := AdvanceFactory(got, FactoryObservation{CI: passed}, now)
	if err != nil {
		t.Fatal(err)
	}
	if next.Decision != nil {
		t.Fatalf("decision = %+v, want none: the checks finished", next.Decision)
	}
	if e == nil || e.Kind != "spawn" || e.WorkerRole != "reviewer" {
		t.Fatalf("derived %+v, want the reviewer spawned once the checks passed", e)
	}
}

// TestRepairlessRoundBlockedChecksAsk: a check on the round's head that
// cannot be read asks the established ci_unavailable question, as the
// ready-evidence re-read does when its checks are blocked.
func TestRepairlessRoundBlockedChecksAsk(t *testing.T) {
	i := repairlessRoundItem()
	blocked := &FactoryCI{HeadSHA: "head", Complete: true,
		Checks: []FactoryCheck{{Key: FactoryCheckKey{Name: "test"}, SHA: "head", Status: "completed", Conclusion: "cancelled"}}}
	got, e, err := AdvanceFactory(i, FactoryObservation{CI: blocked}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if e != nil {
		t.Fatalf("derived %+v, want the question", e)
	}
	if got.Decision == nil || got.Decision.Kind != "ci_unavailable" {
		t.Fatalf("decision = %+v, want ci_unavailable", got.Decision)
	}
}

// TestRepairlessRoundSpawnsReviewerWhenUnreviewed: the same item with its
// checks passed and no review of that head derives the reviewer, the whole
// post-publish step (factory nothing-to-repair D1).
func TestRepairlessRoundSpawnsReviewerWhenUnreviewed(t *testing.T) {
	i := repairlessRoundItem()
	got, e, err := AdvanceFactory(i, FactoryObservation{}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil {
		t.Fatalf("decision = %+v, want none: the reviewer is the next step", got.Decision)
	}
	if e == nil || e.Kind != "spawn" || e.WorkerRole != "reviewer" {
		t.Fatalf("derived %+v, want the reviewer spawned", e)
	}
}

// TestRepairlessRoundSetsReadyWhenClean: the same item whose head is reviewed
// clean and whose checks passed derives ready, the condition the readiness
// branch above it reads (factory nothing-to-repair D1).
func TestRepairlessRoundSetsReadyWhenClean(t *testing.T) {
	i := repairlessRoundItem()
	i.Rounds[0].Review = &FactoryReport{Outcome: "complete", InputsAccessible: true, BaseSHA: "base", HeadSHA: "head", Findings: []ReviewFinding{}}
	pr := i.PRs[0]
	ci := FactoryCI{HeadSHA: "head", Complete: true}
	got, e, err := AdvanceFactory(i, FactoryObservation{PR: &pr, CI: &ci}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil {
		t.Fatalf("decision = %+v, want none: the round is ready", got.Decision)
	}
	if e == nil || e.Kind != "set_ready" {
		t.Fatalf("derived %+v, want the ready step", e)
	}
}

// TestRepairlessRoundWithFailedCheckRepairs: a failed check on the round's
// head is a cause the round answers (factory nothing-to-repair D1), so the
// implement round opens with the failed check named rather than a question no
// work answers.
func TestRepairlessRoundWithFailedCheckRepairs(t *testing.T) {
	i := repairlessRoundItem()
	i.Rounds[0].CI.Checks = []FactoryCheck{{Key: FactoryCheckKey{Name: "test"}, SHA: "head", Status: "completed", Conclusion: "failure", URL: "https://forge.test/check/1", LogTail: "the gate failed"}}
	got, e, err := AdvanceFactory(i, FactoryObservation{}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil {
		t.Fatalf("decision = %+v, want none: a failed check is a cause", got.Decision)
	}
	if e == nil || e.Kind != "implement" || e.Round != 2 {
		t.Fatalf("derived %+v, want the repair round", e)
	}
	causes := factoryRoundCausesOf(got, e.Round, len(got.Effects)-1)
	if len(causes.Checks) != 1 || causes.Checks[0].Key.Name != "test" {
		t.Fatalf("the round's causes = %+v, want the failed check named", causes.Checks)
	}
}

// TestRepairlessRoundDivergedHeadStillAsks: only an unplaceable item asks
// (factory nothing-to-repair D2). A pull request whose head is not the round's
// head, with nothing unpublished, places no step, so the decision is raised and
// it names both heads.
func TestRepairlessRoundDivergedHeadStillAsks(t *testing.T) {
	i := repairlessRoundItem()
	i.PRs[0].HeadSHA = "other-head"
	got, e, err := AdvanceFactory(i, FactoryObservation{}, time.Now())
	if err != nil {
		t.Fatalf("the guard returned %v, want the decision it raises", err)
	}
	if e != nil {
		t.Fatalf("derived %+v, want the question", e)
	}
	if got.Decision == nil || got.Decision.Kind != "nothing_to_repair" {
		t.Fatalf("decision = %+v, want nothing_to_repair", got.Decision)
	}
	for _, want := range []string{"other-head", "head", "nothing to repair", "check the item again"} {
		if !strings.Contains(got.Decision.Reason, want) {
			t.Fatalf("the decision does not say %q: %q", want, got.Decision.Reason)
		}
	}
}

// repairlessReconcileEffects observes a settled item with nothing in flight: the
// reconcile pass reads no effect, no forge error and no worker, so what it does
// to the item's decision is the decision's alone.
type repairlessReconcileEffects struct{}

func (repairlessReconcileEffects) Execute(context.Context, FactoryItem, FactoryEffect) (FactoryOutcome, error) {
	return FactoryOutcome{}, nil
}

func (repairlessReconcileEffects) Observe(context.Context, FactoryItem) (FactoryObservation, error) {
	return FactoryObservation{}, nil
}

// TestReconcileClearsNothingToRepair: "check the item again" on an item stopped
// for nothing to repair clears the decision instead of bumping the version with
// nothing behind it (factory nothing-to-repair D3), and the next derivation
// reads the evidence and takes the step it supports.
func TestReconcileClearsNothingToRepair(t *testing.T) {
	ctx := context.Background()
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	created, err := s.Create(factoryReq(), now)
	if err != nil {
		t.Fatal(err)
	}
	base := repairlessRoundItem()
	i, err := s.Update(created.ID, "decision", created.Version, json.RawMessage(`{"decision":true}`), func(dst *FactoryItem) error {
		id, version := dst.ID, dst.Version
		*dst = base
		dst.ID, dst.Version = id, version
		factoryDecision(dst, "nothing_to_repair", factoryNothingToRepairDetail(*dst, dst.Rounds[0], 2), now)
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	if i.Decision == nil || i.Decision.Kind != "nothing_to_repair" {
		t.Fatalf("the test's premise is wrong: decision = %+v", i.Decision)
	}
	c := NewFactoryController(s, repairlessReconcileEffects{}, time.Now)
	got, err := c.reconcile(ctx, i, false, "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil {
		t.Fatalf("check again left the decision in place: %+v", got.Decision)
	}
	if got.State != factoryStateAfterRecovery(got.Effects[len(got.Effects)-1]) {
		t.Fatalf("state = %q, want the state its last effect runs in", got.State)
	}
	noted := false
	for _, ev := range got.History {
		if ev.Kind == "nothing_to_repair_rechecked" {
			noted = true
		}
	}
	if !noted {
		t.Fatalf("the reconcile journalled no nothing_to_repair_rechecked event: %+v", got.History)
	}
	next, e, err := AdvanceFactory(got, FactoryObservation{}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if next.Decision != nil {
		t.Fatalf("after check again the item still asks: %+v", next.Decision)
	}
	if e == nil || e.Kind != "spawn" || e.WorkerRole != "reviewer" {
		t.Fatalf("derived %+v, want the step the evidence supports", e)
	}
}

// TestFactoryRoundWithNothingToRepairIsNotSent is design D4's guard: a round
// whose prompt has no cause to state is not started, because an implementer sent
// with nothing to do changes nothing and the loop that follows spends a round
// on no work. The factory raises a decision instead, saying the round had
// nothing to repair and offering to check the item again.
func TestFactoryRoundWithNothingToRepairIsNotSent(t *testing.T) {
	i := nothingToRepairItem()
	now := time.Now()
	before := len(i.Effects)

	got, e, err := AdvanceFactory(i, FactoryObservation{}, now)
	if err != nil {
		t.Fatalf("the guard returned %v, want the decision it raises", err)
	}
	if e != nil {
		t.Fatalf("an implementer was sent with nothing to repair: %+v", e)
	}
	if len(got.Effects) != before {
		t.Fatalf("the guard journalled an effect: %+v", got.Effects[before:])
	}
	if got.Decision == nil || got.Decision.Kind != "nothing_to_repair" {
		t.Fatalf("decision = %+v, want nothing_to_repair", got.Decision)
	}
	if got.State != "needs_input" {
		t.Fatalf("state = %q, want the item stopped for the person", got.State)
	}
	for _, want := range []string{"nothing to repair", "check the item again"} {
		if !strings.Contains(got.Decision.Reason, want) {
			t.Fatalf("the decision does not say %q: %q", want, got.Decision.Reason)
		}
	}
}

// TestFactoryFirstRoundIsSent proves the guard is limited to a round that would
// have to say why it exists: the first implementation of an approval is the work
// itself, and it is derived with no cause at all.
func TestFactoryFirstRoundIsSent(t *testing.T) {
	i := loopItem()
	i.State = "queued"
	i.BaseSHA = "base"
	if _, e, err := AdvanceFactory(i, FactoryObservation{BaseSHA: "base"}, time.Now()); err != nil || e == nil {
		t.Fatalf("the first round derived %+v (err %v), want the work started", e, err)
	}
}

// TestFactoryRoundWithACauseIsSent proves the guard does not stop the round the
// journal does owe: a conflict, a finding, a failed check, a question, a hand-back
// and an interrupted turn are each a reason the round exists.
func TestFactoryRoundWithACauseIsSent(t *testing.T) {
	t.Run("an owed conflict", func(t *testing.T) {
		i := nothingToRepairItem()
		i.Effects = append(i.Effects, FactoryEffect{ID: "resume-conflict", Kind: "resume", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, ExpectedBase: "0123abcd"})
		i.History = append(i.History, FactoryEvent{Kind: "pr_conflicting", EffectID: "resume-conflict", Message: "delivery PR #1 conflicts with main"})
		got, e, err := AdvanceFactory(i, FactoryObservation{}, time.Now())
		if err != nil || e == nil || e.Kind != "implement" {
			t.Fatalf("derived %+v (decision %+v) err=%v, want the conflict repair", e, got.Decision, err)
		}
	})

	t.Run("the previous round's findings", func(t *testing.T) {
		i := nothingToRepairItem()
		i.Rounds[0].Review = &FactoryReport{Outcome: "complete", InputsAccessible: true, Findings: []ReviewFinding{{Title: "the gate is broken", Severity: "blocking", Path: "web/bridge/factory_gate.go", Line: 7, Body: "a blocking body"}}}
		got, e, err := AdvanceFactory(i, FactoryObservation{}, time.Now())
		if err != nil || e == nil || e.Kind != "implement" {
			t.Fatalf("derived %+v (decision %+v) err=%v, want the repair", e, got.Decision, err)
		}
	})

	t.Run("a hand-back", func(t *testing.T) {
		i := nothingToRepairItem()
		i.Rounds[0].Implementation = &FactoryReport{Outcome: "partial", Summary: "half the plan", Remaining: []string{"the second half"}}
		got, e, err := AdvanceFactory(i, FactoryObservation{}, time.Now())
		if err != nil || e == nil || e.Kind != "implement" {
			t.Fatalf("derived %+v (decision %+v) err=%v, want the continuation", e, got.Decision, err)
		}
	})
}

// publishedUnreviewedParkItem is the b578bb15 shape: round 2 merged its target
// and published its head, a forge 503 raised a decision before the round's
// checks were read, and parkWaiting parked the implementer with an empty
// ResumeTo — the post-publish step waits on checks, so it derived nothing. The
// person's retry has cleared the decision.
func publishedUnreviewedParkItem() FactoryItem {
	i := loopItem()
	i.State = "queued"
	i.Rounds = []FactoryRound{
		{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-1", TreeSHA: "tree-1", ImplementEffectID: "implement-1",
			Review:     &FactoryReport{Outcome: "complete", HeadSHA: "head-1", BaseSHA: "base", InputsAccessible: true, Findings: []ReviewFinding{{Title: "gap", Severity: "blocking", Path: "a.go"}}},
			FinishedAt: time.Now().Add(-4 * time.Hour)},
		{Number: 2, ApprovalRevision: 1, BaseSHA: "target", HeadSHA: "head-2", TreeSHA: "tree-2", ImplementEffectID: "implement-2", Causes: []string{"review", "conflict"}},
	}
	i.Effects = []FactoryEffect{
		{ID: "implement-2", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 2, ApprovalRevision: 1,
			Outcome: &FactoryOutcome{EffectID: "implement-2", Confirmed: true, HeadSHA: "head-2", TreeSHA: "tree-2", BaseSHA: "target", Report: &FactoryReport{OperationID: "implement-2", Outcome: "complete"}}},
		{ID: "publish-2", Kind: "publish", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1,
			Outcome: &FactoryOutcome{EffectID: "publish-2", Confirmed: true, HeadSHA: "head-2", TreeSHA: "tree-2"}},
		{ID: "park-2", Kind: "park", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, ResumeTo: "",
			Outcome: &FactoryOutcome{EffectID: "park-2", Confirmed: true}},
	}
	i.History = []FactoryEvent{
		{At: time.Now().Add(-2 * time.Hour), Kind: "recovery", Message: "forge API returned 503"},
		{At: time.Now().Add(-2 * time.Hour), Kind: "parked_waiting", EffectID: "park-2", Message: ""},
	}
	return i
}

// TestFactoryEmptyResumeParkAfterPublishWaitsForChecks: a parked_waiting park
// with an empty ResumeTo after an unreviewed published round joins the ordinary
// post-publish rule. With no checks read it waits in checking; it never opens a
// round with nothing to repair.
func TestFactoryEmptyResumeParkAfterPublishWaitsForChecks(t *testing.T) {
	i := publishedUnreviewedParkItem()
	got, e, err := AdvanceFactory(i, FactoryObservation{}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil {
		t.Fatalf("decision = %+v, want none: the round's checks are owed, not a repair", got.Decision)
	}
	if e != nil {
		t.Fatalf("derived %+v, want nothing until the round's checks are read", e)
	}
	if got.State != "checking" {
		t.Fatalf("state = %q, want checking", got.State)
	}
}

// TestFactoryEmptyResumeParkAfterPublishSpawnsReviewer: once the round's checks
// are read on its head, the same park sends the reviewer, as any post-publish
// park does.
func TestFactoryEmptyResumeParkAfterPublishSpawnsReviewer(t *testing.T) {
	i := publishedUnreviewedParkItem()
	ci := &FactoryCI{HeadSHA: "head-2", Complete: true}
	got, e, err := AdvanceFactory(i, FactoryObservation{CI: ci}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil {
		t.Fatalf("decision = %+v, want none", got.Decision)
	}
	if e == nil || e.Kind != "spawn" || e.WorkerRole != "reviewer" {
		t.Fatalf("derived %+v, want the reviewer spawned", e)
	}
}
