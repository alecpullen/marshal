package bridge

import (
	"strings"
	"testing"
	"time"
)

// emptyJournalView is the view a scheduler hands the controller when the item
// has no needs to look up: a stacked item reads its needs through it, so a
// non-nil view is what makes the controller's own pass differ from a bare
// AdvanceFactory.
func emptyJournalView(string) (FactoryItem, bool) { return FactoryItem{}, false }

// conflictedRestackItem is the live item: a stacked item whose restack
// completed with a conflict, so the item stands on the new base and the
// implementer's repair turn is owed.
func conflictedRestackItem(t *testing.T) (FactoryItem, time.Time) {
	t.Helper()
	i, published := stackedOnMergedNeed()
	now := published.Add(time.Hour)
	got, e := advanceUnparked(t, i, waitingObservation(i, "conflicting", "new-main"), now)
	if e == nil || e.Kind != "restack" {
		t.Fatalf("derived %+v, want a restack", e)
	}
	got, err := CompleteFactoryEffect(got, e.ID, restackConflictOutcome(e, "new-main"), now)
	if err != nil {
		t.Fatal(err)
	}
	return got, now
}

// TestFactoryRestackConflictIsNotAnOwnershipConflict is the live Factory
// legibility 4: the restack conflicted and, seconds later, the forge still
// reported a base the journal never recorded (main had moved and the forge only
// follows it when it synchronises). The base moved because the factory's own
// restack conflicted, so the next step is the repair turn and never "changed
// outside factory ownership".
func TestFactoryRestackConflictIsNotAnOwnershipConflict(t *testing.T) {
	got, now := conflictedRestackItem(t)
	obs := waitingObservation(got, "conflicting", "new-main")
	obs.PR.BaseSHA = "main-between"
	next, e, err := advanceFactory(emptyJournalView, got, obs, now)
	if err != nil {
		t.Fatal(err)
	}
	if next.Decision != nil {
		t.Fatalf("the conflicted restack raised %q: %s", next.Decision.Kind, next.Decision.Reason)
	}
	if e == nil || e.Kind != "implement" {
		t.Fatalf("derived %+v, want the implementer's repair turn", e)
	}
	prompt, err := BuildFactoryPrompt(next, *e)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, "git merge new-main") {
		t.Fatalf("the repair prompt does not merge the new base:\n%s", prompt)
	}
}

// A pull request somebody else pushed to, closed or moved is still a change
// outside the factory's ownership, base moved or not.
func TestFactoryForeignChangeAfterConflictedRestackStillConflicts(t *testing.T) {
	for name, mutate := range map[string]func(*FactoryObservation){
		"head moved":     func(o *FactoryObservation) { o.PR.HeadSHA = "foreign-head" },
		"remote differs": func(o *FactoryObservation) { o.RemoteHead = "foreign-remote" },
		"closed":         func(o *FactoryObservation) { o.PR.State = "closed" },
	} {
		t.Run(name, func(t *testing.T) {
			got, now := conflictedRestackItem(t)
			obs := waitingObservation(got, "conflicting", "new-main")
			obs.PR.BaseSHA = "main-between"
			mutate(&obs)
			if name == "head moved" || name == "remote differs" {
				got = pastForgePatience(got, now)
			}
			next, e, err := advanceFactory(emptyJournalView, got, obs, now)
			if err != nil {
				t.Fatal(err)
			}
			if name == "closed" {
				// A closed pull request is a closure, which the controller
				// settles before any ownership question.
				if next.State != "closed" && next.State != "stopping" {
					t.Fatalf("state=%q decision=%+v", next.State, next.Decision)
				}
				return
			}
			if e != nil || next.Decision == nil || next.Decision.Kind != "conflict" {
				t.Fatalf("a foreign change derived %+v (decision %+v), want the ownership conflict", e, next.Decision)
			}
		})
	}
}

// An item already stopped on that decision is let into the repair by a retry:
// the decision's own cause is cleared by the journal, not asked again.
func TestFactoryRetryFromOwnershipConflictAfterRestackEntersTheRepair(t *testing.T) {
	got, now := conflictedRestackItem(t)
	obs := waitingObservation(got, "conflicting", "new-main")
	obs.PR.BaseSHA = "main-between"
	stuck := got
	factoryDecision(&stuck, "conflict", "PR identity, branch, base, or remote head changed outside factory ownership", now)
	stuck.State = "needs_input"
	cmd := FactoryCommand{Kind: "retry", DecisionID: stuck.Decision.ID, Reason: "retry", AdditionalRounds: 0, RequestID: "r1"}
	if err := factoryApplyCommand(&stuck, cmd, now); err != nil {
		t.Fatalf("the retry was refused: %v", err)
	}
	if stuck.Decision != nil {
		t.Fatalf("decision kept: %+v", stuck.Decision)
	}
	next, e, err := advanceFactory(emptyJournalView, stuck, obs, now)
	if err != nil {
		t.Fatal(err)
	}
	if next.Decision != nil || e == nil || e.Kind != "implement" {
		t.Fatalf("the retried item derived %+v (decision %+v), want the repair turn", e, next.Decision)
	}
}
