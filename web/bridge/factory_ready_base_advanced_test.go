package bridge

import (
	"testing"
	"time"
)

// reviewedItemOnAdvancedBase is an item whose last round has green required
// checks and a complete review with nothing but a nit, on a delivery PR that is
// still a draft at the reviewed head. The forge now reports the target
// branch's newer tip as the PR's base: the target moved forward after the
// review, which is what a factory that merges many items does constantly.
func reviewedItemOnAdvancedBase() (FactoryItem, FactoryObservation) {
	i, obs := movedTargetItem()
	i.Rounds[0].Review.Findings = []ReviewFinding{{Severity: "nit", Title: "a small wording thing"}}
	pr := *obs.PR
	pr.BaseSHA = "main-tip"
	obs.PR = &pr
	obs.RemoteHead = "head"
	obs.BaseAdvance = &FactoryBaseAdvance{From: "opened-tip", To: "main-tip"}
	return i, obs
}

// targetStack is the stack an item that had needs keeps after they all merged:
// its base is the target branch itself. Every item the factory built behind a
// need is in this shape for the rest of its life, so the rules for a base the
// target advanced must hold for it as they hold for an item with no needs.
func targetStack() *FactoryStack {
	return &FactoryStack{Kind: factoryStackTarget, BaseBranch: "main", State: factoryStackStacked, Needs: []FactoryStackNeed{{ItemID: "need", Merged: true}}}
}

// mergedNeedView is the journal as the scheduler reads it for such an item: the
// one need it was built on is merged, so nothing moved the stack's base.
func mergedNeedView(string) (FactoryItem, bool) {
	return FactoryItem{ID: "need", State: "closed", PRs: []FactoryPR{{Number: 9, State: "merged"}}}, true
}

func advance(i FactoryItem, obs FactoryObservation, now time.Time) (FactoryItem, *FactoryEffect, error) {
	if i.Stack != nil {
		i.Needs = []string{"need"}
		return advanceFactory(mergedNeedView, i, obs, now)
	}
	return AdvanceFactory(i, obs, now)
}

func TestFactoryReadyGoesOnWhenTheTargetOnlyAdvancedAfterReview(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	for name, stack := range map[string]*FactoryStack{
		"unstacked":             nil,
		"stacked on the target": targetStack(),
	} {
		t.Run(name, func(t *testing.T) {
			i, obs := reviewedItemOnAdvancedBase()
			i.Stack = stack
			n, e, err := advance(i, obs, now)
			if err != nil {
				t.Fatal(err)
			}
			if n.Decision != nil {
				t.Fatalf("a target that only moved forward raised %+v", n.Decision)
			}
			if e == nil || e.Kind != "set_ready" {
				t.Fatalf("derived %+v, want set_ready", e)
			}
			if len(n.Rounds) != 1 {
				t.Fatalf("rounds = %d, the advanced base opened a round", len(n.Rounds))
			}
			if n.PRs[0].BaseSHA != "main-tip" || !factoryHistoryHas(n, "pr_base_advanced") {
				t.Fatalf("the advanced base was not recorded: %+v", n.PRs[0])
			}
			if e.ExpectedBase != "main-tip" || !factoryReadyBaseSeen(n, obs.PR.BaseSHA, e.ExpectedBase) {
				t.Fatalf("set_ready expects base %q; its own pre-check would refuse the observed %q", e.ExpectedBase, obs.PR.BaseSHA)
			}
		})
	}
}

// TestFactoryReadyEvidenceAcceptsAnAdvancedBaseTheObserveStepRecorded keeps the
// ready step's own check consistent with the observe step: once the advanced
// base is the PR's recorded base, a stacked-on-the-target item is read
// against it exactly as an unstacked one is.
func TestFactoryReadyEvidenceAcceptsAnAdvancedBaseTheObserveStepRecorded(t *testing.T) {
	i, obs := reviewedItemOnAdvancedBase()
	i.Stack = targetStack()
	i.PRs[0].BaseSHA = "main-tip"
	if !factoryReadyEvidence(i, obs) {
		t.Fatal("a draft at the reviewed head on the base the PR records is not ready evidence")
	}
}

func TestFactoryReadyStillConflictsWhenTheBaseIsNotAnAdvance(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	for name, mutate := range map[string]func(*FactoryObservation){
		"no proof of descent":  func(o *FactoryObservation) { o.BaseAdvance = nil },
		"a proof for another":  func(o *FactoryObservation) { o.BaseAdvance.To = "older-tip" },
		"head changed":         func(o *FactoryObservation) { o.PR.HeadSHA, o.RemoteHead = "pushed-after-review", "pushed-after-review" },
		"retargeted":           func(o *FactoryObservation) { o.PR.BaseRef = "release" },
		"another pull request": func(o *FactoryObservation) { o.PR.Number = 311 },
	} {
		for stackName, stack := range map[string]*FactoryStack{
			"unstacked":             nil,
			"stacked on the target": targetStack(),
		} {
			t.Run(name+"/"+stackName, func(t *testing.T) {
				i, obs := reviewedItemOnAdvancedBase()
				i.Stack = stack
				mutate(&obs)
				n, e, err := advance(i, obs, now)
				if err != nil {
					t.Fatal(err)
				}
				if e != nil && e.Kind == "set_ready" {
					t.Fatalf("derived set_ready for %s", name)
				}
				if n.Decision == nil || n.Decision.Kind != "conflict" {
					t.Fatalf("decision = %+v, want a conflict", n.Decision)
				}
			})
		}
	}
}

