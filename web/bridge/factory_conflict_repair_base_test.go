package bridge

import (
	"testing"
	"time"
)

// repairDriver walks an unstacked item through conflict repairs by the real
// controller paths: AdvanceFactory derives each effect and CompleteFactoryEffect
// records its outcome. The forge is modelled as GitHub behaves after the
// factory pushes a merge of the target branch: the PR's head is the pushed
// head and its base.sha is the target commit that was merged.
type repairDriver struct {
	t      *testing.T
	i      FactoryItem
	now    time.Time
	head   string // the implementer's checkout
	pushed string // the head the forge has
}

func newRepairDriver(t *testing.T) *repairDriver {
	i, published := parkedDeliveryItem(60)
	return &repairDriver{t: t, i: i, now: published.Add(time.Hour), head: "head", pushed: "head"}
}

// observe is what the factory reads: the PR as the forge reports it.
func (d *repairDriver) observe(mergeable, forgeBase, target string) FactoryObservation {
	pr := d.i.PRs[len(d.i.PRs)-1]
	pr.Mergeable = mergeable
	pr.HeadSHA = d.pushed
	pr.BaseSHA = forgeBase
	return FactoryObservation{
		RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true,
		HeadSHA: d.pushed, RemoteHead: d.pushed, BaseSHA: d.i.BaseSHA, TargetHead: target, PR: &pr,
		CI: &FactoryCI{HeadSHA: d.pushed, Complete: true},
	}
}

func (d *repairDriver) step(want string, obs FactoryObservation) *FactoryEffect {
	d.t.Helper()
	got, e, err := AdvanceFactory(d.i, obs, d.now)
	if err != nil {
		d.t.Fatal(err)
	}
	if e == nil || e.Kind != want {
		d.t.Fatalf("wanted %s, got %+v decision=%+v state=%s", want, e, got.Decision, got.State)
	}
	d.i = got
	return e
}

func (d *repairDriver) finish(e *FactoryEffect, mutate func(*FactoryOutcome)) {
	d.t.Helper()
	out := FactoryOutcome{EffectID: e.ID, Confirmed: true, HeadSHA: d.head, TreeSHA: "tree-" + d.head}
	if mutate != nil {
		mutate(&out)
	}
	var err error
	if d.i, err = CompleteFactoryEffect(d.i, e.ID, out, d.now); err != nil {
		d.t.Fatal(err)
	}
}

// repair runs one conflict repair up to and including its publish: the PR
// conflicts with target, the implementer is resumed to merge it, a round stands
// on it, and the merged head is published as newHead. forgeBase is the base the
// forge reports before the push.
func (d *repairDriver) repair(forgeBase, target, newHead string) {
	d.t.Helper()
	e := d.step("resume", d.observe("conflicting", forgeBase, target))
	if e.ExpectedBase != target {
		d.t.Fatalf("the resume expects base %q, want the target %q", e.ExpectedBase, target)
	}
	d.finish(e, nil)
	e = d.step("implement", d.observe("conflicting", forgeBase, target))
	d.head = newHead
	d.finish(e, func(o *FactoryOutcome) {
		o.Report = &FactoryReport{OperationID: e.ID, Outcome: "complete", Summary: "merged " + target}
	})
	e = d.step("publish", d.observe("conflicting", forgeBase, target))
	if e.ExpectedBase != target {
		d.t.Fatalf("the publish expects base %q, want the merged target %q", e.ExpectedBase, target)
	}
	d.finish(e, nil)
	d.pushed = newHead
}

func (d *repairDriver) noDecision() {
	d.t.Helper()
	if d.i.Decision != nil {
		d.t.Fatalf("decision raised: %+v", d.i.Decision)
	}
}

