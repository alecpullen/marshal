package bridge

import (
	"strings"
	"testing"
	"time"
)

// stackedOnMergedNeed is the live item: stacked onto the target branch because
// the need it was built on merged outside the factory, its implementer parked
// and its delivery pull request waiting for checks the forge will not run.
func stackedOnMergedNeed() (FactoryItem, time.Time) {
	i, published := parkedDeliveryItem(60)
	i.Stack = &FactoryStack{BaseBranch: "main", Kind: factoryStackTarget, State: factoryStackStacked, Needs: []FactoryStackNeed{{ItemID: "need", Merged: true}}}
	i.BaseSHA = "old-main"
	i.PRs[0].BaseSHA = "old-main"
	i.Rounds[0].BaseSHA = "old-main"
	return i, published
}

// advanceUnparked derives the next effect, completing the resume of a parked
// implementer first when that is what the step needs: a restack runs in the
// implementer's checkout, so a parked one is brought back before it.
func advanceUnparked(t *testing.T, i FactoryItem, obs FactoryObservation, now time.Time) (FactoryItem, *FactoryEffect) {
	t.Helper()
	got, e, err := AdvanceFactory(i, obs, now)
	if err != nil {
		t.Fatal(err)
	}
	if e != nil && e.Kind == "resume" {
		got = completeEffect(t, got, e, now)
		got, e, err = AdvanceFactory(got, obs, now)
		if err != nil {
			t.Fatal(err)
		}
	}
	return got, e
}

func restackConflictOutcome(e *FactoryEffect, base string) FactoryOutcome {
	return FactoryOutcome{EffectID: e.ID, Confirmed: true, BaseSHA: base, Error: factoryRestackConflictReason(base, []string{"app/floor.dart"})}
}

// TestFactoryRestackConflictIsNotRetriedInATightLoop reproduces the live loop:
// a stacked item whose pull request the forge says conflicts was restacked, the
// rebase conflicted, and the forge's word restacked the same conflict again on
// every tick. The conflicted restack must instead become the implementer's
// turn, and the same conflict is not attempted again.
func TestFactoryRestackConflictIsNotRetriedInATightLoop(t *testing.T) {
	// The target head is read on every observation of a conflicting pull request,
	// but a read that failed leaves it empty: the loop must stop either way.
	for _, target := range []string{"new-main", ""} {
		t.Run("target head "+target, func(t *testing.T) {
			i, published := stackedOnMergedNeed()
			now := published.Add(time.Hour)
			obs := waitingObservation(i, "conflicting", target)

			got, e := advanceUnparked(t, i, obs, now)
			if e == nil || e.Kind != "restack" {
				t.Fatalf("a conflicting stacked PR derived %+v (decision %+v), want a restack", e, got.Decision)
			}
			got, err := CompleteFactoryEffect(got, e.ID, restackConflictOutcome(e, "new-main"), now)
			if err != nil {
				t.Fatal(err)
			}
			if got.Decision != nil {
				t.Fatalf("the conflicted restack raised %+v", got.Decision)
			}

			// The forge goes on saying the pull request conflicts: the same word
			// must not restack it again, however many times it is read. Each
			// pass is a tick that reads the same journal again.
			for n := 0; n < 3; n++ {
				obs = waitingObservation(got, "conflicting", target)
				next, e := advanceUnparked(t, got, obs, now)
				if e == nil || e.Kind != "implement" {
					t.Fatalf("pass %d: the conflicted restack derived %+v (decision %+v), want the implementer's turn", n, e, next.Decision)
				}
				if !factoryHistoryHas(next, "restack_conflict") {
					t.Fatalf("pass %d: the conflict was not journalled", n)
				}
				prompt, err := BuildFactoryPrompt(next, *e)
				if err != nil {
					t.Fatal(err)
				}
				for _, want := range []string{"new-main", "app/floor.dart", "git merge new-main"} {
					if !strings.Contains(prompt, want) {
						t.Fatalf("the turn's prompt lacks %q:\n%s", want, prompt)
					}
				}
			}
		})
	}
}

// TestFactoryRestackConflictNotRestackedOntoTheHeadItStandsOn proves the forge's
// word alone does not rebase an item onto the very head it already stands on.
func TestFactoryRestackConflictNotRestackedOntoTheHeadItStandsOn(t *testing.T) {
	i, published := stackedOnMergedNeed()
	now := published.Add(time.Hour)
	if _, e := advanceUnparked(t, i, waitingObservation(i, "conflicting", "old-main"), now); e != nil && e.Kind == "restack" {
		t.Fatalf("a conflict on the head the item stands on derived %+v", e)
	}
	if _, e := advanceUnparked(t, i, waitingObservation(i, "conflicting", "new-main"), now); e == nil || e.Kind != "restack" {
		t.Fatalf("a conflict on a moved base derived %+v, want a restack", e)
	}
}

// TestFactoryRestackConflictThatPersistsAsksAPerson proves a conflict that
// outlives the implementer's turn is the person's to resolve, said as such and
// not as checks the forge will not run.
func TestFactoryRestackConflictThatPersistsAsksAPerson(t *testing.T) {
	i, published := stackedOnMergedNeed()
	now := published.Add(time.Hour)
	got, e := advanceUnparked(t, i, waitingObservation(i, "conflicting", "new-main"), now)
	got, _ = CompleteFactoryEffect(got, e.ID, restackConflictOutcome(e, "new-main"), now)
	got, e = advanceUnparked(t, got, waitingObservation(got, "conflicting", "new-main"), now)
	if e == nil || e.Kind != "implement" {
		t.Fatalf("%+v", e)
	}
	got, err := CompleteFactoryEffect(got, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true, HeadSHA: "head2", TreeSHA: "tree2", Report: &FactoryReport{OperationID: e.ID, Outcome: "complete", Summary: "resolved"}}, now)
	if err != nil {
		t.Fatal(err)
	}
	got = parkedAfterPublish(t, got, now)
	obs := waitingObservation(got, "conflicting", "new-main")
	obs.PR.HeadSHA = got.Rounds[len(got.Rounds)-1].HeadSHA
	got, e, err = AdvanceFactory(got, obs, now)
	if err != nil || e != nil || got.Decision == nil || got.Decision.Kind != "restack_conflict" {
		t.Fatalf("a conflict that outlived the repair derived %+v (decision %+v) err=%v", e, got.Decision, err)
	}
}

// parkedAfterPublish completes the publish and park that follow a repair turn.
func parkedAfterPublish(t *testing.T, i FactoryItem, now time.Time) FactoryItem {
	t.Helper()
	for _, want := range []string{"publish", "park"} {
		obs := waitingObservation(i, "conflicting", "new-main")
		if want == "park" {
			// The publish pushed the round's head and the forge reads it back.
			obs.PR.HeadSHA = i.Rounds[len(i.Rounds)-1].HeadSHA
		} else {
			obs.RemoteHead = obs.PR.HeadSHA
		}
		next, e, err := AdvanceFactory(i, obs, now)
		if err != nil || e == nil || e.Kind != want {
			t.Fatalf("wanted %s, got %+v (decision %+v) err=%v", want, e, next.Decision, err)
		}
		i, err = CompleteFactoryEffect(next, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true, HeadSHA: "head2", TreeSHA: "tree2"}, now)
		if err != nil {
			t.Fatal(err)
		}
	}
	return i
}
