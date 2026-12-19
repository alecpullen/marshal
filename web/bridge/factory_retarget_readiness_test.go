package bridge

import (
	"testing"
	"time"
)

// TestFactoryRetryOfReadinessRevokedOnTheRetargetDraftDerivesTheStep is
// factory-polish R1 for the retarget draft: a ready pull request whose stack
// base branch a need moved was returned to draft to be retargeted, and that
// draft journals the readiness evidence marker. Completing it raises
// readiness_revoked, and the person's retry re-reads the round's CI and derives
// the step the evidence now supports, rather than a decisionless needs_input no
// action admits.
func TestFactoryRetryOfReadinessRevokedOnTheRetargetDraftDerivesTheStep(t *testing.T) {
	i, published := readyDeliveryItem(5)
	now := published.Add(3 * time.Hour)
	needBranch := "marshal/factory/need-1"
	i.Needs = []string{"need-1"}
	i.Stack = &FactoryStack{
		BaseBranch: needBranch, Kind: factoryStackNeed, State: factoryStackStacked,
		Needs: []FactoryStackNeed{{ItemID: "need-1", HeadSHA: "need-head"}},
	}
	i.PRs[0].BaseRef = needBranch
	need := FactoryItem{
		ID: "need-1", State: "closed", Branch: needBranch,
		PRs: []FactoryPR{{Number: 9, HeadRef: needBranch, BaseRef: "main", HeadSHA: "need-head", State: "merged"}},
	}
	view := needView(need)
	obs := readyConflictObservation(i, "clean", "target")

	got, e, err := advanceFactory(view, i, obs, now)
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "set_draft" {
		t.Fatalf("the ready item whose need moved derived %+v (decision %+v) state %s, want the retarget draft", e, got.Decision, got.State)
	}
	if !factoryDraftForReadyEvidence(got, e.ID) {
		t.Fatalf("history %+v, want the draft marked as the changed evidence's", got.History)
	}

	draft := got.PRs[0]
	draft.Draft = true
	done, err := CompleteFactoryEffect(got, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true, PR: &draft}, now)
	if err != nil {
		t.Fatal(err)
	}
	if done.Decision == nil || done.Decision.Kind != "readiness_revoked" {
		t.Fatalf("decision = %+v, want readiness_revoked", done.Decision)
	}

	if err := factoryApplyCommand(&done, FactoryCommand{
		RequestID: "retry-1", Kind: "retry", DecisionID: done.Decision.ID, AdditionalRounds: 1, Reason: "retry",
	}, now); err != nil {
		t.Fatal(err)
	}
	if done.Decision != nil {
		t.Fatalf("retry left decision %+v", done.Decision)
	}

	// The retry reads no pull request: nothing restacks, so the draft the
	// retarget derived is the completed effect the step is derived from again.
	// The derived branch re-reads the round's CI; the ready step then waits
	// in checking for the pull request it has none of, with no decision to
	// answer — never the decisionless needs_input no action admits.
	retryObs := obs
	retryObs.PR = nil
	after, e, err := advanceFactory(view, done, retryObs, now)
	if err != nil {
		t.Fatal(err)
	}
	if after.Decision != nil {
		t.Fatalf("the retried item raised %+v, want the step its evidence supports", after.Decision)
	}
	if after.State == "needs_input" {
		t.Fatalf("the retried item fell to needs_input with decision %+v", after.Decision)
	}
	if after.State != "checking" || e != nil {
		t.Fatalf("effect = %+v state %q history %+v rounds %+v, want checking with no decision while the pull request is unread", e, after.State, after.History, after.Rounds)
	}
}
