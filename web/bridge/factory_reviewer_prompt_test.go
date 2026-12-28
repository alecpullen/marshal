package bridge

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// TestFactoryReviewPromptGrantsChecksButNotEdits pins what a reviewer is told
// about running commands under its verify grant (design D3): it may run a
// check, it may not change the code, the required checks run the full suites
// separately so its own are targeted, and a visible change is rendered. The
// read-only ask-mode sentence it replaces is gone.
func TestFactoryReviewPromptGrantsChecksButNotEdits(t *testing.T) {
	i := loopItem()
	review, err := BuildFactoryPrompt(i, *factoryNext(&i, "review", "reviewer", 1, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"You may run commands to check a claim, but you cannot change the code.",
		"Your session holds the verify grant, so tests, builds and scripts run directly in Ask mode.",
		"Do not request Act: it is always refused.",
		"The required checks run the full suites on this head separately, so run targeted checks",
		"scripts/ui-shots.sh",
		"image.view",
	} {
		if !strings.Contains(review, want) {
			t.Fatalf("reviewer prompt does not say %q: %s", want, review)
		}
	}
	if strings.Contains(review, "Use ask mode; do not edit files") {
		t.Fatalf("reviewer prompt still says it may not run anything: %s", review)
	}
	// The guidance is the reviewer's: an implementer runs in Act and is told
	// nothing about a verify grant.
	implement, err := BuildFactoryPrompt(i, *factoryNext(&i, "implement", "implementer", 1, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	// The implementer has its own visual rule (screens looked at, L1); what it
	// must not carry is the reviewer's.
	for _, unwanted := range []string{"cannot change the code", factoryReviewerVisualPrompt} {
		if strings.Contains(implement, unwanted) {
			t.Fatalf("implementer prompt carries the reviewer's guidance %q: %s", unwanted, implement)
		}
	}
}

// TestFactoryReviewPromptIsTheFactoryReviewProcedure: the repository's review
// procedure is for a review a person asks for, so a reviewer that loads it anyway
// is told in one sentence which of the two wins (design D6).
func TestFactoryReviewPromptIsTheFactoryReviewProcedure(t *testing.T) {
	i := loopItem()
	review, err := BuildFactoryPrompt(i, *factoryNext(&i, "review", "reviewer", 1, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	const want = "This is a factory review: the repository's review procedure is for a review a person asks for, and where the two differ this prompt wins."
	if got := strings.Count(review, want); got != 1 {
		t.Fatalf("the reviewer prompt carries the scope sentence %d times, want 1: %s", got, review)
	}
	// It is the reviewer's sentence: an implementer reviews nothing.
	implement, err := BuildFactoryPrompt(i, *factoryNext(&i, "implement", "implementer", 1, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(implement, want) {
		t.Fatalf("the implementer prompt carries the reviewer's scope sentence: %s", implement)
	}
}

// TestFactoryReviewPromptNamesTheFactorysOwnFiles pins S1 to S3: a first
// review is told the factory's own folder is in the diff, with the item's own
// path, and how to treat it.
func TestFactoryReviewPromptNamesTheFactorysOwnFiles(t *testing.T) {
	i := loopItem()
	review, err := BuildFactoryPrompt(i, *factoryNext(&i, "review", "reviewer", 1, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	want := factoryReviewerSeedFilesPrompt(i.ID)
	if got := strings.Count(review, want); got != 1 {
		t.Fatalf("the reviewer prompt carries the seed-files paragraph %d times, want 1:\n%s", got, review)
	}
	if !strings.Contains(review, "docs/marshal-factory/"+i.ID+"/") {
		t.Fatalf("the reviewer prompt does not name the item's own folder:\n%s", review)
	}
}

// TestFactoryRepairReviewPromptNamesTheFactorysOwnFiles: a repair review is
// told the same thing as a first review (S4).
func TestFactoryRepairReviewPromptNamesTheFactorysOwnFiles(t *testing.T) {
	i := loopItem()
	i.Rounds = []FactoryRound{
		{Number: 1, ApprovalRevision: 1, HeadSHA: "head-1", Review: &FactoryReport{Outcome: "complete", BaseSHA: "base", HeadSHA: "head-1", InputsAccessible: true, Findings: []ReviewFinding{
			{Severity: "should-fix", Title: "a defect", Path: "web/bridge/factory_gate.go", Line: 40},
		}}},
		{Number: 2, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-2"},
	}
	prompt, err := BuildFactoryPrompt(i, *factoryNext(&i, "review", "reviewer", 2, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, "Repair review:") {
		t.Fatalf("the fixture did not build a repair review:\n%s", prompt)
	}
	want := factoryReviewerSeedFilesPrompt(i.ID)
	if got := strings.Count(prompt, want); got != 1 {
		t.Fatalf("the repair review prompt carries the seed-files paragraph %d times, want 1:\n%s", got, prompt)
	}
}

// TestExternalReviewPromptNamesTheFactorysOwnFiles: a reviewer on an external
// agent is told too (S4).
func TestExternalReviewPromptNamesTheFactorysOwnFiles(t *testing.T) {
	i := factoryReviewPromptItem()
	i.Approvals[0].Config.ReviewerRouting = json.RawMessage(`{"agent":"claude","options":{"model":"opus"}}`)
	prompt, err := BuildFactoryPrompt(i, *factoryNext(&i, "review", "reviewer", 1, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	want := factoryReviewerSeedFilesPrompt(i.ID)
	if got := strings.Count(prompt, want); got != 1 {
		t.Fatalf("the external reviewer prompt carries the seed-files paragraph %d times, want 1:\n%s", got, prompt)
	}
}

// TestFactoryBuilderPromptLeavesTheFactorysOwnFilesUnsaid: builders' prompts
// are unchanged (S5).
func TestFactoryBuilderPromptLeavesTheFactorysOwnFilesUnsaid(t *testing.T) {
	i := factoryReviewPromptItem()
	for _, tc := range []struct{ name, kind, role string }{
		{"implement", "implement", "implementer"},
		{"describe", "describe", "describe"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prompt, err := BuildFactoryPrompt(i, *factoryNext(&i, tc.kind, tc.role, 1, time.Now()))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(prompt, factoryReviewerSeedFilesPrompt(i.ID)) || strings.Contains(prompt, "The factory's own first commit on this branch added") {
				t.Fatalf("the %s prompt carries the reviewer's seed-files paragraph:\n%s", tc.name, prompt)
			}
		})
	}
}

// TestFactoryReviewPromptCarriesNoCIState pins design C3: the reviewer starts
// on the pushed head while the checks are still running, so no check name,
// conclusion or log tail reaches its prompt.
func TestFactoryReviewPromptCarriesNoCIState(t *testing.T) {
	i := loopItem()
	i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, HeadSHA: "head-1", CI: &FactoryCI{
		HeadSHA:  "head-1",
		Complete: true,
		Checks: []FactoryCheck{{
			Key: FactoryCheckKey{Kind: "check_run", Name: "ci-unique-check-name"}, ID: "run-1",
			SHA: "head-1", Status: "completed", Conclusion: "ci-unique-conclusion", LogTail: "ci-unique-log-tail",
		}},
	}}}
	prompt, err := BuildFactoryPrompt(i, *factoryNext(&i, "review", "reviewer", 2, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	for _, unwanted := range []string{"ci-unique-check-name", "ci-unique-conclusion", "ci-unique-log-tail"} {
		if strings.Contains(prompt, unwanted) {
			t.Fatalf("reviewer prompt carries check state %q: %s", unwanted, prompt)
		}
	}
}

// TestFactoryReviewContinuationGrantsChecksButNotEdits: the second turn of the
// same review says the same thing, because it is a reviewer's turn too. The
// read-only sentence it used to carry is gone.
func TestFactoryReviewContinuationGrantsChecksButNotEdits(t *testing.T) {
	i := loopItem()
	e := factoryNext(&i, "review", "reviewer", 1, time.Now())
	delegated := FactoryDelegatedTurn{EffectID: e.ID, ContinuationID: "cont-1", WorkerID: "agent-1", SessionID: "sess-1", ChildIDs: []int64{1}, State: factoryDelegatedWaiting}
	prompt, err := BuildFactoryContinuationPrompt(i, *e, delegated, []FactoryChild{{ID: 1, SessionID: "sess-1", Status: "done", Terminal: true}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, "You may run commands to check a claim, but you cannot change the code.") {
		t.Fatalf("review continuation lost the verify guidance: %s", prompt)
	}
	if strings.Contains(prompt, "Use ask mode; do not edit files") {
		t.Fatalf("review continuation still says it may not run anything: %s", prompt)
	}
}

// TestFactoryReviewPromptRequiresLookingAtVisibleChanges pins that a reviewer
// is told to render and view a visible change, not merely that it may: a Studio
// screen once passed review that had never been rendered and was broken.
func TestFactoryReviewPromptRequiresLookingAtVisibleChanges(t *testing.T) {
	i := loopItem()
	review, err := BuildFactoryPrompt(i, *factoryNext(&i, "review", "reviewer", 1, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"reading the code is not a review of it. Render it and look before you report",
		"open every PNG it prints with image.view",
		"Render them in this checkout: pictures in another worker's folder cannot be opened.",
		"app/test/support/screens.dart",
		"Passing widget tests, goldens or analysis do not stand in for looking",
		"A child you delegate to cannot see images.",
	} {
		if got := strings.Count(review, want); got != 1 {
			t.Fatalf("reviewer prompt carries %q %d times, want 1: %s", want, got, review)
		}
	}
	implement, err := BuildFactoryPrompt(i, *factoryNext(&i, "implement", "implementer", 1, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(implement, "Render it and look before you report") {
		t.Fatalf("the implementer prompt carries the reviewer's visual rule: %s", implement)
	}
}