// TestFactoryConflictRepairBaseIsRecordedAtPublish is the live failure of
// 2026-12-09: after the repair's publish, GitHub reports the PR's base.sha as
// the target commit the factory merged. That is the factory's own work, not a
// change outside its ownership, so the next observation must neither raise a
// conflict decision nor stop the item, and it must go on through CI and review
// to ready.
func TestFactoryConflictRepairBaseIsRecordedAtPublish(t *testing.T) {
	d := newRepairDriver(t)
	d.repair("base", "target", "merged-head")

	if got := d.i.PRs[0].BaseSHA; got != "target" {
		t.Fatalf("the PR's recorded base = %q after the publish, want the merged target", got)
	}
	if got := d.i.PRs[0].HeadSHA; got != "merged-head" {
		t.Fatalf("the PR's recorded head = %q", got)
	}
	if got := d.i.BaseSHA; got != "base" {
		t.Fatalf("the item's own base moved to %q", got)
	}

	// The next read: the new head, and base.sha is the merged target.
	e := d.step("park", d.observe("clean", "target", "target"))
	d.noDecision()
	d.finish(e, nil)

	// CI on the merged head passed: the item reaches review without a stop.
	passed := d.observe("clean", "target", "target")
	passed.CI = &FactoryCI{HeadSHA: "merged-head", Complete: true, Checks: []FactoryCheck{{Key: conflictCheck, SHA: "merged-head", Status: "completed", Conclusion: "success"}}}
	e = d.step("spawn", passed)
	d.noDecision()
	d.finish(e, func(o *FactoryOutcome) {
		o.Worker = &FactoryWorker{AgentID: "reviewer", SessionID: "reviewer", Role: "reviewer", SpawnEffectID: e.ID}
	})
	e = d.step("review", passed)
	if e.ExpectedBase != "target" || e.ExpectedHead != "merged-head" {
		t.Fatalf("the reviewer is asked to review %s..%s, want target..merged-head", e.ExpectedBase, e.ExpectedHead)
	}
	d.finish(e, func(o *FactoryOutcome) {
		o.Report = &FactoryReport{OperationID: e.ID, Outcome: "complete", Summary: "fine", InputsAccessible: true, BaseSHA: "target", HeadSHA: "merged-head", Findings: []ReviewFinding{}}
	})
	e = d.step("park", passed)
	d.finish(e, nil)

	// The ready step reads the PR's base against the one it recorded.
	e = d.step("set_ready", passed)
	d.noDecision()
	if e.ExpectedBase != "target" || e.ExpectedHead != "merged-head" {
		t.Fatalf("set_ready expects PR %s..%s, want target..merged-head", e.ExpectedBase, e.ExpectedHead)
	}
	d.finish(e, func(o *FactoryOutcome) {
		pr := passed.PR
		ready := *pr
		ready.Draft = false
		o.PR = &ready
	})
	if d.i.State != "ready" {
		t.Fatalf("state = %s, want ready", d.i.State)
	}
	// A ready item whose PR still reports the merged base stays ready.
	readyObs := passed
	pr := *passed.PR
	pr.Draft = false
	readyObs.PR = &pr
	got, e, err := AdvanceFactory(d.i, readyObs, d.now)
	if err != nil || e != nil || got.Decision != nil || got.State != "ready" {
		t.Fatalf("ready item observed again: effect=%+v decision=%+v state=%s err=%v", e, got.Decision, got.State, err)
	}
}

// TestFactoryConflictRepairBaseMovedElsewhereStillConflicts keeps the guard: a
// base the factory did not merge is a change outside its ownership, repaired
// or not. Here the PR reports a commit that is neither the base it recorded nor
// the target the repair merged.
func TestFactoryConflictRepairBaseMovedElsewhereStillConflicts(t *testing.T) {
	d := newRepairDriver(t)
	d.repair("base", "target", "merged-head")

	got, e, err := AdvanceFactory(d.i, d.observe("clean", "someone-elses-commit", "target"), d.now)
	if err != nil {
		t.Fatal(err)
	}
	if e != nil || got.Decision == nil || got.Decision.Kind != "conflict" {
		t.Fatalf("an unrelated base move derived %+v (decision %+v), want a conflict decision", e, got.Decision)
	}

	// The same guard holds with no repair at all.
	i, _ := parkedDeliveryItem(60)
	obs := waitingObservation(i, "clean", "target")
	obs.PR.BaseSHA = "someone-elses-commit"
	got, e, err = AdvanceFactory(i, obs, d.now)
	if err != nil || e != nil || got.Decision == nil || got.Decision.Kind != "conflict" {
		t.Fatalf("unrepaired item: effect=%+v decision=%+v err=%v", e, got.Decision, err)
	}
}

