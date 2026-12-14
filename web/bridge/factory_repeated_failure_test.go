// web/bridge/factory_repeated_failure_test.go — the count behind the rule that
// a step failing the same way three times in a row stops the item for a person
// (journal-size design J3).
package bridge

import (
	"testing"
)

// restackFailure is one completed restack git could not apply, as the loop of
// 11 December journalled them: the same conflict, on another base commit.
func restackFailure(id, base string) FactoryEffect {
	return FactoryEffect{ID: id, Kind: "restack", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1,
		Outcome: &FactoryOutcome{EffectID: id, Confirmed: true, Error: factoryRestackConflictReason(base, []string{"app/floor.dart"})}}
}

// failedEffect is one completed step of any kind that ended in an error.
func failedEffect(id, kind, err string) FactoryEffect {
	return FactoryEffect{ID: id, Kind: kind, Status: "completed", Outcome: &FactoryOutcome{EffectID: id, Confirmed: true, Error: err}}
}

// TestMaskErrorMatchesRebaseErrorsWithDifferentShas is the failure the loop
// repeated: the same rebase, conflicting in the same paths, onto a different
// base commit each time. Masked, they are one failure.
func TestMaskErrorMatchesRebaseErrorsWithDifferentShas(t *testing.T) {
	first := factoryRestackConflictReason("1111111aaaaaaa", []string{"app/floor.dart"})
	second := factoryRestackConflictReason("2222222bbbbbbb", []string{"app/floor.dart"})
	if first == second {
		t.Fatal("the two errors are the same string before masking, so the test proves nothing")
	}
	if got, want := factoryMaskError(second), factoryMaskError(first); got != want {
		t.Fatalf("masked %q, want %q", got, want)
	}
	// Decimal numbers are the other part of a message that names one attempt.
	if got, want := factoryMaskError("exit status 1"), factoryMaskError("exit status 128"); got != want {
		t.Fatalf("masked %q, want %q", got, want)
	}
	// A short run is not a commit ID, and masking must not eat the words.
	if got, want := factoryMaskError("the floor moved"), "the floor moved"; got != want {
		t.Fatalf("masked %q, want %q", got, want)
	}
}

// TestMaskErrorKeepsDifferentPaths proves masking keeps the part of a failure
// that says what actually broke: two rebases that conflict in different paths
// are different failures.
func TestMaskErrorKeepsDifferentPaths(t *testing.T) {
	first := factoryRestackConflictReason("1111111aaaaaaa", []string{"app/floor.dart"})
	second := factoryRestackConflictReason("1111111aaaaaaa", []string{"app/other.dart"})
	if factoryMaskError(first) == factoryMaskError(second) {
		t.Fatalf("two conflicts in different paths masked alike: %q", factoryMaskError(first))
	}
}

// TestRepeatedFailureNeedsThreeInARow proves the count and the threshold.
func TestRepeatedFailureNeedsThreeInARow(t *testing.T) {
	next := FactoryEffect{Kind: "restack"}
	one := FactoryItem{ID: "item", Effects: []FactoryEffect{restackFailure("r1", "1111111aaaaaaa")}}
	if count, ok := factoryRepeatedFailure(one, next); ok || count != 1 {
		t.Fatalf("one failure counted %d ok=%v, want 1 and no stop", count, ok)
	}
	two := FactoryItem{ID: "item", Effects: []FactoryEffect{
		restackFailure("r1", "1111111aaaaaaa"),
		restackFailure("r2", "2222222bbbbbbb"),
	}}
	if count, ok := factoryRepeatedFailure(two, next); ok || count != 2 {
		t.Fatalf("two failures counted %d ok=%v, want 2 and no stop", count, ok)
	}
	three := FactoryItem{ID: "item", Effects: []FactoryEffect{
		restackFailure("r1", "1111111aaaaaaa"),
		restackFailure("r2", "2222222bbbbbbb"),
		restackFailure("r3", "3333333ccccccc"),
	}}
	if count, ok := factoryRepeatedFailure(three, next); !ok || count != 3 {
		t.Fatalf("three failures counted %d ok=%v, want 3 and a stop", count, ok)
	}
}

// A step that succeeded between the failures breaks the run: the item is making
// progress, so nothing is asked.
func TestASuccessBetweenFailuresResetsTheCount(t *testing.T) {
	i := FactoryItem{ID: "item", Effects: []FactoryEffect{
		restackFailure("r1", "1111111aaaaaaa"),
		restackFailure("r2", "2222222bbbbbbb"),
		{ID: "r3", Kind: "restack", Status: "completed", Outcome: &FactoryOutcome{EffectID: "r3", Confirmed: true}},
		restackFailure("r4", "4444444ddddddd"),
	}}
	count, ok := factoryRepeatedFailure(i, FactoryEffect{Kind: "restack"})
	if ok || count != 1 {
		t.Fatalf("counted %d ok=%v, want 1 and no stop", count, ok)
	}
}

// Three failures of one step say nothing about another step.
func TestDifferentKindsDoNotCount(t *testing.T) {
	i := FactoryItem{ID: "item", Effects: []FactoryEffect{
		restackFailure("r1", "1111111aaaaaaa"),
		restackFailure("r2", "2222222bbbbbbb"),
		failedEffect("i1", "implement", factoryRestackConflictReason("3333333ccccccc", []string{"app/floor.dart"})),
	}}
	if count, ok := factoryRepeatedFailure(i, FactoryEffect{Kind: "restack"}); ok || count != 0 {
		t.Fatalf("restack counted %d ok=%v, want 0 and no stop", count, ok)
	}
	if count, ok := factoryRepeatedFailure(i, FactoryEffect{Kind: "publish"}); ok || count != 0 {
		t.Fatalf("publish counted %d ok=%v, want 0 and no stop", count, ok)
	}
}