// TestFactoryReadyReadsTheBaseThePRRecordedForAnItemStackedOnTheTarget is the
// message itself: the target moved between the item's base being fixed and its
// pull request being opened, so the forge reports a tip the round never stood
// on, and the journal recorded that tip when it linked the pull request. Nothing
// changed after review, and the ready step reads the PR against the base the PR
// records, as it does for an item with no stack.
func TestFactoryReadyReadsTheBaseThePRRecordedForAnItemStackedOnTheTarget(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	i, obs := movedTargetItem()
	i.Stack = targetStack()
	n, e, err := advance(i, obs, now)
	if err != nil {
		t.Fatal(err)
	}
	if n.Decision != nil || e == nil || e.Kind != "set_ready" {
		t.Fatalf("derived %+v with decision %+v, want set_ready and no conflict", e, n.Decision)
	}
	if len(n.Rounds) != 1 {
		t.Fatalf("rounds = %d, want the one that was reviewed", len(n.Rounds))
	}
}

// TestFactoryBaseTheBridgeCannotProveYetWaits is the other way a moved target
// stopped an item: the forge reports a newer tip, the pull request is exactly as
// the factory left it, and the bridge's git could not say whether the tip
// descends from the recorded base (its refresh of the mirror failed, or the
// commit had not reached it yet). That is no proof either way, so the item waits
// for a later pass instead of stopping for a person; a base git proved does not
// descend still conflicts, and so does one that stays unproven past the patience.
func TestFactoryBaseTheBridgeCannotProveYetWaits(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	for stackName, stack := range map[string]*FactoryStack{"unstacked": nil, "stacked on the target": targetStack()} {
		t.Run(stackName, func(t *testing.T) {
			i, obs := reviewedItemOnAdvancedBase()
			i.Stack = stack
			obs.BaseAdvance, obs.BaseUnproven = nil, true

			n, e, err := advance(i, obs, now)
			if err != nil {
				t.Fatal(err)
			}
			if n.Decision != nil || e != nil {
				t.Fatalf("an unproven base stopped or moved the item: decision=%+v effect=%+v", n.Decision, e)
			}
			if !factoryHistoryHas(n, "pr_base_unproven") || n.PRs[0].BaseSHA != "opened-tip" {
				t.Fatalf("the wait was not journalled, or the base was recorded: %+v", n.History)
			}

			// The next pass waits again and journals nothing more.
			again, e, err := advance(n, obs, now.Add(time.Minute))
			if err != nil || again.Decision != nil || e != nil {
				t.Fatalf("second pass: decision=%+v effect=%+v err=%v", again.Decision, e, err)
			}
			count := 0
			for _, ev := range again.History {
				if ev.Kind == "pr_base_unproven" {
					count++
				}
			}
			if count != 1 {
				t.Fatalf("pr_base_unproven journalled %d times, want once", count)
			}

			// A later pass that gets its proof goes on to ready.
			obs.BaseAdvance, obs.BaseUnproven = &FactoryBaseAdvance{From: "opened-tip", To: "main-tip"}, false
			ready, e, err := advance(again, obs, now.Add(2*time.Minute))
			if err != nil || ready.Decision != nil || e == nil || e.Kind != "set_ready" {
				t.Fatalf("proof arrived: decision=%+v effect=%+v err=%v", ready.Decision, e, err)
			}

			// Unproven for longer than the patience is a question for a person.
			obs.BaseAdvance, obs.BaseUnproven = nil, true
			late, e, err := advance(again, obs, now.Add(factoryBaseProofPatience+time.Minute))
			if err != nil || e != nil || late.Decision == nil || late.Decision.Kind != "conflict" {
				t.Fatalf("a base unproven past the patience: decision=%+v effect=%+v err=%v", late.Decision, e, err)
			}
		})
	}
}

// TestFactoryBaseUnprovenNeverExcusesAForeignChange keeps the guard: an
// unproven base is a wait only while the pull request is otherwise exactly as
// the factory left it.
func TestFactoryBaseUnprovenNeverExcusesAForeignChange(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	for name, mutate := range map[string]func(*FactoryObservation){
		"a foreign head push": func(o *FactoryObservation) { o.PR.HeadSHA, o.RemoteHead = "someone-elses-head", "someone-elses-head" },
		"a retarget":          func(o *FactoryObservation) { o.PR.BaseRef = "release" },
		"another PR":          func(o *FactoryObservation) { o.PR.Number = 311 },
	} {
		t.Run(name, func(t *testing.T) {
			i, obs := reviewedItemOnAdvancedBase()
			obs.BaseAdvance, obs.BaseUnproven = nil, true
			mutate(&obs)
			n, _, err := AdvanceFactory(i, obs, now)
			if err != nil || n.Decision == nil || n.Decision.Kind != "conflict" {
				t.Fatalf("decision = %+v err=%v, want a conflict", n.Decision, err)
			}
		})
	}
}
