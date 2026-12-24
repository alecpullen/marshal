package bridge

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

func TestFactoryPlanStepsReadsNumbersTitlesAndFiles(t *testing.T) {
	plan := strings.Join([]string{
		"# Plan",
		"**Goal.** Do the thing.",
		"",
		"## Task 1: Answering",
		"**Files.** `web/bridge/a.go` and `internal/x/y.go`",
		"Also `docs/readme.md`.",
		"",
		"## Task 2 — Second step",
		"**Files:** `pkg/z.go`",
		"",
		"```",
		"## Task 9: Not a step",
		"```",
		"",
		"## Task 3",
		"- **Files** `cmd/main.go`",
	}, "\n")
	got := factoryPlanSteps(plan)
	if len(got) != 3 {
		t.Fatalf("steps = %+v, want 3", got)
	}
	if got[0].Number != 1 || got[0].Title != "Answering" || !reflect.DeepEqual(got[0].Files, []string{"web/bridge/a.go", "internal/x/y.go", "docs/readme.md"}) {
		t.Fatalf("step 1 = %+v", got[0])
	}
	if got[1].Number != 2 || got[1].Title != "Second step" {
		t.Fatalf("step 2 = %+v", got[1])
	}
	if got[2].Number != 3 || got[2].Title != "Task 3" || !reflect.DeepEqual(got[2].Files, []string{"cmd/main.go"}) {
		t.Fatalf("step 3 = %+v", got[2])
	}
}

