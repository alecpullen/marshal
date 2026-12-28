package bridge

import (
	"strings"
	"testing"
)

// reviewedRoundItem is a delivery item whose round was reviewed, whose checks
// passed, and whose pull request stands on the head the round recorded. d.head and
// d.pushed are the same head, so the item is where the ready step reads it.
func adoptReadyDriver(t *testing.T) *repairDriver {
	t.Helper()
	d := newRepairDriver(t)
	d.i.Rounds[0].Review = &FactoryReport{
		OperationID: "review", Outcome: "complete", Summary: "fine",
		InputsAccessible: true, BaseSHA: "base", HeadSHA: "head", Findings: []ReviewFinding{},
	}
	d.i.Rounds[0].CI = passedCI("head")
	return d
}

// adoptedObservation is what the factory reads after a head was adopted: the forge
// reports the adopted head, the remote stands on it, and its checks have passed.
func adoptedObservation(d *repairDriver, head string) FactoryObservation {
	obs := d.observe("clean", "base", "")
	obs.CI = passedCI(head)
	return obs
}

// TestFactoryAdoptedHeadIsNotStoppedAgainByTheReadyStep is the eight stops in the
// week to 15 December that followed a head a person had just adopted: the ready
// step compared the pull request with the head the review had read and stopped the
// item again as "PR revision changed after review". The adopted head is the round's
// head, so its checks and a review of it run first, and the item then goes ready on
// it without a second stop (design D2).
func TestFactoryAdoptedHeadIsNotStoppedAgainByTheReadyStep(t *testing.T) {
	d := adoptReadyDriver(t)
	factoryDecision(&d.i, "conflict", "PR identity, branch, base, or remote head changed outside factory ownership", d.now)
	ev := &factoryCompletionEvidence{Link: d.i.PRs[len(d.i.PRs)-1]}
	ev.Link.HeadSHA = "rebased-head"
	if err := factoryApplyAdoptHead(&d.i, adoptCommand(d.i.Decision.ID, "rebased onto main by hand"), nil, ev, d.now); err != nil {
		t.Fatal(err)
	}
	d.head, d.pushed = "rebased-head", "rebased-head"
	obs := adoptedObservation(d, "rebased-head")

	// The review the round already carried is of the head the adoption replaced, so
	// the reviewer reads the adopted head rather than the item going ready on the
	// old one.
	e := d.step("spawn", obs)
	d.noDecision()
	if e.ExpectedHead != "rebased-head" {
		t.Fatalf("the reviewer is started on %q, want the adopted head", e.ExpectedHead)
	}
	d.finish(e, func(o *FactoryOutcome) {
		o.Worker = &FactoryWorker{AgentID: "reviewer-2", SessionID: "reviewer-2", Role: "reviewer", SpawnEffectID: e.ID}
	})
	e = d.step("review", obs)
	d.finish(e, func(o *FactoryOutcome) {
		o.Report = &FactoryReport{OperationID: e.ID, Outcome: "complete", Summary: "fine", InputsAccessible: true, BaseSHA: "base", HeadSHA: "rebased-head", Findings: []ReviewFinding{}}
	})
	e = d.step("park", obs)
	d.finish(e, nil)

	// The ready step reads the adopted head as the round's head, so it marks the pull
	// request ready instead of stopping the item for a revision that is the one it
	// adopted.
	e = d.step("set_ready", obs)
	d.noDecision()
	if e.ExpectedHead != "rebased-head" {
		t.Fatalf("set_ready expects head %q, want the adopted head", e.ExpectedHead)
	}
	d.finish(e, func(o *FactoryOutcome) {
		ready := *obs.PR
		ready.Draft = false
		o.PR = &ready
	})
	if d.i.State != "ready" {
		t.Fatalf("state = %s, want ready on the adopted head", d.i.State)
	}
	if d.i.Decision != nil {
		t.Fatalf("the ready step stopped a head the journal adopted: %+v", d.i.Decision)
	}
}

func testAdoptedTargetMerge(t *testing.T, carried, proven bool, kind, role string) {
	t.Helper()
	d := adoptReadyDriver(t)
	if carried {
		d.head, d.pushed = "restacked-head", "restacked-head"
		d.i.PRs[0].HeadSHA = d.head
		r := &d.i.Rounds[0]
		r.HeadSHA, r.CarriedReviewFrom, r.CI = d.head, "head", passedCI(d.head)
	}
	obs := forwardHead(d, "forward-head")
	obs.HeadMergedTarget = proven
	got, e, err := AdvanceFactory(d.i, obs, d.now)
	if err != nil || e == nil || e.Kind != kind || e.WorkerRole != role || e.ExpectedHead != "forward-head" {
		t.Fatalf("effect=%+v state=%s err=%v, want %s/%s on the adopted head", e, got.State, err, kind, role)
	}
	if proven && got.Rounds[0].CarriedReviewFrom != "head" {
		t.Fatalf("carried from %q, want original review head", got.Rounds[0].CarriedReviewFrom)
	}
}

