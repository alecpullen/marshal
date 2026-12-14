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
	return completeHandBackAt(t, i, effectID, head, "tree-"+head, remaining)
}

// completeHandBackAt is completeHandBack with the tree spelled out, so a turn
// that left the checkout exactly as it found it can be described.
func completeHandBackAt(t *testing.T, i FactoryItem, effectID, head, tree string, remaining []string) FactoryItem {
	t.Helper()
	now := i.Rounds[len(i.Rounds)-1].StartedAt.Add(time.Hour)
	out, err := CompleteFactoryEffect(i, effectID, FactoryOutcome{
		EffectID: effectID, Confirmed: true, HeadSHA: head, TreeSHA: tree, BaseSHA: "base",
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

// factoryEventCount counts the item's history events of one kind.
func factoryEventCount(i FactoryItem, kind string) int {
	n := 0
	for _, ev := range i.History {
		if ev.Kind == kind {
			n++
		}
	}
	return n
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

	// The second round hands back again with a different list, and there is no
	// round left to continue in.
	second := completeHandBack(t, next, effect.ID, "head2", []string{"task 2b: the controller's second half"})
	stopped, _, err := AdvanceFactory(second, FactoryObservation{}, second.Rounds[1].StartedAt.Add(2*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if stopped.Decision == nil || stopped.Decision.Kind != "exhausted" {
		t.Fatalf("decision = %+v, want the spent allowance", stopped.Decision)
	}
}

// A continuation that made no commit has nothing to continue from: it is the
// same checkout and the same list, so the item stops for a person instead of
// spending the next round on it.
func TestPartialWithoutNewCommitsStops(t *testing.T) {
	i := completeHandBack(t, partialItem(t, 5), "e1", "head1", []string{"task 2: the controller"})
	next, effect, err := AdvanceFactory(i, FactoryObservation{}, i.Rounds[0].StartedAt.Add(2*time.Hour))
	if err != nil || effect == nil {
		t.Fatalf("deriving the continuation: %+v %v", effect, err)
	}
	// The continuation leaves the checkout exactly as it found it: same head,
	// same tree, and a list of its own (so only the no-commit rule can fire).
	second := completeHandBackAt(t, next, effect.ID, "head1", "tree-head1", []string{"task 3: the documentation"})
	if second.Decision == nil || second.Decision.Kind != "no_progress" {
		t.Fatalf("decision = %+v, want no_progress", second.Decision)
	}
	if second.State != "needs_input" {
		t.Fatalf("state = %q, want the item stopped", second.State)
	}
	if !strings.Contains(second.Decision.Reason, "no new commit") {
		t.Fatalf("reason = %q, want it to say the continuation committed nothing", second.Decision.Reason)
	}
	if !strings.Contains(second.Decision.Reason, "task 3: the documentation") {
		t.Fatalf("reason = %q, want it to carry what is left", second.Decision.Reason)
	}
	// Both lists are in the reason: what the round before it handed back and
	// what this one still leaves. The person reads one sentence to see the
	// continuation made no progress on the work it was given.
	if !strings.Contains(second.Decision.Reason, "task 2: the controller") {
		t.Fatalf("reason = %q, want it to carry the previous round's list too", second.Decision.Reason)
	}
	// No third round was derived past the stop.
	if _, effect, err := AdvanceFactory(second, FactoryObservation{}, second.Rounds[1].StartedAt.Add(time.Hour)); err != nil || effect != nil {
		t.Fatalf("a stopped item was resumed: %+v %v", effect, err)
	}
}

// The same remaining work worded the same way twice is not progress, however
// much was committed: the item stops with both lists, so the person can see
// that the continuation had nothing new to say.
func TestRepeatedRemainingListStops(t *testing.T) {
	i := completeHandBack(t, partialItem(t, 5), "e1", "head1", []string{"Task 2: The Controller"})
	next, effect, err := AdvanceFactory(i, FactoryObservation{}, i.Rounds[0].StartedAt.Add(2*time.Hour))
	if err != nil || effect == nil {
		t.Fatalf("deriving the continuation: %+v %v", effect, err)
	}
	// A commit was made, so the no-commit rule cannot fire; the list is the
	// previous one after case and whitespace are normalised.
	second := completeHandBackAt(t, next, effect.ID, "head2", "tree-head2", []string{"task 2:   the controller"})
	if second.Decision == nil || second.Decision.Kind != "no_progress" {
		t.Fatalf("decision = %+v, want no_progress", second.Decision)
	}
	if !strings.Contains(second.Decision.Reason, "twice") {
		t.Fatalf("reason = %q, want it to say the list repeated", second.Decision.Reason)
	}
	for _, want := range []string{"Task 2: The Controller", "task 2:   the controller"} {
		if !strings.Contains(second.Decision.Reason, want) {
			t.Fatalf("reason = %q, want both lists, missing %q", second.Decision.Reason, want)
		}
	}
	// The hand-back is still on the round: the person reads what was said.
	if impl := second.Rounds[1].Implementation; impl == nil || impl.Outcome != "partial" {
		t.Fatalf("round implementation = %+v, want the hand-back recorded", impl)
	}
}

// A list that is merely worded differently is progress and continues: the
// comparison is what the turn said, not whether it repeated a phrase.
func TestChangedRemainingListContinues(t *testing.T) {
	i := completeHandBack(t, partialItem(t, 5), "e1", "head1", []string{"task 2: the controller"})
	next, effect, err := AdvanceFactory(i, FactoryObservation{}, i.Rounds[0].StartedAt.Add(2*time.Hour))
	if err != nil || effect == nil {
		t.Fatalf("deriving the continuation: %+v %v", effect, err)
	}
	second := completeHandBack(t, next, effect.ID, "head2", []string{"task 2b: the controller's second half"})
	if second.Decision != nil {
		t.Fatalf("a changed list stopped the item: %+v", second.Decision)
	}
	third, effect, err := AdvanceFactory(second, FactoryObservation{}, second.Rounds[1].StartedAt.Add(2*time.Hour))
	if err != nil || effect == nil || effect.Round != 3 {
		t.Fatalf("next effect = %+v %v, want a third round", effect, err)
	}
	if third.Decision != nil {
		t.Fatalf("the third round was refused: %+v", third.Decision)
	}
}

// completeTurn completes effectID with a finished implementer report.
func completeTurn(t *testing.T, i FactoryItem, effectID, head string) FactoryItem {
	t.Helper()
	now := i.Rounds[len(i.Rounds)-1].StartedAt.Add(time.Hour)
	out, err := CompleteFactoryEffect(i, effectID, FactoryOutcome{
		EffectID: effectID, Confirmed: true, HeadSHA: head, TreeSHA: "tree-" + head, BaseSHA: "base",
		Report: &FactoryReport{
			OperationID: effectID, Outcome: "complete",
			Summary: "finished the plan",
		},
	}, now)
	if err != nil {
		t.Fatalf("completing the finished turn: %v", err)
	}
	return out
}

// factoryEffectCount counts the item's effects of one kind.
func factoryEffectCount(i FactoryItem, kind string) int {
	n := 0
	for _, e := range i.Effects {
		if e.Kind == kind {
			n++
		}
	}
	return n
}

// Publishing waits for the turn that finished the plan: a hand-back never
// publishes, and the first complete turn publishes once, so CI and the review
// see the finished work rather than half of it.
func TestFinishedContinuationPublishesOnce(t *testing.T) {
	i := completeHandBack(t, partialItem(t, 5), "e1", "head1", []string{"task 2: the controller"})
	if got, want := factoryEventCount(i, "continued"), 0; got != want {
		t.Fatalf("continued events = %d, want %d before a round is derived", got, want)
	}

	next, effect, err := AdvanceFactory(i, FactoryObservation{}, i.Rounds[0].StartedAt.Add(2*time.Hour))
	if err != nil || effect == nil {
		t.Fatalf("deriving the continuation: %+v %v", effect, err)
	}
	if effect.Kind != "implement" || effect.Round != 2 {
		t.Fatalf("continuation = %+v, want implement round 2", effect)
	}
	if got := factoryEffectCount(next, "publish"); got != 0 {
		t.Fatalf("publishes after a hand-back = %d, want none", got)
	}
	if msg, ok := factoryEventMessage(next, "continued"); !ok || msg != "round 2" {
		t.Fatalf("continued event = %q/%v, want it to name round 2", msg, ok)
	}

	// The continuation finishes the plan, and that is the turn that publishes.
	done := completeTurn(t, next, effect.ID, "head2")
	final, published, err := AdvanceFactory(done, FactoryObservation{}, done.Rounds[1].StartedAt.Add(2*time.Hour))
	if err != nil || published == nil {
		t.Fatalf("deriving the publish: %+v %v", published, err)
	}
	if published.Kind != "publish" || published.ExpectedHead != "head2" {
		t.Fatalf("published = %+v, want the publish of head2", published)
	}
	if got := factoryEffectCount(final, "publish"); got != 1 {
		t.Fatalf("publishes = %d, want exactly one", got)
	}
	if impl := final.Rounds[1].Implementation; impl == nil || impl.Outcome != "complete" {
		t.Fatalf("finished round implementation = %+v, want complete", impl)
	}
	// The item is no longer continuing anything: its newest round finished.
	if _, ok := factoryContinuing(final); ok {
		t.Fatal("the item still reads as continuing after the plan was finished")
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

// The status line's "continuing: N items left" belongs to the continuation, not
// to the newest round: the round a continuation runs is appended empty the
// moment its effect is derived, so it must read what is left for the whole of
// the turn, and it must say nothing once the item is stopped for a person or
// the plan is finished.
func TestContinuingFollowsTheContinuation(t *testing.T) {
	remaining := []string{"task 2: the controller", "task 3: the documentation"}

	t.Run("the running continuation reports what is left", func(t *testing.T) {
		i := completeHandBack(t, partialItem(t, 5), "e1", "head1", remaining)
		next, _, err := AdvanceFactory(i, FactoryObservation{}, i.Rounds[0].StartedAt.Add(2*time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		// The continuation's own round is on record and unfinished, which is
		// exactly the state the running turn reports.
		if len(next.Rounds) != 2 || next.Rounds[1].Implementation != nil {
			t.Fatalf("rounds = %+v, want the continuation's empty round on record", next.Rounds)
		}
		if got, ok := factoryContinuing(next); !ok || got != 2 {
			t.Fatalf("continuing = %d/%v, want 2 items while the continuation runs", got, ok)
		}
	})

	t.Run("a stopped item reports nothing", func(t *testing.T) {
		i := partialItem(t, 1)
		i = completeHandBack(t, i, "e1", "head1", remaining)
		stopped, _, err := AdvanceFactory(i, FactoryObservation{}, i.Rounds[0].StartedAt.Add(2*time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		if stopped.Decision == nil {
			t.Fatal("the spent allowance left no decision")
		}
		if got, ok := factoryContinuing(stopped); ok {
			t.Fatalf("continuing = %d, want nothing: the item is stopped for a person", got)
		}
	})

	t.Run("a reviewed continuation reports nothing", func(t *testing.T) {
		i := completeHandBack(t, partialItem(t, 5), "e1", "head1", remaining)
		next, effect, err := AdvanceFactory(i, FactoryObservation{}, i.Rounds[0].StartedAt.Add(2*time.Hour))
		if err != nil || effect == nil {
			t.Fatalf("deriving the continuation: %+v %v", effect, err)
		}
		done := completeTurn(t, next, effect.ID, "head2")
		done.Rounds[1].Review = &FactoryReport{Outcome: "complete", Findings: []ReviewFinding{}}
		if got, ok := factoryContinuing(done); ok {
			t.Fatalf("continuing = %d, want nothing: the continuation was reviewed", got)
		}
	})
}

// An item the factory no longer advances is continuing nothing, however much of
// the plan its last finished round left. A decision is not what says so: a
// person stopping an item clears the decision it held and keeps every round, so
// the state is the only evidence left, and the status line must not keep
// offering a count for work nobody is doing.
func TestStoppedItemIsNotContinuing(t *testing.T) {
	i := completeHandBack(t, partialItem(t, 5), "e1", "head1", []string{"task 2: the controller", "task 3: the documentation"})
	next, effect, err := AdvanceFactory(i, FactoryObservation{}, i.Rounds[0].StartedAt.Add(2*time.Hour))
	if err != nil || effect == nil {
		t.Fatalf("deriving the continuation: %+v %v", effect, err)
	}
	// The continuation is under way, so the count is real before the state
	// changes and its absence afterwards is the state's doing.
	if got, ok := factoryContinuing(next); !ok || got != 2 {
		t.Fatalf("continuing = %d/%v, want 2 items while the continuation runs", got, ok)
	}
	for _, state := range []string{"stopping", "stopped", "closed"} {
		stopped := next
		stopped.State = state
		stopped.Decision = nil
		if got, ok := factoryContinuing(stopped); ok {
			t.Fatalf("%s: continuing = %d, want nothing: the factory no longer advances the item", state, got)
		}
	}
}

// The status line is what a person reads, so the count is checked through the
// route that serves it rather than only through the helper: an item a person
// stopped carries no continuation, and the same rounds with a live state do.
func TestStoppedItemStatusShowsNoContinuation(t *testing.T) {
	store := actionStore(t)
	handBack := []FactoryRound{{
		Number: 1, ApprovalRevision: 1, ImplementEffectID: "e1", BaseSHA: "base", HeadSHA: "head1", StartedAt: time.Now().UTC(),
		Implementation: &FactoryReport{Outcome: "partial", Summary: "finished part of the plan",
			Remaining: []string{"task 2: the controller", "task 3: the documentation"}},
	}}
	continuing := statusItem(t, store, "continuing", func(dst *FactoryItem) error {
		dst.State = "implementing"
		dst.Rounds = handBack
		return nil
	})
	stopped := statusItem(t, store, "stopped", func(dst *FactoryItem) error {
		// A person stopping the item clears the decision it held and forces the
		// state; every round stays exactly as the hand-back left it.
		dst.State = "stopped"
		dst.Rounds = handBack
		return nil
	})

	api := &factoryAPI{store: store}
	statuses := api.Statuses(t.Context()).Statuses
	if got := statuses[continuing.ID].Continuing; got != 2 {
		t.Fatalf("continuing = %d, want 2 while the continuation runs", got)
	}
	if got := statuses[stopped.ID].Continuing; got != 0 {
		t.Fatalf("continuing = %d, want nothing: the item was stopped", got)
	}
}

// A continuation is not a repair: nothing was rejected, so the item says it is
// implementing rather than repairing, which is what the Studio reads.
func TestContinuationIsImplementingNotRepairing(t *testing.T) {
	i := completeHandBack(t, partialItem(t, 5), "e1", "head1", []string{"task 2: the controller"})
	next, effect, err := AdvanceFactory(i, FactoryObservation{}, i.Rounds[0].StartedAt.Add(2*time.Hour))
	if err != nil || effect == nil || effect.Round != 2 {
		t.Fatalf("deriving the continuation: %+v %v", effect, err)
	}
	if next.State != "implementing" {
		t.Fatalf("state = %q, want implementing: nothing was rejected", next.State)
	}

	// A round that retries a failed turn is a repair, and still reads as one.
	repair := loopItem()
	repair.State = "repairing"
	repair.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: "e1", BaseSHA: "base", HeadSHA: "head1", StartedAt: repair.ApprovedAt}}
	repair.Workers = []FactoryWorker{{AgentID: "i1", SessionID: "s1", Role: "implementer", SpawnEffectID: "spawn1"}}
	repair.Effects = []FactoryEffect{{ID: "e1", Kind: "implement", Status: "completed", Round: 1, Worker: &repair.Workers[0], ExpectedBase: "base",
		Outcome: &FactoryOutcome{EffectID: "e1", Confirmed: true, Error: "the turn failed"}}}
	repaired, effect, err := AdvanceFactory(repair, FactoryObservation{}, repair.Rounds[0].StartedAt.Add(2*time.Hour))
	if err != nil || effect == nil || effect.Kind != "implement" || effect.Round != 2 {
		t.Fatalf("deriving the repair: %+v %v", effect, err)
	}
	if repaired.State != "repairing" {
		t.Fatalf("state = %q, want repairing", repaired.State)
	}
}

// A parked implementer puts a resume between the hand-back and the round that
// continues it. The continuation is the same continuation, so the history says
// so: the event is read from the round before the new one, not from the effect
// that ran last.
func TestContinuationEventSurvivesAResume(t *testing.T) {
	i := completeHandBack(t, partialItem(t, 5), "e1", "head1", []string{"task 2: the controller"})
	// The implementer is parked while its continuation is derived: the resume
	// comes first, exactly as it does for any step that runs in that session.
	i.Workers[0].Parked = true
	resumed, resume, err := AdvanceFactory(i, FactoryObservation{}, i.Rounds[0].StartedAt.Add(2*time.Hour))
	if err != nil || resume == nil || resume.Kind != "resume" {
		t.Fatalf("deriving the resume: %+v %v", resume, err)
	}
	if got := factoryEventCount(resumed, "continued"); got != 0 {
		t.Fatalf("continued events = %d, want none before the round is derived", got)
	}
	// The resume settles, and the tick after it derives the continuation.
	settled, err := CompleteFactoryEffect(resumed, resume.ID, FactoryOutcome{
		EffectID: resume.ID, Confirmed: true,
		Worker: &FactoryWorker{AgentID: "i1", SessionID: "s1", Role: "implementer"},
	}, resumed.Rounds[0].StartedAt.Add(3*time.Hour))
	if err != nil {
		t.Fatalf("completing the resume: %v", err)
	}
	next, effect, err := AdvanceFactory(settled, FactoryObservation{}, settled.Rounds[0].StartedAt.Add(4*time.Hour))
	if err != nil || effect == nil || effect.Kind != "implement" || effect.Round != 2 {
		t.Fatalf("deriving the continuation after the resume: %+v %v", effect, err)
	}
	if msg, ok := factoryEventMessage(next, "continued"); !ok || msg != "round 2" {
		t.Fatalf("continued event = %q/%v, want it to name round 2 across the resume", msg, ok)
	}
}
