package agent

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"

	"marshal/internal/acpwire"
)

// synthReviewAnswer builds a completed reviewer answer in the shape a strict
// structured-output provider returns.
func synthReviewAnswer(summary, counts, findings string) string {
	return synthReviewAnswerWithReason(summary, counts, findings, "")
}

// synthReviewAnswerWithReason adds the reviewer's reason for an empty list.
func synthReviewAnswerWithReason(summary, counts, findings, reason string) string {
	if counts == "" {
		counts = `"findingCounts": null,`
	} else {
		counts = `"findingCounts": ` + counts + `,`
	}
	return `{"outcome":"complete","summary":` + synthJSONString(summary) + `,"question":"","reason":"","inputsAccessible":true,` + counts + `"findings":[` + findings + `],"noFindingsReason":` + synthJSONString(reason) + `}`
}

func synthJSONString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func synthReviewFinding(severity, title string) string {
	return `{"severity":` + synthJSONString(severity) + `,"title":` + synthJSONString(title) + `,"path":"a.go","line":1,"body":"","outsideRepair":false}`
}

// TestAReviewThatLosesItsFindingsIsAskedAgain pins the real shape the issue
// reported: the summary names five should-fix findings, the counts say five,
// and the list is empty. The repair turn names both numbers and the second
// answer is kept.
func TestAReviewThatLosesItsFindingsIsAskedAgain(t *testing.T) {
	lost := synthReviewAnswer("The change leaves five should-fix findings standing.", `{"blocking":0,"shouldFix":5,"nit":9}`, "")
	fixed := synthReviewAnswer("One should-fix finding remains.", `{"blocking":0,"shouldFix":1,"nit":0}`, synthReviewFinding("should-fix", "The error is ignored"))
	p := newSynthProvider(synthCapsStructured, synthStep{text: lost}, synthStep{text: fixed})

	res := mustSynth(t, p, acpwire.SynthesizeReportParams{Role: "reviewer", FinalMessage: "The change leaves five should-fix findings standing."})
	if res.Attempts != 2 {
		t.Fatalf("Attempts = %d, want 2", res.Attempts)
	}
	if len(p.reqs) != 2 {
		t.Fatalf("requests = %d, want the bounded repair retry", len(p.reqs))
	}
	if len(res.Findings) != 1 || res.Findings[0].Title != "The error is ignored" {
		t.Fatalf("findings = %+v, want the repaired list", res.Findings)
	}
	repair := p.reqs[1].Messages[3].Content
	if !strings.Contains(repair, "findingCounts says 5 should-fix, but findings lists 0") {
		t.Fatalf("repair prompt = %q, want both numbers named", repair)
	}
	if !strings.Contains(repair, "list every finding the review reports as standing") {
		t.Fatalf("repair prompt = %q, want it to say what is missing", repair)
	}
}

// TestAReviewThatLosesThemTwiceIsRefused pins C2: a list still short of
// serious findings after the repair attempt is refused, never accepted as
// clean.
func TestAReviewThatLosesThemTwiceIsRefused(t *testing.T) {
	lost := synthReviewAnswer("Five should-fix findings remain.", `{"blocking":0,"shouldFix":5,"nit":9}`, "")
	p := newSynthProvider(synthCapsStructured, synthStep{text: lost}, synthStep{text: lost})

	err := wantSynthError(t, p, acpwire.SynthesizeReportParams{Role: "reviewer", FinalMessage: "Five should-fix findings remain."})
	if !strings.Contains(err.Error(), "findingCounts says 5 should-fix, but findings lists 0") {
		t.Fatalf("error = %v, want the missing findings named", err)
	}
	if len(p.reqs) != synthesizeMaxAttempts {
		t.Fatalf("requests = %d, want exactly %d", len(p.reqs), synthesizeMaxAttempts)
	}
}

