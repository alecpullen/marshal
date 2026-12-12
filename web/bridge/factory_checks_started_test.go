package bridge

import (
	"testing"
	"time"
)

// checksStartedClock is the fixed time these tests complete a draft at.
var checksStartedClock = time.Date(2026, 12, 12, 9, 30, 0, 0, time.UTC)

// checksStartedItem is a ready item whose only step is the draft that takes it
// off ready, with the entries beside it that decide why the draft was taken.
func checksStartedItem(history ...FactoryEvent) FactoryItem {
	const draft = "e-draft"
	return FactoryItem{
		ID:    "item-checks-started",
		State: "ready",
		Effects: []FactoryEffect{
			{ID: draft, Kind: "set_draft", Status: "prepared", CreatedAt: checksStartedClock.Add(-time.Minute)},
		},
		History: history,
	}
}

// TestDraftIntoCheckingJournalsChecksStarted proves every way a set_draft
// completion leaves the item at checking records where that wait began. A wait
// that starts anywhere other than a publish has no anchor the timeline could read
// otherwise, so an item that waits there for a need or a repair would be served as
// a gap nobody could date.
func TestDraftIntoCheckingJournalsChecksStarted(t *testing.T) {
	cases := []struct {
		name    string
		history []FactoryEvent
		stack   *FactoryStack
		beside  string
	}{
		{
			name:    "the revision transition took the pull request off ready",
			history: []FactoryEvent{{At: checksStartedClock.Add(-time.Hour), Kind: "revision_transition", EffectID: "e-draft", Message: "proposal-1"}},
			beside:  "revision_transition_drafted",
		},
		{
			name:    "the restack onto a moved base is next",
			history: []FactoryEvent{{At: checksStartedClock.Add(-time.Hour), Kind: "stack_pending"}},
			stack:   &FactoryStack{State: factoryStackRestacking, BaseBranch: "main"},
			beside:  "restack_pending",
		},
		{
			name:    "the pull request conflicts with its base",
			history: []FactoryEvent{{At: checksStartedClock.Add(-time.Hour), Kind: factoryEventReadyConflicting, EffectID: "e-draft"}},
		},
		{
			name:    "a need left ready",
			history: []FactoryEvent{{At: checksStartedClock.Add(-time.Hour), Kind: "needs_pending", EffectID: "e-draft", Message: "needs item-2"}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			item := checksStartedItem(tc.history...)
			item.Stack = tc.stack

			got, err := CompleteFactoryEffect(item, "e-draft", FactoryOutcome{EffectID: "e-draft", Confirmed: true}, checksStartedClock)
			if err != nil {
				t.Fatal(err)
			}
			if got.State != "checking" {
				t.Fatalf("state = %q, want the item waiting at checking", got.State)
			}
			if got.Decision != nil {
				t.Fatalf("the draft raised %+v, want no decision", got.Decision)
			}
			at, ok := checksStartedAt(got)
			if !ok {
				t.Fatalf("history = %+v, want an entry recording when the checks wait began", got.History)
			}
			if !at.Equal(checksStartedClock) {
				t.Fatalf("checks_started at = %v, want the moment the draft completed", at)
			}
			if tc.beside != "" && !factoryHistoryHas(got, tc.beside) {
				t.Fatalf("history = %+v, want %q kept beside the checks entry", got.History, tc.beside)
			}
		})
	}
}

// checksStartedAt is the moment the journal recorded the item beginning to wait
// on checks, and whether it recorded one at all.
func checksStartedAt(i FactoryItem) (time.Time, bool) {
	for _, ev := range i.History {
		if ev.Kind == factoryEventChecksStarted {
			return ev.At, true
		}
	}
	return time.Time{}, false
}
