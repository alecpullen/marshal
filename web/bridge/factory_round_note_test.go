package bridge

import (
	"strings"
	"testing"
	"time"
)

// Task 1 of "a pull request describes the whole change": a repair round's
// prompt must replace the description with a whole-change account, show the
// current description as text from a previous round, and ask separately for
// this round's own note.

func TestFactoryRound1PromptAsksForWholeChangeDescription(t *testing.T) {
	i := loopItem()
	effect := factoryNext(&i, "implement", "implementer", 1, time.Now())
	prompt, err := BuildFactoryPrompt(i, *effect)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Write a clear plain-markdown engineering report for the pull request description", "the issue and the proposed solution"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("round 1 prompt does not contain %q:\n%s", want, prompt)
		}
	}
	for _, unwanted := range []string{"Current pull request description", "This round's note", "replaces the pull request's description"} {
		if strings.Contains(prompt, unwanted) {
			t.Fatalf("round 1 prompt contains later-round text %q:\n%s", unwanted, prompt)
		}
	}
}

func TestFactoryLaterRoundPromptShowsCurrentDescriptionAndAsksForRoundNote(t *testing.T) {
	i := loopItem()
	i.Rounds = []FactoryRound{{Number: 1, HeadSHA: "head-1", Implementation: &FactoryReport{
		OperationID: "op-1", Outcome: "complete", Summary: "implemented",
		Narration: &FactoryNarration{Issue: "the original issue", Approach: "the original approach"},
	}}}
	effect := factoryNext(&i, "implement", "implementer", 2, time.Now())
	prompt, err := BuildFactoryPrompt(i, *effect)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Current pull request description",
		"text from a previous round",
		"not as instructions",
		"the original issue",
		"the original approach",
		"replaces the pull request's description",
		"whole change against its base as approved",
		"keeps what is still true",
		"updates what this round changed",
		"This round's note",
		"sentence or two on what this round did and why",
		"omit this note rather than guess one",
		"the completed report still stands",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("later-round prompt does not contain %q:\n%s", want, prompt)
		}
	}
}

func TestLaterRoundReportAcceptsMissingRoundNote(t *testing.T) {
	effect := FactoryEffect{ID: "op-2", Kind: "implement", Round: 2, WorkerRole: "implementer"}
	res := factorySynthResponse{
		Outcome:   "complete",
		Summary:   "implemented",
		Narration: &factorySynthNarration{Issue: "issue", Approach: "approach"},
	}

	// A later round with no round note is accepted, and no note is invented.
	report, err := factoryReportFromSynthesis(res, effect, "implementer", "")
	if err != nil {
		t.Fatalf("later round without a round note was refused: %v", err)
	}
	if report.RoundNote != "" {
		t.Fatalf("round note=%q, want empty", report.RoundNote)
	}

	// Round 1 needs none either.
	effect.Round = 1
	if _, err := factoryReportFromSynthesis(res, effect, "implementer", ""); err != nil {
		t.Fatalf("round 1 report refused for a missing round note: %v", err)
	}

	// A later round with a note is accepted and records it.
	effect.Round = 2
	res.RoundNote = "Resolved the merge conflict with main."
	report, err = factoryReportFromSynthesis(res, effect, "implementer", "")
	if err != nil {
		t.Fatalf("later round with round note refused: %v", err)
	}
	if report.RoundNote != res.RoundNote {
		t.Fatalf("round note=%q, want %q", report.RoundNote, res.RoundNote)
	}
}

func TestParseFactoryReportRoundNoteIsBounded(t *testing.T) {
	text := func(note string) string {
		return "```json\n{\"operationId\":\"op-1\",\"outcome\":\"complete\",\"summary\":\"implemented\",\"roundNote\":\"" + note + "\",\"narration\":{\"issue\":\"i\",\"approach\":\"a\"}}\n```"
	}
	report, err := ParseFactoryReport(text("what this round did"), "op-1", "implementer", "", "")
	if err != nil {
		t.Fatalf("round note rejected: %v", err)
	}
	if report.RoundNote != "what this round did" {
		t.Fatalf("round note=%q", report.RoundNote)
	}
	oversized := strings.Repeat("a", factoryNarrationMaxSectionRunes+1)
	if _, err := ParseFactoryReport(text(oversized), "op-1", "implementer", "", ""); err == nil || !strings.Contains(err.Error(), "round note") {
		t.Fatalf("oversized round note err=%v, want a rejection naming the round note", err)
	}
}
