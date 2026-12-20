package bridge

import (
	"context"
	"strings"
	"testing"
)

// A missing round note is metadata, not a failed turn (F1/R1): a later
// implementer round's complete report is accepted without one on both the
// synthesized and legacy report paths. The bridge never invents a note, and an
// oversized one is still refused.
func TestFactoryLaterRoundCompleteReportWithoutRoundNoteIsAccepted(t *testing.T) {
	complete := factorySynthResponse{
		Outcome:   "complete",
		Summary:   "implemented",
		Narration: &factorySynthNarration{Issue: "the issue", Approach: "the approach"},
	}
	effect := FactoryEffect{ID: "op-2", Kind: "implement", Round: 2, WorkerRole: "implementer"}
	report, err := factoryReportFromSynthesis(complete, effect, "implementer", "")
	if err != nil {
		t.Fatalf("a complete later-round report without a round note was refused: %v", err)
	}
	if report.RoundNote != "" {
		t.Fatalf("round note=%q, want empty without inventing one", report.RoundNote)
	}

	oversized := complete
	oversized.RoundNote = strings.Repeat("a", factoryNarrationMaxSectionRunes+1)
	if _, err := factoryReportFromSynthesis(oversized, effect, "implementer", ""); err == nil || !strings.Contains(err.Error(), "round note") {
		t.Fatalf("an oversized round note err=%v, want a rejection naming the round note", err)
	}

	// The narration is still required: an absent round note must not hide a
	// missing whole-change description.
	missingNarration := factorySynthResponse{Outcome: "complete", Summary: "implemented"}
	if _, err := factoryReportFromSynthesis(missingNarration, effect, "implementer", ""); err == nil {
		t.Fatal("a complete later-round report without its narration was accepted")
	}
}

// The legacy JSON path has the same contract: a complete later implementer
// report with no roundNote field is accepted, and the bridge never invents one.
func TestFactoryLegacyLaterRoundCompleteReportWithoutRoundNoteIsAccepted(t *testing.T) {
	fx := newSynthFixture(t, "s1")
	base, _, _ := delegatedRepo(t, fx.dw)
	fx.dw.item.BaseSHA = base
	fx.answer = func(factorySynthRequest) (factorySynthResponse, error) {
		return factorySynthResponse{}, ErrUnsupported{Feature: "synthesize_report"}
	}
	fx.dw.item.Rounds = []FactoryRound{{
		Number: 1, HeadSHA: "head-1",
		Implementation: &FactoryReport{
			OperationID: "op-1", Outcome: "complete", Summary: "implemented",
			Narration: &FactoryNarration{Issue: "the issue", Approach: "the approach"},
		},
	}}
	legacy := "```json\n{\"operationId\":\"op1\",\"outcome\":\"complete\",\"summary\":\"implemented\",\"narration\":{\"issue\":\"the issue\",\"approach\":\"the approach\"}}\n```"
	fx.dw.script(t, 0,
		synthTurnStack(t, "turn:1", "do the work", nil, ""),
		synthTurnStack(t, "turn:2", "do the work", nil, legacy),
		nil)
	worker := fx.dw.workers[0]
	effect := FactoryEffect{ID: "op1", Kind: "implement", Round: 2, Worker: &worker, ExpectedBase: base}
	out, err := fx.workers.Execute(context.Background(), fx.dw.item, effect)
	if err != nil {
		t.Fatalf("a legacy complete later-round report without a round note was refused: %v", err)
	}
	if out.Report == nil || out.Report.Outcome != "complete" || !out.Confirmed {
		t.Fatalf("the legacy report was not read: %+v", out)
	}
	if out.Report.RoundNote != "" {
		t.Fatalf("round note=%q, want empty without inventing one", out.Report.RoundNote)
	}
}
