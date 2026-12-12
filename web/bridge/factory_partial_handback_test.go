package bridge

import (
	"strings"
	"testing"
	"time"
)

// partialItem is an item whose implementer has run one round and handed part of
// the plan back: the round on record, the effect in flight, and the worker
// session the continuation runs in.
func partialItem(t *testing.T, allowance int) FactoryItem {
	t.Helper()
	i := loopItem()
	i.State = "implementing"
	i.Draft.Config.MaxRounds = allowance
	i.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: allowance, At: i.ApprovedAt}}
	i.Workers = []FactoryWorker{{AgentID: "i1", SessionID: "s1", Role: "implementer", SpawnEffectID: "spawn1"}}
	i.Effects = []FactoryEffect{{
		ID: "e1", Kind: "implement", Status: "dispatched", WorkerRole: "implementer",
		Round: 1, ApprovalRevision: 1, Worker: &i.Workers[0],
		ExpectedBase: "base", CreatedAt: i.ApprovedAt,
	}}
	i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: "e1", BaseSHA: "base", StartedAt: i.ApprovedAt}}
	return i
}

// completeHandBack completes effectID with a hand-back that says what is left.
func completeHandBack(t *testing.T, i FactoryItem, effectID, head string, remaining []string) FactoryItem {
	t.Helper()
	now := i.Rounds[len(i.Rounds)-1].StartedAt.Add(time.Hour)
	out, err := CompleteFactoryEffect(i, effectID, FactoryOutcome{
		EffectID: effectID, Confirmed: true, HeadSHA: head, TreeSHA: "tree-" + head, BaseSHA: "base",
		Report: &FactoryReport{
			OperationID: effectID, Outcome: "partial",
			Summary: "finished part of the plan", Remaining: remaining,
		},
	}, now)
	if err != nil {
		t.Fatalf("completing the hand-back: %v", err)
	}
	return out
}

// factoryEventMessage is the message of the first event of the given kind, and
// whether there is one.
func factoryEventMessage(i FactoryItem, kind string) (string, bool) {
	for _, ev := range i.History {
		if ev.Kind == kind {
			return ev.Message, true
		}
	}
	return "", false
}

// A hand-back is not the end of the run: the same implementer session continues
// in a new round, told exactly what it said was left and where its commits
// stand. Nothing is published in between.
func TestPartialResumesTheSameSessionWithTheRemainingList(t *testing.T) {
	i := completeHandBack(t, partialItem(t, 5), "e1", "head1", []string{"task 2: the controller", "task 3: the documentation"})

	if i.Decision != nil {
		t.Fatalf("a hand-back stopped the item for a person: %+v", i.Decision)
	}
	if len(i.Rounds) != 1 {
		t.Fatalf("rounds = %d, want the hand-back's round alone", len(i.Rounds))
	}
	round := i.Rounds[0]
	if round.Implementation == nil || round.Implementation.Outcome != "partial" {
		t.Fatalf("round implementation = %+v, want the hand-back", round.Implementation)
	}
	// The range and the head are the bridge's own evidence, never the model's.
	if round.Implementation.BaseSHA != "base" || round.Implementation.HeadSHA != "head1" {
		t.Fatalf("hand-back range = %q..%q, want base..head1", round.Implementation.BaseSHA, round.Implementation.HeadSHA)
	}
	if round.HeadSHA != "head1" || round.TreeSHA != "tree-head1" {
		t.Fatalf("round evidence = %q/%q", round.HeadSHA, round.TreeSHA)
	}
	if msg, ok := factoryEventMessage(i, "handed_back"); !ok || !strings.Contains(msg, "task 2: the controller") {
		t.Fatalf("handed_back event = %q/%v, want it to name what is left", msg, ok)
	}
	// No publish was derived: the hand-back is the last effect, and the next
	// step is the continuation rather than the delivery of unfinished work.
	next, effect, err := AdvanceFactory(i, FactoryObservation{}, i.Rounds[0].StartedAt.Add(2*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if effect == nil || effect.Kind != "implement" || effect.Round != 2 {
		t.Fatalf("next effect = %+v, want implement round 2", effect)
	}
	if effect.Worker == nil || effect.Worker.AgentID != "i1" || effect.Worker.SessionID != "s1" {
		t.Fatalf("continuation worker = %+v, want the same session", effect.Worker)
	}
	if effect.ExpectedHead != "head1" {
		t.Fatalf("continuation start head = %q, want the head the hand-back left", effect.ExpectedHead)
	}
	if len(next.Rounds) != 2 || next.Rounds[1].Number != 2 {
		t.Fatalf("rounds = %+v, want a second round", next.Rounds)
	}

	prompt, err := BuildFactoryRepairPrompt(next, *effect, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Continue the approved plan",
		"task 2: the controller",
		"task 3: the documentation",
		"finished part of the plan",
		"head1",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("the continuation prompt does not mention %q:\n%s", want, prompt)
		}
	}
	if strings.Contains(prompt, "Repair round") {
		t.Fatalf("a continuation was prompted as a repair:\n%s", prompt)
	}
}

// A continuation is a round like any other, so it spends the allowance: the
// round the hand-back asked for is the round the person's approval bought.
func TestContinuationCountsAgainstTheAllowance(t *testing.T) {
	i := completeHandBack(t, partialItem(t, 2), "e1", "head1", []string{"task 2: the controller"})
	next, effect, err := AdvanceFactory(i, FactoryObservation{}, i.Rounds[0].StartedAt.Add(2*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if effect == nil || effect.Kind != "implement" || effect.Round != 2 {
		t.Fatalf("next effect = %+v, want the continuation in round 2", effect)
	}
	if next.Decision != nil {
		t.Fatalf("the second round was refused: %+v", next.Decision)
	}
	if got, want := len(next.Rounds), 2; got != want {
		t.Fatalf("rounds = %d, want %d", got, want)
	}

	// The second round hands back again, and there is no round left to
	// continue in.
	second := completeHandBack(t, next, effect.ID, "head2", []string{"task 2: the controller"})
	stopped, _, err := AdvanceFactory(second, FactoryObservation{}, second.Rounds[1].StartedAt.Add(2*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if stopped.Decision == nil || stopped.Decision.Kind != "exhausted" {
		t.Fatalf("decision = %+v, want the spent allowance", stopped.Decision)
	}
}

// A hand-back that has nowhere to continue is the person's question, and the
// list it handed back is what they need to answer it.
func TestSpentAllowanceStopsWithTheRemainingList(t *testing.T) {
	i := partialItem(t, 1)
	i = completeHandBack(t, i, "e1", "head1", []string{"task 2: the controller", "task 3: the documentation"})
	stopped, effect, err := AdvanceFactory(i, FactoryObservation{}, i.Rounds[0].StartedAt.Add(2*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if effect != nil {
		t.Fatalf("a continuation was derived past the allowance: %+v", effect)
	}
	if stopped.Decision == nil || stopped.Decision.Kind != "exhausted" {
		t.Fatalf("decision = %+v, want the spent allowance", stopped.Decision)
	}
	for _, want := range []string{"task 2: the controller", "task 3: the documentation"} {
		if !strings.Contains(stopped.Decision.Reason, want) {
			t.Fatalf("decision reason %q does not carry %q", stopped.Decision.Reason, want)
		}
	}
}