// TestFactoryConflictRepairTwiceMovesTheBaseTwice proves a second repair, after
// the target moved again, records its own target the same way, and that the
// first target is no longer the base the PR is expected to report.
func TestFactoryConflictRepairTwiceMovesTheBaseTwice(t *testing.T) {
	d := newRepairDriver(t)
	d.repair("base", "target", "merged-head")
	e := d.step("park", d.observe("clean", "target", "target"))
	d.finish(e, nil)
	d.noDecision()

	// The target moved again and the PR conflicts once more; the forge still
	// reports the base the first repair left it on until the next push.
	d.repair("target", "target-2", "merged-head-2")
	if got := d.i.PRs[0].BaseSHA; got != "target-2" {
		t.Fatalf("the PR's recorded base = %q after the second publish, want target-2", got)
	}
	if got := d.i.Rounds[len(d.i.Rounds)-1].BaseSHA; got != "target-2" {
		t.Fatalf("round base = %q, want target-2", got)
	}
	e = d.step("park", d.observe("clean", "target-2", "target-2"))
	d.noDecision()
	d.finish(e, nil)
	if len(d.i.Rounds) != 3 {
		t.Fatalf("rounds = %d, want 3", len(d.i.Rounds))
	}

	// A base the factory did not merge still stops it.
	got, e2, err := AdvanceFactory(d.i, d.observe("clean", "target", "target-2"), d.now)
	if err != nil {
		t.Fatal(err)
	}
	if e2 != nil || got.Decision == nil || got.Decision.Kind != "conflict" {
		t.Fatalf("the first repair's target after the second: effect=%+v decision=%+v", e2, got.Decision)
	}
}

// TestFactoryConflictRepairThenReviewRepairKeepsBase proves a review-driven
// round after the conflict repair keeps the PR's base on the merged target.
func TestFactoryConflictRepairThenReviewRepairKeepsBase(t *testing.T) {
	d := newRepairDriver(t)
	d.repair("base", "target", "merged-head")
	e := d.step("park", d.observe("clean", "target", "target"))
	d.finish(e, nil)

	// A later, review-driven round publishes on the same target.
	d.i.Rounds = append(d.i.Rounds, FactoryRound{Number: 3, ApprovalRevision: 1, BaseSHA: "target", HeadSHA: "merged-head", TreeSHA: "t"})
	d.i.Effects = append(d.i.Effects, FactoryEffect{ID: "item-pub-3", Kind: "publish", Status: "prepared", WorkerRole: "implementer", ApprovalRevision: 1, ExpectedBase: "target"})
	out, err := CompleteFactoryEffect(d.i, "item-pub-3", FactoryOutcome{EffectID: "item-pub-3", Confirmed: true, HeadSHA: "h3", TreeSHA: "t3"}, d.now)
	if err != nil {
		t.Fatal(err)
	}
	if got := out.PRs[0].BaseSHA; got != "target" {
		t.Fatalf("PR base = %q, want target", got)
	}
}

// staleRepairItem is an item shaped like the live one of 2026-12-09: a conflict
// repair's publish completed before publishes recorded the merged target, so
// the PR's recorded base is still the old one, the repair round's head is the
// PR's head, the item stopped on a conflict decision, and the worker is parked.
func staleRepairItem(t *testing.T) *repairDriver {
	d := newRepairDriver(t)
	d.repair("base", "target", "merged-head")
	e := d.step("park", d.observe("clean", "target", "target"))
	d.finish(e, nil)
	d.i.PRs[0].BaseSHA = "base" // what a publish completed before the fix left
	factoryDecision(&d.i, "conflict", "PR identity, branch, base, or remote head changed outside factory ownership", d.now)
	return d
}