// TestAListShortOfNitsIsAcceptedTheSecondTime pins C3: a list short only of
// nits is sent back once, and the second answer is accepted.
func TestAListShortOfNitsIsAcceptedTheSecondTime(t *testing.T) {
	short := synthReviewAnswer("Some tidying remains.", `{"blocking":0,"shouldFix":0,"nit":2}`, synthReviewFinding("nit", "Tidy the comment"))
	p := newSynthProvider(synthCapsStructured, synthStep{text: short}, synthStep{text: short})

	res := mustSynth(t, p, acpwire.SynthesizeReportParams{Role: "reviewer", FinalMessage: "One nit remains."})
	if res.Attempts != 2 {
		t.Fatalf("Attempts = %d, want 2", res.Attempts)
	}
	if len(p.reqs) != 2 {
		t.Fatalf("requests = %d, want the one repair retry", len(p.reqs))
	}
	if len(res.Findings) != 1 || res.Findings[0].Severity != "nit" {
		t.Fatalf("findings = %+v, want the listed nit kept", res.Findings)
	}
	if got := p.reqs[1].Messages[3].Content; !strings.Contains(got, "findingCounts says 2 nit, but findings lists 1") {
		t.Fatalf("repair prompt = %q, want the nit count named", got)
	}
}

// TestALongerListThanTheCountIsAccepted pins C4: a model that counted nine
// nits as seven and listed all nine must not be refused.
func TestALongerListThanTheCountIsAccepted(t *testing.T) {
	longer := synthReviewAnswer("Nits listed.", `{"blocking":0,"shouldFix":0,"nit":1}`,
		synthReviewFinding("nit", "First nit")+","+synthReviewFinding("nit", "Second nit"))
	p := newSynthProvider(synthCapsStructured, synthStep{text: longer})

	res := mustSynth(t, p, acpwire.SynthesizeReportParams{Role: "reviewer", FinalMessage: "Two nits."})
	if res.Attempts != 1 {
		t.Fatalf("Attempts = %d, want 1", res.Attempts)
	}
	if len(res.Findings) != 2 {
		t.Fatalf("findings = %+v, want both kept", res.Findings)
	}
}

// TestAShouldFixListedAsBlockingIsNotMissing pins that a finding listed under
// the more serious of blocking and should-fix counts as present.
func TestAShouldFixListedAsBlockingIsNotMissing(t *testing.T) {
	answer := synthReviewAnswer("One should-fix finding.", `{"blocking":0,"shouldFix":1,"nit":0}`,
		synthReviewFinding("blocking", "The error is ignored"))
	p := newSynthProvider(synthCapsStructured, synthStep{text: answer})

	res := mustSynth(t, p, acpwire.SynthesizeReportParams{Role: "reviewer", FinalMessage: "One should-fix finding."})
	if res.Attempts != 1 {
		t.Fatalf("Attempts = %d, want 1: the listed blocking finding answers the should-fix count", res.Attempts)
	}
	if len(res.Findings) != 1 || res.Findings[0].Severity != "blocking" {
		t.Fatalf("findings = %+v, want the reviewer's blocking severity kept", res.Findings)
	}
}

// TestCountsMissingFromAnAnswerAreNotAnError pins that a provider which
// ignores the schema and leaves the counts out skips the check rather than
// failing the report.
func TestCountsMissingFromAnAnswerAreNotAnError(t *testing.T) {
	answer := synthReviewAnswer("One should-fix finding.", "", synthReviewFinding("should-fix", "The error is ignored"))
	p := newSynthProvider(synthCapsStructured, synthStep{text: answer})
	res := mustSynth(t, p, acpwire.SynthesizeReportParams{Role: "reviewer", FinalMessage: "One should-fix finding."})
	if res.Attempts != 1 || len(res.Findings) != 1 {
		t.Fatalf("result = %+v, want the answer accepted with its finding", res)
	}
}

