package bridge

import (
	"testing"
	"time"
)

// movedTargetItem is an unstacked item seeded on one commit of its target
// branch whose pull request opened after the branch moved: the round stands on
// "seed-tip", the forge (and so the journal's PR record) says "opened-tip", and
// the round's head is the reviewed head the pull request still carries.
func movedTargetItem() (FactoryItem, FactoryObservation) {
	i := loopItem()
	i.BaseSHA = "seed-tip"
	i.State = "checking"
	i.PRs = []FactoryPR{{Number: 310, NodeID: "node", HeadRef: i.Branch, BaseRef: "main", State: "open", Draft: true, HeadSHA: "head", BaseSHA: "opened-tip"}}
	i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "seed-tip", HeadSHA: "head", CI: &FactoryCI{HeadSHA: "head", Complete: true}, Review: &FactoryReport{Outcome: "complete", InputsAccessible: true, BaseSHA: "seed-tip", HeadSHA: "head", Findings: []ReviewFinding{}}}}
	i.Effects = []FactoryEffect{{ID: "park", Kind: "park", WorkerRole: "reviewer", Status: "completed"}}
	p := i.PRs[0]
	return i, FactoryObservation{PR: &p, CI: &FactoryCI{HeadSHA: "head", Complete: true}}
}

func TestFactoryReadyAcceptsTargetThatMovedBeforeThePROpened(t *testing.T) {
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	i, obs := movedTargetItem()
	if !factoryReadyEvidence(i, obs) {
		t.Fatal("a draft at the reviewed head, on the base the journal recorded for it, is not ready evidence")
	}
	n, e, err := AdvanceFactory(i, obs, now)
	if err != nil || e == nil || e.Kind != "set_ready" {
		t.Fatalf("derived %+v, %v; want set_ready", e, err)
	}
	if n.Decision != nil || len(n.Rounds) != 1 {
		t.Fatalf("decision %+v, rounds %d; want neither a conflict nor a new round", n.Decision, len(n.Rounds))
	}
	if e.ExpectedBase != "opened-tip" {
		t.Fatalf("set_ready expects base %q, want the one the forge reports", e.ExpectedBase)
	}
	if !factoryReadyBaseSeen(n, obs.PR.BaseSHA, e.ExpectedBase) {
		t.Fatal("the effect's own pre-check would refuse the base it was derived with")
	}
}

func TestFactoryReadyRecoversFromTheMovedTargetConflict(t *testing.T) {
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	i, obs := movedTargetItem()
	i.State = "conflict"
	i.Decision = &FactoryDecision{ID: "block", Kind: "conflict", Reason: "PR revision changed after review"}
	if err := factoryApplyCommand(&i, FactoryCommand{Kind: "retry", DecisionID: "block", RequestID: "retry-1", Reason: "the target only moved", AdditionalRounds: 0}, now); err != nil {
		t.Fatal(err)
	}
	n, e, err := AdvanceFactory(i, obs, now)
	if err != nil || e == nil || e.Kind != "set_ready" {
		t.Fatalf("after a zero-round retry derived %+v, %v; want set_ready", e, err)
	}
	if n.Decision != nil || len(n.Rounds) != 1 {
		t.Fatalf("decision %+v, rounds %d; the retry looped or opened a round", n.Decision, len(n.Rounds))
	}
}

func TestFactoryReadyStillConflictsOnARevisionChangedAfterReview(t *testing.T) {
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	for name, mutate := range map[string]func(*FactoryObservation){
		"head changed":         func(o *FactoryObservation) { o.PR.HeadSHA = "pushed-after-review" },
		"retargeted":           func(o *FactoryObservation) { o.PR.BaseRef = "release" },
		"another pull request": func(o *FactoryObservation) { o.PR.Number = 311 },
	} {
		t.Run(name, func(t *testing.T) {
			i, obs := movedTargetItem()
			pr := *obs.PR
			obs.PR = &pr
			mutate(&obs)
			if factoryReadyEvidence(i, obs) {
				t.Fatal("changed pull request counted as ready evidence")
			}
			// Derive the ready step itself: the earlier observation checks
			// would otherwise answer first with their own conflict.
			i.Stage = ""
			n, e, err := AdvanceFactory(i, obs, now)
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

func TestFactoryReadyRefusesABaseTheJournalNeverRecorded(t *testing.T) {
	i, obs := movedTargetItem()
	pr := *obs.PR
	pr.BaseSHA = "somebody-elses-tip"
	obs.PR = &pr
	if factoryReadyEvidence(i, obs) {
		t.Fatal("a base the journal never recorded for the pull request counted as ready evidence")
	}
	// The round's own base is not a pass either once the pull request records another.
	pr.BaseSHA = "seed-tip"
	if factoryReadyEvidence(i, obs) {
		t.Fatal("the seed commit was accepted although the pull request recorded another base")
	}
}
