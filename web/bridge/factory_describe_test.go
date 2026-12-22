package bridge

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func describeRound(number int, issue, note string) FactoryRound {
	r := FactoryRound{
		Number: number, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head",
		CI: &FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{{
			Key: FactoryCheckKey{Kind: "check_run", Name: "build"}, SHA: "head", Status: "completed", Conclusion: "success",
		}}},
		Implementation: &FactoryReport{
			OperationID: "op", Outcome: "complete", Summary: "implemented",
			RoundNote: note,
			Narration: &FactoryNarration{Issue: issue, Approach: "approach for " + issue},
		},
		Review: &FactoryReport{
			OperationID: "review", Outcome: "complete", InputsAccessible: true,
			BaseSHA: "base", HeadSHA: "head", Findings: []ReviewFinding{},
		},
	}
	return r
}

func describeReadyItem(rounds []FactoryRound) FactoryItem {
	i := loopItem()
	i.State = "checking"
	i.PRs = []FactoryPR{{Number: 1, NodeID: "node", HeadRef: i.Branch, BaseRef: "main", State: "open", Draft: true, HeadSHA: "head", BaseSHA: "base"}}
	i.Rounds = rounds
	i.Workers = []FactoryWorker{
		{AgentID: "implementer", SessionID: "session-impl", Role: "implementer", SpawnEffectID: "spawn-impl"},
		{AgentID: "reviewer", SessionID: "session-rev", Role: "reviewer", SpawnEffectID: "spawn-rev", Parked: true},
	}
	i.Effects = []FactoryEffect{
		{ID: "spawn-impl", Kind: "spawn", WorkerRole: "implementer", Status: "completed"},
		{ID: "review-park", Kind: "park", WorkerRole: "reviewer", Status: "completed"},
	}
	return i
}

func TestFactoryDerivesDescribeBeforeReadyForOldRepairNarration(t *testing.T) {
	now := time.Now().UTC()
	i := describeReadyItem([]FactoryRound{
		describeRound(1, "original issue", ""),
		describeRound(2, "repair issue", ""),
	})
	n, e, err := AdvanceFactory(i, readyObservation(i), now)
	if err != nil || e == nil {
		t.Fatalf("no effect derived: %+v %v", e, err)
	}
	if e.Kind != "describe" || e.WorkerRole != "implementer" {
		t.Fatalf("effect=%+v, want a describe implementer step", e)
	}
	if e.Round != 0 {
		t.Fatalf("describe effect round=%d, want 0 so it spends no round", e.Round)
	}
	if len(n.Rounds) != len(i.Rounds) || factoryRepairRounds(n) != factoryRepairRounds(i) {
		t.Fatalf("the describe step changed rounds or repairs: rounds=%d repairs=%d", len(n.Rounds), factoryRepairRounds(n))
	}
}

func TestFactoryRoundOneAloneDerivesNoDescribe(t *testing.T) {
	now := time.Now().UTC()
	i := describeReadyItem([]FactoryRound{describeRound(1, "original issue", "")})
	_, e, err := AdvanceFactory(i, readyObservation(i), now)
	if err != nil || e == nil || e.Kind != "set_ready" {
		t.Fatalf("effect=%+v err=%v, want set_ready", e, err)
	}
}

func TestFactoryRoundWithNoteDerivesNoDescribe(t *testing.T) {
	now := time.Now().UTC()
	i := describeReadyItem([]FactoryRound{
		describeRound(1, "original issue", ""),
		describeRound(2, "repair issue", "resolved the merge conflict"),
	})
	_, e, err := AdvanceFactory(i, readyObservation(i), now)
	if err != nil || e == nil || e.Kind != "set_ready" {
		t.Fatalf("effect=%+v err=%v, want set_ready", e, err)
	}
}

func TestFactoryDescribeRunsOncePerItem(t *testing.T) {
	now := time.Now().UTC()
	i := describeReadyItem([]FactoryRound{
		describeRound(1, "original issue", ""),
		describeRound(2, "repair issue", ""),
	})
	i.Effects = []FactoryEffect{
		{ID: "spawn-impl", Kind: "spawn", WorkerRole: "implementer", Status: "completed"},
		{ID: "describe-1", Kind: "describe", WorkerRole: "implementer", Status: "completed", Outcome: &FactoryOutcome{
			EffectID: "describe-1", Confirmed: true,
			Report: &FactoryReport{OperationID: "describe-1", Outcome: "complete", Summary: "described", Narration: &FactoryNarration{Issue: "whole change", Approach: "whole approach"}},
		}},
		{ID: "review-park", Kind: "park", WorkerRole: "reviewer", Status: "completed"},
	}
	_, e, err := AdvanceFactory(i, readyObservation(i), now)
	if err != nil || e == nil || e.Kind != "set_ready" {
		t.Fatalf("effect=%+v err=%v, want set_ready after one describe", e, err)
	}
}

