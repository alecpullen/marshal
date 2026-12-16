package bridge

import (
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// conflictRound is one round of a conflict repair under an approval: the round
// the implementer is sent to merge the target branch. usedConflictRounds builds
// the journal that says how many merges an approval has already used.
func conflictRounds(used int) []FactoryRound {
	rounds := make([]FactoryRound, 0, used)
	for n := 1; n <= used; n++ {
		rounds = append(rounds, FactoryRound{
			Number:           n,
			ApprovalRevision: 1,
			BaseSHA:          "target",
			HeadSHA:          "head",
			TreeSHA:          "tree",
			Causes:           []string{contract.FactoryRoundCauseConflict},
		})
	}
	return rounds
}

// TestFactoryConflictCapStopsPastSixAndAGrantContinues proves design D3's cap:
// conflict merges have their own limit per approval, six by default. A
// conflict past that stops the item with a decision saying how many merges the
// approval has used, and a grant for merges continues it — and the grant adds
// to the merge cap, not to the repair allowance.
func TestFactoryConflictCapStopsPastSixAndAGrantContinues(t *testing.T) {
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	i, _ := parkedDeliveryItem(60)
	i.Rounds = conflictRounds(6)
	i.PRs[0].HeadSHA = "head"
	obs := waitingObservation(i, "conflicting", "target")

	got, e, err := AdvanceFactory(i, obs, now)
	if err != nil {
		t.Fatal(err)
	}
	if e != nil {
		t.Fatalf("past the merge cap an implementer was still resumed: %+v", e)
	}
	if got.Decision == nil || got.Decision.Kind != "merge_cap" {
		t.Fatalf("decision = %+v, want merge_cap", got.Decision)
	}
	if !strings.Contains(got.Decision.Reason, "6") || !strings.Contains(got.Decision.Reason, "merge") {
		t.Fatalf("the decision does not say how many merges the approval used: %q", got.Decision.Reason)
	}

	// A retry that grants no merges is refused: the merge cap is what is spent.
	before := len(got.Grants)
	bare := FactoryCommand{RequestID: "retry-0", Kind: "retry", DecisionID: got.Decision.ID, Reason: "retry"}
	if err := factoryApplyCommand(&got, bare, now); err == nil {
		t.Fatal("a retry with no merge grant was admitted past the merge cap")
	}
	if got.Decision == nil || len(got.Grants) != before {
		t.Fatalf("the refused retry moved the item: decision=%+v grants=%+v", got.Decision, got.Grants)
	}

	// A grant for merges continues it, and is recorded as merges rather than
	// rounds: the repair allowance is untouched.
	allowanceBefore := factoryAllowance(got)
	grant := FactoryCommand{RequestID: "retry-1", Kind: "retry", DecisionID: got.Decision.ID, Reason: "main moved faster than the work", AdditionalMerges: 1}
	if err := factoryApplyCommand(&got, grant, now); err != nil {
		t.Fatalf("a merge grant was refused: %v", err)
	}
	if got.Decision != nil {
		t.Fatalf("the grant left the decision standing: %+v", got.Decision)
	}
	last := got.Grants[len(got.Grants)-1]
	if last.AdditionalMerges != 1 || last.AdditionalRounds != 0 {
		t.Fatalf("grant = %+v, want one merge and no repair rounds", last)
	}
	if got := factoryAllowance(got); got != allowanceBefore {
		t.Fatalf("allowance = %d, want the %d rounds the approval already granted", got, allowanceBefore)
	}

	resumed, e, err := AdvanceFactory(got, obs, now)
	if err != nil || e == nil || e.Kind != "resume" || e.ExpectedBase != "target" {
		t.Fatalf("after the merge grant derived %+v (decision %+v) err=%v, want the conflict resume on target", e, resumed.Decision, err)
	}
}

// TestFactoryConflictCapCanBeSetOnTheApprovalAndFactory proves the cap is a
// setting beside maxRounds: an approval can lower it, and a factory create
// keeps the value it states (defaulting to six).
func TestFactoryConflictCapCanBeSetOnTheApprovalAndFactory(t *testing.T) {
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)

	t.Run("approval lowers the cap", func(t *testing.T) {
		i, _ := parkedDeliveryItem(60)
		i.Approvals[0].Config.MaxMerges = 2
		i.Rounds = conflictRounds(2)
		i.PRs[0].HeadSHA = "head"
		got, e, err := AdvanceFactory(i, waitingObservation(i, "conflicting", "target"), now)
		if err != nil {
			t.Fatal(err)
		}
		if e != nil || got.Decision == nil || got.Decision.Kind != "merge_cap" {
			t.Fatalf("with a cap of 2 and two merges used: effect=%+v decision=%+v, want merge_cap", e, got.Decision)
		}
		if !strings.Contains(got.Decision.Reason, "2") {
			t.Fatalf("the decision does not name the cap of 2: %q", got.Decision.Reason)
		}
	})

	t.Run("a cap of three admits two used merges", func(t *testing.T) {
		i, _ := parkedDeliveryItem(60)
		i.Approvals[0].Config.MaxMerges = 3
		i.Rounds = conflictRounds(2)
		i.PRs[0].HeadSHA = "head"
		got, e, err := AdvanceFactory(i, waitingObservation(i, "conflicting", "target"), now)
		if err != nil {
			t.Fatal(err)
		}
		if e == nil || e.Kind != "resume" || got.Decision != nil {
			t.Fatalf("with a cap of 3 and two merges used: effect=%+v decision=%+v, want the resume", e, got.Decision)
		}
	})

	t.Run("factory create keeps its cap and defaults to six", func(t *testing.T) {
		req := factoryReq()
		req.Config.MaxMerges = 2
		if err := factoryNormalize(&req); err != nil {
			t.Fatal(err)
		}
		if req.Config.MaxMerges != 2 {
			t.Fatalf("maxMerges = %d, want the two the factory stated", req.Config.MaxMerges)
		}
		unset := factoryReq()
		if err := factoryNormalize(&unset); err != nil {
			t.Fatal(err)
		}
		if unset.Config.MaxMerges != 6 {
			t.Fatalf("maxMerges = %d, want the built-in six", unset.Config.MaxMerges)
		}
		negative := factoryReq()
		negative.Config.MaxMerges = -1
		if err := factoryNormalize(&negative); err == nil {
			t.Fatal("a negative maxMerges was admitted")
		}
	})
}