// TestTheCountComesBeforeTheListInTheSchema pins that findingCounts is
// required and sits directly after outcome and before summary in both the
// required list and the properties, so a model writing in schema order
// commits to the count before it lists.
func TestTheCountComesBeforeTheListInTheSchema(t *testing.T) {
	var schema struct {
		Required   []string                   `json:"required"`
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal([]byte(synthesizeReviewerSchema), &schema); err != nil {
		t.Fatalf("the reviewer schema is not valid JSON: %v", err)
	}
	wantOrder := []string{"outcome", "findingCounts", "summary"}
	if len(schema.Required) < 3 || schema.Required[0] != wantOrder[0] || schema.Required[1] != wantOrder[1] || schema.Required[2] != wantOrder[2] {
		t.Fatalf("required = %v, want outcome, findingCounts, summary first", schema.Required)
	}
	raw := synthesizeReviewerSchema
	outcomeAt := strings.Index(raw, `"outcome":`)
	countsAt := strings.Index(raw, `"findingCounts":`)
	summaryAt := strings.Index(raw, `"summary":`)
	if outcomeAt < 0 || countsAt < 0 || summaryAt < 0 || !(outcomeAt < countsAt && countsAt < summaryAt) {
		t.Fatalf("schema properties order is outcome(%d) findingCounts(%d) summary(%d), want counts between them", outcomeAt, countsAt, summaryAt)
	}
	var counts struct {
		Type       string                     `json:"type"`
		Required   []string                   `json:"required"`
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(schema.Properties["findingCounts"], &counts); err != nil {
		t.Fatalf("findingCounts schema: %v", err)
	}
	if counts.Type != "object" || strings.Join(counts.Required, ",") != "blocking,shouldFix,nit" {
		t.Fatalf("findingCounts = %+v, want an object requiring blocking, shouldFix and nit", counts)
	}
	for _, name := range []string{"blocking", "shouldFix", "nit"} {
		if !strings.Contains(string(counts.Properties[name]), `"integer"`) {
			t.Fatalf("findingCounts.%s = %s, want an integer", name, counts.Properties[name])
		}
	}
	rules := synthesizeSystemPrompt(acpwire.SynthesizeRoleReviewer)
	countRule := "First count the findings that still stand in the turn, by severity, into findingCounts; then list every one of them in findings."
	if !strings.Contains(rules, countRule) {
		t.Fatal("the reviewer rules do not carry the count-before-list rule")
	}
	if strings.Index(rules, countRule) > strings.Index(rules, "Quote the reviewer's own title") {
		t.Fatal("the count rule does not come before the rule about titles")
	}
}

// TestAnInaccessibleReviewNeedsNoCounts pins that a review that could not read
// what it needed is not asked to count findings it never stood behind.
func TestAnInaccessibleReviewNeedsNoCounts(t *testing.T) {
	inaccessible := `{"outcome":"complete","summary":"Could not read the diff.","question":"","reason":"the diff was truncated","inputsAccessible":false,"findingCounts":{"blocking":3,"shouldFix":0,"nit":0},"findings":[]}`
	p := newSynthProvider(synthCapsStructured, synthStep{text: inaccessible})
	res := mustSynth(t, p, acpwire.SynthesizeReportParams{Role: "reviewer", FinalMessage: "I could not read the diff."})
	if res.Attempts != 1 {
		t.Fatalf("Attempts = %d, want 1: an inaccessible review skips the count check", res.Attempts)
	}
	if res.InputsAccessible == nil || *res.InputsAccessible {
		t.Fatalf("InputsAccessible = %v, want false preserved", res.InputsAccessible)
	}
}

// TestTheCountsNeverLeaveTheHost pins that the counts and the no-findings
// reason are read from the model's answer and not carried in the report the
// host returns.
func TestTheCountsNeverLeaveTheHost(t *testing.T) {
	answer := synthReviewAnswer("One should-fix finding.", `{"blocking":0,"shouldFix":1,"nit":0}`,
		synthReviewFinding("should-fix", "The error is ignored"))
	p := newSynthProvider(synthCapsStructured, synthStep{text: answer})
	res := mustSynth(t, p, acpwire.SynthesizeReportParams{Role: "reviewer", FinalMessage: "One should-fix finding."})
	encoded := string(mustMarshal(t, res))
	for _, forbidden := range []string{"findingCounts", "noFindingsReason"} {
		if strings.Contains(encoded, forbidden) {
			t.Fatalf("the host's report carries %q: %s", forbidden, encoded)
		}
	}
}

// TestCountsCompareTrimmedSeverity pins that a finding whose severity carries
// padding counts under its severity, as normalization trims it rather than
// counting it as none and refusing an answer the normalizer accepts.
func TestCountsCompareTrimmedSeverity(t *testing.T) {
	answer := synthReviewAnswer("One should-fix finding.", `{"blocking":0,"shouldFix":1,"nit":0}`,
		synthReviewFinding("should-fix ", "The error is ignored"))
	p := newSynthProvider(synthCapsStructured, synthStep{text: answer})
	res := mustSynth(t, p, acpwire.SynthesizeReportParams{Role: "reviewer", FinalMessage: "One should-fix finding."})
	if res.Attempts != 1 {
		t.Fatalf("Attempts = %d, want 1: the padded severity counts as should-fix", res.Attempts)
	}
	if len(res.Findings) != 1 || res.Findings[0].Severity != "should-fix" {
		t.Fatalf("findings = %+v, want the trimmed should-fix finding kept", res.Findings)
	}
}

// TestADowngradedProviderStillGetsItsDoubtAndRepair pins that a provider which
// rejects json_schema spends a mechanism retry, not an answer attempt: its
// first parsed answer is still asked about when the review names findings and
// still gets the one repair turn.
func TestADowngradedProviderStillGetsItsDoubtAndRepair(t *testing.T) {
	empty := synthReviewAnswer("Five should-fix findings remain.", `{"blocking":0,"shouldFix":0,"nit":0}`, "")
	listed := synthReviewAnswer("One should-fix finding remains.", `{"blocking":0,"shouldFix":1,"nit":0}`,
		synthReviewFinding("should-fix", "The error is ignored"))
	p := newSynthProvider(synthCapsStructured,
		synthStep{err: errors.New("400 Bad Request: response_format json_schema is not supported by this model"), errAtOpen: true},
		synthStep{text: empty},
		synthStep{text: listed},
	)
	res := mustSynth(t, p, acpwire.SynthesizeReportParams{Role: "reviewer", FinalMessage: "Five should-fix findings remain."})
	if res.Attempts != 2 {
		t.Fatalf("Attempts = %d, want 2: the downgrade spends no answer attempt and the repair is the second", res.Attempts)
	}
	if len(p.reqs) != 3 {
		t.Fatalf("requests = %d, want 3: downgrade, first answer, repair", len(p.reqs))
	}
	if len(res.Findings) != 1 || res.Findings[0].Title != "The error is ignored" {
		t.Fatalf("findings = %+v, want the repaired list kept", res.Findings)
	}
	repair := p.reqs[2].Messages[len(p.reqs[2].Messages)-1].Content
	if !strings.Contains(repair, "The turn names findings, but findings is empty.") {
		t.Fatalf("repair prompt = %q, want the doubt question on the downgraded provider's first answer", repair)
	}
}

// TestAnEmptyListIsDoubtedWhenTheReviewNamesFindings pins C5: an empty list
// with a zero count where the review's own words name standing findings is
// asked about once, and the second answer with the list is accepted.
func TestAnEmptyListIsDoubtedWhenTheReviewNamesFindings(t *testing.T) {
	empty := synthReviewAnswer("Five should-fix findings remain.", `{"blocking":0,"shouldFix":0,"nit":0}`, "")
	listed := synthReviewAnswer("One should-fix finding remains.", `{"blocking":0,"shouldFix":1,"nit":0}`,
		synthReviewFinding("should-fix", "The error is ignored"))
	p := newSynthProvider(synthCapsStructured, synthStep{text: empty}, synthStep{text: listed})

	res := mustSynth(t, p, acpwire.SynthesizeReportParams{Role: "reviewer", FinalMessage: "Five should-fix findings remain."})
	if res.Attempts != 2 {
		t.Fatalf("Attempts = %d, want 2", res.Attempts)
	}
	if len(res.Findings) != 1 {
		t.Fatalf("findings = %+v, want the listed finding kept", res.Findings)
	}
	repair := p.reqs[1].Messages[3].Content
	want := "The turn names findings, but findings is empty. List each one that still stands, or set noFindingsReason to why none does"
	if !strings.Contains(repair, want) {
		t.Fatalf("repair prompt = %q, want the doubt question", repair)
	}
	if !strings.Contains(repair, "Five should-fix findings remain.") {
		t.Fatalf("repair prompt = %q, want it to quote the matching line", repair)
	}
}

// TestAReasonForNoFindingsIsAccepted pins that a reviewer's reason why
// nothing stands answers the doubt, on the first answer or after it.
func TestAReasonForNoFindingsIsAccepted(t *testing.T) {
	counts := `{"blocking":0,"shouldFix":0,"nit":0}`
	reason := "Every finding from the earlier round is fixed in this repair."

	t.Run("given at once", func(t *testing.T) {
		answer := synthReviewAnswerWithReason("Five should-fix findings remain.", counts, "", reason)
		p := newSynthProvider(synthCapsStructured, synthStep{text: answer})
		res := mustSynth(t, p, acpwire.SynthesizeReportParams{Role: "reviewer", FinalMessage: "Five should-fix findings remain."})
		if res.Attempts != 1 || len(res.Findings) != 0 {
			t.Fatalf("result = %+v, want the empty list accepted with its reason", res)
		}
	})

	t.Run("given after the doubt", func(t *testing.T) {
		empty := synthReviewAnswer("Five should-fix findings remain.", counts, "")
		withReason := synthReviewAnswerWithReason("No finding stands.", counts, "", reason)
		p := newSynthProvider(synthCapsStructured, synthStep{text: empty}, synthStep{text: withReason})
		res := mustSynth(t, p, acpwire.SynthesizeReportParams{Role: "reviewer", FinalMessage: "Five should-fix findings remain."})
		if res.Attempts != 2 || len(res.Findings) != 0 {
			t.Fatalf("result = %+v, want the reasoned empty list accepted after the doubt", res)
		}
	})
}

// TestNoBlockingFindingsIsNotDoubted pins that a sentence saying none stands
// is not a match, even though it names blocking findings.
func TestNoBlockingFindingsIsNotDoubted(t *testing.T) {
	answer := synthReviewAnswer("No blocking findings.", `{"blocking":0,"shouldFix":0,"nit":0}`, "")
	p := newSynthProvider(synthCapsStructured, synthStep{text: answer})
	res := mustSynth(t, p, acpwire.SynthesizeReportParams{Role: "reviewer", FinalMessage: "No blocking findings."})
	if res.Attempts != 1 || len(p.reqs) != 1 {
		t.Fatalf("Attempts = %d, requests = %d, want the clean review accepted at once", res.Attempts, len(p.reqs))
	}
}

// TestAllFixedIsNotDoubted pins that a sentence about findings that are fixed
// is skipped, so a clean repair review costs no extra request.
func TestAllFixedIsNotDoubted(t *testing.T) {
	answer := synthReviewAnswer("All should-fix findings are fixed.", `{"blocking":0,"shouldFix":0,"nit":0}`, "")
	p := newSynthProvider(synthCapsStructured, synthStep{text: answer})
	res := mustSynth(t, p, acpwire.SynthesizeReportParams{Role: "reviewer", FinalMessage: "All should-fix findings are fixed."})
	if res.Attempts != 1 || len(p.reqs) != 1 {
		t.Fatalf("Attempts = %d, requests = %d, want the fixed findings accepted at once", res.Attempts, len(p.reqs))
	}
}

// TestTheDoubtQuotesFewShortLines pins that the doubt quotes at most five
// matching lines, each cut to 200 characters.
func TestTheDoubtQuotesFewShortLines(t *testing.T) {
	var lines []string
	for i := 0; i < 8; i++ {
		lines = append(lines, "blocking finding "+strconv.Itoa(i)+": "+strings.Repeat("x", 250))
	}
	err := synthesizeCheckFindings(synthesizeReviewCheck{FindingCounts: &synthesizeFindingCounts{}},
		nil, "Reviewed.", strings.Join(lines, "\n"), false)
	if err == nil {
		t.Fatal("want the doubt error")
	}
	const prefix = "The turn names findings, but findings is empty. List each one that still stands, or set noFindingsReason to why none does: "
	if !strings.HasPrefix(err.Error(), prefix) {
		t.Fatalf("error = %q, want it to start with the doubt question", err)
	}
	quoted := strings.Split(strings.TrimPrefix(err.Error(), prefix), "; ")
	if len(quoted) != 5 {
		t.Fatalf("quoted %d lines, want at most 5", len(quoted))
	}
	for _, line := range quoted {
		if n := len([]rune(line)); n > 200 {
			t.Fatalf("quoted line is %d runes, want at most 200: %q", n, line)
		}
		if !strings.HasSuffix(line, "…") {
			t.Fatalf("long line was cut without an ellipsis: %q", line)
		}
	}
}

// TestACleanReviewCostsOneRequest pins that a review that found nothing and
// says nothing about findings is accepted at once, with no doubt request.
func TestACleanReviewCostsOneRequest(t *testing.T) {
	answer := synthReviewAnswer("Reviewed the change; nothing stands.", `{"blocking":0,"shouldFix":0,"nit":0}`, "")
	p := newSynthProvider(synthCapsStructured, synthStep{text: answer})
	res := mustSynth(t, p, acpwire.SynthesizeReportParams{Role: "reviewer", FinalMessage: "LGTM."})
	if res.Attempts != 1 || len(p.reqs) != 1 {
		t.Fatalf("Attempts = %d, requests = %d, want the clean review accepted at once", res.Attempts, len(p.reqs))
	}
}

// TestNoFindingsReasonFollowsFindingsInSchema pins that noFindingsReason is
// required and sits after findings.
func TestNoFindingsReasonFollowsFindingsInSchema(t *testing.T) {
	var schema struct {
		Required   []string                   `json:"required"`
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal([]byte(synthesizeReviewerSchema), &schema); err != nil {
		t.Fatalf("the reviewer schema is not valid JSON: %v", err)
	}
	required := strings.Join(schema.Required, ",")
	if !strings.Contains(required, "findings,noFindingsReason,findingAnswers") {
		t.Fatalf("required = %v, want noFindingsReason directly after findings", schema.Required)
	}
	raw := synthesizeReviewerSchema
	findingsAt := strings.Index(raw, `"findings":`)
	reasonAt := strings.Index(raw, `"noFindingsReason":`)
	answersAt := strings.Index(raw, `"findingAnswers":`)
	if findingsAt < 0 || reasonAt < 0 || answersAt < 0 || !(findingsAt < reasonAt && reasonAt < answersAt) {
		t.Fatalf("schema property order findings(%d) noFindingsReason(%d) findingAnswers(%d), want the reason after findings", findingsAt, reasonAt, answersAt)
	}
	if strings.TrimSpace(string(schema.Properties["noFindingsReason"])) != `{"type": "string"}` {
		t.Fatalf("noFindingsReason = %s, want a string", schema.Properties["noFindingsReason"])
	}
}