func TestFactoryStepNumbersReadsTheTrailerAndTheOldSubject(t *testing.T) {
	cases := []struct {
		name, message string
		want          []int
	}{
		{"trailer", "Finish the work\n\nPlan-step: 3", []int{3}},
		{"two trailers", "Two steps\n\nPlan-step: 2\nPlan-step: 4", []int{2, 4}},
		{"older subject", "plan 22: task 5 — wire the delta", []int{5}},
		{"mentions only", "fix the typo in task 4 notes", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := factoryStepNumbers(tc.message); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("numbers = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestReadFactoryStepWorkKeepsEachStepsFirstCommit(t *testing.T) {
	g := testGitRunner(t)
	dir := t.TempDir()
	mustGit(t, dir, "init", "--initial-branch=main")
	mustGit(t, dir, "config", "user.email", "test@example.com")
	mustGit(t, dir, "config", "user.name", "Test")
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		mustGit(t, dir, "add", name)
	}
	write("base.txt", "base\n")
	mustGitAt(t, dir, "2026-01-01T10:00:00Z", "commit", "-m", "seed")
	out, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	base := strings.TrimSpace(string(out))

	write("a.txt", "a\n")
	mustGitAt(t, dir, "2026-01-01T11:00:00Z", "commit", "-m", "step one first\n\nPlan-step: 1")
	write("b.txt", "b\n")
	mustGitAt(t, dir, "2026-01-01T12:00:00Z", "commit", "-m", "step one second\n\nPlan-step: 1")
	write("c.txt", "c\n")
	mustGitAt(t, dir, "2026-01-01T13:00:00Z", "commit", "-m", "step two\n\nPlan-step: 2")
	write("d.txt", "d\n")
	mustGitAt(t, dir, "2026-01-01T14:00:00Z", "commit", "-m", "unnumbered work")
	if err := os.WriteFile(filepath.Join(dir, "e.txt"), []byte("e\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	work, err := g.readFactoryStepWork(context.Background(), dir, base, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(work.Commits) != 2 || work.Commits[0].Number != 1 || work.Commits[1].Number != 2 {
		t.Fatalf("commits = %+v", work.Commits)
	}
	if !work.Commits[0].At.Equal(time.Date(2026, 1, 1, 11, 0, 0, 0, time.UTC)) {
		t.Fatalf("step 1 at = %v", work.Commits[0].At)
	}
	if !containsString(work.Touched, "d.txt") || !containsString(work.Touched, "e.txt") {
		t.Fatalf("touched = %v", work.Touched)
	}
}

func TestImplementOutcomeKeepsStepCommitsOnTheRound(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	commits := []FactoryStepCommit{{Number: 1, At: now}}
	for _, outcome := range []string{"complete", "partial"} {
		t.Run(outcome, func(t *testing.T) {
			report := &FactoryReport{OperationID: "e1", Outcome: outcome, Summary: "did it"}
			if outcome == "complete" {
				report.Narration = &FactoryNarration{Issue: "i", Approach: "a"}
			} else {
				report.Remaining = []string{"rest"}
			}
			item := FactoryItem{
				ID: "item-1", State: "checking",
				Approvals: []FactoryApproval{{Revision: 1, Plan: "## Task 1: One", Spec: "spec"}},
				Rounds:    []FactoryRound{{Number: 1, ImplementEffectID: "e1", ApprovalRevision: 1, StartedAt: now}},
				Effects:   []FactoryEffect{{ID: "e1", Kind: "implement", Status: "dispatched", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, CreatedAt: now}},
			}
			got, err := CompleteFactoryEffect(item, "e1", FactoryOutcome{
				EffectID: "e1", Confirmed: true, Report: report,
				HeadSHA: "head", TreeSHA: "tree", BaseSHA: "base",
				StepCommits: commits,
			}, now)
			if err != nil {
				t.Fatal(err)
			}
			if len(got.Rounds) == 0 || !reflect.DeepEqual(got.Rounds[0].StepCommits, commits) {
				t.Fatalf("rounds = %+v", got.Rounds)
			}
		})
	}
}

func TestImplementerPromptAsksForPlanSteps(t *testing.T) {
	item := FactoryItem{
		ID: "item-1", Title: "title",
		Approvals: []FactoryApproval{{Revision: 1, Plan: "## Task 1: One\n**Files.** `a/b.go`", Spec: "spec"}},
	}
	implement, err := BuildFactoryPrompt(item, FactoryEffect{ID: "e1", Kind: "implement", Round: 1})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(implement, "Plan-step: N") || !strings.Contains(implement, "In plain words") {
		t.Fatalf("implementer prompt does not ask for steps: %s", implement)
	}
	review, err := BuildFactoryPrompt(item, FactoryEffect{ID: "e2", Kind: "review", Round: 1, ExpectedBase: "b", ExpectedHead: "h"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(review, "Plan-step: N") {
		t.Fatalf("reviewer prompt asks for plan steps: %s", review)
	}
}

func TestStepStatesFromCommitsAndReport(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	steps := []factoryPlanStep{{Number: 1, Title: "One"}, {Number: 2, Title: "Two"}}
	states := func(list []contract.FactoryOverviewStep) []string {
		var out []string
		for _, s := range list {
			out = append(out, s.State)
		}
		return out
	}
	cases := []struct {
		name string
		item FactoryItem
		live *factoryStepWork
		want []string
	}{
		{
			"rule 1 review passed",
			FactoryItem{Rounds: []FactoryRound{{Number: 1, Review: &FactoryReport{Outcome: "complete"}}}},
			nil,
			[]string{"done", "done"},
		},
		{
			"rule 1 ready",
			FactoryItem{State: "ready"},
			nil,
			[]string{"done", "done"},
		},
		{
			"rule 2 left",
			FactoryItem{Rounds: []FactoryRound{{Number: 1, Implementation: &FactoryReport{Outcome: "partial", Summary: "s", Steps: []FactoryStepReport{{Number: 2, State: "left"}}}}}},
			nil,
			[]string{"pending", "left"},
		},
		{
			"rule 3 report done",
			FactoryItem{Rounds: []FactoryRound{{Number: 1, Implementation: &FactoryReport{Outcome: "complete", Summary: "s", Steps: []FactoryStepReport{{Number: 1, State: "done"}}}}}},
			nil,
			[]string{"done", "unconfirmed"},
		},
		{
			"rule 3 commit",
			FactoryItem{Rounds: []FactoryRound{{Number: 1, StepCommits: []FactoryStepCommit{{Number: 1, At: now}}}}},
			nil,
			[]string{"done", "pending"},
		},
		{
			"rule 5 unconfirmed",
			FactoryItem{Rounds: []FactoryRound{{Number: 1, Implementation: &FactoryReport{Outcome: "complete", Summary: "s"}}}},
			nil,
			[]string{"unconfirmed", "unconfirmed"},
		},
		{
			"rule 6 pending",
			FactoryItem{},
			nil,
			[]string{"pending", "pending"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := factoryStepStates(tc.item, steps, tc.live)
			if !reflect.DeepEqual(states(got), tc.want) {
				t.Fatalf("states = %v, want %v", states(got), tc.want)
			}
		})
	}
	// Rule 4: the touching step is doing.
	live := &factoryStepWork{Touched: []string{"a.go"}}
	withFiles := []factoryPlanStep{{Number: 1, Title: "One", Files: []string{"a.go"}}, {Number: 2, Title: "Two", Files: []string{"b.go"}}}
	if got := states(factoryStepStates(FactoryItem{}, withFiles, live)); !reflect.DeepEqual(got, []string{"doing", "pending"}) {
		t.Fatalf("doing by touched = %v", got)
	}
}

func TestStepLeftThenCommittedInTheNextRoundIsDone(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	item := FactoryItem{Rounds: []FactoryRound{
		{Number: 1, StartedAt: t0, Implementation: &FactoryReport{Outcome: "partial", Summary: "s", Steps: []FactoryStepReport{{Number: 3, State: "left"}}}},
		{Number: 2, StartedAt: t0.Add(time.Hour), StepCommits: []FactoryStepCommit{{Number: 3, At: t0.Add(90 * time.Minute)}}},
	}}
	steps := []factoryPlanStep{{Number: 3, Title: "Three"}}
	got := factoryStepStates(item, steps, nil)
	if len(got) != 1 || got[0].State != "done" {
		t.Fatalf("states = %+v", got)
	}
}

func TestStepBeingDoneFollowsTouchedFiles(t *testing.T) {
	steps := []factoryPlanStep{
		{Number: 1, Title: "One", Files: []string{"a.go"}},
		{Number: 2, Title: "Two", Files: []string{"b.go", "shared.go"}},
		{Number: 3, Title: "Three", Files: []string{"shared.go"}},
	}
	got := factoryStepStates(FactoryItem{}, steps, &factoryStepWork{Touched: []string{"shared.go", "b.go"}})
	if got[1].State != "doing" {
		t.Fatalf("states = %+v, want step 2 doing", got)
	}
	got = factoryStepStates(FactoryItem{}, steps, &factoryStepWork{Touched: []string{"shared.go"}})
	if got[0].State != "doing" {
		t.Fatalf("states = %+v, want lowest not-done step doing", got)
	}
}

func TestStepSecondsStopAtARoundBoundary(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	item := FactoryItem{Rounds: []FactoryRound{
		{Number: 1, StartedAt: t0},
		{Number: 2, StartedAt: t0.Add(60 * time.Second)},
	}}
	steps := []factoryPlanStep{{Number: 1, Title: "One"}, {Number: 2, Title: "Two"}, {Number: 3, Title: "Three"}}
	live := &factoryStepWork{Commits: []FactoryStepCommit{
		{Number: 1, At: t0.Add(10 * time.Second)},
		{Number: 2, At: t0.Add(70 * time.Second)},
		{Number: 3, At: t0.Add(80 * time.Second)},
	}}
	got := factoryStepStates(item, steps, live)
	if got[0].Seconds != 10 {
		t.Fatalf("step 1 seconds = %d, want 10", got[0].Seconds)
	}
	if got[1].Seconds != 0 {
		t.Fatalf("step 2 seconds = %d, want 0 across the boundary", got[1].Seconds)
	}
	if got[2].Seconds != 10 {
		t.Fatalf("step 3 seconds = %d, want 10", got[2].Seconds)
	}
}

func TestReviewerIsAskedAboutUnconfirmedSteps(t *testing.T) {
	plan := "## Task 3: Answering\n## Task 4: One owner each\n"
	item := FactoryItem{
		ID: "item-1", Title: "title",
		Approvals: []FactoryApproval{{Revision: 1, Plan: plan, Spec: "spec"}},
		Rounds: []FactoryRound{{Number: 1, Implementation: &FactoryReport{
			Outcome: "complete", Summary: "s",
			Steps: []FactoryStepReport{{Number: 3, State: "left"}},
		}}},
	}
	got := factoryStepsReviewSection(item)
	if !strings.Contains(got, "Task 3: Answering (it says this is left)") || !strings.Contains(got, "Task 4: One owner each (its report does not say)") {
		t.Fatalf("section = %q", got)
	}
	confirmed := item
	confirmed.Rounds = []FactoryRound{{Number: 1, Implementation: &FactoryReport{
		Outcome: "complete", Summary: "s",
		Steps: []FactoryStepReport{{Number: 3, State: "done"}, {Number: 4, State: "done"}},
	}}}
	if got := factoryStepsReviewSection(confirmed); got != "" {
		t.Fatalf("confirmed plan section = %q, want empty", got)
	}
	prompt, err := BuildFactoryPrompt(confirmed, FactoryEffect{ID: "e2", Kind: "review", Round: 1, ExpectedBase: "b", ExpectedHead: "h"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(prompt, "did not confirm") {
		t.Fatalf("confirmed plan adds section: %s", prompt)
	}
}
