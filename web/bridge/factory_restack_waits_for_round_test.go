// web/bridge/factory_restack_waits_for_round_test.go — a restack is derived
// after the round whose implement turn asked a question, never over it.
package bridge

import (
	"strings"
	"testing"
	"time"
)

// answeredQuestionItem is the live item "Direct models 6": a stacked item whose
// first implement turn ended in a question, so its round never published a head
// and the implementer's work stands uncommitted in its checkout. The person has
// answered, the implementer is resumed, and in the meantime its needs merged, so
// the stack says a restack is owed.
func answeredQuestionItem() (FactoryItem, time.Time) {
	i, published := stackedOnMergedNeed()
	now := published.Add(time.Hour)
	i.Stack.State = factoryStackRestacking
	i.Workers[0].Parked = false
	i.State = "repairing"
	i.Stage = "resume"
	i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "old-main", ImplementEffectID: "implement", StartedAt: published.Add(-time.Hour)}}
	i.Effects = []FactoryEffect{
		{ID: "implement", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, ExpectedBase: "old-main",
			Outcome: &FactoryOutcome{EffectID: "implement", Confirmed: true, Report: &FactoryReport{OperationID: "implement", Outcome: "needs_input", Question: "which models?", Reason: "the plan names two"}}},
		{ID: "park", Kind: "park", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, ResumeTo: "implement", Worker: &i.Workers[0]},
		{ID: "resume", Kind: "resume", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Worker: &i.Workers[0]},
	}
	i.History = append(i.History, FactoryEvent{At: now, Kind: "answer", EffectID: "implement", Message: "the first one"})
	return i, now
}

// movedBaseObservation is what the forge reports while the restack is owed: the
// pull request is at the head the journal recorded and names a base the journal
// never recorded, because its needs moved the base.
func movedBaseObservation(i FactoryItem) FactoryObservation {
	pr := i.PRs[len(i.PRs)-1]
	pr.BaseSHA = "new-main"
	return FactoryObservation{
		RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true,
		HeadSHA: pr.HeadSHA, RemoteHead: pr.HeadSHA, BaseSHA: i.BaseSHA, TargetHead: "new-main",
		PR: &pr, CI: &FactoryCI{HeadSHA: pr.HeadSHA, Complete: true},
	}
}

// TestFactoryRestackWaitsForTheRoundThatAskedAQuestion is the live incident: the
// restack was derived over the implementer's uncommitted work, refused, and left
// the item uncertain for good. The answered question's round goes first, and the
// restack follows once it has published.
func TestFactoryRestackWaitsForTheRoundThatAskedAQuestion(t *testing.T) {
	i, now := answeredQuestionItem()
	if !factoryRoundAwaitsAnswer(i) {
		t.Fatal("the round whose implement turn asked a question is not read as unfinished")
	}
	obs := movedBaseObservation(i)

	next, e, err := advanceFactory(emptyJournalView, i, obs, now)
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "implement" || e.WorkerRole != "implementer" {
		t.Fatalf("derived %+v (decision %+v), want the implement turn that continues the round", e, next.Decision)
	}
	// A deferred restack is still owed, so it must not read as a change outside
	// the factory's ownership: the forge reports the moved base.
	if next.Decision != nil {
		t.Fatalf("the deferred restack raised %q: %s", next.Decision.Kind, next.Decision.Reason)
	}
	if next.Stack.State != factoryStackRestacking {
		t.Fatalf("stack state %q, want the restack still owed", next.Stack.State)
	}
	prompt, err := BuildFactoryPrompt(next, *e)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, "the first one") {
		t.Fatalf("the continuing turn is not shown the answer:\n%s", prompt)
	}

	// The turn publishes the round's head; the restack is derived after it.
	done, err := CompleteFactoryEffect(next, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true, HeadSHA: "head2", TreeSHA: "tree2",
		Report: &FactoryReport{OperationID: e.ID, Outcome: "complete", Summary: "done"}}, now)
	if err != nil {
		t.Fatal(err)
	}
	if factoryRoundAwaitsAnswer(done) {
		t.Fatal("a round that published its head still reads as unfinished")
	}
	after, e, err := advanceFactory(emptyJournalView, done, obs, now)
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "restack" {
		t.Fatalf("after the round published derived %+v (decision %+v), want the restack", e, after.Decision)
	}
}

// A turn that asks again is the same wait: the restack is still not derived.
func TestFactoryRestackWaitsWhileTheRoundKeepsAsking(t *testing.T) {
	i, now := answeredQuestionItem()
	obs := movedBaseObservation(i)
	next, e, err := advanceFactory(emptyJournalView, i, obs, now)
	if err != nil || e == nil || e.Kind != "implement" {
		t.Fatalf("derived %+v err=%v", e, err)
	}
	asked, err := CompleteFactoryEffect(next, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true,
		Report: &FactoryReport{OperationID: e.ID, Outcome: "needs_input", Question: "and the rest?", Reason: "unclear"}}, now)
	if err != nil {
		t.Fatal(err)
	}
	if asked.Decision == nil || asked.Decision.Kind != "question" || !factoryRoundAwaitsAnswer(asked) {
		t.Fatalf("the second question left decision %+v", asked.Decision)
	}
}

// A round that finished, a first round that has not started and an item with no
// restack owed are not the deferral's to touch.
func TestFactoryRestackIsNotDeferredWithoutAnUnfinishedRound(t *testing.T) {
	i, now := answeredQuestionItem()
	i.Rounds[0].HeadSHA = "head"
	i.Effects[0].Outcome.Report = &FactoryReport{OperationID: "implement", Outcome: "complete", Summary: "done"}
	if factoryRoundAwaitsAnswer(i) {
		t.Fatal("a published round reads as unfinished")
	}
	got, e, err := advanceFactory(emptyJournalView, i, movedBaseObservation(i), now)
	if err != nil || e == nil || e.Kind != "restack" {
		t.Fatalf("a published round derived %+v (decision %+v) err=%v, want the restack", e, got.Decision, err)
	}
	if factoryRoundAwaitsAnswer(FactoryItem{}) {
		t.Fatal("an item with no round reads as unfinished")
	}
}

// A park journalled before the round published may have recorded the restack
// as the step it continues into; the round still goes first.
func TestFactoryRestackWaitsEvenWhenTheParkRecordedIt(t *testing.T) {
	i, now := answeredQuestionItem()
	i.Effects[1].ResumeTo = "restack"
	got, e, err := advanceFactory(emptyJournalView, i, movedBaseObservation(i), now)
	if err != nil || e == nil || e.Kind != "implement" {
		t.Fatalf("derived %+v (decision %+v) err=%v, want the implement turn", e, got.Decision, err)
	}
	// And with the worker still parked, the park's own ResumeTo is read.
	i, now = answeredQuestionItem()
	i.Effects = i.Effects[:2]
	i.Effects[1].ResumeTo = "restack"
	i.Workers[0].Parked = true
	got, e, err = advanceFactory(emptyJournalView, i, movedBaseObservation(i), now)
	if err != nil || e == nil || e.Kind != "resume" {
		t.Fatalf("a parked implementer derived %+v (decision %+v) err=%v, want its resume", e, got.Decision, err)
	}
}
