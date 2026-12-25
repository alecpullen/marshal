// web/bridge/factory_repeated_failure_decision_test.go — the decision the
// factory raises instead of sending a step that keeps failing the same way, and
// the two answers it takes (journal-size design J3).
package bridge

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// repeatedRestackItem is the journal the 11 December loop left behind, scripted:
// a stacked item the factory restacked three times, each restack failing with
// the same conflict on another base and moving nothing, so the derivation wants
// to send a fourth. Its implementer is live, because it is what ran the three.
func repeatedRestackItem(t *testing.T) (FactoryItem, time.Time) {
	t.Helper()
	i, published := stackedOnMergedNeed()
	now := published.Add(time.Hour)
	i.State = "checking"
	i.Stage = "restack"
	i.Workers[0].Parked = false
	i.Effects = append(i.Effects,
		restackFailure("restack-1", "1111111aaaaaaa"),
		restackFailure("restack-2", "2222222bbbbbbb"),
		restackFailure("restack-3", "3333333ccccccc"),
	)
	return i, now
}

// TestThirdIdenticalRestackFailureRaisesRepeatedFailure reproduces Finding 1:
// the factory kept sending the same restack, and nothing asked. The fourth send
// is a decision instead, naming the step, the count and the error.
func TestThirdIdenticalRestackFailureRaisesRepeatedFailure(t *testing.T) {
	i, now := repeatedRestackItem(t)
	// Without the rule this is what the derivation does: a fourth restack.
	if _, unguarded, err := deriveFactoryEffect(nil, i, waitingObservation(i, "conflicting", "new-main"), now, nil, nil); err != nil || unguarded == nil || unguarded.Kind != "restack" {
		t.Fatalf("the scripted item does not derive the restack the rule is for: %+v err=%v", unguarded, err)
	}

	next, e, err := AdvanceFactory(i, waitingObservation(i, "conflicting", "new-main"), now)
	if err != nil {
		t.Fatal(err)
	}
	if e != nil {
		t.Fatalf("the fourth identical failure sent %+v, want no step", e)
	}
	if next.Decision == nil || next.Decision.Kind != "repeated_failure" {
		t.Fatalf("decision = %+v, want a repeated_failure stop", next.Decision)
	}
	if next.State != "needs_input" {
		t.Fatalf("state %q, want the item waiting for a person", next.State)
	}
	reason := next.Decision.Reason
	for _, want := range []string{"restack", "3", "app/floor.dart"} {
		if !strings.Contains(reason, want) {
			t.Fatalf("reason %q does not name %q", reason, want)
		}
	}
	if !strings.Contains(next.Decision.Question, "Retry it, or stop the item?") {
		t.Fatalf("question %q does not offer the two answers", next.Decision.Question)
	}
	// The step is not journalled: a prepared effect would hold the item.
	for _, effect := range next.Effects {
		if effect.Kind == "restack" && effect.Status != "completed" {
			t.Fatalf("the stopped step was journalled: %+v", effect)
		}
	}
	if !factoryHistoryHas(next, "repeated_failure") {
		t.Fatal("the stop was not journalled")
	}
}

