package bridge

import (
	"strings"
	"testing"
	"time"
)

// operationIDAnchor is the text a report-fields line quotes an ID with.
func operationIDAnchor(id string) string {
	return `operationId ("` + id + `"`
}

// reportFieldsLine returns the line of a prompt that names the report fields.
func reportFieldsLine(t *testing.T, prompt string) string {
	t.Helper()
	for _, line := range strings.Split(prompt, "\n") {
		if strings.HasPrefix(line, "Finish with a fenced JSON block containing ") {
			return line
		}
	}
	t.Fatalf("no report-fields line in %q", prompt)
	return ""
}

// A worker resumed for round 2 still holds its round 1 report in context, so
// the report-fields line must carry this effect's ID, not leave the worker to
// find it at the top of a long prompt.
func TestFactoryReportFieldsQuoteTheCurrentOperationID(t *testing.T) {
	i := loopItem()
	i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, HeadSHA: "head-1"}}
	round1 := factoryNext(&i, "implement", "implementer", 1, time.Now())
	round2 := factoryNext(&i, "implement", "implementer", 2, time.Now())
	if round1.ID == round2.ID {
		t.Fatalf("rounds share an effect ID %q", round1.ID)
	}

	implement, err := BuildFactoryPrompt(i, *round2)
	if err != nil {
		t.Fatal(err)
	}
	line := reportFieldsLine(t, implement)
	if !strings.Contains(line, operationIDAnchor(round2.ID)) || strings.Contains(line, round1.ID) || !strings.Contains(line, "never copy an operation ID from an earlier report") {
		t.Fatalf("round 2 implement report line does not quote %q: %s", round2.ID, line)
	}

	review := factoryNext(&i, "review", "reviewer", 2, time.Now())
	reviewPrompt, err := BuildFactoryPrompt(i, *review)
	if err != nil {
		t.Fatal(err)
	}
	if line := reportFieldsLine(t, reviewPrompt); !strings.Contains(line, operationIDAnchor(review.ID)) {
		t.Fatalf("review report line does not quote %q: %s", review.ID, line)
	}

	delegated := FactoryDelegatedTurn{EffectID: round2.ID, ContinuationID: "cont-9"}
	continuation, err := BuildFactoryContinuationPrompt(i, *round2, delegated, nil)
	if err != nil {
		t.Fatal(err)
	}
	line = reportFieldsLine(t, continuation)
	if !strings.Contains(line, operationIDAnchor(round2.ID)) || !strings.Contains(line, `continuationId ("cont-9")`) {
		t.Fatalf("continuation report line does not quote %q: %s", round2.ID, line)
	}
}

func reviewReportWithFindings(findings string) string {
	return "```json\n{\"operationId\":\"op-1\",\"outcome\":\"complete\",\"summary\":\"reviewed\",\"baseSha\":\"base\",\"headSha\":\"head\",\"inputsAccessible\":true,\"findings\":" + findings + "}\n```"
}

func parseReview(t *testing.T, findings string) (FactoryReport, error) {
	t.Helper()
	return ParseFactoryReport(reviewReportWithFindings(findings), "op-1", "reviewer", "base", "head")
}

func TestParseFactoryReportDerivesAMissingFindingTitle(t *testing.T) {
	long := strings.Repeat("alpha beta ", 20)
	report, err := parseReview(t, `[
		{"severity":"should-fix","body":"\n  \n  The cache is never invalidated.  \nSecond line."},
		{"severity":"blocking","title":"   ","body":"`+long+`"},
		{"severity":"nit","title":"kept","body":"ignored"}]`)
	if err != nil {
		t.Fatalf("a finding without a title lost the review: %v", err)
	}
	if len(report.Findings) != 3 {
		t.Fatalf("findings=%+v", report.Findings)
	}
	if got := report.Findings[0].Title; got != "The cache is never invalidated." {
		t.Fatalf("title=%q, want the body's first non-empty line", got)
	}
	cut := report.Findings[1].Title
	if !strings.HasSuffix(cut, "…") || len([]rune(cut)) > factoryFindingTitleMaxRunes || !strings.HasPrefix(long, strings.TrimSuffix(cut, "…")) {
		t.Fatalf("long title=%q (%d runes)", cut, len([]rune(cut)))
	}
	if body := strings.TrimSuffix(cut, "…"); !strings.HasSuffix(body, "beta") && !strings.HasSuffix(body, "alpha") {
		t.Fatalf("title %q was not cut at a word boundary", cut)
	}
	if report.Findings[2].Title != "kept" {
		t.Fatalf("a given title was replaced: %+v", report.Findings[2])
	}
}

// A finding with neither title nor body cannot be shown. A nit is dropped; a
// blocking or should-fix finding must not silently vanish, so it rejects.
func TestParseFactoryReportBlankFindingRule(t *testing.T) {
	report, err := parseReview(t, `[{"severity":"nit","title":" ","body":"  "},{"severity":"blocking","title":"real"}]`)
	if err != nil {
		t.Fatalf("a blank nit rejected the review: %v", err)
	}
	if len(report.Findings) != 1 || report.Findings[0].Title != "real" {
		t.Fatalf("findings=%+v, want only the real one", report.Findings)
	}
	for _, severity := range []string{"blocking", "should-fix", "huge"} {
		_, err := parseReview(t, `[{"severity":"`+severity+`","title":"","body":""}]`)
		if err == nil || !strings.Contains(err.Error(), "review finding requires title") {
			t.Fatalf("%s: err=%v, want a rejection", severity, err)
		}
	}
	// Every finding blank and dropped still leaves a complete review with none.
	report, err = parseReview(t, `[{"severity":"nit"}]`)
	if err != nil || report.Findings == nil || len(report.Findings) != 0 {
		t.Fatalf("report=%+v err=%v", report, err)
	}
}

// The bridge's rejection of another operation's ID is what stops a stale
// message being read as fresh; the prompt fix must not loosen it.
func TestParseFactoryReportStillRejectsAMismatchedOperationID(t *testing.T) {
	for _, role := range []string{"reviewer", "implementer"} {
		stale := strings.Replace(reviewReportWithFindings(`[]`), `"op-1"`, `"op-0"`, 1)
		_, err := ParseFactoryReport(stale, "op-1", role, "base", "head")
		if err == nil || !strings.Contains(err.Error(), "report operation does not match") {
			t.Fatalf("%s: err=%v, want the mismatch rejection", role, err)
		}
	}
}
