package bridge

import (
	"strings"
	"testing"
)

func narratedRound(number int, issue, note string) FactoryRound {
	r := FactoryRound{Number: number, HeadSHA: "head", BaseSHA: "base"}
	r.CI = &FactoryCI{HeadSHA: "head", Complete: true}
	r.Implementation = &FactoryReport{
		OperationID: "op", Outcome: "complete", Summary: "implemented",
		RoundNote: note,
		Narration: &FactoryNarration{Issue: issue, Approach: "approach " + issue},
	}
	return r
}

func TestFactoryPRBodyRendersRoundHistoryAfterTheNewestNarration(t *testing.T) {
	rounds := []FactoryRound{
		narratedRound(1, "old issue", ""),
		narratedRound(2, "middle issue", "merged main into the branch"),
		narratedRound(3, "newest issue", "addressed the review finding"),
	}
	body, err := composeFactoryPRBody(rounds, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(body, "newest issue") {
		t.Fatalf("body does not render the newest narration:\n%s", body)
	}
	for _, older := range []string{"old issue", "middle issue"} {
		if strings.Contains(body, older) {
			t.Fatalf("body rendered an older narration %q:\n%s", older, body)
		}
	}
	assertSubstringOrder(t, body, "## Issue", "newest issue", "## Rounds", "- Round 2: merged main into the branch", "- Round 3: addressed the review finding")
	if strings.Contains(body, "- Round 1:") {
		t.Fatalf("round 1 appears in the round history:\n%s", body)
	}
}

func TestFactoryPRBodySingleRoundRendersNoRoundHistory(t *testing.T) {
	body, err := composeFactoryPRBody([]FactoryRound{narratedRound(1, "only issue", "")}, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(body, "## Rounds") {
		t.Fatalf("a one-round item rendered a Rounds section:\n%s", body)
	}
}

func TestFactoryPRBodyRoundWithNoNoteIsStillListed(t *testing.T) {
	rounds := []FactoryRound{
		narratedRound(1, "old issue", ""),
		narratedRound(2, "newest issue", ""),
	}
	body, err := composeFactoryPRBody(rounds, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(body, "## Rounds") || !strings.Contains(body, "- Round 2: no note recorded") {
		t.Fatalf("a round without a note was skipped or mislabelled:\n%s", body)
	}
}
