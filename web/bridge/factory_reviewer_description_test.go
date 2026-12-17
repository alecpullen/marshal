package bridge

import (
	"strings"
	"testing"
	"time"
)

func TestFactoryReviewerPromptReadsThePullRequestDescription(t *testing.T) {
	i := loopItem()
	i.Rounds = []FactoryRound{
		{Number: 1, HeadSHA: "head", Implementation: &FactoryReport{
			OperationID: "op-1", Outcome: "complete", Summary: "implemented",
			Narration: &FactoryNarration{Issue: "subscription usage holds", Approach: "hold usage on the plan"},
		}},
		{Number: 2, HeadSHA: "head", Implementation: &FactoryReport{
			OperationID: "op-2", Outcome: "complete", Summary: "implemented",
			RoundNote: "merged main into the branch",
			Narration: &FactoryNarration{Issue: "whole change issue", Approach: "whole change approach"},
		}},
	}
	prompt, err := BuildFactoryPrompt(i, *factoryNext(&i, "review", "reviewer", 2, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Pull request description",
		"whole change issue",
		"whole change approach",
		"- Round 2: merged main into the branch",
		"does not describe the diff",
		"a missing feature, a stale approach, or an account of only one round",
		"should-fix finding named \"description\"",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("reviewer prompt does not contain %q:\n%s", want, prompt)
		}
	}
}
