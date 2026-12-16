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
