package bridge

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// repairFindingsItem is an item at the implement step of round 2, the repair of
// round 1's review: the review reported a blocking, a should-fix and a nit
// finding, and round 2 is the round that answers them.
func repairFindingsItem() FactoryItem {
	i := loopItem()
	i.State = "repairing"
	i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-1", TreeSHA: "tree-1", Review: &FactoryReport{Outcome: "complete", InputsAccessible: true, BaseSHA: "base", HeadSHA: "head-1", Findings: []ReviewFinding{
		{Severity: "blocking", Title: "the gate is broken", Path: "web/bridge/factory_gate.go", Line: 7, Body: "a blocking body"},
		{Severity: "should-fix", Title: "the gate lets a should-fix through", Path: "web/bridge/factory_gate.go", Line: 40, Body: "a should-fix body"},
		{Severity: "nit", Title: "rename the helper", Path: "web/bridge/factory_gate.go", Line: 51, Body: "a nit body"},
	}}}}
	return i
}

// TestRepairPromptListsFindingIDsAndAsksForResponses pins task 1 at the repair
// prompt: every required finding carries the id the next review will name it by,
// and the implementer is asked to say for each whether it fixed, disputed or
// deferred it.
func TestRepairPromptListsFindingIDsAndAsksForResponses(t *testing.T) {
	i := repairFindingsItem()
	e := factoryNext(&i, "implement", "implementer", 2, time.Now())
	prompt, err := BuildFactoryPrompt(i, *e)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Review finding [blocking] the gate is broken web/bridge/factory_gate.go:7: a blocking body (id 1/0)",
		"Review finding [should-fix] the gate lets a should-fix through web/bridge/factory_gate.go:40: a should-fix body (id 1/1)",
		"For each finding above, say in your report whether you fixed it (where), dispute it (why it is not a defect), or defer it (should-fix only; why it belongs in a later change).",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("the repair prompt does not say %q:\n%s", want, prompt)
		}
	}
	if strings.Contains(prompt, "a nit body (id") {
		t.Fatalf("the optional nit carries a required finding id:\n%s", prompt)
	}
	// An earlier finding that is still unfixed keeps its own id, so the two
	// id lists never drift apart.
	earlier := completeFactoryReviewWithAnswers(t, repairReviewItem([]ReviewFinding{
		{Severity: "should-fix", Path: "web/repair.go", Line: 4, Title: "earlier defect", Body: "still broken"},
	}), nil, []FindingAnswer{{ID: "1/0", Fixed: false}})
	earlierPrompt, err := BuildFactoryPrompt(earlier, *factoryNext(&earlier, "implement", "implementer", 3, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(earlierPrompt, "Earlier review finding [should-fix] earlier defect (id 1/0) web/repair.go:4: still broken") {
		t.Fatalf("the repair prompt lost the earlier finding id:\n%s", earlierPrompt)
	}
	for _, want := range []string{"1/0"} {
		if ids := factoryRepairRequiredIDs(earlier, *factoryNext(&earlier, "implement", "implementer", 3, time.Now())); !strings.Contains(strings.Join(ids, ","), want) {
			t.Fatalf("the required ids = %v, want %s", ids, want)
		}
	}
}

// TestSynthesizedImplementerReportKeepsFindingResponses pins that a
// synthesized implementer report keeps each response it wrote, with the id
// trimmed, and drops an entry whose status is not one of the four.
func TestSynthesizedImplementerReportKeepsFindingResponses(t *testing.T) {
	effect := FactoryEffect{ID: "op-1", Kind: "implement", ExpectedBase: "base", ExpectedHead: "head"}
	report, err := factoryReportFromSynthesis(factorySynthResponse{
		Outcome:   "complete",
		Summary:   "fixed the gate",
		Narration: &factorySynthNarration{Issue: "the gate lets it through", Approach: "narrow the check"},
		FindingResponses: []FindingResponse{
			{ID: " 1/0 ", Status: "fixed", Where: "abc123"},
			{ID: "1/1", Status: "disputed", Reason: "not a defect in this plan"},
			{ID: "1/2", Status: "deferred", Reason: "belongs in a later change"},
			{ID: "1/3", Status: "bogus", Reason: "dropped"},
		},
	}, effect, "implementer", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(report.FindingResponses) != 3 {
		t.Fatalf("findingResponses = %+v, want the three valid answers", report.FindingResponses)
	}
	if got := report.FindingResponses[0]; got != (FindingResponse{ID: "1/0", Status: "fixed", Where: "abc123"}) {
		t.Fatalf("the fixed response = %+v, want the id trimmed and where kept", got)
	}
	if got := report.FindingResponses[1]; got != (FindingResponse{ID: "1/1", Status: "disputed", Reason: "not a defect in this plan"}) {
		t.Fatalf("the disputed response = %+v", got)
	}
	if got := report.FindingResponses[2]; got != (FindingResponse{ID: "1/2", Status: "deferred", Reason: "belongs in a later change"}) {
		t.Fatalf("the deferred response = %+v", got)
	}
}

// TestMissingResponseBecomesUnanswered pins that a required finding id the
// report did not mention is recorded as unanswered rather than left out.
func TestMissingResponseBecomesUnanswered(t *testing.T) {
	effect := FactoryEffect{ID: "op-1", Kind: "implement", ExpectedBase: "base", ExpectedHead: "head"}
	report, err := factoryReportFromSynthesis(factorySynthResponse{
		Outcome:          "complete",
		Summary:          "fixed most of it",
		Narration:        &factorySynthNarration{Issue: "the gate lets it through", Approach: "narrow the check"},
		FindingResponses: []FindingResponse{{ID: "1/0", Status: "fixed", Where: "abc123"}},
	}, effect, "implementer", "", "1/0", "1/1")
	if err != nil {
		t.Fatal(err)
	}
	if len(report.FindingResponses) != 2 {
		t.Fatalf("findingResponses = %+v, want both required findings", report.FindingResponses)
	}
	if got := report.FindingResponses[1]; got != (FindingResponse{ID: "1/1", Status: "unanswered"}) {
		t.Fatalf("the missing response = %+v, want unanswered", got)
	}
}

// TestOldReportWithoutResponsesParsesUnchanged pins that a report written
// before finding responses existed round-trips byte for byte: the field is
// omitted, never written empty, and appended last when it is present.
func TestOldReportWithoutResponsesParsesUnchanged(t *testing.T) {
	legacy := `{"operationId":"op-1","outcome":"complete","summary":"implemented","question":"","reason":"","baseSha":"base","headSha":"head","inputsAccessible":false,"findings":null,"narration":{"issue":"i","approach":"a","existingBehaviour":"","alternatives":"","tradeoffs":"","choice":"","verification":"","limitations":""}}`
	var report FactoryReport
	if err := json.Unmarshal([]byte(legacy), &report); err != nil {
		t.Fatalf("decode %s: %v", legacy, err)
	}
	if len(report.FindingResponses) != 0 {
		t.Fatalf("a report without findingResponses decoded %+v", report.FindingResponses)
	}
	encoded, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	if string(encoded) != legacy {
		t.Fatalf("replay changed the bytes:\n got %s\nwant %s", encoded, legacy)
	}
	report.FindingResponses = []FindingResponse{{ID: "1/0", Status: "fixed", Where: "abc123"}}
	encoded, err = json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	if want := legacy[:len(legacy)-1] + `,"findingResponses":[{"id":"1/0","status":"fixed","where":"abc123"}]}`; string(encoded) != want {
		t.Fatalf("a report with findingResponses wrote:\n got %s\nwant %s", encoded, want)
	}
}

// repairReviewResponsesItem is an item at the repeat review of round 2: round
// 1's review found a should-fix, round 2's implementer report answers it, and
// round 2's review is being written with the given verdict.
func repairReviewResponsesItem(verdict string) FactoryItem {
	i := loopItem()
	i.State = "reviewing"
	i.Rounds = []FactoryRound{
		{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-1", TreeSHA: "tree-1", Implementation: &FactoryReport{Outcome: "complete", Summary: "did the work"}, Review: &FactoryReport{Outcome: "complete", InputsAccessible: true, BaseSHA: "base", HeadSHA: "head-1", Findings: []ReviewFinding{
			{Severity: "should-fix", Title: "the gate lets it through", Path: "web/gate.go", Line: 4, Body: "narrow the check"},
		}}},
		{Number: 2, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-2", TreeSHA: "tree-2", Implementation: &FactoryReport{Outcome: "complete", Summary: "repaired", FindingResponses: []FindingResponse{
			{ID: "1/0", Status: "disputed", Reason: "the check is intended"},
		}}},
	}
	if verdict != "" {
		i.Rounds[1].Review = &FactoryReport{Outcome: "complete", InputsAccessible: true, BaseSHA: "base", HeadSHA: "head-2", FindingAnswers: []FindingAnswer{
			{ID: "1/0", Fixed: false, Verdict: verdict, Reason: "the reviewer's reason"},
		}}
	}
	return i
}

