package bridge

import (
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

func moveReviewedRound(i *FactoryItem, head string, unchanged bool, at time.Time) {
	r := i.Rounds[len(i.Rounds)-1]
	out := FactoryOutcome{HeadSHA: head, BaseSHA: r.BaseSHA, TreeSHA: "tree-" + head}
	if unchanged {
		out.Report = &FactoryReport{HeadSHA: r.HeadSHA}
	}
	factoryRoundHeadsMoved(i, out, at, "move-"+head, "head moved")
}

func TestReviewSurvivesTwoUnchangedMoves(t *testing.T) {
	i, at := parkedDeliveryItem(60)
	reviewParked(t, &i, at)
	original := i.Rounds[0].HeadSHA
	moveReviewedRound(&i, "head-two", true, at)
	moveReviewedRound(&i, "head-three", true, at)
	r := i.Rounds[0]
	if !factoryRoundReviewed(i, r) || r.CarriedReviewFrom != original {
		t.Fatalf("carried from %q, want a review from %q that still counts", r.CarriedReviewFrom, original)
	}
}

func TestReviewIsLostWhenOneMoveChangedThePatches(t *testing.T) {
	i, at := parkedDeliveryItem(60)
	reviewParked(t, &i, at)
	moveReviewedRound(&i, "head-two", false, at)
	moveReviewedRound(&i, "head-three", true, at)
	if factoryRoundReviewCovers(i, i.Rounds[0]) {
		t.Fatal("a later unchanged move revived a review of different patches")
	}
}

func TestAcceptanceSurvivesTwoUnchangedMoves(t *testing.T) {
	i, at := parkedDeliveryItem(60)
	reviewParked(t, &i, at)
	moveReviewedRound(&i, "head-two", true, at)
	r := &i.Rounds[0]
	r.Review.Findings = []ReviewFinding{{Severity: "should-fix", Title: "Handle the empty input"}}
	r.Acceptance = &contract.FactoryAcceptance{DecisionID: "accept", HeadSHA: r.HeadSHA, Findings: r.Review.Findings}
	if !factoryRoundAcceptanceApplies(i, *r) {
		t.Fatal("acceptance fixture does not apply before move")
	}
	moveReviewedRound(&i, "head-three", true, at)
	if !factoryRoundAcceptanceApplies(i, *r) {
		t.Fatal("acceptance did not survive the move")
	}
}

func parkedCarriedFault(t *testing.T) (FactoryItem, time.Time) {
	i, at := parkedDeliveryItem(60)
	park := i.Effects[len(i.Effects)-1]
	reviewParked(t, &i, at)
	i.Rounds[0].Review.Findings = []ReviewFinding{{Severity: "should-fix", Title: "Handle the empty input"}}
	moveReviewedRound(&i, "head-two", true, at)
	park.ID = "park-after-move"
	i.Effects = append(i.Effects, park)
	return i, at
}

func TestCarriedReviewWithFaultsGoesToTheImplementer(t *testing.T) {
	for _, state := range []string{"passed", "failed"} {
		t.Run(state, func(t *testing.T) {
			i, at := parkedCarriedFault(t)
			_, e, err := AdvanceFactory(i, ciObservation(i, state), at.Add(time.Minute))
			if err != nil || e == nil || e.Kind != "resume" || e.WorkerRole != "implementer" {
				t.Fatalf("effect=%+v err=%v, want implementer resume", e, err)
			}
		})
	}
}

func TestCarriedReviewWithFaultsWaitsForChecks(t *testing.T) {
	i, at := parkedCarriedFault(t)
	got, e, err := AdvanceFactory(i, waitingObservation(i, "clean", ""), at.Add(time.Minute))
	if err != nil || e != nil || got.State != "checking" {
		t.Fatalf("effect=%+v state=%s err=%v, want to wait in checking", e, got.State, err)
	}
}