func TestFactoryDescribeResumesAParkedImplementerIntoDescribe(t *testing.T) {
	now := time.Now().UTC()
	i := describeReadyItem([]FactoryRound{
		describeRound(1, "original issue", ""),
		describeRound(2, "repair issue", ""),
	})
	i.Workers[0].Parked = true
	n, e, err := AdvanceFactory(i, readyObservation(i), now)
	if err != nil || e == nil || e.Kind != "resume" || e.ResumeTo != "describe" || e.WorkerRole != "implementer" {
		t.Fatalf("effect=%+v err=%v, want a resume into describe", e, err)
	}
	n, err = CompleteFactoryEffect(n, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true}, now)
	if err != nil {
		t.Fatal(err)
	}
	n2, e2, err := AdvanceFactory(n, readyObservation(n), now)
	if err != nil || e2 == nil || e2.Kind != "describe" || e2.WorkerRole != "implementer" {
		t.Fatalf("after resume effect=%+v err=%v, want describe", e2, err)
	}
	if len(n2.Rounds) != len(i.Rounds) {
		t.Fatalf("resume/describe changed rounds")
	}
}

func TestFactoryDescribePromptCarriesPlanSpecDiffAndCurrentDescription(t *testing.T) {
	i := loopItem()
	i.Approvals[0].Plan = "approved plan body"
	i.Approvals[0].Spec = "approved spec body"
	i.Rounds = []FactoryRound{describeRound(1, "original issue", "")}
	e := FactoryEffect{ID: "describe-1", Kind: "describe", WorkerRole: "implementer", ExpectedBase: "base", ExpectedHead: "head"}
	diff := "diff --git a/x.go b/x.go\n+added line\n"
	prompt, err := buildFactoryPrompt(i, e, nil, nil, false, diff)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"approved plan body",
		"approved spec body",
		"diff --git a/x.go b/x.go",
		"+added line",
		"Current pull request description",
		"text from a previous round",
		"original issue",
		"whole change",
		"no commits",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("describe prompt lacks %q:\n%s", want, prompt)
		}
	}
	for _, unwanted := range []string{"Implement the approved scope", "Settle these yourself", "This round's note", "partial"} {
		if strings.Contains(prompt, unwanted) {
			t.Fatalf("describe prompt carries %q:\n%s", unwanted, prompt)
		}
	}
}

func TestFactoryDescribeRecordsWholeNarrationOnNewestRound(t *testing.T) {
	now := time.Now().UTC()
	i := describeReadyItem([]FactoryRound{
		describeRound(1, "original issue", ""),
		describeRound(2, "repair issue", ""),
	})
	n, e, err := AdvanceFactory(i, readyObservation(i), now)
	if err != nil || e == nil || e.Kind != "describe" {
		t.Fatalf("no describe effect: %+v %v", e, err)
	}
	report := &FactoryReport{
		OperationID: e.ID, Outcome: "complete", Summary: "described the whole change",
		Narration: &FactoryNarration{Issue: "whole change issue", Approach: "whole change approach"},
	}
	n2, err := CompleteFactoryEffect(n, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true, Report: report}, now)
	if err != nil {
		t.Fatal(err)
	}
	last := n2.Rounds[len(n2.Rounds)-1]
	if last.Implementation == nil || last.Implementation.Narration == nil || last.Implementation.Narration.Issue != "whole change issue" {
		t.Fatalf("describe narration not recorded on the newest round: %+v", last.Implementation)
	}
	if len(n2.Rounds) != len(i.Rounds) || factoryRepairRounds(n2) != factoryRepairRounds(i) {
		t.Fatalf("describe changed rounds or repairs")
	}
	body, err := composeFactoryPRBody(n2.Rounds, nil, "head")
	if err != nil || !strings.Contains(body, "whole change issue") {
		t.Fatalf("body was not rewritten with the new narration: %v\n%s", err, body)
	}
}

