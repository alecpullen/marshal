package bridge

import (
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
