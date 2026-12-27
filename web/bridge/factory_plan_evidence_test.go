package bridge

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPlanCommandsReadsVerifyLines(t *testing.T) {
	plan := "# Plan\n\n## Task 1: one\n\n**Files:** `a.go`\n\n**Verify:** run `go test ./pkg` and `go test \"quoted arg\"`\n\n```\n**Verify:** `not a command`\n```\n\n## Task 2: two\n\n**Verify:** `go test ./pkg` and `go vet ./pkg`\n"
	commands, unrunnable := factoryPlanCommands(plan)
	if len(unrunnable) != 0 {
		t.Fatalf("unrunnable = %v, want none", unrunnable)
	}
	if len(commands) != 3 {
		t.Fatalf("commands = %v, want three distinct commands", commands)
	}
	if got := strings.Join(commands[0], "|"); got != "go|test|./pkg" {
		t.Fatalf("first command = %v", commands[0])
	}
	if got := strings.Join(commands[1], "|"); got != "go|test|quoted arg" {
		t.Fatalf("quoted command = %v, want the quoted word kept as one argument", commands[1])
	}
	if got := strings.Join(commands[2], "|"); got != "go|vet|./pkg" {
		t.Fatalf("third command = %v", commands[2])
	}
}

func TestPlanCommandsRefusesAShell(t *testing.T) {
	plan := "## Task 1: one\n\n**Verify:** `go test ./... && go vet ./...` and `go test $PKG` and `echo \"unclosed` and `go test ./...`\n"
	commands, unrunnable := factoryPlanCommands(plan)
	if len(commands) != 1 || strings.Join(commands[0], " ") != "go test ./..." {
		t.Fatalf("commands = %v, want only the runnable one", commands)
	}
	if len(unrunnable) != 3 {
		t.Fatalf("unrunnable = %v, want the three shell spans", unrunnable)
	}
}

func TestUnplannedPathsAllowsStepFilesAndTouches(t *testing.T) {
	plan := "## Task 1: one\n\n**Files:** `a/b.go:12`, `dir/`\n\n## Task 2: two\n\n**Files:** `c.go`\n"
	changed := []string{"a/b.go", "dir/one.md", "dir/sub/two.txt", "c.go", "declared.txt", "other.go"}
	got := factoryUnplannedPaths("item-1", plan, []string{"declared.txt"}, changed)
	if len(got) != 1 || got[0] != "other.go" {
		t.Fatalf("unplanned = %v, want only other.go", got)
	}
}

func TestUnplannedPathsAllowsTheItemsOwnFactoryFolder(t *testing.T) {
	// The seed commit writes the plan, spec and approved inputs into the
	// item's own folder on top of its base, so the diff the evidence reads
	// always names them; they are the item's own files, never unplanned.
	plan := "## Task 1: one\n\n**Files:** `a.go`\n"
	changed := []string{
		"a.go",
		"docs/marshal-factory/item-1/plan.md",
		"docs/marshal-factory/item-1/spec.md",
		"docs/marshal-factory/item-1/inputs/docs/design.md",
		"docs/marshal-factory/other-item/plan.md",
	}
	got := factoryUnplannedPaths("item-1", plan, nil, changed)
	if len(got) != 1 || got[0] != "docs/marshal-factory/other-item/plan.md" {
		t.Fatalf("unplanned = %v, want only the other item's file", got)
	}
}

func TestUnplannedPathsSkipsAnUnreadableEntry(t *testing.T) {
	// An entry the touch normaliser refuses must not be read as matching
	// everything: "../bad" is skipped, so every changed file is still judged.
	plan := "## Task 1: one\n\n**Files:** `../bad`, `ok.go`\n"
	got := factoryUnplannedPaths("item-1", plan, nil, []string{"ok.go", "other.go"})
	if len(got) != 1 || got[0] != "other.go" {
		t.Fatalf("unplanned = %v, want other.go unplanned", got)
	}
}

// runEvidencePublish drives one publish from a real checkout and answers the
// outcome, with the item's plan, its choice and its other checks set by the
// caller.
func runEvidencePublish(t *testing.T, plan string, choice bool, configure func(*FactoryItem), prepare func(work string)) (FactoryOutcome, string, FactoryItem, FactoryWorker) {
	t.Helper()
	fx, item, worker, work := prepushPublishFixture(t)
	item.Approvals[0].Plan = plan
	if choice {
		item.ReviewChoice = &FactoryReviewChoice{SkipIfClean: true, At: time.Now().UTC()}
	}
	if configure != nil {
		configure(&item)
	}
	if prepare != nil {
		prepare(work)
	}
	e := FactoryEffect{ID: "publish-1", Kind: "publish", Status: "dispatched", WorkerRole: "implementer", Worker: &worker, Round: 1, ApprovalRevision: 1, ExpectedBase: item.BaseSHA}
	out, err := fx.Execute(context.Background(), item, e)
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	return out, work, item, worker
}

func writePassScript(t *testing.T, name, marker string) string {
	t.Helper()
	script := filepath.Join(t.TempDir(), name)
	body := "#!/bin/sh\n" + "echo ok > " + marker + "\nexit 0\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return script
}

