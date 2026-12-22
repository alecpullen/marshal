package bridge

import (
	"fmt"
	"testing"

	"marshal/web/bridge/contract"
)

// TestFactoryNotConvergingDistinctFindingsDoNotStop: three reviews whose
// counts are 1, 1, 1 but whose findings are all different do not stop the
// item as not_converging. Counts alone are no longer the rule: the newest
// review's findings must repeat the earlier ones in the window.
func TestFactoryNotConvergingDistinctFindingsDoNotStop(t *testing.T) {
	rounds := convergenceRounds(1, 1, 1)
	for n := range rounds {
		rounds[n].Review.Findings = []ReviewFinding{{
			Title:    fmt.Sprintf("defect %d in module %d", n+1, n+1),
			Severity: "should-fix",
			Path:     fmt.Sprintf("web/module%d/file%d.go", n+1, n+1),
		}}
	}
	rounds = convergenceAnswers(rounds)
	i := convergenceItem(rounds...)
	reviews := factoryApprovalReviews(i)
	if len(reviews) != 3 {
		t.Fatalf("reviews = %d, want 3", len(reviews))
	}
	if factoryReviewsNotConverging(reviews) {
		t.Fatal("three distinct findings stopped as not_converging")
	}
	got, e, err := AdvanceFactory(i, FactoryObservation{}, factoryConvergenceNow)
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil {
		t.Fatalf("distinct findings raised a decision: %+v", got.Decision)
	}
	if e == nil || e.Kind != "implement" {
		t.Fatalf("distinct findings derived %+v, want implement", e)
	}
}

// TestFactoryNotConvergingIgnoresDescriptionOnlyReviewAfterConflictMerge:
// a review that follows a conflict-merge round and whose findings concern only
// the pull request description does not count toward the convergence window.
// Two such reviews and one real finding leave fewer than three in the window,
// so the item does not stop.
func TestFactoryNotConvergingIgnoresDescriptionOnlyReviewAfterConflictMerge(t *testing.T) {
	rounds := convergenceRounds(1, 1, 1)
	for n := 0; n < 2; n++ {
		rounds[n].Causes = []string{contract.FactoryRoundCauseConflict}
		rounds[n].Review.Findings = []ReviewFinding{{
			Title:    "description",
			Severity: "should-fix",
			Body:     "the description is stale after the conflict merge",
		}}
	}
	rounds[2].Review.Findings = []ReviewFinding{{
		Title:    "the parser drops a token",
		Severity: "blocking",
		Path:     "web/parser/token.go",
	}}
	rounds = convergenceAnswers(rounds)
	i := convergenceItem(rounds...)
	reviews := factoryApprovalReviews(i)
	if len(reviews) != 1 {
		t.Fatalf("reviews = %d, want only the code finding counted", len(reviews))
	}
	if factoryReviewsNotConverging(reviews) {
		t.Fatal("description-only reviews after conflict merges stopped as not_converging")
	}
	got, e, err := AdvanceFactory(i, FactoryObservation{}, factoryConvergenceNow)
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil {
		t.Fatalf("description-only reviews raised a decision: %+v", got.Decision)
	}
	if e == nil || e.Kind != "implement" {
		t.Fatalf("description-only reviews derived %+v, want implement", e)
	}
}