// TestReviewOwesAnswersOnly pins D3's rule: a complete review with no finding
// of its own that sends the item back, whose only unresolved required findings
// are answered unanswered, is one that owes answers only. A review that also
// answered a finding not fixed, reported a new should-fix, or answered every
// finding fixed is not.
func TestReviewOwesAnswersOnly(t *testing.T) {
	item := func(answers []FindingAnswer, findings []ReviewFinding) FactoryItem {
		i := loopItem()
		i.State = "reviewing"
		i.Rounds = []FactoryRound{
			{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-1", TreeSHA: "tree-1", Review: &FactoryReport{Outcome: "complete", InputsAccessible: true, BaseSHA: "base", HeadSHA: "head-1", Findings: []ReviewFinding{
				{Severity: "should-fix", Title: "the gate lets it through", Path: "web/gate.go", Line: 4, Body: "narrow the check"},
				{Severity: "should-fix", Title: "the check ignores the target", Path: "web/gate.go", Line: 9, Body: "read the target"},
			}}},
			{Number: 2, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-2", TreeSHA: "tree-2", Review: &FactoryReport{
				Outcome: "complete", InputsAccessible: true, BaseSHA: "base", HeadSHA: "head-2",
				Findings: findings, FindingAnswers: answers,
			}},
		}
		return i
	}
	both := []FindingAnswer{
		{ID: "1/0", Fixed: false, Verdict: factoryVerdictUnanswered},
		{ID: "1/1", Fixed: false, Verdict: factoryVerdictUnanswered},
	}
	notFixed := []FindingAnswer{
		{ID: "1/0", Fixed: false, Verdict: factoryVerdictUnanswered},
		{ID: "1/1", Fixed: false},
	}
	allFixed := []FindingAnswer{{ID: "1/0", Fixed: true}, {ID: "1/1", Fixed: true}}
	cases := []struct {
		name    string
		answers []FindingAnswer
		finding []ReviewFinding
		want    bool
	}{
		{"unanswered alone", both, nil, true},
		{"one answered not fixed", notFixed, nil, false},
		{"a new should-fix finding", both, []ReviewFinding{{Severity: "should-fix", Title: "a new defect", Path: "web/gate.go"}}, false},
		{"answered fixed", allFixed, nil, false},
		{"nothing required", allFixed, nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			i := item(tc.answers, tc.finding)
			if got := factoryReviewOwesAnswersOnly(i, i.Rounds[1]); got != tc.want {
				t.Fatalf("factoryReviewOwesAnswersOnly = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestRepairReviewShowsImplementerResponses pins Task 2 at the prompt: after
// an earlier finding, the implementer's response is shown with where or reason.
func TestRepairReviewShowsImplementerResponses(t *testing.T) {
	i := repairReviewResponsesItem("")
	e := factoryNext(&i, "review", "reviewer", 2, time.Now())
	prompt, err := BuildFactoryPrompt(i, *e)
	if err != nil {
		t.Fatal(err)
	}
	if want := "- round 1 [should-fix] the gate lets it through (web/gate.go) [id 1/0]\n  implementer: disputed — the check is intended"; !strings.Contains(prompt, want) {
		t.Fatalf("the repair review prompt does not show the implementer's response:\n%s", prompt)
	}
	i.Rounds[1].Implementation.FindingResponses = []FindingResponse{{ID: "1/0", Status: "fixed", Where: "abc123"}}
	prompt, err = BuildFactoryPrompt(i, *e)
	if err != nil {
		t.Fatal(err)
	}
	if want := "  implementer: fixed — abc123"; !strings.Contains(prompt, want) {
		t.Fatalf("the repair review prompt lacks %q:\n%s", want, prompt)
	}
}

// TestReviewerVerdictParsed pins that a reviewer's verdict and reason are read
// and that fixed is derived for old readers.
func TestReviewerVerdictParsed(t *testing.T) {
	text := "```json\n{\"operationId\":\"op-1\",\"outcome\":\"complete\",\"summary\":\"reviewed\",\"baseSha\":\"base\",\"headSha\":\"head\",\"inputsAccessible\":true,\"findings\":[],\"findingAnswers\":[{\"id\":\"1/0\",\"fixed\":false,\"verdict\":\"accepted\",\"reason\":\"the change is intended\"},{\"id\":\"1/1\",\"fixed\":false,\"verdict\":\"rejected\",\"reason\":\"a real defect\"}]}\n```"
	report, err := ParseFactoryReport(text, "op-1", "reviewer", "base", "head")
	if err != nil {
		t.Fatal(err)
	}
	if len(report.FindingAnswers) != 2 {
		t.Fatalf("finding answers = %+v, want two", report.FindingAnswers)
	}
	if got := report.FindingAnswers[0]; got.ID != "1/0" || got.Verdict != "accepted" || got.Reason != "the change is intended" || !got.Fixed {
		t.Fatalf("accepted answer = %+v, want the verdict and a derived fixed", got)
	}
	if got := report.FindingAnswers[1]; got.ID != "1/1" || got.Verdict != "rejected" || got.Reason != "a real defect" || got.Fixed {
		t.Fatalf("rejected answer = %+v, want the verdict and fixed false", got)
	}
}

// TestBadVerdictIsMalformed pins that a verdict outside accepted and rejected
// is a malformed report.
func TestBadVerdictIsMalformed(t *testing.T) {
	text := "```json\n{\"operationId\":\"op-1\",\"outcome\":\"complete\",\"summary\":\"reviewed\",\"baseSha\":\"base\",\"headSha\":\"head\",\"inputsAccessible\":true,\"findings\":[],\"findingAnswers\":[{\"id\":\"1/0\",\"fixed\":false,\"verdict\":\"maybe\"}]}\n```"
	if _, err := ParseFactoryReport(text, "op-1", "reviewer", "base", "head"); err == nil || !strings.Contains(err.Error(), "malformed report") {
		t.Fatalf("err = %v, want a malformed report", err)
	}
}

// TestAcceptedDisputeDoesNotSendBack pins that an accepted dispute clears the
// earlier finding while a rejected one still sends the round back.
func TestAcceptedDisputeDoesNotSendBack(t *testing.T) {
	i := repairReviewResponsesItem("accepted")
	if factoryRoundReviewSendsBack(i, i.Rounds[1]) {
		t.Fatal("an accepted dispute still sent the item back")
	}
	if !factoryRoundReviewClears(i, i.Rounds[1]) {
		t.Fatal("an accepted dispute did not clear the round")
	}
	if got := factoryRoundReviewSendBackCount(i, i.Rounds[1]); got != 0 {
		t.Fatalf("send-back count = %d, want 0", got)
	}
	if unfixed := factoryUnfixedEarlierFindings(i, i.Rounds[1]); len(unfixed) != 0 {
		t.Fatalf("unfixed earlier = %+v, want none", unfixed)
	}
	rejected := repairReviewResponsesItem("rejected")
	if !factoryRoundReviewSendsBack(rejected, rejected.Rounds[1]) {
		t.Fatal("a rejected dispute did not send the item back")
	}
}

// TestAcceptedDeferralGoesToBacklog pins that an accepted deferral of a
// should-fix finding is filed to the backlog through the review entry path.
func TestAcceptedDeferralGoesToBacklog(t *testing.T) {
	i := repairReviewResponsesItem("accepted")
	i.Rounds[1].Implementation.FindingResponses = []FindingResponse{{ID: "1/0", Status: "deferred", Reason: "belongs in a later change"}}
	if factoryRoundReviewSendsBack(i, i.Rounds[1]) {
		t.Fatal("an accepted deferral still sent the item back")
	}
	found := false
	for _, c := range backlogReviewCandidates(i) {
		if !c.Deferred || c.Round.Number != 1 || c.Index != 0 {
			continue
		}
		found = true
		entry := backlogReviewCreate(i, c)
		if entry.Tags[1] != backlogTagShouldFix {
			t.Fatalf("deferred entry tags = %v, want should-fix", entry.Tags)
		}
		if entry.RequestID != "review-finding:item:1:0" {
			t.Fatalf("deferred entry request id = %q", entry.RequestID)
		}
	}
	if !found {
		t.Fatalf("backlog candidates = %+v, want the accepted deferral", backlogReviewCandidates(i))
	}
}

// disputedRoundItem is an item at the implement step after round 1 reported a
// should-fix finding and each later round is a repeat review that answered it
// with the given verdict, its implementer disputing the finding. The reviews do
// not converge, so both the dispute and the not-converging stop apply.
func disputedRoundItem(verdicts ...string) FactoryItem {
	rounds := []FactoryRound{{
		Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-1", TreeSHA: "tree-1",
		Review: &FactoryReport{
			Outcome: "complete", InputsAccessible: true, BaseSHA: "base", HeadSHA: "head-1",
			Findings: []ReviewFinding{{Severity: "should-fix", Title: "the gate lets it through", Path: "web/gate.go", Line: 4, Body: "narrow the check"}},
		},
	}}
	for n, verdict := range verdicts {
		number := n + 2
		rounds = append(rounds, FactoryRound{
			Number: number, ApprovalRevision: 1, BaseSHA: "base",
			HeadSHA: fmt.Sprintf("head-%d", number), TreeSHA: fmt.Sprintf("tree-%d", number),
			Implementation: &FactoryReport{
				Outcome: "complete",
				FindingResponses: []FindingResponse{{
					ID: "1/0", Status: "disputed", Reason: fmt.Sprintf("the implementer's reason, round %d", number),
				}},
			},
			Review: &FactoryReport{
				Outcome: "complete", InputsAccessible: true, BaseSHA: "base", HeadSHA: fmt.Sprintf("head-%d", number),
				FindingAnswers: []FindingAnswer{{
					ID: "1/0", Fixed: false, Verdict: verdict, Reason: fmt.Sprintf("the reviewer's reason, round %d", number),
				}},
			},
		})
	}
	return convergenceItem(rounds...)
}

// TestTwoRejectedDisputesRaiseFindingDispute pins that two rejected dispute
// cycles on one finding raise finding_dispute with both reasons and three
// choices, instead of not_converging.
func TestTwoRejectedDisputesRaiseFindingDispute(t *testing.T) {
	got, e, err := AdvanceFactory(disputedRoundItem("rejected", "rejected"), FactoryObservation{}, factoryConvergenceNow)
	if err != nil {
		t.Fatal(err)
	}
	if e != nil || got.Decision == nil || got.Decision.Kind != factoryDisputeKind {
		t.Fatalf("effect=%+v decision=%+v, want finding_dispute", e, got.Decision)
	}
	reason := got.Decision.Reason
	for _, want := range []string{
		"the gate lets it through (web/gate.go): the implementer disputes it — the implementer's reason, round 3; the reviewer keeps it — the reviewer's reason, round 3",
	} {
		if !strings.Contains(reason, want) {
			t.Fatalf("the dispute reason %q lacks %q", reason, want)
		}
	}
	wantLabels := []string{factoryDisputeSideImplementer, factoryDisputeSideReviewer, factoryDisputeStop}
	if len(got.Decision.Choices) != len(wantLabels) {
		t.Fatalf("choices = %+v, want the three labels", got.Decision.Choices)
	}
	for n, label := range wantLabels {
		if got.Decision.Choices[n].Label != label {
			t.Fatalf("choice %d = %q, want %q", n, got.Decision.Choices[n].Label, label)
		}
	}
}

// TestOneRejectedDisputeStillRepairs pins that one rejected dispute cycle is
// not enough to stop for the person.
func TestOneRejectedDisputeStillRepairs(t *testing.T) {
	got, e, err := AdvanceFactory(disputedRoundItem("rejected"), FactoryObservation{}, factoryConvergenceNow)
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil {
		t.Fatalf("one rejected dispute raised decision %+v", got.Decision)
	}
	if e == nil || e.Kind != "implement" {
		t.Fatalf("effect=%+v, want another implement round", e)
	}
}

// disputeItemAtDecision is an item parked on a finding_dispute decision.
func disputeItemAtDecision(t *testing.T) FactoryItem {
	t.Helper()
	got, e, err := AdvanceFactory(disputedRoundItem("rejected", "rejected"), FactoryObservation{}, factoryConvergenceNow)
	if err != nil || e != nil || got.Decision == nil || got.Decision.Kind != factoryDisputeKind {
		t.Fatalf("effect=%+v decision=%+v err=%v, want finding_dispute", e, got.Decision, err)
	}
	return got
}

// TestSideWithImplementerWaivesFinding pins the first choice: the finding is
// waived for this approval, its history records it, and the round no longer
// sends the change back.
func TestSideWithImplementerWaivesFinding(t *testing.T) {
	i := disputeItemAtDecision(t)
	cmd := FactoryCommand{Kind: "answer", DecisionID: i.Decision.ID, Answer: factoryDisputeSideImplementer}
	if err := factoryApplyCommand(&i, cmd, factoryConvergenceNow); err != nil {
		t.Fatal(err)
	}
	waived := false
	for _, ev := range i.History {
		if ev.Kind == "finding_waived" && ev.Message == "1/0" {
			waived = true
		}
	}
	if !waived {
		t.Fatalf("the history has no finding_waived event for 1/0: %+v", i.History)
	}
	if !factoryWaivedFindings(i)["1/0"] {
		t.Fatal("the waived finding is not read for the current approval")
	}
	if factoryRoundReviewSendsBack(i, i.Rounds[2]) {
		t.Fatal("the waived finding still sends the round back")
	}
	if !factoryRoundReviewClears(i, i.Rounds[2]) {
		t.Fatal("the waived finding did not clear the round")
	}
}

// TestSideWithReviewerGrantsRoundWithReason pins the second choice: one more
// round is granted, carrying the reviewer's reason as the retry brief.
func TestSideWithReviewerGrantsRoundWithReason(t *testing.T) {
	i := disputeItemAtDecision(t)
	cmd := FactoryCommand{Kind: "answer", DecisionID: i.Decision.ID, Answer: factoryDisputeSideReviewer, RequestID: "req-1"}
	if err := factoryApplyCommand(&i, cmd, factoryConvergenceNow); err != nil {
		t.Fatal(err)
	}
	grant := i.Grants[len(i.Grants)-1]
	if grant.AdditionalRounds != 1 || grant.ID != "req-1" {
		t.Fatalf("grant = %+v, want one round under the request id", grant)
	}
	want := "The person sided with the reviewer on the gate lets it through: the reviewer's reason, round 3. Fix it as the reviewer describes."
	if grant.Reason != want {
		t.Fatalf("grant reason = %q, want %q", grant.Reason, want)
	}
	if i.Decision != nil {
		t.Fatalf("the decision was not cleared: %+v", i.Decision)
	}
}

// TestDisputeStopStops pins the third choice: the stop command's body runs.
func TestDisputeStopStops(t *testing.T) {
	i := disputeItemAtDecision(t)
	cmd := FactoryCommand{Kind: "answer", DecisionID: i.Decision.ID, Answer: factoryDisputeStop}
	if err := factoryApplyCommand(&i, cmd, factoryConvergenceNow); err != nil {
		t.Fatal(err)
	}
	if i.State != "stopping" || i.Decision != nil {
		t.Fatalf("state=%s decision=%+v, want stopping with no decision", i.State, i.Decision)
	}
}

// TestDisputeTakesPrecedenceOverNotConverging pins that the dispute stop is
// raised before not_converging when both rule would fire.
func TestDisputeTakesPrecedenceOverNotConverging(t *testing.T) {
	i := disputedRoundItem("rejected", "rejected")
	if !factoryReviewsNotConverging(factoryApprovalReviews(i)) {
		t.Fatal("the fixture does not also meet the not-converging rule")
	}
	got, e, err := AdvanceFactory(i, FactoryObservation{}, factoryConvergenceNow)
	if err != nil || e != nil || got.Decision == nil {
		t.Fatalf("effect=%+v decision=%+v err=%v", e, got.Decision, err)
	}
	if got.Decision.Kind != factoryDisputeKind {
		t.Fatalf("decision = %+v, want finding_dispute before not_converging", got.Decision)
	}
}
