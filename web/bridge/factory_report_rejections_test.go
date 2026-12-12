package bridge

import (
	"strings"
	"testing"
	"time"
)

// reportFieldsLine returns the line of a prompt that closes with what the
// worker's plain-markdown report must carry.
func reportFieldsLine(t *testing.T, prompt, kind string) string {
	t.Helper()
	anchor := reportFieldsAnchor(kind)
	for _, line := range strings.Split(prompt, "\n") {
		if strings.HasPrefix(line, anchor) {
			return line
		}
	}
	t.Fatalf("no report-fields line in %q", prompt)
	return ""
}

// Under Mode A the identifiers a report carries are the bridge's to stamp, so
// no prompt asks the worker for one — not for a resumed round, a review, or a
// continuation. The rejection of a stale ID stays in the legacy parser, which
// is what stops an old JSON report being read as fresh.
func TestFactoryPromptsAskForNoReportIdentifiers(t *testing.T) {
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
	if line := reportFieldsLine(t, implement, "implement"); strings.Contains(line, round1.ID) || strings.Contains(line, round2.ID) || strings.Contains(line, "operationId") {
		t.Fatalf("round 2 implement report line still quotes an operation ID: %s", line)
	}

	review := factoryNext(&i, "review", "reviewer", 2, time.Now())
	reviewPrompt, err := BuildFactoryPrompt(i, *review)
	if err != nil {
		t.Fatal(err)
	}
	if line := reportFieldsLine(t, reviewPrompt, "review"); strings.Contains(line, "operationId") || strings.Contains(line, review.ID) {
		t.Fatalf("review report line still quotes an operation ID: %s", line)
	}

	// The continuation keeps its "Continuation ID:" header line, because crash
	// recovery matches on it (decision D9), but the report fields ask for none.
	delegated := FactoryDelegatedTurn{EffectID: round2.ID, ContinuationID: "cont-9"}
	continuation, err := BuildFactoryContinuationPrompt(i, *round2, delegated, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(continuation, "Continuation ID: cont-9\n") {
		t.Fatalf("the continuation prompt lost its structural Continuation ID line: %s", continuation)
	}
	if line := reportFieldsLine(t, continuation, "implement"); strings.Contains(line, "continuationId") || strings.Contains(line, "operationId") {
		t.Fatalf("continuation report line still quotes identifiers: %s", line)
	}
	for _, prompt := range []string{implement, reviewPrompt, continuation} {
		for _, unwanted := range []string{"fenced JSON", "never copy an operation ID from an earlier report"} {
			if strings.Contains(prompt, unwanted) {
				t.Fatalf("a prompt still asks for %q:\n%s", unwanted, prompt)
			}
		}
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