func TestFactoryAdoptedTargetMergeKeepsItsReview(t *testing.T) {
	testAdoptedTargetMerge(t, false, true, "set_ready", "")
}

func TestFactoryAdoptedTargetMergeAfterACarriedReviewKeepsIt(t *testing.T) {
	testAdoptedTargetMerge(t, true, true, "set_ready", "")
}

func TestFactoryAdoptedPushIsStillReviewed(t *testing.T) {
	testAdoptedTargetMerge(t, false, false, "spawn", "reviewer")
}

// TestFactoryAdoptedHeadWithACarriedReviewIsReviewedAgain: a restack or update
// carries the review it replayed onto the new base, but an adoption adopts a head
// pushed outside the factory whose patches no review has read. Moving the round
// onto the adopted head drops the carried-review exemption, so the adopted head is
// reviewed rather than merged on the review of the head the adoption replaced
// (design D2).
func TestFactoryAdoptedHeadWithACarriedReviewIsReviewedAgain(t *testing.T) {
	d := adoptReadyDriver(t)
	// The round stands on a restacked head whose review is the carried review of
	// the head before it.
	d.head, d.pushed = "restacked-head", "restacked-head"
	d.i.PRs[len(d.i.PRs)-1].HeadSHA = "restacked-head"
	r := &d.i.Rounds[0]
	r.HeadSHA = "restacked-head"
	r.Review.HeadSHA = "head"
	r.CarriedReviewFrom = "head"
	r.CI = passedCI("restacked-head")
	if !factoryReviewCarried(d.i) {
		t.Fatal("fixture is not a carried review")
	}

	obs := forwardHead(d, "forward-head")
	got, e, err := AdvanceFactory(d.i, obs, d.now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil {
		t.Fatalf("adopting a forward head with a carried review raised %+v", got.Decision)
	}
	if got.Rounds[0].CarriedReviewFrom != "" {
		t.Fatalf("the adopted round still carries the review of %q", got.Rounds[0].CarriedReviewFrom)
	}
	if !factoryRoundReviewOfAnOlderHead(got, got.Rounds[0]) || factoryReviewCarried(got) {
		t.Fatalf("the adopted head reads as reviewed: older=%v carried=%v",
			factoryRoundReviewOfAnOlderHead(got, got.Rounds[0]), factoryReviewCarried(got))
	}
	if e == nil || e.Kind != "spawn" || e.WorkerRole != "reviewer" || e.ExpectedHead != "forward-head" {
		t.Fatalf("the adopted head was not sent to a reviewer: effect=%+v state=%s", e, got.State)
	}
}

// TestFactoryReadyItemWhoseHeadWasRewrittenStopsOnOwnershipConflict: a rewritten
// head is still the person's (design D2), and a ready pull request returns to draft
// first. Its completion raises the ownership conflict, not a revoked readiness, so
// the person can adopt the head the forge reports at that stop.
func TestFactoryReadyItemWhoseHeadWasRewrittenStopsOnOwnershipConflict(t *testing.T) {
	d := adoptReadyDriver(t)
	d.i.State = "ready"
	d.i.PRs[0].Draft = false
	d.pushed = "rewritten-head"
	obs := d.observe("clean", "base", "")
	obs.CI = passedCI("rewritten-head")
	obs.HeadAdvance = nil

	got, e, err := AdvanceFactory(d.i, obs, d.now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil {
		t.Fatalf("the ready item raised %+v before its draft completed", got.Decision)
	}
	if e == nil || e.Kind != "set_draft" {
		t.Fatalf("effect = %+v, want the draft before the stop", e)
	}
	draft := *obs.PR
	draft.Draft = true
	done, err := CompleteFactoryEffect(got, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true, PR: &draft}, d.now)
	if err != nil {
		t.Fatal(err)
	}
	if done.Decision == nil || done.Decision.Kind != "conflict" {
		t.Fatalf("decision = %+v, want the ownership conflict", done.Decision)
	}
	if !strings.Contains(done.Decision.Reason, "changed outside factory ownership") {
		t.Fatalf("the decision does not say what changed: %q", done.Decision.Reason)
	}
	if !factoryAdoptHeadAdmitted(done) {
		t.Fatalf("the rewritten head stopped the item where the person cannot adopt it: history=%+v", done.History)
	}
	// The person adopts the head the forge reports at that stop.
	ev := &factoryCompletionEvidence{Link: draft}
	if err := factoryApplyAdoptHead(&done, adoptCommand(done.Decision.ID, "force-pushed by hand"), nil, ev, d.now); err != nil {
		t.Fatalf("the adoption at the ownership stop was refused: %v", err)
	}
	if done.PRs[0].HeadSHA != "rewritten-head" || done.State != "checking" {
		t.Fatalf("the adoption left head %q state %s", done.PRs[0].HeadSHA, done.State)
	}
}

// TestFactoryReadyItemWhoseHeadMovedForwardReturnsToDraft: a ready pull request is
// never rewritten under its checks, so the adopted head returns it to draft first.
// The draft is a step of the run and not a revoked readiness: no decision is raised,
// and the adopted head's checks and review follow (design D2).
func TestFactoryReadyItemWhoseHeadMovedForwardReturnsToDraft(t *testing.T) {
	d := adoptReadyDriver(t)
	d.i.State = "ready"
	d.i.PRs[0].Draft = false

	obs := forwardHead(d, "forward-head")
	obs.PR.Draft = false
	got, e, err := AdvanceFactory(d.i, obs, d.now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil {
		t.Fatalf("a ready item whose head moved forward raised %+v", got.Decision)
	}
	if e == nil || e.Kind != "set_draft" {
		t.Fatalf("effect = %+v, want the draft the adopted head needs", e)
	}
	if !factoryDraftForAdoptedHead(got, e.ID) {
		t.Fatalf("history %+v, want the draft marked as the adopted head's", got.History)
	}
	if got.PRs[0].HeadSHA != "forward-head" || got.Rounds[0].HeadSHA != "forward-head" {
		t.Fatalf("pull request head %q, round head %q, want the adopted head in both", got.PRs[0].HeadSHA, got.Rounds[0].HeadSHA)
	}

	// The draft completes into the adopted head's checks, raising nothing: the
	// readiness was not revoked, the head moved onto the item's own work.
	draft := *obs.PR
	draft.Draft = true
	done, err := CompleteFactoryEffect(got, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true, PR: &draft}, d.now)
	if err != nil {
		t.Fatal(err)
	}
	if done.Decision != nil {
		t.Fatalf("the adopted head's draft raised %+v", done.Decision)
	}
	if msg := lastEvent(done, factoryEventChecksStarted).Message; !strings.Contains(msg, "adopted head went back to draft") {
		t.Fatalf("the last wait is %q, want the adopted head's checks", msg)
	}

	// The draft is a step of the run and not its end: the adopted head's review
	// follows, and the item then goes ready on that head (design D2).
	d.i = done
	d.head, d.pushed = "forward-head", "forward-head"
	obs2 := d.observe("clean", "base", "")
	obs2.CI = passedCI("forward-head")
	e = d.step("spawn", obs2)
	d.noDecision()
	if e.WorkerRole != "reviewer" || e.ExpectedHead != "forward-head" {
		t.Fatalf("the adopted head did not go to a reviewer: %+v", e)
	}
	d.finish(e, func(o *FactoryOutcome) {
		o.Worker = &FactoryWorker{AgentID: "reviewer-2", SessionID: "reviewer-2", Role: "reviewer", SpawnEffectID: e.ID}
	})
	e = d.step("review", obs2)
	d.finish(e, func(o *FactoryOutcome) {
		o.Report = &FactoryReport{OperationID: e.ID, Outcome: "complete", Summary: "fine", InputsAccessible: true, BaseSHA: "base", HeadSHA: "forward-head", Findings: []ReviewFinding{}}
	})
	e = d.step("park", obs2)
	d.finish(e, nil)
	e = d.step("set_ready", obs2)
	d.noDecision()
	if e.ExpectedHead != "forward-head" {
		t.Fatalf("set_ready expects head %q, want the adopted head", e.ExpectedHead)
	}
	d.finish(e, func(o *FactoryOutcome) {
		ready := *obs2.PR
		ready.Draft = false
		o.PR = &ready
	})
	if d.i.State != "ready" {
		t.Fatalf("state = %s, want ready on the adopted head; decision=%+v", d.i.State, d.i.Decision)
	}
}

// TestFactoryReadyItemWhoseHeadWasRewrittenIsAdoptedReviewedThenReady drives a
// person's adoption of a rewritten head on a ready item past the draft: the
// adopted head is the round's head, so a reviewer reads it and the item then
// goes ready on it. The draft is a step of the run, not a place the item
// strands (design D2).
func TestFactoryReadyItemWhoseHeadWasRewrittenIsAdoptedReviewedThenReady(t *testing.T) {
	d := adoptReadyDriver(t)
	d.i.State = "ready"
	d.i.PRs[0].Draft = false
	d.pushed = "rewritten-head"
	obs := d.observe("clean", "base", "")
	obs.CI = passedCI("rewritten-head")
	obs.HeadAdvance = nil

	got, e, err := AdvanceFactory(d.i, obs, d.now)
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "set_draft" || !factoryDraftForOwnership(got, e.ID) {
		t.Fatalf("effect = %+v, want the ownership draft", e)
	}
	draft := *obs.PR
	draft.Draft = true
	done, err := CompleteFactoryEffect(got, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true, PR: &draft}, d.now)
	if err != nil {
		t.Fatal(err)
	}
	if done.Decision == nil || done.Decision.Kind != "conflict" {
		t.Fatalf("decision = %+v, want the ownership conflict", done.Decision)
	}
	ev := &factoryCompletionEvidence{Link: draft}
	if err := factoryApplyAdoptHead(&done, adoptCommand(done.Decision.ID, "force-pushed by hand"), nil, ev, d.now); err != nil {
		t.Fatalf("the adoption at the ownership stop was refused: %v", err)
	}

	d.i = done
	d.head, d.pushed = "rewritten-head", "rewritten-head"
	obs2 := d.observe("clean", "base", "")
	obs2.CI = passedCI("rewritten-head")
	e = d.step("spawn", obs2)
	d.noDecision()
	if e.WorkerRole != "reviewer" || e.ExpectedHead != "rewritten-head" {
		t.Fatalf("the adopted head did not go to a reviewer: %+v", e)
	}
	d.finish(e, func(o *FactoryOutcome) {
		o.Worker = &FactoryWorker{AgentID: "reviewer-2", SessionID: "reviewer-2", Role: "reviewer", SpawnEffectID: e.ID}
	})
	e = d.step("review", obs2)
	d.finish(e, func(o *FactoryOutcome) {
		o.Report = &FactoryReport{OperationID: e.ID, Outcome: "complete", Summary: "fine", InputsAccessible: true, BaseSHA: "base", HeadSHA: "rewritten-head", Findings: []ReviewFinding{}}
	})
	e = d.step("park", obs2)
	d.finish(e, nil)
	e = d.step("set_ready", obs2)
	d.noDecision()
	if e.ExpectedHead != "rewritten-head" {
		t.Fatalf("set_ready expects head %q, want the adopted head", e.ExpectedHead)
	}
	d.finish(e, func(o *FactoryOutcome) {
		ready := *obs2.PR
		ready.Draft = false
		o.PR = &ready
	})
	if d.i.State != "ready" || d.i.Decision != nil {
		t.Fatalf("state = %s decision=%+v, want ready on the adopted head", d.i.State, d.i.Decision)
	}
}

