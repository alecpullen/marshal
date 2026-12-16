package bridge

import (
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// targetObservation is a failed check on the item's head together with the
// answer the forge gave about the target branch's head: checked says the
// question was asked, and failed names the checks the target also fails (design
// D6).
func targetObservation(i FactoryItem, checked bool, failed ...FactoryCheckKey) FactoryObservation {
	obs := ciObservation(i, "failed")
	obs.CheckReRunnable = false
	obs.TargetChecked = checked
	obs.TargetCheckHead = "target-tip"
	if len(failed) > 0 {
		obs.TargetFailed = failed
	}
	return obs
}

// TestFactoryTargetFailureMakesTheItemWait proves the first half of design D6's
// target rule: a failed check the target branch's head also fails does not start
// a round. The item waits on the target, and continues once the target's head
// no longer fails the check.
func TestFactoryTargetFailureMakesTheItemWait(t *testing.T) {
	i, published := parkedDeliveryItem(60)
	reviewParked(t, &i, published)
	obs := targetObservation(i, true, conflictCheck)

	waiting, e, err := AdvanceFactory(i, obs, published.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if e != nil || waiting.Decision != nil || waiting.State != "checking" {
		t.Fatalf("a shared target failure: effect=%+v decision=%+v state=%s err=%v, want the item waiting on the target", e, waiting.Decision, waiting.State, err)
	}
	if len(waiting.Rounds) != 1 {
		t.Fatalf("a shared target failure started a round: %+v", waiting.Rounds)
	}
	r := waiting.Rounds[0]
	if r.TargetWait == nil || r.TargetWait.TargetHead != "target-tip" || len(r.TargetWait.Checks) != 1 || r.TargetWait.Checks[0] != conflictCheck || !r.TargetWait.Since.Equal(published.Add(time.Minute)) {
		t.Fatalf("the target wait was not recorded: %+v", r.TargetWait)
	}
	if !factoryHistoryHas(waiting, "ci_target_wait") {
		t.Fatalf("the journal does not say why the item waits: %+v", waiting.History)
	}

	// A pass carrying no answer about the target — a status derivation, or a
	// caller with no observation — leaves the wait in place.
	noAnswer := FactoryObservation{CI: obs.CI}
	still, e, err := AdvanceFactory(waiting, noAnswer, published.Add(2*time.Minute))
	if err != nil || e != nil || still.Rounds[0].TargetWait == nil || still.State != "checking" {
		t.Fatalf("a pass with no target answer: effect=%+v wait=%+v state=%s err=%v, want the wait kept", e, still.Rounds[0].TargetWait, still.State, err)
	}

	// When the target's head no longer fails the check, the item continues and
	// is sent back as today.
	passing := targetObservation(waiting, true)
	resumed, e, err := AdvanceFactory(waiting, passing, published.Add(3*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "resume" || e.WorkerRole != "implementer" {
		t.Fatalf("a target that passes derived %+v, want the implementer sent back as today", e)
	}
	if resumed.Rounds[0].TargetWait != nil {
		t.Fatalf("the target wait survived the target's pass: %+v", resumed.Rounds[0].TargetWait)
	}
	if !factoryHistoryHas(resumed, "ci_target_cleared") {
		t.Fatalf("the journal does not say the target wait ended: %+v", resumed.History)
	}
}

// TestFactoryTargetFailureSentBackWhenTheForgeCannotSay proves the second half:
// when the target's head passes the check, or the forge cannot say, the item is
// sent back as today.
func TestFactoryTargetFailureSentBackWhenTheForgeCannotSay(t *testing.T) {
	i, published := parkedDeliveryItem(60)
	reviewParked(t, &i, published)

	// The forge asked and could not read the target's check: checked is true,
	// TargetFailed is empty.
	obs := targetObservation(i, true)
	got, e, err := AdvanceFactory(i, obs, published.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "resume" || e.WorkerRole != "implementer" {
		t.Fatalf("a forge that could not say derived %+v, want the implementer sent back as today", e)
	}
	if got.Rounds[0].TargetWait != nil {
		t.Fatalf("a forge that could not say recorded a target wait: %+v", got.Rounds[0].TargetWait)
	}
}

// TestFactoryWaitingOnTargetAndQueueNameIt proves the queue and the status say
// the item waits on its target, dated to when the wait began (design D6).
func TestFactoryWaitingOnTargetAndQueueNameIt(t *testing.T) {
	x := newWaitingFixture(t)
	since := x.fixed.Add(-7 * time.Minute)
	i := statusItem(t, x.store, "target-wait", func(dst *FactoryItem) error {
		dst.State = "checking"
		dst.Rounds = []FactoryRound{{
			Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head",
			TargetWait: &FactoryTargetWait{Checks: []FactoryCheckKey{conflictCheck}, TargetHead: "target-tip", Since: since},
		}}
		dst.Effects = []FactoryEffect{{ID: "park-reviewer", Kind: "park", Status: "completed", WorkerRole: "reviewer", ApprovalRevision: 1}}
		return nil
	})
	on, gotSince := x.waitingOf(t, i.ID)
	if on != contract.FactoryWaitingTarget {
		t.Fatalf("waitingOn = %q, want %q", on, contract.FactoryWaitingTarget)
	}
	if !gotSince.Equal(since) {
		t.Fatalf("waitingSince = %s, want the target wait's %s", gotSince, since)
	}
	item, ok := x.c.Item(i.ID)
	if !ok {
		t.Fatal("the item is not in the journal")
	}
	waiting, onItems := x.c.factoryQueueWaiting(item)
	if waiting != "target" || len(onItems) != 0 {
		t.Fatalf("queue waiting = %q on %v, want target on nothing", waiting, onItems)
	}
}