func (d *repairDriver) retry() {
	d.t.Helper()
	if err := factoryApplyCommand(&d.i, FactoryCommand{RequestID: "retry-1", Kind: "retry", DecisionID: d.i.Decision.ID, AdditionalRounds: 1, Reason: "retry"}, d.now); err != nil {
		d.t.Fatal(err)
	}
	if d.i.Decision != nil {
		d.t.Fatalf("retry left decision %+v", d.i.Decision)
	}
}

// TestFactoryConflictRepairStalePRBaseHealsAndProceeds is the item that stopped
// live: its repair published before the PR's base was recorded. After a Retry
// the forge still reports the merged target as base.sha, and main has moved
// again so the PR conflicts once more. The base is the factory's own, so it is
// recorded (and journalled) and the item goes on into the next conflict repair
// rather than raising the same stop.
func TestFactoryConflictRepairStalePRBaseHealsAndProceeds(t *testing.T) {
	d := staleRepairItem(t)
	d.retry()

	e := d.step("resume", d.observe("conflicting", "target", "target-2"))
	if d.i.Decision != nil {
		t.Fatalf("decision raised: %+v", d.i.Decision)
	}
	if got := d.i.PRs[0].BaseSHA; got != "target" {
		t.Fatalf("the PR's recorded base = %q, want the base the repair published", got)
	}
	if !factoryHistoryHas(d.i, "pr_base_recorded") || !factoryHistoryHas(d.i, "pr_conflicting") {
		t.Fatalf("history lacks the recorded base or the conflict: %+v", d.i.History)
	}
	if e.ExpectedBase != "target-2" {
		t.Fatalf("the resume expects base %q, want the new target", e.ExpectedBase)
	}
	if got := d.i.BaseSHA; got != "base" {
		t.Fatalf("the item's own base moved to %q", got)
	}
}

// TestFactoryConflictRepairStalePRBaseHealIsStrict keeps everything else
// strict: only the latest repaired round's base, on the head that round
// published, is the factory's own.
func TestFactoryConflictRepairStalePRBaseHealIsStrict(t *testing.T) {
	for _, tc := range []struct {
		name      string
		forgeBase string
		pushed    string
	}{
		{"a base the factory did not merge", "someone-elses-commit", "merged-head"},
		{"an earlier base", "older-target", "merged-head"},
		{"the repaired base on a head the factory did not publish", "target", "someone-elses-head"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := staleRepairItem(t)
			d.retry()
			d.pushed = tc.pushed
			got, e, err := AdvanceFactory(d.i, d.observe("clean", tc.forgeBase, "target-2"), d.now.Add(3*time.Minute))
			if err != nil {
				t.Fatal(err)
			}
			if e != nil || got.Decision == nil || got.Decision.Kind != "conflict" {
				t.Fatalf("derived %+v (decision %+v), want a conflict decision", e, got.Decision)
			}
			if factoryHistoryHas(got, "pr_base_recorded") || got.PRs[0].BaseSHA != "base" {
				t.Fatalf("the base was recorded: %+v", got.PRs[0])
			}
		})
	}

	// An item no repair moved never heals: its round stands on the item's base.
	i, _ := parkedDeliveryItem(60)
	i.PRs[0].BaseSHA = "stale"
	obs := waitingObservation(i, "clean", "target")
	obs.PR.BaseSHA = "base" // the round's own base, but no repair moved the round off it
	got, e, err := AdvanceFactory(i, obs, time.Now())
	if err != nil || e != nil || got.Decision == nil || got.Decision.Kind != "conflict" || got.PRs[0].BaseSHA != "stale" {
		t.Fatalf("unrepaired item: effect=%+v decision=%+v pr=%+v err=%v", e, got.Decision, got.PRs[0], err)
	}
}
