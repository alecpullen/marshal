package bridge

import (
	"strings"
	"testing"
	"time"
)

// forgeRetargetedItem is a delivery pull request the forge moved onto the item's
// target branch by itself: the need the item was stacked on merged, the branch the
// pull request was opened on was deleted with that merge, and the forge retargeted
// it onto the branch that branch merged into (design D2).
func forgeRetargetedItem(t *testing.T) (FactoryItem, FactoryItem, time.Time) {
	t.Helper()
	i, published := parkedDeliveryItem(60)
	needBranch := "marshal/factory/need-1"
	i.Needs = []string{"need-1"}
	i.Stack = &FactoryStack{
		BaseBranch: needBranch, Kind: factoryStackNeed, State: factoryStackStacked,
		Needs: []FactoryStackNeed{{ItemID: "need-1", HeadSHA: "need-head"}},
	}
	i.PRs[len(i.PRs)-1].BaseRef = needBranch
	need := FactoryItem{
		ID: "need-1", State: "closed", Branch: needBranch, Approvals: i.Approvals,
		PRs: []FactoryPR{{Number: 9, HeadRef: needBranch, BaseRef: "main", HeadSHA: "need-head", State: "merged"}},
	}
	return i, need, published.Add(2 * time.Hour)
}

// needView answers the journal's view of the item's needs.
func needView(need FactoryItem) factoryItemView {
	return func(id string) (FactoryItem, bool) {
		if id == need.ID {
			return need, true
		}
		return FactoryItem{}, false
	}
}

// retargetedObservation is what the factory reads of a pull request the forge moved
// onto the target: it merges into the target branch now, on exactly the head the
// journal recorded.
func retargetedObservation(i FactoryItem, target string) FactoryObservation {
	pr := i.PRs[len(i.PRs)-1]
	pr.BaseRef = "main"
	pr.BaseSHA = target
	pr.Mergeable = "clean"
	r := i.Rounds[len(i.Rounds)-1]
	return FactoryObservation{
		RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true,
		HeadSHA: r.HeadSHA, RemoteHead: r.HeadSHA, BaseSHA: i.BaseSHA, TargetHead: target,
		PR: &pr, CI: passedCI(r.HeadSHA),
	}
}

// TestFactoryForgeRetargetOntoTargetIsAccepted is the retarget the factory's own
// pass would make, made by the forge instead: the need merged, its branch was
// deleted, and the pull request now merges into the target. It is recorded where
// the controller records its own retarget (pr_retargeted), the item continues on
// the target, and no conflict is raised.
func TestFactoryForgeRetargetOntoTargetIsAccepted(t *testing.T) {
	i, need, now := forgeRetargetedItem(t)
	view := needView(need)

	got, e, err := advanceFactory(view, i, retargetedObservation(i, "target-tip"), now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil {
		t.Fatalf("a retarget onto the item's target raised %+v", got.Decision)
	}
	if e != nil {
		t.Fatalf("the pass that recorded the retarget derived %+v", e)
	}
	if got.Stack == nil || got.Stack.BaseBranch != "main" || got.Stack.Kind != factoryStackTarget {
		t.Fatalf("the stack after the retarget is %+v, want the target branch", got.Stack)
	}
	if got.Stack.State != factoryStackRestacking {
		t.Fatalf("stack state %q, want the restack the retarget owes", got.Stack.State)
	}
	if ref := got.PRs[len(got.PRs)-1].BaseRef; ref != "main" {
		t.Fatalf("the pull request's base is recorded as %q, want main", ref)
	}
	ev := lastEvent(got, "pr_retargeted")
	if !strings.Contains(ev.Message, "marshal/factory/need-1") || !strings.Contains(ev.Message, "main") {
		t.Fatalf("the retarget journalled %+v, want the two branches", ev)
	}

	// The item continues on the target: the restack onto that branch's head is the
	// next boundary's step. The fixture's implementer is parked, so the resume that
	// reopens it comes first, exactly as it does before any restack.
	restack, next, err := advanceFactory(view, got, retargetedObservation(got, "target-tip"), now)
	if err != nil {
		t.Fatal(err)
	}
	if restack.Decision != nil {
		t.Fatalf("the item stopped after the retarget: %+v", restack.Decision)
	}
	if next == nil || (next.Kind != "resume" && next.Kind != "restack") {
		t.Fatalf("the item did not continue towards the restack: effect=%+v state=%s", next, restack.State)
	}
}

// TestFactoryForgeRetargetElsewhereIsNotAccepted keeps the acceptance to the one
// move the factory's own pass would make: a pull request the forge pointed at some
// other branch is not the item's, and nothing is recorded for it.
func TestFactoryForgeRetargetElsewhereIsNotAccepted(t *testing.T) {
	i, need, now := forgeRetargetedItem(t)
	obs := retargetedObservation(i, "target-tip")
	obs.PR.BaseRef = "somebody-elses-branch"

	got, _, err := advanceFactory(needView(need), i, obs, now)
	if err != nil {
		t.Fatal(err)
	}
	if factoryHistoryHas(got, "pr_retargeted") {
		t.Fatalf("history %+v, want no retarget recorded", got.History)
	}
	if got.Stack.BaseBranch != "marshal/factory/need-1" || got.Stack.State != factoryStackStacked {
		t.Fatalf("a refused retarget moved the stack to %+v", got.Stack)
	}
	if ref := got.PRs[len(got.PRs)-1].BaseRef; ref != "marshal/factory/need-1" {
		t.Fatalf("a refused retarget moved the pull request's base to %q", ref)
	}
}