func TestPrePushRunsPlanCommandsOnlyWithoutOtherChecks(t *testing.T) {
	t.Run("no other checks runs the plan's commands", func(t *testing.T) {
		marker := filepath.Join(t.TempDir(), "ran")
		script := writePassScript(t, "verify.sh", marker)
		plan := "## Task 1: one\n\n**Files:** `impl.txt`\n\n**Verify:** `" + script + " arg`\n"
		out, _, _, _ := runEvidencePublish(t, plan, true, nil, func(work string) {
			if err := os.WriteFile(filepath.Join(work, "impl.txt"), []byte("work\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		})
		if out.StopReason != "" {
			t.Fatalf("the plan command stopped the push: %+v", out)
		}
		ev := out.PlanEvidence
		if ev == nil {
			t.Fatal("no plan evidence was taken")
		}
		if len(ev.Commands) != 1 || !ev.Commands[0].Passed || strings.Join(ev.Commands[0].Command, " ") != script+" arg" {
			t.Fatalf("evidence commands = %+v, want the passing plan command", ev.Commands)
		}
		if !ev.Checked {
			t.Fatal("Checked = false, want the passing plan command to count")
		}
		if _, err := os.Stat(marker); err != nil {
			t.Fatalf("the plan command did not run: %v", err)
		}
		if len(ev.Unplanned) != 0 {
			t.Fatalf("unplanned = %v, want none", ev.Unplanned)
		}
	})

	t.Run("a configured check means the plan's commands do not run", func(t *testing.T) {
		marker := filepath.Join(t.TempDir(), "plan-ran")
		planScript := writePassScript(t, "verify.sh", marker)
		checkScript := writePassScript(t, "check.sh", filepath.Join(t.TempDir(), "check-ran"))
		plan := "## Task 1: one\n\n**Files:** `impl.txt`\n\n**Verify:** `" + planScript + " arg`\n"
		out, _, _, _ := runEvidencePublish(t, plan, true, func(i *FactoryItem) {
			i.Approvals[0].Config.PrePushCheck = &FactoryPrePushCheck{Command: []string{checkScript}}
		}, func(work string) {
			if err := os.WriteFile(filepath.Join(work, "impl.txt"), []byte("work\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		})
		ev := out.PlanEvidence
		if ev == nil {
			t.Fatal("no plan evidence was taken")
		}
		if len(ev.Commands) != 0 {
			t.Fatalf("commands = %+v, want none beside a configured check", ev.Commands)
		}
		if !ev.Checked {
			t.Fatal("Checked = false, want the configured check's pass to count")
		}
		if _, err := os.Stat(marker); err == nil {
			t.Fatal("the plan's command ran beside a configured check")
		}
	})
}

func TestPrePushFailingPlanCommandDoesNotStopThePush(t *testing.T) {
	script := filepath.Join(t.TempDir(), "verify.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho FAIL\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	plan := "## Task 1: one\n\n**Files:** `impl.txt`\n\n**Verify:** `" + script + " arg`\n"
	out, work, _, _ := runEvidencePublish(t, plan, true, nil, func(work string) {
		if err := os.WriteFile(filepath.Join(work, "impl.txt"), []byte("work\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	})
	if out.StopReason != "" {
		t.Fatalf("a failing plan command stopped the push: %+v", out)
	}
	if out.HeadSHA == "" {
		t.Fatal("the push did not happen")
	}
	remote := gitText(t, work, "ls-remote", "origin", "refs/heads/marshal/factory/item-1")
	if !strings.HasPrefix(remote, out.HeadSHA) {
		t.Fatalf("the remote is at %q, want the pushed head %s", remote, out.HeadSHA)
	}
	ev := out.PlanEvidence
	if ev == nil {
		t.Fatal("no plan evidence was taken")
	}
	if ev.Checked {
		t.Fatal("Checked = true after a failing plan command")
	}
	if len(ev.Commands) != 1 || ev.Commands[0].Passed {
		t.Fatalf("commands = %+v, want the failed command recorded", ev.Commands)
	}
}

func TestPlanCommandsReadsOnlyTaskVerifyLines(t *testing.T) {
	plan := "## Task 1: one\n\n**Verify:** `go test ./a/...`\n\n## Final verification\n\n**Verify:** `go test ./b/...`\n"
	commands, unrunnable := factoryPlanCommands(plan)
	if len(unrunnable) != 0 {
		t.Fatalf("unrunnable = %v, want none", unrunnable)
	}
	if len(commands) != 1 || strings.Join(commands[0], " ") != "go test ./a/..." {
		t.Fatalf("commands = %v, want only the task's own verify command", commands)
	}
}

func TestPrePushRunsRunnablePlanCommandsBesideAnUnrunnableOne(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "ran")
	script := writePassScript(t, "verify.sh", marker)
	plan := "## Task 1: one\n\n**Files:** `impl.txt`\n\n**Verify:** `" + script + " arg` and `go test ./... && go vet ./...`\n"
	out, _, _, _ := runEvidencePublish(t, plan, true, nil, func(work string) {
		if err := os.WriteFile(filepath.Join(work, "impl.txt"), []byte("work\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	})
	ev := out.PlanEvidence
	if ev == nil {
		t.Fatal("no plan evidence was taken")
	}
	if len(ev.Commands) != 1 || !ev.Commands[0].Passed || strings.Join(ev.Commands[0].Command, " ") != script+" arg" {
		t.Fatalf("commands = %+v, want the runnable command to have run", ev.Commands)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("the runnable plan command did not run: %v", err)
	}
	if ev.Checked {
		t.Fatal("Checked = true although one command could not run by itself")
	}
}

func TestPrePushTakesNoEvidenceWithoutTheChoice(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "ran")
	script := writePassScript(t, "verify.sh", marker)
	plan := "## Task 1: one\n\n**Files:** `impl.txt`\n\n**Verify:** `" + script + " arg`\n"
	out, _, _, _ := runEvidencePublish(t, plan, false, nil, func(work string) {
		if err := os.WriteFile(filepath.Join(work, "impl.txt"), []byte("work\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	})
	if out.PlanEvidence != nil {
		t.Fatalf("plan evidence = %+v, want none without the choice", out.PlanEvidence)
	}
}

func TestRestackCarriesPlanEvidenceUnchecked(t *testing.T) {
	f := newRestackFixture(t)
	saved, err := f.store.Update(f.dep.ID, "evidence", f.dep.Version, json.RawMessage(`{"evidence":true}`), func(dst *FactoryItem) error {
		r := &dst.Rounds[len(dst.Rounds)-1]
		r.PlanEvidence = &FactoryPlanEvidence{
			BaseSHA: r.BaseSHA, HeadSHA: r.HeadSHA,
			Unplanned: []string{"extra.txt"}, UnplannedCount: 1,
			Checked:  true,
			Commands: []FactoryPrePush{{Command: []string{"go", "test"}, Passed: true, DurationMillis: 5}},
		}
		return nil
	}, f.now)
	if err != nil {
		t.Fatal(err)
	}
	f.dep = saved

	// The need moves a file the dependent never touched, so its own patch is
	// replayed unchanged.
	newHead := f.repairNeed(func() { writeLines(t, f.work, "notes.md", []string{"the need's own notes"}) })
	item := f.restacked()
	r := item.Rounds[len(item.Rounds)-1]
	if r.HeadSHA == f.depAt {
		t.Fatal("the round did not move")
	}
	if r.PlanEvidence == nil {
		t.Fatal("the restack dropped the plan evidence")
	}
	if r.PlanEvidence.BaseSHA != newHead || r.PlanEvidence.HeadSHA != r.HeadSHA {
		t.Fatalf("evidence range = %s..%s, want the new base %s and head %s", r.PlanEvidence.BaseSHA, r.PlanEvidence.HeadSHA, newHead, r.HeadSHA)
	}
	if r.PlanEvidence.Checked {
		t.Fatal("Checked = true after a restack, want it judged again")
	}
	if len(r.PlanEvidence.Commands) != 0 {
		t.Fatalf("commands = %+v, want none kept from the old head", r.PlanEvidence.Commands)
	}
	if len(r.PlanEvidence.Unplanned) != 1 || r.PlanEvidence.Unplanned[0] != "extra.txt" || r.PlanEvidence.UnplannedCount != 1 {
		t.Fatalf("unplanned = %+v count %d, want the list kept", r.PlanEvidence.Unplanned, r.PlanEvidence.UnplannedCount)
	}
	if r.CarriedReviewFrom != "" {
		t.Fatalf("CarriedReviewFrom = %q, want none for a round with no review", r.CarriedReviewFrom)
	}
}

func TestNewHeadDropsPlanEvidence(t *testing.T) {
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	i := prepushItem(nil)
	i.Rounds[0].HeadSHA = "old"
	i.Rounds[0].PlanEvidence = &FactoryPlanEvidence{BaseSHA: "base", HeadSHA: "old", Checked: true}
	i.Rounds[0].ReviewSkip = &FactoryReviewSkip{HeadSHA: "old", At: now}
	out := FactoryOutcome{EffectID: "publish-1", HeadSHA: "new", TreeSHA: "tree", Confirmed: true,
		PlanEvidence: &FactoryPlanEvidence{BaseSHA: "base", HeadSHA: "old", Checked: true}}
	next, err := CompleteFactoryEffect(i, "publish-1", out, now)
	if err != nil {
		t.Fatal(err)
	}
	r := next.Rounds[0]
	if r.HeadSHA != "new" {
		t.Fatalf("round head = %q, want new", r.HeadSHA)
	}
	if r.PlanEvidence != nil {
		t.Fatalf("plan evidence = %+v, want it dropped for a head it does not name", r.PlanEvidence)
	}
	if r.ReviewSkip != nil {
		t.Fatalf("review skip = %+v, want it dropped for the new head", r.ReviewSkip)
	}
}
