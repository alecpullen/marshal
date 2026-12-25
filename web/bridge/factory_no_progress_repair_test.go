package bridge

import (
	"strings"
	"testing"
	"time"
)

// TestFactoryNoProgressOnlyWhenPriorCalledForRepair guards against false
// no_progress decisions when the newest round was NOT a repair of the prior
// round (incident F39D55). A round can only be judged as a no-progress repair
// of the immediately preceding round when both belong to the same approval
// revision and the prior round itself had a blocking review or failed CI.
func TestFactoryNoProgressOnlyWhenPriorCalledForRepair(t *testing.T) {
	now := time.Date(2026, 12, 12, 2, 0, 0, 0, time.UTC)

	passedCI := func(head string) *FactoryCI {
		return &FactoryCI{
			HeadSHA:  head,
			Complete: true,
			Checks: []FactoryCheck{{
				Key:        FactoryCheckKey{Name: "test"},
				SHA:        head,
				Status:     "completed",
				Conclusion: "success",
			}},
		}
	}
	failedCI := func(head string) *FactoryCI {
		return &FactoryCI{
			HeadSHA:  head,
			Complete: true,
			Checks: []FactoryCheck{{
				Key:        FactoryCheckKey{Name: "test"},
				SHA:        head,
				Status:     "completed",
				Conclusion: "failure",
			}},
		}
	}
	shouldFixReview := func(head, title string) *FactoryReport {
		return &FactoryReport{
			Outcome:          "complete",
			InputsAccessible: true,
			BaseSHA:          "base",
			HeadSHA:          head,
			Findings:         []ReviewFinding{{Title: title, Severity: "should-fix"}},
		}
	}
	blockingReview := func(head, title string) *FactoryReport {
		return &FactoryReport{
			Outcome:          "complete",
			InputsAccessible: true,
			BaseSHA:          "base",
			HeadSHA:          head,
			Findings:         []ReviewFinding{{Title: title, Severity: "blocking"}},
		}
	}
	nitReview := func(head, title string) *FactoryReport {
		return &FactoryReport{
			Outcome:          "complete",
			InputsAccessible: true,
			BaseSHA:          "base",
			HeadSHA:          head,
			Findings:         []ReviewFinding{{Title: title, Severity: "nit"}},
		}
	}

	t.Run("prior CI passed and review nil derives implement", func(t *testing.T) {
		i := loopItem()
		i.State = "repairing"
		i.Effects = []FactoryEffect{{ID: "resume", Kind: "resume", Status: "completed", ApprovalRevision: 1}}
		i.Rounds = []FactoryRound{
			{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-1", TreeSHA: "same", CI: passedCI("head-1"), Review: nil},
			{Number: 2, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-2", TreeSHA: "same", CI: passedCI("head-2"), Review: shouldFixReview("head-2", "first finding")},
		}

		got, e, err := AdvanceFactory(i, FactoryObservation{}, now)
		if err != nil {
			t.Fatal(err)
		}
		if got.Decision != nil || e == nil || e.Kind != "implement" || e.Round != 3 {
			t.Fatalf("decision=%+v effect=%+v, want implement round 3 without no_progress", got.Decision, e)
		}
	})

	t.Run("prior round from earlier approval revision derives implement", func(t *testing.T) {
		i := loopItem()
		i.Approvals = append(i.Approvals, FactoryApproval{
			Revision:   2,
			Plan:       i.Draft.Plan,
			Spec:       i.Draft.Spec,
			PlanHash:   FactoryPlanHash(i.Draft.Plan, i.Draft.Spec),
			Config:     i.Draft.Config,
			ApprovedAt: now.Add(-time.Minute),
		})
		i.State = "repairing"
		i.Effects = []FactoryEffect{{ID: "resume", Kind: "resume", Status: "completed", ApprovalRevision: 2}}
		i.Rounds = []FactoryRound{
			{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-1", TreeSHA: "same", Review: blockingReview("head-1", "old approval finding")},
			{Number: 2, ApprovalRevision: 2, BaseSHA: "base", HeadSHA: "head-2", TreeSHA: "same", Review: shouldFixReview("head-2", "new approval finding")},
		}

		got, e, err := AdvanceFactory(i, FactoryObservation{}, now)
		if err != nil {
			t.Fatal(err)
		}
		if got.Decision != nil || e == nil || e.Kind != "implement" || e.Round != 3 {
			t.Fatalf("decision=%+v effect=%+v, want implement round 3 across approval revisions", got.Decision, e)
		}
	})

	t.Run("prior nit-only review with CI passed derives implement", func(t *testing.T) {
		i := loopItem()
		i.State = "repairing"
		i.Effects = []FactoryEffect{{ID: "resume", Kind: "resume", Status: "completed", ApprovalRevision: 1}}
		i.Rounds = []FactoryRound{
			{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-1", TreeSHA: "same", CI: passedCI("head-1"), Review: nitReview("head-1", "style nit")},
			{Number: 2, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-2", TreeSHA: "same", CI: passedCI("head-2"), Review: shouldFixReview("head-2", "first should-fix")},
		}

		got, e, err := AdvanceFactory(i, FactoryObservation{}, now)
		if err != nil {
			t.Fatal(err)
		}
		if got.Decision != nil || e == nil || e.Kind != "implement" || e.Round != 3 {
			t.Fatalf("decision=%+v effect=%+v, want implement round 3 after nit-only prior round", got.Decision, e)
		}
	})

	t.Run("prior blocking or should-fix review raises no_progress", func(t *testing.T) {
		for _, tc := range []struct {
			name        string
			priorReview *FactoryReport
			prevReview  *FactoryReport
		}{
			{
				name:        "should-fix to should-fix",
				priorReview: shouldFixReview("head-1", "fix error handling"),
				prevReview:  shouldFixReview("head-2", "still missing error handling"),
			},
			{
				name:        "blocking to blocking",
				priorReview: blockingReview("head-1", "broken API"),
				prevReview:  blockingReview("head-2", "still broken API"),
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				i := loopItem()
				i.State = "repairing"
				i.Effects = []FactoryEffect{{ID: "resume", Kind: "resume", Status: "completed", ApprovalRevision: 1}}
				i.Rounds = []FactoryRound{
					{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-1", TreeSHA: "same", Review: tc.priorReview},
					{Number: 2, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-2", TreeSHA: "same", Review: tc.prevReview},
				}

				got, e, err := AdvanceFactory(i, FactoryObservation{}, now)
				if err != nil {
					t.Fatal(err)
				}
				if e != nil || got.Decision == nil || got.Decision.Kind != "no_progress" {
					t.Fatalf("effect=%+v decision=%+v, want no_progress", e, got.Decision)
				}
			})
		}
	})

	t.Run("prior failed CI raises no_progress", func(t *testing.T) {
		i := loopItem()
		i.State = "repairing"
		i.Effects = []FactoryEffect{{ID: "resume", Kind: "resume", Status: "completed", ApprovalRevision: 1}}
		i.Rounds = []FactoryRound{
			{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-1", TreeSHA: "same", CI: failedCI("head-1"), Review: nil},
			{Number: 2, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-2", TreeSHA: "same", CI: passedCI("head-2"), Review: shouldFixReview("head-2", "still failing review")},
		}

		got, e, err := AdvanceFactory(i, FactoryObservation{}, now)
		if err != nil {
			t.Fatal(err)
		}
		if e != nil || got.Decision == nil || got.Decision.Kind != "no_progress" {
			t.Fatalf("effect=%+v decision=%+v, want no_progress after failed CI prior round", e, got.Decision)
		}
	})
}

// unchangedCIRepairItem is an item whose newest round is a repair of the round
// before it that left the tree unchanged while the same check still fails. Both
// rounds stand on the same head and tree, and round 2's review is a nit only.
func unchangedCIRepairItem(now time.Time) FactoryItem {
	failedCI := func(head, id, url string) *FactoryCI {
		return &FactoryCI{
			HeadSHA:  head,
			Complete: true,
			Checks: []FactoryCheck{{
				Key:        FactoryCheckKey{Kind: "check_run", Name: "test", AppID: 1},
				ID:         id,
				SHA:        head,
				Status:     "completed",
				Conclusion: "failure",
				URL:        url,
				LogTail:    "the suite failed",
			}},
		}
	}
	i := loopItem()
	i.State = "repairing"
	i.Effects = []FactoryEffect{{ID: "resume", Kind: "resume", Status: "completed", ApprovalRevision: 1}}
	i.Rounds = []FactoryRound{
		{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-1", TreeSHA: "same", CI: failedCI("head-1", "7", "https://ci.example/failed/7"), FinishedAt: now.Add(-time.Hour)},
		{
			Number: 2, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-1", TreeSHA: "same",
			CI: failedCI("head-1", "7", "https://ci.example/failed/7"),
			Review: &FactoryReport{Outcome: "complete", InputsAccessible: true, BaseSHA: "base", HeadSHA: "head-1",
				Findings: []ReviewFinding{{Title: "tidy", Severity: "nit"}}},
			FinishedAt: now.Add(-30 * time.Minute),
		},
	}
	return i
}

func TestFactoryUnchangedCIRepairStops(t *testing.T) {
	now := time.Date(2026, 12, 12, 2, 0, 0, 0, time.UTC)
	i := unchangedCIRepairItem(now)

	got, e, err := AdvanceFactory(i, FactoryObservation{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if e != nil || got.Decision == nil || got.Decision.Kind != "no_progress" {
		t.Fatalf("effect=%+v decision=%+v, want no_progress after an unchanged repair whose check still fails", e, got.Decision)
	}
	if !strings.Contains(got.Decision.Reason, "test") || !strings.Contains(got.Decision.Reason, "https://ci.example/failed/7") {
		t.Fatalf("the no_progress reason = %q, want the failed check's name and link", got.Decision.Reason)
	}
}

func TestFactoryUnchangedCIRepairRunsAfterAGrant(t *testing.T) {
	now := time.Date(2026, 12, 12, 2, 0, 0, 0, time.UTC)
	i := unchangedCIRepairItem(now)
	i.Grants = append(i.Grants, FactoryGrant{ID: "retry-1", AdditionalRounds: 2, At: now.Add(-10 * time.Minute)})

	got, e, err := AdvanceFactory(i, FactoryObservation{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil || e == nil || e.Kind != "implement" || e.Round != 3 {
		t.Fatalf("decision=%+v effect=%+v, want implement round 3 after a round-granting retry", got.Decision, e)
	}
}

func TestFactoryChangedCIRepairGoesOn(t *testing.T) {
	now := time.Date(2026, 12, 12, 2, 0, 0, 0, time.UTC)
	i := unchangedCIRepairItem(now)
	i.Rounds[1].TreeSHA = "different"

	got, e, err := AdvanceFactory(i, FactoryObservation{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil || e == nil || e.Kind != "implement" || e.Round != 3 {
		t.Fatalf("decision=%+v effect=%+v, want implement round 3 after a repair that changed the tree", got.Decision, e)
	}
}

func TestFactoryUnchangedStaleCIRepairGoesOn(t *testing.T) {
	now := time.Date(2026, 12, 12, 2, 0, 0, 0, time.UTC)
	i := unchangedCIRepairItem(now)
	i.Rounds[1].TargetHead = "main-now"
	i.Rounds[1].CI.Checks[0].RunBase = "old-main"

	if factoryNoProgressRepair(i) {
		t.Fatal("an unchanged repair whose failed check ran against an older target raised no_progress")
	}
	got, e, err := AdvanceFactory(i, FactoryObservation{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil && got.Decision.Kind == "no_progress" {
		t.Fatalf("decision=%+v, want no no_progress for a stale failed check", got.Decision)
	}
	if e == nil || e.Kind != "implement" || e.Round != 3 {
		t.Fatalf("effect=%+v decision=%+v, want implement round 3", e, got.Decision)
	}
}