// TestRetryOfRepeatedFailureSendsTheStepAgain proves the retry's two halves: the
// step goes out again, and the count starts from it.
func TestRetryOfRepeatedFailureSendsTheStepAgain(t *testing.T) {
	i, now := repeatedRestackItem(t)
	stopped, _, err := AdvanceFactory(i, waitingObservation(i, "conflicting", "new-main"), now)
	if err != nil || stopped.Decision == nil {
		t.Fatalf("no repeated_failure decision to retry: %+v err=%v", stopped.Decision, err)
	}
	retried := stopped
	if err := factoryApplyCommand(&retried, FactoryCommand{Kind: "retry", RequestID: "retry-1", DecisionID: stopped.Decision.ID, Reason: "send it again"}, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	later := now.Add(2 * time.Minute)
	next, e, err := AdvanceFactory(retried, waitingObservation(retried, "conflicting", "new-main"), later)
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "restack" {
		t.Fatalf("the retry derived %+v (decision %+v), want the restack it answered", e, next.Decision)
	}
	if next.Decision != nil {
		t.Fatalf("the retry left decision %+v", next.Decision)
	}

	// The count starts from the retry: two more identical failures do not stop
	// the item again, and the third does.
	two := factoryCopy(retried)
	two.Effects = append(two.Effects,
		restackFailure("after-retry-1", "4444444ddddddd"),
		restackFailure("after-retry-2", "5555555eeeeeee"),
	)
	if _, e, err := AdvanceFactory(two, waitingObservation(two, "conflicting", "new-main"), later); err != nil || e == nil || e.Kind != "restack" {
		t.Fatalf("two failures after the retry derived %+v err=%v, want the restack again", e, err)
	}
	three := factoryCopy(two)
	three.Effects = append(three.Effects, restackFailure("after-retry-3", "6666666fffffff"))
	stoppedAgain, e, err := AdvanceFactory(three, waitingObservation(three, "conflicting", "new-main"), later)
	if err != nil {
		t.Fatal(err)
	}
	if e != nil {
		t.Fatalf("the third failure after the retry sent %+v, want no step", e)
	}
	if stoppedAgain.Decision == nil || stoppedAgain.Decision.Kind != "repeated_failure" {
		t.Fatalf("decision = %+v, want the rule to fire three failures after the retry", stoppedAgain.Decision)
	}
}

// TestStopOfRepeatedFailureStopsTheItem proves the other answer: stop is the
// command every stop already takes.
func TestStopOfRepeatedFailureStopsTheItem(t *testing.T) {
	i, now := repeatedRestackItem(t)
	stopped, _, err := AdvanceFactory(i, waitingObservation(i, "conflicting", "new-main"), now)
	if err != nil || stopped.Decision == nil {
		t.Fatalf("no repeated_failure decision to stop: %+v err=%v", stopped.Decision, err)
	}
	if err := factoryApplyCommand(&stopped, FactoryCommand{Kind: "stop", RequestID: "stop-1", DecisionID: stopped.Decision.ID, Reason: "stop it"}, now); err != nil {
		t.Fatal(err)
	}
	if stopped.State != "stopping" {
		t.Fatalf("state %q, want the item stopping", stopped.State)
	}
}

// TestPathsThatAlreadyAskAreUnchanged proves the rule changes nothing where a
// failure already stops the item: the completion path raises its own decision,
// the run never reaches four, and the guard does not replace it.
func TestPathsThatAlreadyAskAreUnchanged(t *testing.T) {
	i, published := stackedOnMergedNeed()
	now := published.Add(time.Hour)
	i.State = "checking"
	// The implementer ran the restacks below, so it is live.
	i.Workers[0].Parked = false
	// Two restacks that could not make their base: each is the person's
	// question at completion, and neither is a restack the guard counts.
	i.Effects = append(i.Effects,
		FactoryEffect{ID: "restack-1", Kind: "restack", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1,
			Outcome: &FactoryOutcome{EffectID: "restack-1", Confirmed: true, Error: "the base could not be made"}},
		FactoryEffect{ID: "restack-2", Kind: "restack", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1,
			Outcome: &FactoryOutcome{EffectID: "restack-2", Confirmed: true, Error: "the base could not be made"}},
	)
	next, e, err := AdvanceFactory(i, waitingObservation(i, "conflicting", "new-main"), now)
	if err != nil || e == nil || e.Kind != "restack" {
		t.Fatalf("derived %+v (decision %+v) err=%v, want the third restack", e, next.Decision, err)
	}
	// Its completion raises the path's own decision, exactly as before.
	done, err := CompleteFactoryEffect(next, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true, Error: "the base could not be made"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if done.Decision == nil || done.Decision.Kind != "need_conflict" {
		t.Fatalf("decision = %+v, want the path's own need_conflict", done.Decision)
	}
	// The guard is not consulted while a decision stands, so nothing rewrites it.
	after, again, err := AdvanceFactory(done, waitingObservation(done, "conflicting", "new-main"), now)
	if err != nil || again != nil {
		t.Fatalf("an item waiting for a person derived %+v err=%v", again, err)
	}
	if after.Decision == nil || after.Decision.Kind != "need_conflict" {
		t.Fatalf("the stop was rewritten to %+v", after.Decision)
	}
}

// A journal written before the rule existed can carry more than three identical
// failures; the decision says how many, and the question says the same.
func TestALongerRunIsCountedAndSaid(t *testing.T) {
	i, now := repeatedRestackItem(t)
	for n := 4; n <= 6; n++ {
		i.Effects = append(i.Effects, restackFailure(fmt.Sprintf("restack-%d", n), fmt.Sprintf("%d111111aaaaaaa", n)))
	}
	next, e, err := AdvanceFactory(i, waitingObservation(i, "conflicting", "new-main"), now)
	if err != nil || e != nil {
		t.Fatalf("derived %+v err=%v, want no step", e, err)
	}
	if next.Decision == nil || next.Decision.Kind != "repeated_failure" {
		t.Fatalf("decision = %+v, want a repeated_failure stop", next.Decision)
	}
	if !strings.Contains(next.Decision.Reason, "6") {
		t.Fatalf("reason %q does not say how many failures there were", next.Decision.Reason)
	}
	if !strings.Contains(next.Decision.Question, "6 times") {
		t.Fatalf("question %q does not say how many failures there were", next.Decision.Question)
	}
}
