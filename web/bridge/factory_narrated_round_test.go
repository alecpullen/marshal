package bridge

import "testing"

// TestFactoryNarratedRoundSkipsARoundThatDidNotImplement is the wedge the live
// factory hit: the newest round recorded no implementation at all, so it
// describes nothing, and refusing readiness over it is permanent.
func TestFactoryNarratedRoundSkipsARoundThatDidNotImplement(t *testing.T) {
	item := FactoryItem{Rounds: []FactoryRound{
		{Number: 1, HeadSHA: "head-1", Implementation: &FactoryReport{Outcome: "complete", Narration: &FactoryNarration{Issue: "one"}}},
		{Number: 2},
	}}
	got, ok := factoryNarratedRound(item)
	if !ok {
		t.Fatal("no round selected")
	}
	if got.Number != 1 {
		t.Fatalf("selected round %d, want round 1", got.Number)
	}
}

// The newest round that did implement is the one whose narration describes the
// head, even with later rounds the journal opened and never filled.
func TestFactoryNarratedRoundPrefersTheNewestThatImplemented(t *testing.T) {
	item := FactoryItem{Rounds: []FactoryRound{
		{Number: 1, Implementation: &FactoryReport{Narration: &FactoryNarration{Issue: "one"}}},
		{Number: 2},
		{Number: 3, Implementation: &FactoryReport{Narration: &FactoryNarration{Issue: "three"}}},
		{Number: 4},
	}}
	got, ok := factoryNarratedRound(item)
	if !ok || got.Number != 3 {
		t.Fatalf("selected round %d (ok=%v), want round 3", got.Number, ok)
	}
}

// A round that implemented without a narration is not a candidate either: the
// body is composed from the narration, and there is none to borrow.
func TestFactoryNarratedRoundSkipsAnImplementationWithoutNarration(t *testing.T) {
	item := FactoryItem{Rounds: []FactoryRound{
		{Number: 1, Implementation: &FactoryReport{Narration: &FactoryNarration{Issue: "one"}}},
		{Number: 2, Implementation: &FactoryReport{Outcome: "complete"}},
	}}
	got, ok := factoryNarratedRound(item)
	if !ok || got.Number != 1 {
		t.Fatalf("selected round %d (ok=%v), want round 1", got.Number, ok)
	}
}

// Nothing narrated anywhere stays a refusal: there is nothing to describe the
// pull request with.
func TestFactoryNarratedRoundReportsNoneWhenNothingNarrated(t *testing.T) {
	if _, ok := factoryNarratedRound(FactoryItem{Rounds: []FactoryRound{{Number: 1}, {Number: 2}}}); ok {
		t.Fatal("a journal with no narration selected a round")
	}
	if _, ok := factoryNarratedRound(FactoryItem{}); ok {
		t.Fatal("a journal with no rounds selected a round")
	}
}

// A later narration with no round note still owes the whole-change description
// until a completed describe report carries one (design D7): accepting the
// missing note must not skip the description step.
func TestFactoryDescriptionOwedWithNoRoundNoteUntilDescribed(t *testing.T) {
	item := FactoryItem{Rounds: []FactoryRound{
		{Number: 1, Implementation: &FactoryReport{Outcome: "complete",
			Narration: &FactoryNarration{Issue: "original issue", Approach: "original approach"}}},
		{Number: 2, Implementation: &FactoryReport{Outcome: "complete", Summary: "implemented",
			Narration: &FactoryNarration{Issue: "repair issue", Approach: "repair approach"}}},
	}}
	if !factoryDescriptionOwed(item) {
		t.Fatal("a later narration with no round note did not owe a description")
	}
	item.Effects = []FactoryEffect{{
		ID: "describe-1", Kind: "describe", Status: "completed",
		Outcome: &FactoryOutcome{EffectID: "describe-1", Confirmed: true, Report: &FactoryReport{
			OperationID: "describe-1", Outcome: "complete", Summary: "described",
			Narration: &FactoryNarration{Issue: "whole change", Approach: "whole approach"},
		}},
	}}
	if factoryDescriptionOwed(item) {
		t.Fatal("a completed describe report did not discharge the owed description")
	}
}
