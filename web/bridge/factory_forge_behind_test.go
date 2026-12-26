package bridge

import (
	"strings"
	"testing"
	"time"
)

func countFactoryHistory(i FactoryItem, kind string) int {
	n := 0
	for _, ev := range i.History {
		if ev.Kind == kind {
			n++
		}
	}
	return n
}

// splitReadObs is what the factory reads when the branch and the pull request
// disagree about the head: the branch stands on branchHead and the forge's
// pull request reports prHead.
func splitReadObs(d *repairDriver, branchHead, prHead string) FactoryObservation {
	obs := d.observe("clean", "base", "")
	obs.RemoteHead = branchHead
	obs.HeadSHA = branchHead
	obs.PR.HeadSHA = prHead
	return obs
}

// pastForgePatience journals a wait that began longer ago than the forge-lag
// patience, so a test exercising the ownership stop on a split read reaches it
// on its next pass.
func pastForgePatience(i FactoryItem, now time.Time) FactoryItem {
	i.History = append(i.History, FactoryEvent{At: now.Add(-factoryForgeLagPatience - time.Minute), Kind: "pr_head_unsettled"})
	return i
}

// TestStalePullRequestReadWaits: the branch shows the recorded head and the
// pull request an older one. The forge disagrees with itself, so the item waits
// and journals the wait once (spec D1, D6).
func TestStalePullRequestReadWaits(t *testing.T) {
	d := newRepairDriver(t)
	obs := splitReadObs(d, "head", "old")

	got, e, err := AdvanceFactory(d.i, obs, d.now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil {
		t.Fatalf("a stale pull request read stopped the item: %+v", got.Decision)
	}
	if e != nil {
		t.Fatalf("a stale pull request read derived %+v", e)
	}
	if n := countFactoryHistory(got, "pr_head_unsettled"); n != 1 {
		t.Fatalf("pr_head_unsettled events = %d, want one: %+v", n, got.History)
	}
}

// TestStaleBranchReadWaits is the reverse: the pull request shows the recorded
// head and the branch an older one (spec D1).
func TestStaleBranchReadWaits(t *testing.T) {
	d := newRepairDriver(t)
	obs := splitReadObs(d, "old", "head")

	got, e, err := AdvanceFactory(d.i, obs, d.now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil {
		t.Fatalf("a stale branch read stopped the item: %+v", got.Decision)
	}
	if e != nil {
		t.Fatalf("a stale branch read derived %+v", e)
	}
	if n := countFactoryHistory(got, "pr_head_unsettled"); n != 1 {
		t.Fatalf("pr_head_unsettled events = %d, want one: %+v", n, got.History)
	}
}

// TestForgeWaitIsJournalledOnce: repeated passes over the same split leave the
// wait journalled once rather than growing the history each time (spec D6).
func TestForgeWaitIsJournalledOnce(t *testing.T) {
	d := newRepairDriver(t)
	obs := splitReadObs(d, "head", "old")
	got := d.i
	for pass := 0; pass < 3; pass++ {
		next, e, err := AdvanceFactory(got, obs, d.now)
		if err != nil {
			t.Fatal(err)
		}
		if next.Decision != nil || e != nil {
			t.Fatalf("pass %d: decision=%+v effect=%+v", pass, next.Decision, e)
		}
		got = next
	}
	if n := countFactoryHistory(got, "pr_head_unsettled"); n != 1 {
		t.Fatalf("pr_head_unsettled events = %d after three passes, want one", n)
	}
}

// TestForgeWaitEndsWhenTheReadsAgree: once both reads show the recorded head
// the item carries on, with no decision and no new round.
func TestForgeWaitEndsWhenTheReadsAgree(t *testing.T) {
	d := newRepairDriver(t)
	split := splitReadObs(d, "head", "old")
	waiting, e, err := AdvanceFactory(d.i, split, d.now)
	if err != nil || e != nil || waiting.Decision != nil {
		t.Fatalf("the split did not wait: effect=%+v decision=%+v err=%v", e, waiting.Decision, err)
	}
	rounds := len(waiting.Rounds)

	obs := splitReadObs(d, "head", "head")
	obs.CI = passedCI("head")
	got, _, err := AdvanceFactory(waiting, obs, d.now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil {
		t.Fatalf("the agreeing reads stopped the item: %+v", got.Decision)
	}
	if len(got.Rounds) != rounds {
		t.Fatalf("rounds = %d, want no new round beyond %d", len(got.Rounds), rounds)
	}
}

// TestForgeWaitStopsAfterItsPatience: the split persisting past ten minutes is
// a real change and stops the item (spec D3).
func TestForgeWaitStopsAfterItsPatience(t *testing.T) {
	d := newRepairDriver(t)
	split := splitReadObs(d, "head", "old")
	waiting, e, err := AdvanceFactory(d.i, split, d.now)
	if err != nil || e != nil || waiting.Decision != nil {
		t.Fatalf("the split did not wait: effect=%+v decision=%+v err=%v", e, waiting.Decision, err)
	}

	got, _, err := AdvanceFactory(waiting, split, d.now.Add(11*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision == nil || got.Decision.Kind != "conflict" {
		t.Fatalf("past the patience the split raised %+v, want a conflict", got.Decision)
	}
}

// TestBothReadsBehindAfterOwnPushWait: both reads showing the previous head
// shortly after the factory's own publish is the forge catching up (spec D2).
func TestBothReadsBehindAfterOwnPushWait(t *testing.T) {
	d := newRepairDriver(t)
	pushAt := d.now
	d.i.History = append(d.i.History, FactoryEvent{At: pushAt, Kind: "effect_completed", Message: "publish"})
	obs := splitReadObs(d, "prev", "prev")

	got, e, err := AdvanceFactory(d.i, obs, pushAt.Add(30*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil {
		t.Fatalf("both reads behind right after the publish stopped the item: %+v", got.Decision)
	}
	if e != nil {
		t.Fatalf("both reads behind right after the publish derived %+v", e)
	}
}

// TestBothReadsChangedLongAfterAPushStop: the same two agreeing reads, but
// longer than the settle window after the publish, are a real change (spec D2).
func TestBothReadsChangedLongAfterAPushStop(t *testing.T) {
	d := newRepairDriver(t)
	pushAt := d.now
	d.i.History = append(d.i.History, FactoryEvent{At: pushAt, Kind: "effect_completed", Message: "publish"})
	obs := splitReadObs(d, "prev", "prev")

	got, _, err := AdvanceFactory(d.i, obs, pushAt.Add(3*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision == nil || got.Decision.Kind != "conflict" {
		t.Fatalf("both reads changed long after the publish raised %+v, want a conflict", got.Decision)
	}
}

// TestRetargetStopsAtOnceDuringASplitRead: a different base branch is the
// pull request not being the item's own, so it stops even while a head read is
// split (spec D4).
func TestRetargetStopsAtOnceDuringASplitRead(t *testing.T) {
	d := newRepairDriver(t)
	obs := splitReadObs(d, "head", "old")
	obs.PR.BaseRef = "other-branch"

	got, e, err := AdvanceFactory(d.i, obs, d.now)
	if err != nil {
		t.Fatal(err)
	}
	if e != nil {
		t.Fatalf("a retarget during a split read derived %+v", e)
	}
	if got.Decision == nil || got.Decision.Kind != "conflict" {
		t.Fatalf("a retarget during a split read raised %+v, want a conflict", got.Decision)
	}
	if countFactoryHistory(got, "pr_head_unsettled") != 0 {
		t.Fatalf("a retarget during a split read journalled a wait: %+v", got.History)
	}
}

// TestReadyItemStaysReadyDuringASplitRead: while the forge catches up, a ready
// pull request is not returned to draft (spec D5).
func TestReadyItemStaysReadyDuringASplitRead(t *testing.T) {
	d := adoptReadyDriver(t)
	d.i.State = "ready"
	d.i.PRs[0].Draft = false
	obs := splitReadObs(d, "head", "old")

	got, e, err := AdvanceFactory(d.i, obs, d.now)
	if err != nil {
		t.Fatal(err)
	}
	if e != nil {
		t.Fatalf("a ready item during a split read derived %+v, want nothing", e)
	}
	if got.Decision != nil {
		t.Fatalf("a ready item during a split read raised %+v", got.Decision)
	}
	if got.State != "ready" {
		t.Fatalf("a ready item during a split read left ready for %s", got.State)
	}
	if countFactoryHistory(got, "pr_head_unsettled") != 1 {
		t.Fatalf("history %+v, want the wait journalled", got.History)
	}
}

// TestOwnershipStopNamesTheHead: an ownership stop names the head the forge
// reported and the one the journal recorded (spec D6).
func TestOwnershipStopNamesTheHead(t *testing.T) {
	d := newRepairDriver(t)
	obs := splitReadObs(d, "foreign-head", "foreign-head")

	got, _, err := AdvanceFactory(d.i, obs, d.now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision == nil || got.Decision.Kind != "conflict" {
		t.Fatalf("a foreign head raised %+v, want a conflict", got.Decision)
	}
	if !strings.Contains(got.Decision.Reason, "changed outside factory ownership") {
		t.Fatalf("the reason lost the ownership sentence: %q", got.Decision.Reason)
	}
	if !strings.Contains(got.Decision.Reason, "its head is") {
		t.Fatalf("the reason does not name the head: %q", got.Decision.Reason)
	}
}

// TestOwnershipStopNamesTheTarget: an ownership stop on another base branch
// names the branch it now merges into (spec D6).
func TestOwnershipStopNamesTheTarget(t *testing.T) {
	d := newRepairDriver(t)
	obs := splitReadObs(d, "head", "head")
	obs.PR.BaseRef = "other-branch"

	got, _, err := AdvanceFactory(d.i, obs, d.now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision == nil || got.Decision.Kind != "conflict" {
		t.Fatalf("another base branch raised %+v, want a conflict", got.Decision)
	}
	if !strings.Contains(got.Decision.Reason, "it merges into") {
		t.Fatalf("the reason does not name the target: %q", got.Decision.Reason)
	}
}
