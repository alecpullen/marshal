package bridge

import (
	"errors"
	"testing"
	"time"
)

// retryableStop is loopItem() stopped after a completed implement effect: the
// item the one-click retry exists for. Its next step is publish, which the
// allowance already covers, so no rounds are needed to continue.
func retryableStop(kind, reason string) FactoryItem {
	i := loopItem()
	i.State = "needs_input"
	i.Decision = &FactoryDecision{ID: "decision-item-1", Kind: kind, Reason: reason}
	i.Effects = []FactoryEffect{{
		ID: "item-1", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1,
		Outcome: &FactoryOutcome{EffectID: "item-1", Confirmed: true, HeadSHA: "head", TreeSHA: "tree"},
	}}
	return i
}

// TestFactoryRetryWithoutRoundsAfterAForgeStop proves a stop the item can walk
// out of needs no form: the retry is accepted with zero rounds, it is journalled
// so the person's action is recorded, and the item continues into the step the
// stop interrupted (legibility spec D4).
func TestFactoryRetryWithoutRoundsAfterAForgeStop(t *testing.T) {
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	i := retryableStop("ci_unavailable", "forge API returned 502")
	before := len(i.Grants)

	cmd := FactoryCommand{RequestID: "retry-1", Kind: "retry", DecisionID: "decision-item-1", Reason: "Retry from the Studio"}
	if err := factoryApplyCommand(&i, cmd, now); err != nil {
		t.Fatalf("a retry without rounds was refused: %v", err)
	}
	if i.Decision != nil {
		t.Fatalf("the retry left the decision in place: %+v", i.Decision)
	}
	if len(i.Grants) != before+1 {
		t.Fatalf("grants = %d, want the retry recorded beside the initial grant", len(i.Grants))
	}
	if got := i.Grants[len(i.Grants)-1]; got.AdditionalRounds != 0 || got.ID != "retry-1" {
		t.Fatalf("journalled grant = %+v, want a zero-round grant named by the request", got)
	}
	if i.State != "repairing" {
		t.Fatalf("state = %q, want repairing", i.State)
	}

	// The item continues into the step the forge stop interrupted.
	next, e, err := AdvanceFactory(i, FactoryObservation{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "publish" {
		t.Fatalf("derived %+v, want the publish the stop interrupted", e)
	}
	if next.Decision != nil {
		t.Fatalf("the advance re-raised %+v", next.Decision)
	}
}

// TestFactoryRetryWithoutRoundsRefusedWhenExhausted proves the form is still
// required exactly when there is nothing left to run: a spent allowance refuses
// a retry that grants no rounds, and admits the one that grants one.
func TestFactoryRetryWithoutRoundsRefusedWhenExhausted(t *testing.T) {
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	i := retryableStop("exhausted", "implementation round allowance exhausted")

	zero := FactoryCommand{RequestID: "retry-0", Kind: "retry", DecisionID: "decision-item-1", Reason: "Retry from the Studio"}
	if err := factoryApplyCommand(&i, zero, now); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("a spent allowance accepted a retry without rounds: %v", err)
	}
	if i.Decision == nil || i.Decision.Kind != "exhausted" {
		t.Fatalf("the refused retry moved the item: %+v", i.Decision)
	}

	one := FactoryCommand{RequestID: "retry-1", Kind: "retry", DecisionID: "decision-item-1", Reason: "Retry from the Studio", AdditionalRounds: 1}
	if err := factoryApplyCommand(&i, one, now); err != nil {
		t.Fatalf("a retry granting a round was refused: %v", err)
	}
	if got := i.Grants[len(i.Grants)-1]; got.AdditionalRounds != 1 {
		t.Fatalf("journalled grant = %+v, want one round", got)
	}
	// The allowance is spent no longer: the item continues instead of being
	// stopped again for it.
	next, e, err := AdvanceFactory(i, FactoryObservation{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if e == nil {
		t.Fatalf("the granted retry derived no step (decision %+v)", next.Decision)
	}
	if next.Decision != nil {
		t.Fatalf("the granted retry re-raised %+v", next.Decision)
	}
}

// TestFactoryZeroRoundGrantDoesNotHideNoProgress proves a zero-round retry is
// never read as "the allowance was extended": a repair that leaves the tree
// exactly as the review saw it still raises no_progress, whatever the person
// pressed afterwards (legibility spec D4).
func TestFactoryZeroRoundGrantDoesNotHideNoProgress(t *testing.T) {
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	finished := now.Add(-time.Hour)

	i := loopItem()
	i.State = "repairing"
	i.Effects = []FactoryEffect{{ID: "item-1", Kind: "resume", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "item-1", Confirmed: true, HeadSHA: "head", TreeSHA: "tree"}}}
	i.Rounds = []FactoryRound{
		{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-1", TreeSHA: "tree", StartedAt: finished.Add(-time.Hour), FinishedAt: finished.Add(-30 * time.Minute),
			Review: &FactoryReport{Outcome: "complete", Findings: []ReviewFinding{{Title: "the API is broken", Severity: "blocking"}}}},
		{Number: 2, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head", TreeSHA: "tree", StartedAt: finished.Add(-30 * time.Minute), FinishedAt: finished,
			Review: &FactoryReport{Outcome: "complete", Findings: []ReviewFinding{{Title: "the API is still broken", Severity: "blocking"}}}},
	}
	// The person retried with no rounds after the round finished: nothing was
	// granted, so nothing was extended.
	i.Grants = []FactoryGrant{
		{ID: "initial", AdditionalRounds: 5, At: now.Add(-2 * time.Hour)},
		{ID: "retry-0", Reason: "Retry from the Studio", AdditionalRounds: 0, At: finished.Add(time.Minute)},
	}

	got, e, err := AdvanceFactory(i, FactoryObservation{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if e != nil || got.Decision == nil || got.Decision.Kind != "no_progress" {
		t.Fatalf("effect=%+v decision=%+v, want no_progress", e, got.Decision)
	}

	// A grant that really adds a round is what lets the repair run instead.
	granted := i
	granted.Grants = []FactoryGrant{
		{ID: "initial", AdditionalRounds: 5, At: now.Add(-2 * time.Hour)},
		{ID: "retry-1", Reason: "one more", AdditionalRounds: 1, At: finished.Add(time.Minute)},
	}
	got, e, err = AdvanceFactory(granted, FactoryObservation{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "implement" || got.Decision != nil {
		t.Fatalf("effect=%+v decision=%+v, want the granted repair round", e, got.Decision)
	}
}