func TestFactoryDescribeRefusesAHeadThatMovedAsAnEdit(t *testing.T) {
	fx := newSynthFixture(t, "s1")
	base, head, _ := delegatedRepo(t, fx.dw)
	fx.dw.item.BaseSHA = base
	// The worker commits while the describe step runs: the head no longer
	// matches the one the description was asked for.
	checkout := fx.dw.checkout(t)
	if err := os.WriteFile(filepath.Join(checkout, "moved.txt"), []byte("moved\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitText(t, checkout, "add", "moved.txt")
	gitText(t, checkout, "commit", "-m", "moved the head during describe")
	fx.dw.script(t, 0,
		synthTurnStack(t, "turn:1", "describe the change", nil, ""),
		synthTurnStack(t, "turn:1", "describe the change", nil, "The whole change does this."),
		nil)
	worker := fx.dw.workers[0]
	effect := FactoryEffect{ID: "describe-1", Kind: "describe", WorkerRole: "implementer", Worker: &worker, ExpectedBase: base, ExpectedHead: head}
	_, err := fx.workers.Execute(context.Background(), fx.dw.item, effect)
	if err == nil || !strings.Contains(err.Error(), "describe") || !strings.Contains(err.Error(), "edit") {
		t.Fatalf("err=%v, want the describe turn refused as an edit", err)
	}
}

// TestFactoryDescribeDiffMeasuresAgainstRoundBase pins the diff base the
// describe step reads: the round's own base, which after an update or conflict
// repair is the target commit merged into the branch, never the item's planned
// base that stays put (design D7, #414).
func TestFactoryDescribeDiffMeasuresAgainstRoundBase(t *testing.T) {
	fx := newSynthFixture(t, "s1")
	base, head, _ := delegatedRepo(t, fx.dw)
	// The item's planned base is older than the round's base, as after the
	// target branch was merged into an already-advanced round.
	fx.dw.item.BaseSHA = base
	worker := fx.dw.workers[0]
	effect := FactoryEffect{ID: "describe-1", Kind: "describe", WorkerRole: "implementer", ExpectedBase: head, ExpectedHead: head}
	diff, err := fx.workers.factoryDescribeDiff(context.Background(), fx.dw.item, worker, effect)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(diff, "head.txt") {
		t.Fatalf("describe diff measured against the planned base, not the round's:\n%s", diff)
	}
}

// describeRepoCommit writes one file into a fixture checkout and commits it,
// answering the commit's SHA.
func describeRepoCommit(t *testing.T, dir, name, contents, message string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
	gitText(t, dir, "add", name)
	gitText(t, dir, "commit", "-m", message)
	return gitText(t, dir, "rev-parse", "HEAD")
}

// describeInitRepo makes the fixture checkout a real repository with one
// commit on main, answering the commit's SHA.
func describeInitRepo(t *testing.T, dir string) string {
	t.Helper()
	gitText(t, dir, "init", "--initial-branch=main")
	gitText(t, dir, "config", "user.email", "test@example.com")
	gitText(t, dir, "config", "user.name", "Test")
	return describeRepoCommit(t, dir, "base.txt", "base\n", "base")
}

// describeMergedRepo builds a repository where main gained a file after the
// branch left the item's base and the branch then merged main into itself.
// It answers the round's base, the branch's head and main's tip as the pull
// request's base.
func describeMergedRepo(t *testing.T, dir string) (base, head, prBase string) {
	t.Helper()
	base = describeInitRepo(t, dir)
	gitText(t, dir, "checkout", "-b", "feature")
	describeRepoCommit(t, dir, "own.txt", "own work\n", "own work")
	gitText(t, dir, "checkout", "main")
	prBase = describeRepoCommit(t, dir, "target.txt", "target work\n", "target advanced")
	gitText(t, dir, "checkout", "feature")
	gitText(t, dir, "merge", "--no-ff", "--no-edit", "main")
	head = gitText(t, dir, "rev-parse", "HEAD")
	return base, head, prBase
}

// TestFactoryDescribeDiffAfterMergingTargetInRound pins design D1: a branch
// that merged its target during the round is described from its own change.
// The round's base sits behind the merge, so the diff is measured from the
// merge base of the pull request's base and the head.
func TestFactoryDescribeDiffAfterMergingTargetInRound(t *testing.T) {
	fx := newSynthFixture(t, "s1")
	checkout := fx.dw.checkout(t)
	base, _, prBase := describeMergedRepo(t, checkout)
	fx.dw.item.BaseSHA = base
	fx.dw.item.PRs = []FactoryPR{{Number: 1, NodeID: "node", HeadRef: "feature", BaseRef: "main", State: "open", HeadSHA: "HEAD", BaseSHA: prBase}}
	worker := fx.dw.workers[0]
	effect := FactoryEffect{ID: "describe-1", Kind: "describe", WorkerRole: "implementer", ExpectedBase: base, ExpectedHead: "HEAD"}
	diff, err := fx.workers.factoryDescribeDiff(context.Background(), fx.dw.item, worker, effect)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(diff, "own.txt") {
		t.Fatalf("describe diff lacks the branch's own file:\n%s", diff)
	}
	if strings.Contains(diff, "target.txt") {
		t.Fatalf("describe diff carries main's work the merge brought in:\n%s", diff)
	}
}

// TestFactoryDescribeDiffUnknownPRBaseFallsBack pins design D1's fallback: a
// pull request's base that is not in this checkout leaves the round's base
// in place rather than failing the description.
func TestFactoryDescribeDiffUnknownPRBaseFallsBack(t *testing.T) {
	fx := newSynthFixture(t, "s1")
	base, head, _ := delegatedRepo(t, fx.dw)
	fx.dw.item.BaseSHA = base
	fx.dw.item.PRs = []FactoryPR{{Number: 1, NodeID: "node", HeadRef: "feature", BaseRef: "main", State: "open", HeadSHA: head, BaseSHA: "0000000000000000000000000000000000000000"}}
	worker := fx.dw.workers[0]
	effect := FactoryEffect{ID: "describe-1", Kind: "describe", WorkerRole: "implementer", ExpectedBase: base, ExpectedHead: head}
	diff, err := fx.workers.factoryDescribeDiff(context.Background(), fx.dw.item, worker, effect)
	if err != nil {
		t.Fatalf("an unknown pull request base failed the description: %v", err)
	}
	if !strings.Contains(diff, "head.txt") {
		t.Fatalf("describe diff did not fall back to the round's base:\n%s", diff)
	}
}
