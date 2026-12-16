package bridge

import (
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// parkWaitingFor journals the park parkWaiting writes for an item stopped for a
// person: the worker gives its lane back, and the step it resumes into is
// recorded beside the park. It stands in for the controller's own pass, which a
// derivation test does not run.
func parkWaitingFor(t *testing.T, i FactoryItem, resumeTo string, now time.Time) FactoryItem {
	t.Helper()
	e := factoryNext(&i, "park", "implementer", 0, now)
	e.ResumeTo = resumeTo
	i.Effects[len(i.Effects)-1].ResumeTo = resumeTo
	i.History = append(i.History, FactoryEvent{At: now, Kind: "parked_waiting", EffectID: e.ID, Message: resumeTo})
	out, err := CompleteFactoryEffect(i, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true}, now)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// resumeIntoImplement derives the resume the park left owed and settles it, so
// the item stands where the implementer's next turn is derived from.
func resumeIntoImplement(t *testing.T, i FactoryItem, obs FactoryObservation, now time.Time) FactoryItem {
	t.Helper()
	got, e, err := AdvanceFactory(i, obs, now)
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "resume" {
		t.Fatalf("after the wait derived %+v (decision %+v), want the resume of the parked implementer", e, got.Decision)
	}
	return completeEffect(t, got, e, now)
}

// TestConflictRoundNamesTheMerge is the live loop on CI speed 2: the delivery
// pull request conflicts, the implementer is resumed to merge the target, and
// the implement that follows reported "no findings and no failed check" because
// its prompt never named the conflict. The round that answers the conflict is
// free work (design D1), and its prompt says so — the target head and all —
// however many parks and resumes stand between the conflict and the turn.
func TestConflictRoundNamesTheMerge(t *testing.T) {
	i, published := parkedDeliveryItem(60)
	i.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 1, At: published}}
	now := published.Add(time.Hour)
	obs := waitingObservation(i, "conflicting", "0123abcd")

	// The forge says the delivery pull request conflicts: the implementer is
	// resumed to merge the target.
	got, e, err := AdvanceFactory(i, obs, now)
	if err != nil || e == nil || e.Kind != "resume" {
		t.Fatalf("%+v %v", e, err)
	}
	got = completeEffect(t, got, e, now)

	// A merge of the target spends no allowance, so the round starts on the
	// target head rather than stopping for one the person would have to grant.
	got, e, err = AdvanceFactory(got, obs, now)
	if err != nil || e == nil || e.Kind != "implement" || got.Decision != nil {
		t.Fatalf("effect=%+v decision=%+v err=%v, want the round that merges the target", e, got.Decision, err)
	}
	if r := got.Rounds[len(got.Rounds)-1]; r.BaseSHA != "0123abcd" {
		t.Fatalf("the conflict round stands on %q, want the target head", r.BaseSHA)
	}
	if r := got.Rounds[len(got.Rounds)-1]; len(r.Causes) != 1 || r.Causes[0] != contract.FactoryRoundCauseConflict {
		t.Fatalf("the round's causes = %v, want exactly %q", r.Causes, contract.FactoryRoundCauseConflict)
	}
	prompt, err := BuildFactoryPrompt(got, *e)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"conflicts with",
		"0123abcd",
		"git merge 0123abcd",
		"never rebase",
		"Do not push",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("the conflict round's prompt lacks %q:\n%s", want, prompt)
		}
	}
}

// TestFactoryGrantedRestackConflictRoundNamesTheMerge is the same for a restack
// git could not apply: the conflict is owed by the journal, so a park and a
// resume between the failed rebase and the implementer's turn do not lose it.
func TestFactoryGrantedRestackConflictRoundNamesTheMerge(t *testing.T) {
	i, published := stackedOnMergedNeed()
	now := published.Add(time.Hour)
	obs := waitingObservation(i, "conflicting", "new-main")

	got, e := advanceUnparked(t, i, obs, now)
	if e == nil || e.Kind != "restack" {
		t.Fatalf("a conflicting stacked PR derived %+v (decision %+v), want a restack", e, got.Decision)
	}
	got, err := CompleteFactoryEffect(got, e.ID, restackConflictOutcome(e, "new-main"), now)
	if err != nil {
		t.Fatal(err)
	}

	// The item waits on the person for a moment — a park hands its lane back —
	// and the wait ends with a resume before the implementer's turn.
	got = parkWaitingFor(t, got, "implement", now)
	got = resumeIntoImplement(t, got, obs, now)

	got, e, err = AdvanceFactory(got, obs, now)
	if err != nil || e == nil || e.Kind != "implement" {
		t.Fatalf("after the wait derived %+v (decision %+v) err=%v, want the implement", e, got.Decision, err)
	}
	prompt, err := BuildFactoryPrompt(got, *e)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"new-main", "app/floor.dart", "git merge new-main"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("the granted restack round's prompt lacks %q:\n%s", want, prompt)
		}
	}
}