// TestFactoryReadyItemWithAnOlderHeadReviewReturnsToDraftForItsAdoptedHead is
// the ready-block branch for an item whose round already stands on a head an
// adoption moved it onto while its recorded review is of the head the adoption
// replaced: the pull request goes back to draft for that head's review rather
// than stopping the item or marking it ready on the older review (design D2).
func TestFactoryReadyItemWithAnOlderHeadReviewReturnsToDraftForItsAdoptedHead(t *testing.T) {
	d := adoptReadyDriver(t)
	d.i.State = "ready"
	d.i.PRs[0].Draft = false
	// The round stands on the adopted head; its review is of the head before it.
	d.i.PRs[0].HeadSHA = "adopted-head"
	d.i.Rounds[0].HeadSHA = "adopted-head"
	d.i.Rounds[0].Review.HeadSHA = "head"
	d.head, d.pushed = "adopted-head", "adopted-head"
	obs := d.observe("clean", "base", "")
	obs.CI = passedCI("adopted-head")

	got, e, err := AdvanceFactory(d.i, obs, d.now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil {
		t.Fatalf("a ready item with an older-head review raised %+v", got.Decision)
	}
	if e == nil || e.Kind != "set_draft" {
		t.Fatalf("effect = %+v, want the draft the adopted head needs", e)
	}
	if !factoryDraftForAdoptedHead(got, e.ID) {
		t.Fatalf("history %+v, want the draft marked as the adopted head's", got.History)
	}
	if got.State != "checking" {
		t.Fatalf("state = %s, want checking for the draft", got.State)
	}
}
