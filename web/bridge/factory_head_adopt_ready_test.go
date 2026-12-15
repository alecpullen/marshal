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
}
