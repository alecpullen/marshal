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

// adoptedRepairObservation is what the factory sees once an implementer resolved
// a restack's conflict by hand and pushed the repaired branch: the delivery
// pull request stands on a head the journal never recorded, the remote branch
// stands on it too, and git proved it descends from the recorded head.
func adoptedRepairObservation(i FactoryItem, head, targetHead string) FactoryObservation {
	obs := waitingObservation(i, "conflicting", targetHead)
	obs.PR.HeadSHA = head
	obs.RemoteHead = head
	obs.HeadAdvance = &FactoryBaseAdvance{From: i.PRs[len(i.PRs)-1].HeadSHA, To: head}
	return obs
}

// TestFactoryAdoptedHeadPaysTheRepairOfAConflictedRestack reproduces item
// 72f51129 (pull request #559): a stacked item whose restack onto new main
// conflicted, whose repair turn ended without a publish, and whose implementer
// resolved the conflict by hand and pushed the repaired branch on top of the
// head the factory recorded. The factory adopted that head and then stopped the
// item as a conflict that persists, saying it already stood on the target's head
// while the target had moved on, and did so again on every retry: a repair was
// paid only by a publish. An adoption is the same record, of a branch rebased by
// hand, so it pays the repair, and a target that moved again is restacked as it
// is after a published repair.
func TestFactoryAdoptedHeadPaysTheRepairOfAConflictedRestack(t *testing.T) {
	i, published := stackedOnMergedNeed()
	now := published.Add(time.Hour)
	got, e := advanceUnparked(t, i, waitingObservation(i, "conflicting", "new-main"), now)
	if e == nil || e.Kind != "restack" {
		t.Fatalf("a conflicting stacked PR derived %+v, want a restack", e)
	}
	got, err := CompleteFactoryEffect(got, e.ID, restackConflictOutcome(e, "new-main"), now)
	if err != nil {
		t.Fatal(err)
	}
	got, e = advanceUnparked(t, got, waitingObservation(got, "conflicting", "new-main"), now)
	if e == nil || e.Kind != "implement" {
		t.Fatalf("the conflicted restack derived %+v, want the repair implement", e)
	}
	// The repair turn ended without a publish: its worker did not survive to
	// run it, and nothing since has recorded a head.
	got, err = CompleteFactoryEffect(got, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true, Error: "unknown agent"}, now)
	if err != nil {
		t.Fatal(err)
	}
	got.Decision = nil
	got.State = "repairing"

	// The factory adopts the head in the tick that observes it.
	next, _ := advanceUnparked(t, got, adoptedRepairObservation(got, "head2", "newer-main"), now)
	if !factoryHistoryHas(next, "pr_head_adopted") {
		t.Fatalf("the push on top of the recorded head was not adopted (decision %+v)", next.Decision)
	}
	if next.Decision != nil && next.Decision.Kind == "restack_conflict" {
		t.Fatalf("the adopted head was stopped on as a conflict that persists: %+v", next.Decision)
	}

	// The boundary after the adoption is where the rest of the run follows an
	// adopted head, and there the repair counts as paid: a target that moved on
	// is restacked, as it is after a repair that published, and one that did not
	// is not, because the item already stands on its head.
	adopted := factoryCopy(got)
	factoryAdoptForwardHead(&adopted, *adoptedRepairObservation(got, "head2", "newer-main").PR, now)
	for _, target := range []string{"newer-main", "new-main"} {
		obs := waitingObservation(adopted, "conflicting", target)
		obs.PR.HeadSHA, obs.RemoteHead = "head2", "head2"
		_, e := advanceUnparked(t, adopted, obs, now)
		if target == "newer-main" && (e == nil || e.Kind != "restack") {
			t.Fatalf("target %q: derived %+v, want a restack", target, e)
		}
		if target == "new-main" && e != nil && e.Kind == "restack" {
			t.Fatalf("target %q: derived a restack onto the head the item already stands on", target)
		}
	}
}

// TestFactoryAdoptionBeforeTheRestackDoesNotPayItsRepair: only an adoption the
// journal records after the conflicted restack says that restack's branch was
// rebased. One journalled before it, and a restack whose conflict left no entry
// to order an adoption by, leave the repair owed.
func TestFactoryAdoptionBeforeTheRestackDoesNotPayItsRepair(t *testing.T) {
	i, published := stackedOnMergedNeed()
	now := published.Add(time.Hour)
	got, e := advanceUnparked(t, i, waitingObservation(i, "conflicting", "new-main"), now)
	if e == nil || e.Kind != "restack" {
		t.Fatalf("a conflicting stacked PR derived %+v, want a restack", e)
	}
	got, err := CompleteFactoryEffect(got, e.ID, restackConflictOutcome(e, "new-main"), now)
	if err != nil {
		t.Fatal(err)
	}
	if factoryRestackRepairPending(got) == nil {
		t.Fatal("a conflicted restack owes no repair")
	}
	adoption := FactoryEvent{At: now, Kind: "pr_head_adopted", Message: "the factory adopted head 000000011111 for pull request #1, replacing 000000000000"}

	after := factoryCopy(got)
	after.History = append(after.History, adoption)
	if factoryRestackRepairPending(after) != nil {
		t.Fatal("an adoption recorded after the restack left its repair owed")
	}

	earlier := factoryCopy(got)
	earlier.History = append([]FactoryEvent{adoption}, earlier.History...)
	if factoryRestackRepairPending(earlier) == nil {
		t.Fatal("an adoption recorded before the restack paid its repair")
	}

	unjournalled := factoryCopy(got)
	unjournalled.History = nil
	unjournalled.History = append(unjournalled.History, adoption)
	if factoryRestackRepairPending(unjournalled) == nil {
		t.Fatal("an adoption paid a restack whose conflict the history does not place")
	}
}

// TestFactoryStackedConflictPersistsOnlyWhereTheItemStands: a conflict that
// persists is the person's to resolve only where the sentence raised with it is
// true, that the repair of the restack is paid and the item stands on the
// target's head. A target that moved on from the base the item stands on is the
// factory's to restack, not a person's to resolve by hand, so the item is not
// stopped as though it stood there. While the repair is still owed nothing has
// paid it, and the stop stays: the item must not wait in silence for checks a
// conflicting pull request never gets. It stays too where the target's head
// could not be read.
func TestFactoryStackedConflictPersistsOnlyWhereTheItemStands(t *testing.T) {
	owed, now := repairPendingItem(t)
	for _, target := range []string{"new-main", "newer-main", ""} {
		if !factoryStackedConflictPersists(owed, waitingObservation(owed, "conflicting", target)) {
			t.Fatalf("target %q: a conflict whose repair is still owed was not raised", target)
		}
	}

	paid := factoryCopy(owed)
	factoryAdoptForwardHead(&paid, *adoptedRepairObservation(owed, "head2", "newer-main").PR, now)
	if factoryRestackRepairPending(paid) != nil {
		t.Fatal("the adopted head left the repair owed")
	}
	for _, target := range []string{"new-main", ""} {
		if !factoryStackedConflictPersists(paid, waitingObservation(paid, "conflicting", target)) {
			t.Fatalf("target %q: a conflict on the head the item stands on was not raised", target)
		}
	}
	if factoryStackedConflictPersists(paid, waitingObservation(paid, "conflicting", "newer-main")) {
		t.Fatal("a paid repair was raised as a conflict on the target's head while the target has moved on")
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
