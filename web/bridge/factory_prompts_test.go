package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFactoryPromptCompletion(t *testing.T) {
	valid := "```json\n{\"operationId\":\"op-1\",\"outcome\":\"complete\",\"summary\":\"Implemented and tested\",\"narration\":{\"issue\":\"the issue\",\"approach\":\"the approach\"}}\n```"
	for _, tc := range []struct {
		name, text, role, base, head string
		ok                           bool
	}{
		{"implementation", valid, "implementer", "", "", true},
		{"wrong operation", strings.Replace(valid, "op-1", "op-old", 1), "implementer", "", "", false},
		{"missing summary", strings.Replace(valid, "Implemented and tested", "", 1), "implementer", "", "", false},
		{"needs input", "```json\n{\"operationId\":\"op-1\",\"outcome\":\"needs_input\",\"question\":\"What next?\",\"reason\":\"infrastructure_suspected\"}\n```", "implementer", "", "", true},
		{"malformed review", "```json\n{\"operationId\":\"op-1\",\"outcome\":\"complete\",\"summary\":\"reviewed\",\"baseSha\":\"base\",\"headSha\":\"head\",\"inputsAccessible\":true}\n```", "reviewer", "base", "head", false},
		{"review inaccessible", "```json\n{\"operationId\":\"op-1\",\"outcome\":\"complete\",\"summary\":\"reviewed\",\"baseSha\":\"base\",\"headSha\":\"head\",\"inputsAccessible\":false,\"findings\":[]}\n```", "reviewer", "base", "head", false},
		{"review complete", "```json\n{\"operationId\":\"op-1\",\"outcome\":\"complete\",\"summary\":\"reviewed\",\"baseSha\":\"base\",\"headSha\":\"head\",\"inputsAccessible\":true,\"findings\":[]}\n```", "reviewer", "base", "head", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseFactoryReport(tc.text, "op-1", tc.role, tc.base, tc.head)
			if (err == nil) != tc.ok {
				t.Fatalf("err=%v, want success=%v", err, tc.ok)
			}
		})
	}
}

func TestFactoryPromptResultStopReason(t *testing.T) {
	for _, reason := range []string{"end_turn", "cancelled", "max_tokens", "unexpected"} {
		t.Run(reason, func(t *testing.T) {
			tr := &captureTransport{results: map[string]json.RawMessage{"session/prompt": json.RawMessage(`{"stopReason":"` + reason + `"}`)}}
			r := newStackTestRegistry(t, tr)
			r.track("s-1", AgentPath(t.TempDir()))
			got, err := r.PromptResult(context.Background(), "s-1", "hello")
			if err != nil || got.StopReason != reason {
				t.Fatalf("result=%+v err=%v", got, err)
			}
			if err := r.Prompt(context.Background(), "s-1", "ordinary caller"); err != nil {
				t.Fatalf("Prompt changed signature behavior: %v", err)
			}
		})
	}
}
func TestFactoryPromptDispatchedRepairUsesPreviousRound(t *testing.T) {
	i := loopItem()
	i.Rounds = []FactoryRound{{Number: 1, HeadSHA: "prior-head", CI: &FactoryCI{HeadSHA: "prior-head", Complete: true, Checks: []FactoryCheck{{Key: FactoryCheckKey{Kind: "check_run", Name: "build", AppID: 1}, Conclusion: "failure", LogTail: "compile failed"}}}, Review: &FactoryReport{Findings: []ReviewFinding{{Title: "broken API", Severity: "blocking"}}}}}
	e := factoryNext(&i, "implement", "implementer", 2, time.Now())
	prompt, err := BuildFactoryPrompt(i, *e)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, "prior-head") || !strings.Contains(prompt, "compile failed") || !strings.Contains(prompt, "broken API") {
		t.Fatalf("dispatched repair lost evidence: %s", prompt)
	}
}

// narrationReportText builds a completed implementer report whose narration
// field is the given raw JSON, omitted when empty.
func narrationReportText(narration string) string {
	field := ""
	if narration != "" {
		field = `,"narration":` + narration
	}
	return "```json\n{\"operationId\":\"op-1\",\"outcome\":\"complete\",\"summary\":\"implemented\"" + field + "}\n```"
}

func narrationReportFor(t *testing.T, n *FactoryNarration) string {
	t.Helper()
	raw, err := json.Marshal(n)
	if err != nil {
		t.Fatal(err)
	}
	return narrationReportText(string(raw))
}

func excerptPathReport(t *testing.T, path string) string {
	t.Helper()
	return excerptReport(t, path, "", "x")
}

func excerptReport(t *testing.T, path, lang, code string) string {
	t.Helper()
	quotedPath, err := json.Marshal(path)
	if err != nil {
		t.Fatal(err)
	}
	quotedLang, err := json.Marshal(lang)
	if err != nil {
		t.Fatal(err)
	}
	quotedCode, err := json.Marshal(code)
	if err != nil {
		t.Fatal(err)
	}
	return narrationReportText(`{"issue":"i","approach":"a","excerpts":[{"path":` + string(quotedPath) + `,"lang":` + string(quotedLang) + `,"code":` + string(quotedCode) + `}]}`)
}

func TestParseFactoryReportRequiresNarrationForCompletedImplementer(t *testing.T) {
	for _, tc := range []struct{ name, narration, want string }{
		{"missing", "", "narration"},
		{"null", "null", "narration"},
		{"empty object", "{}", "issue"},
		{"empty issue", `{"issue":"","approach":"a"}`, "issue"},
		{"empty approach", `{"issue":"i","approach":""}`, "approach"},
		{"whitespace approach", `{"issue":"i","approach":"  "}`, "approach"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseFactoryReport(narrationReportText(tc.narration), "op-1", "implementer", "", "")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err=%v, want mention of %q", err, tc.want)
			}
		})
	}
}

func TestParseFactoryReportNarrationRequirementByRole(t *testing.T) {
	review := "```json\n{\"operationId\":\"op-1\",\"outcome\":\"complete\",\"summary\":\"reviewed\",\"baseSha\":\"base\",\"headSha\":\"head\",\"inputsAccessible\":true,\"findings\":[]}\n```"
	if _, err := ParseFactoryReport(review, "op-1", "reviewer", "base", "head"); err != nil {
		t.Fatalf("reviewer report required a narration: %v", err)
	}
	needsInput := "```json\n{\"operationId\":\"op-1\",\"outcome\":\"needs_input\",\"question\":\"What next?\",\"reason\":\"infrastructure_suspected\"}\n```"
	if _, err := ParseFactoryReport(needsInput, "op-1", "implementer", "", ""); err != nil {
		t.Fatalf("implementer needs_input required a narration: %v", err)
	}
}

func TestParseFactoryReportRejectsInvalidExcerptPaths(t *testing.T) {
	for _, tc := range []struct {
		name, path string
		ok         bool
	}{
		{"relative", "x.go", true},
		{"nested relative", "internal/app/x.go", true},
		{"dotfile", ".gitignore", true},
		{"dot directory", ".github/ci.yml", true},
		{"absolute", "/etc/passwd", false},
		{"leading slash", "/x.go", false},
		{"leading tilde", "~/x.go", false},
		{"parent", "../x.go", false},
		{"mid parent", "internal/../x.go", false},
		{"backslash", `internal\x.go`, false},
		{"windows drive", `C:\work\x.go`, false},
		{"forward drive", "C:/work/x.go", false},
		{"empty", "", false},
		{"double slash", "internal//x.go", false},
		{"dot segment", "./x.go", false},
		{"trailing slash", "internal/", false},
		{"newline", "internal/\nx.go", false},
		{"carriage return", "internal/\rx.go", false},
		{"tab", "internal/\tx.go", false},
		{"nul", "internal/\x00x.go", false},
		{"delete", "internal/\x7fx.go", false},
		{"bare drive", "C:", false},
		{"lower drive", "c:/work/x.go", false},
		{"drive end after letter", "z:work/x.go", true},
		{"colon is not a drive", "a:b", true},
		{"path at bound", strings.Repeat("a", factoryNarrationMaxPathRunes), true},
		{"path over bound", strings.Repeat("a", factoryNarrationMaxPathRunes+1), false},
		{"nested path over bound", strings.Repeat("dir/", 128) + strings.Repeat("a", 5), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseFactoryReport(excerptPathReport(t, tc.path), "op-1", "implementer", "", "")
			if (err == nil) != tc.ok {
				t.Fatalf("path %q: err=%v, want accepted=%v", tc.path, err, tc.ok)
			}
		})
	}
}

func TestParseFactoryReportRejectsInvalidExcerptLanguage(t *testing.T) {
	for _, tc := range []struct {
		name, lang string
		ok         bool
	}{
		{"plain", "go", true},
		{"omitted", "", true},
		{"punctuation", "c++", true},
		{"at bound", strings.Repeat("a", factoryNarrationMaxLangRunes), true},
		{"backtick", "go`", false},
		{"newline", "go\nx", false},
		{"carriage return", "go\rx", false},
		{"tab", "go\tx", false},
		{"nul", "go\x00x", false},
		{"delete", "go\x7fx", false},
		{"over bound", strings.Repeat("a", factoryNarrationMaxLangRunes+1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseFactoryReport(excerptReport(t, "x.go", tc.lang, "x"), "op-1", "implementer", "", "")
			if (err == nil) != tc.ok {
				t.Fatalf("lang %q: err=%v, want accepted=%v", tc.lang, err, tc.ok)
			}
			if tc.ok {
				return
			}
			for _, field := range []string{"excerpt", "lang"} {
				if !strings.Contains(err.Error(), field) {
					t.Fatalf("lang %q: error %v does not name %q", tc.lang, err, field)
				}
			}
		})
	}
	// A language carrying a full fence never reaches the validator: the report
	// is itself a fenced block, so that payload is truncated before it is
	// parsed. It is refused either way, and never rendered on the fence line.
	if _, err := ParseFactoryReport(excerptReport(t, "x.go", "go```", "x"), "op-1", "implementer", "", ""); err == nil {
		t.Fatal("a language carrying a fence was accepted")
	}
}

func TestParseFactoryReportAcceptsNarrationAtBounds(t *testing.T) {
	section := strings.Repeat("a", factoryNarrationMaxSectionRunes)
	code := strings.Repeat("x", factoryNarrationMaxExcerptRunes)
	eight := make([]FactoryExcerpt, factoryNarrationMaxExcerpts)
	for n := range eight {
		eight[n] = FactoryExcerpt{Path: "x.go", Code: "x"}
	}
	full := &FactoryNarration{
		Issue: section, Approach: section, ExistingBehaviour: section,
		Alternatives: section, Tradeoffs: section, Choice: section,
		Verification: section, Limitations: section,
	}
	for _, tc := range []struct {
		name string
		n    *FactoryNarration
	}{
		{"section at bound", &FactoryNarration{Issue: section, Approach: "a"}},
		{"excerpt at bound", &FactoryNarration{Issue: "i", Approach: "a", Excerpts: []FactoryExcerpt{{Path: "x.go", Code: code}}}},
		{"excerpt count at bound", &FactoryNarration{Issue: "i", Approach: "a", Excerpts: eight}},
		{"total at bound", full},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseFactoryReport(narrationReportFor(t, tc.n), "op-1", "implementer", "", ""); err != nil {
				t.Fatalf("narration at its bound rejected: %v", err)
			}
		})
	}
}

func TestParseFactoryReportRejectsOversizedNarration(t *testing.T) {
	section := strings.Repeat("a", factoryNarrationMaxSectionRunes)
	full := &FactoryNarration{
		Issue: section, Approach: section, ExistingBehaviour: section,
		Alternatives: section, Tradeoffs: section, Choice: section,
		Verification: section, Limitations: section,
	}
	excess := *full
	excess.Excerpts = []FactoryExcerpt{{Path: "x.go", Code: "x"}}
	excessSection := &FactoryNarration{Issue: strings.Repeat("a", factoryNarrationMaxSectionRunes+1), Approach: "a"}
	excessExcerpt := &FactoryNarration{Issue: "i", Approach: "a", Excerpts: []FactoryExcerpt{{Path: "x.go", Code: strings.Repeat("x", factoryNarrationMaxExcerptRunes+1)}}}
	tooMany := &FactoryNarration{Issue: "i", Approach: "a"}
	for n := 0; n < factoryNarrationMaxExcerpts+1; n++ {
		tooMany.Excerpts = append(tooMany.Excerpts, FactoryExcerpt{Path: "x.go", Code: "x"})
	}
	for _, tc := range []struct {
		name, want string
		n          *FactoryNarration
	}{
		{"section over bound", "issue", excessSection},
		{"excerpt over bound", "excerpt", excessExcerpt},
		{"too many excerpts", "excerpt", tooMany},
		{"total over bound", "narration total", &excess},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseFactoryReport(narrationReportFor(t, tc.n), "op-1", "implementer", "", "")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err=%v, want mention of %q", err, tc.want)
			}
		})
	}
}

func TestFactoryPromptNamesNarrationSections(t *testing.T) {
	i := loopItem()
	implement, err := BuildFactoryPrompt(i, *factoryNext(&i, "implement", "implementer", 1, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"issue", "approach", "existing behaviour", "alternatives and trade-offs", "implementation choice", "verified", "limitations", "code excerpts", "repository-relative file path"} {
		if !strings.Contains(implement, want) {
			t.Fatalf("implementer prompt does not name %q: %s", want, implement)
		}
	}
	review, err := BuildFactoryPrompt(i, *factoryNext(&i, "review", "reviewer", 1, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	for _, unwanted := range []string{"narration", "existing behaviour the change alters", "code excerpts"} {
		if strings.Contains(review, unwanted) {
			t.Fatalf("reviewer prompt asks for the implementer's %q: %s", unwanted, review)
		}
	}
}

// implementerReportWithFindings is a completed implementer report that also
// carries the given raw JSON as its findings, omitted when empty.
func implementerReportWithFindings(findings string) string {
	field := ""
	if findings != "" {
		field = `,"findings":` + findings
	}
	return "```json\n{\"operationId\":\"op-1\",\"outcome\":\"complete\",\"summary\":\"implemented\"" + field + ",\"narration\":{\"issue\":\"i\",\"approach\":\"a\"}}\n```"
}

func TestParseFactoryReportImplementerIgnoresReviewerOnlyFields(t *testing.T) {
	for _, tc := range []struct{ name, findings string }{
		{"string findings", `["a string"]`},
		{"object findings", `[{"title":"a finding","severity":"nit"}]`},
		{"findings without a title", `[{"severity":"bogus"}]`},
		{"null findings", `null`},
		{"no findings", ``},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report, err := ParseFactoryReport(implementerReportWithFindings(tc.findings), "op-1", "implementer", "", "")
			if err != nil {
				t.Fatalf("implementer report refused for findings %s: %v", tc.findings, err)
			}
			if report.Outcome != "complete" || report.Narration == nil || len(report.Findings) != 0 {
				t.Fatalf("report=%+v", report)
			}
		})
	}
	odd := "```json\n{\"operationId\":\"op-1\",\"outcome\":\"complete\",\"summary\":\"implemented\",\"baseSha\":7,\"headSha\":[1],\"inputsAccessible\":\"yes\",\"findings\":\"none\",\"narration\":{\"issue\":\"i\",\"approach\":\"a\"}}\n```"
	if _, err := ParseFactoryReport(odd, "op-1", "implementer", "", ""); err != nil {
		t.Fatalf("implementer report refused for reviewer-only fields of any shape: %v", err)
	}
}

func TestParseFactoryReportReviewerRefusesMalformedFindings(t *testing.T) {
	review := func(findings string) string {
		return "```json\n{\"operationId\":\"op-1\",\"outcome\":\"complete\",\"summary\":\"reviewed\",\"baseSha\":\"base\",\"headSha\":\"head\",\"inputsAccessible\":true,\"findings\":" + findings + "}\n```"
	}
	_, err := ParseFactoryReport(review(`["a string"]`), "op-1", "reviewer", "base", "head")
	if err == nil || !strings.Contains(err.Error(), "findings") {
		t.Fatalf("err=%v, want a refusal that names findings", err)
	}
	report, err := ParseFactoryReport(review(`[{"severity":"should-fix","title":"t","path":"a.go","line":3,"body":"b"}]`), "op-1", "reviewer", "base", "head")
	if err != nil || len(report.Findings) != 1 || report.Findings[0].Title != "t" || !report.InputsAccessible || report.BaseSHA != "base" || report.HeadSHA != "head" {
		t.Fatalf("report=%+v err=%v", report, err)
	}
	for name, findings := range map[string]string{
		// A should-fix with neither a title nor a body is rejected; a nit
		// with neither is dropped (factory_report_rejections_test.go).
		"no title":         `[{"severity":"should-fix"}]`,
		"unknown severity": `[{"severity":"huge","title":"t"}]`,
	} {
		if _, err := ParseFactoryReport(review(findings), "op-1", "reviewer", "base", "head"); err == nil {
			t.Fatalf("%s: reviewer finding accepted", name)
		}
	}
}

// TestReviewerVisualPromptNamesTheReviewCommand pins L3: a reviewer is told
// the one command that renders every state, both widths and both brightnesses,
// and never has to compose the environment variables by hand.
func TestReviewerVisualPromptNamesTheReviewCommand(t *testing.T) {
	i := loopItem()
	review, err := BuildFactoryPrompt(i, *factoryNext(&i, "review", "reviewer", 1, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(review, "scripts/ui-shots.sh --review") {
		t.Fatalf("reviewer prompt does not name the review command: %s", review)
	}
	for _, unwanted := range []string{"UI_SHOTS_CASES", "UI_SHOTS_WIDTHS", "UI_SHOTS_BRIGHTNESS"} {
		if strings.Contains(review, unwanted) {
			t.Fatalf("reviewer prompt still names %q for the reviewer to compose: %s", unwanted, review)
		}
	}
}

// TestFactoryReviewPromptGradesSeverities pins what a reviewer is told the
// three severities mean, and what each one does (decision C1): only blocking
// and should-fix findings send the change back for repair, a nit is recorded in
// the pull request, and no finding is graded higher to get it fixed. An
// implementer never sees the definitions.
func TestFactoryReviewPromptGradesSeverities(t *testing.T) {
	i := loopItem()
	review, err := BuildFactoryPrompt(i, *factoryNext(&i, "review", "reviewer", 1, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"blocking: the change breaks something, loses data, or cannot ship.",
		"should-fix: a defect in behaviour the approved plan or spec requires, a regression, or a plan task left undone.",
		"nit: everything else, including style, naming, comments, duplication, efficiency without a measured cost, and test shape.",
		"Only blocking and should-fix findings send the change back for repair; nits are recorded in the pull request.",
		"Never grade a finding higher than it is in order to get it fixed.",
	} {
		if !strings.Contains(review, want) {
			t.Fatalf("reviewer prompt does not say %q: %s", want, review)
		}
	}
	// The schema sentence that names the three words is still there, once the
	// report fields are described.
	if !strings.Contains(review, "severity (blocking, should-fix or nit)") {
		t.Fatalf("reviewer prompt lost the finding schema: %s", review)
	}
	implement, err := BuildFactoryPrompt(i, *factoryNext(&i, "implement", "implementer", 1, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	for _, unwanted := range []string{
		"blocking: the change breaks something",
		"should-fix: a defect in behaviour",
		"nit: everything else",
		"Only blocking and should-fix",
		"Never grade a finding higher",
	} {
		if strings.Contains(implement, unwanted) {
			t.Fatalf("implementer prompt carries %q: %s", unwanted, implement)
		}
	}
}

// TestFactoryRepairPromptSeparatesNits pins task 3 of decision C1: a repair
// round is told the previous review's blocking and should-fix findings first,
// and its nits after them under one sentence saying they are optional. A round
// repaired for a should-fix must not grow to chase nits.
func TestFactoryRepairPromptSeparatesNits(t *testing.T) {
	i := loopItem()
	i.Rounds = []FactoryRound{{Number: 1, HeadSHA: "prior-head", Review: &FactoryReport{Findings: []ReviewFinding{
		{Title: "the gate counts a nit", Severity: "nit", Path: "web/bridge/factory_gate.go", Line: 12, Body: "a nit body"},
		{Title: "the gate lets a should-fix through", Severity: "should-fix", Path: "web/bridge/factory_gate.go", Line: 40, Body: "a should-fix body"},
		{Title: "rename the helper", Severity: "nit", Path: "web/bridge/factory_gate.go", Line: 51, Body: "another nit body"},
	}}}}
	prompt, err := BuildFactoryPrompt(i, *factoryNext(&i, "implement", "implementer", 2, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	const optional = "These nits are optional: fix one only if it lies in code this repair changes anyway, never widen the change for a nit, and never undo an earlier round's fix for one.\n"
	if got := strings.Count(prompt, optional); got != 1 {
		t.Fatalf("optional-nits sentence appears %d times, want 1: %s", got, prompt)
	}
	optionalAt := strings.Index(prompt, optional)
	shouldFixAt := strings.Index(prompt, "Review finding [should-fix] the gate lets a should-fix through web/bridge/factory_gate.go:40: a should-fix body")
	if shouldFixAt < 0 {
		t.Fatalf("repair prompt does not list the should-fix finding: %s", prompt)
	}
	if shouldFixAt > optionalAt {
		t.Fatalf("the should-fix finding is not before the optional nits: %s", prompt)
	}
	for _, nit := range []string{
		"Review finding [nit] the gate counts a nit web/bridge/factory_gate.go:12: a nit body",
		"Review finding [nit] rename the helper web/bridge/factory_gate.go:51: another nit body",
	} {
		at := strings.Index(prompt, nit)
		if at < 0 {
			t.Fatalf("repair prompt does not list the nit %q: %s", nit, prompt)
		}
		if at < optionalAt {
			t.Fatalf("the nit %q is not under the optional sentence: %s", nit, prompt)
		}
	}
	// A review with no nits keeps the shape it always had: findings, no
	// optional sentence.
	clean := loopItem()
	clean.Rounds = []FactoryRound{{Number: 1, HeadSHA: "prior-head", Review: &FactoryReport{Findings: []ReviewFinding{{Title: "the gate is broken", Severity: "blocking", Path: "web/bridge/factory_gate.go", Line: 7, Body: "a blocking body"}}}}}
	cleanPrompt, err := BuildFactoryPrompt(clean, *factoryNext(&clean, "implement", "implementer", 2, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(cleanPrompt, "Review finding [blocking] the gate is broken web/bridge/factory_gate.go:7: a blocking body") {
		t.Fatalf("repair prompt does not list the blocking finding: %s", cleanPrompt)
	}
	if strings.Contains(cleanPrompt, "These nits are optional") {
		t.Fatalf("a review without nits carries the optional sentence: %s", cleanPrompt)
	}
}

func TestFactoryPromptsSplitReportFieldsByRole(t *testing.T) {
	i := loopItem()
	implement, err := BuildFactoryPrompt(i, *factoryNext(&i, "implement", "implementer", 1, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	for _, word := range []string{"findings", "inputsAccessible", "baseSha", "headSha"} {
		if strings.Contains(implement, word) {
			t.Fatalf("implementer prompt asks for %q: %s", word, implement)
		}
	}
	review, err := BuildFactoryPrompt(i, *factoryNext(&i, "review", "reviewer", 1, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	for _, word := range []string{"findings", "severity", "blocking", "should-fix", "nit", "title", "inputsAccessible", "Review base SHA", "Candidate head SHA"} {
		if !strings.Contains(review, word) {
			t.Fatalf("reviewer prompt does not name %q: %s", word, review)
		}
	}
	delegated := FactoryDelegatedTurn{EffectID: "op-1", ContinuationID: "c-1"}
	for _, tc := range []struct {
		kind, role string
		reviewer   bool
	}{{"implement", "implementer", false}, {"review", "reviewer", true}} {
		prompt, err := BuildFactoryContinuationPrompt(i, FactoryEffect{ID: "op-1", Kind: tc.kind}, delegated, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(prompt, "severity"); got != tc.reviewer {
			t.Fatalf("%s continuation prompt names severity=%v, want %v: %s", tc.role, got, tc.reviewer, prompt)
		}
		if !tc.reviewer && strings.Contains(prompt, "inputsAccessible") {
			t.Fatalf("implementer continuation asks for inputsAccessible: %s", prompt)
		}
		if !strings.Contains(prompt, "Continuation ID: "+delegated.ContinuationID) {
			t.Fatalf("%s continuation prompt lost its Continuation ID line: %s", tc.role, prompt)
		}
	}
}

// TestFactoryImplementerPromptAsksForPlainMarkdown pins the Mode A cutover: the
// implementer prompt asks for a plain-markdown engineering report and never
// asks the worker to serialize a fenced JSON block, a narration object, or the
// identifiers the bridge stamps.
func TestFactoryImplementerPromptAsksForPlainMarkdown(t *testing.T) {
	i := loopItem()
	implement, err := BuildFactoryPrompt(i, *factoryNext(&i, "implement", "implementer", 1, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	continuation, err := BuildFactoryContinuationPrompt(i, FactoryEffect{ID: "op-1", Kind: "implement"}, FactoryDelegatedTurn{EffectID: "op-1", ContinuationID: "c-1"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	review, err := BuildFactoryPrompt(i, *factoryNext(&i, "review", "reviewer", 1, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	reviewContinuation, err := BuildFactoryContinuationPrompt(i, FactoryEffect{ID: "op-1", Kind: "review"}, FactoryDelegatedTurn{EffectID: "op-1", ContinuationID: "c-1"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, prompt := range map[string]string{
		"implement": implement, "continuation": continuation,
		"review": review, "review continuation": reviewContinuation,
	} {
		for _, unwanted := range []string{
			"fenced JSON", "```json", "operationId", "continuationId",
			`"narration": {`, "existingBehaviour", "tradeoffs",
			"never copy an operation ID from an earlier report",
		} {
			if strings.Contains(prompt, unwanted) {
				t.Fatalf("%s prompt still asks for %q: %s", name, unwanted, prompt)
			}
		}
		if !strings.Contains(prompt, "no JSON block is required") {
			t.Fatalf("%s prompt does not say the JSON block is gone: %s", name, prompt)
		}
	}
	for name, prompt := range map[string]string{"implement": implement, "continuation": continuation} {
		if strings.Contains(prompt, "inputsAccessible") {
			t.Fatalf("%s prompt asks for the reviewer's evidence: %s", name, prompt)
		}
		for _, want := range []string{"plain-markdown", "issue", "approach", "limitations"} {
			if !strings.Contains(prompt, want) {
				t.Fatalf("%s prompt does not ask for %q: %s", name, want, prompt)
			}
		}
	}
	// The discarded-subagent accounting survives the cutover: the implementer is
	// told its report's limitations must name every subagent it discarded, which
	// is what factoryDelegatedIntegration enforces.
	if !strings.Contains(implement, "naming every subagent you discarded") {
		t.Fatalf("the implementer prompt lost the discarded-subagent reminder: %s", implement)
	}
}

// stackedPromptItem is an item whose stack records the given needs, which is
// what a dependent carries once it has been stacked.
func stackedPromptItem(needIDs ...string) FactoryItem {
	i := loopItem()
	stack := FactoryStack{BaseBranch: "marshal/factory/" + needIDs[0], Kind: factoryStackNeed, State: factoryStackStacked, Needs: []FactoryStackNeed{}}
	for _, id := range needIDs {
		stack.Needs = append(stack.Needs, FactoryStackNeed{ItemID: id, HeadSHA: id + "-head"})
	}
	i.Stack = &stack
	return i
}

// TestFactoryReviewPromptNamesWhatItBuildsOn pins what a stacked item's
// reviewer is told: each need the stack records, with its title, its delivery
// pull request, and the issue and approach its last implementation round
// narrated — after the reviewer instructions and before the report fields.
func TestFactoryReviewPromptNamesWhatItBuildsOn(t *testing.T) {
	i := stackedPromptItem("need-a", "need-b")
	needA := FactoryItem{
		ID: "need-a", Title: "Add the queue edges",
		PRs: []FactoryPR{{Number: 42, URL: "https://forge.test/acme/repo/pull/42", HeadSHA: "need-a-head", State: "open"}},
		Rounds: []FactoryRound{{Number: 1, Implementation: &FactoryReport{Narration: &FactoryNarration{
			Issue:    "a dependent could start before what it needs was ready",
			Approach: "journal the edges on the item and gate the dependent on them",
		}}}},
	}
	needB := FactoryItem{
		ID: "need-b", Title: "Rank the queue",
		PRs: []FactoryPR{{Number: 43, URL: "https://forge.test/acme/repo/pull/43", HeadSHA: "need-b-head", State: "open"}},
		Rounds: []FactoryRound{{Number: 1, Implementation: &FactoryReport{Narration: &FactoryNarration{
			Issue:    "the queue had no order a person could read",
			Approach: "a fractional index on the item, so one move rewrites one item",
		}}}},
	}
	prompt, err := BuildFactoryPrompt(i, *factoryNext(&i, "review", "reviewer", 1, time.Now()), factoryBuiltOnOf(needA), factoryBuiltOnOf(needB))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Built on:",
		"Add the queue edges", "https://forge.test/acme/repo/pull/42", "#42",
		"a dependent could start before what it needs was ready",
		"journal the edges on the item and gate the dependent on them",
		"Rank the queue", "https://forge.test/acme/repo/pull/43", "#43",
		"the queue had no order a person could read",
		"a fractional index on the item, so one move rewrites one item",
		"Review only the diff from the review base; the work it builds on was reviewed separately.",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("reviewer prompt does not name %q: %s", want, prompt)
		}
	}
	// The section sits after the reviewer instructions and before the fields
	// the report must carry.
	section := strings.Index(prompt, "Built on:")
	if base := strings.Index(prompt, "Reviewer instructions:"); base < 0 || base > section {
		t.Fatalf("Built on is not after the reviewer instructions: %s", prompt)
	}
	if fields := strings.Index(prompt, reportFieldsAnchor("review")); fields < 0 || fields < section {
		t.Fatalf("Built on is not before the report fields: %s", prompt)
	}
	// The first need is named before the second: the stack's order is the order
	// the base was made in.
	if a, b := strings.Index(prompt, "Add the queue edges"), strings.Index(prompt, "Rank the queue"); a > b {
		t.Fatalf("needs are out of stack order: %s", prompt)
	}
	// An item with no needs gets no section, and neither does a review that
	// passes none: the prompt is the one it always was.
	for name, item := range map[string]FactoryItem{"no needs": loopItem(), "no stack": loopItem()} {
		plain, err := BuildFactoryPrompt(item, *factoryNext(&item, "review", "reviewer", 1, time.Now()))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(plain, "Built on") {
			t.Fatalf("%s: an unstacked review prompt carries a Built on section: %s", name, plain)
		}
	}
}

// TestFactoryReviewPromptCutsLongNarration pins the bound: each narrated field
// is cut to 1,000 runes with an ellipsis, and a field at the bound is not cut.
func TestFactoryReviewPromptCutsLongNarration(t *testing.T) {
	i := stackedPromptItem("need-a")
	longIssue := strings.Repeat("i", factoryBuiltOnMaxRunes+1)
	longApproach := strings.Repeat("a", factoryBuiltOnMaxRunes*3)
	atBound := strings.Repeat("b", factoryBuiltOnMaxRunes)
	need := FactoryItem{ID: "need-a", Title: "A long round", Rounds: []FactoryRound{{Number: 1, Implementation: &FactoryReport{Narration: &FactoryNarration{Issue: longIssue, Approach: longApproach}}}}}
	prompt, err := BuildFactoryPrompt(i, *factoryNext(&i, "review", "reviewer", 1, time.Now()), factoryBuiltOnOf(need))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(prompt, longIssue) {
		t.Fatalf("an over-long issue reached the prompt uncut: %s", prompt)
	}
	if want := "Issue: " + string([]rune(longIssue)[:factoryBuiltOnMaxRunes]) + "…"; !strings.Contains(prompt, want) {
		t.Fatalf("issue was not cut at %d runes with an ellipsis: %s", factoryBuiltOnMaxRunes, prompt)
	}
	if strings.Contains(prompt, longApproach) {
		t.Fatalf("an over-long approach reached the prompt uncut: %s", prompt)
	}
	if want := "Approach: " + string([]rune(longApproach)[:factoryBuiltOnMaxRunes]) + "…"; !strings.Contains(prompt, want) {
		t.Fatalf("approach was not cut at %d runes with an ellipsis: %s", factoryBuiltOnMaxRunes, prompt)
	}
	// A field exactly at the bound is whole.
	exact := FactoryItem{ID: "need-b", Title: "At the bound", Rounds: []FactoryRound{{Number: 1, Implementation: &FactoryReport{Narration: &FactoryNarration{Issue: atBound, Approach: "short"}}}}}
	whole, err := BuildFactoryPrompt(i, *factoryNext(&i, "review", "reviewer", 1, time.Now()), factoryBuiltOnOf(exact))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(whole, "Issue: "+atBound+"\n") {
		t.Fatalf("a field at the bound was cut: %s", whole)
	}
}

// reviewPromptWithoutRepair writes out the review prompt an approval's first
// review gets, byte for byte: the header, the reviewer instructions, the
// severity definitions and the report fields, with no repair section and no
// needs passed. It is the prompt the builder rendered before a repair review
// was told anything about the rounds before it.
func reviewPromptWithoutRepair(i FactoryItem, e FactoryEffect) string {
	a := i.Approvals[len(i.Approvals)-1]
	return "Factory operation ID: " + e.ID + "\nTask: " + i.Title + "\nApproved plan:\n" + a.Plan + "\nApproved spec:\n" + a.Spec + "\n" +
		"Review base SHA: " + e.ExpectedBase + "\nCandidate head SHA: " + e.ExpectedHead + "\nReviewer instructions:\n" + a.Config.ReviewerInstructions + "\n" + reviewInstructionLine(e) + "\n" +
		factoryReviewerVerifyPrompt +
		factoryReviewerVisualPrompt +
		factoryReviewerScopePrompt +
		factoryReviewerSeedFilesPrompt(i.ID) +
		factoryReviewSeveritiesPrompt +
		factoryReviewerNeedsInputPrompt +
		factoryReviewerDescriptionSection(i) +
		factoryReportFieldsPrompt("review")
}

// reviewInstructionLine is the sentence a reviewer is given after its own
// approved instructions: what its plain-markdown report must state.
func reviewInstructionLine(e FactoryEffect) string {
	return "Read the diff and approved inputs. Report in plain markdown whether every input you needed was readable — naming any input you could not read and why — a concise verdict summary, and every finding you have, with its severity (blocking, should-fix or nit), title, file path, line number when it applies, and explanation; when there are no findings, say so explicitly. If you are blocked, state that human input is needed, with the question and the reason."
}

// reportFieldsAnchor is the sentence a role's prompt closes with: what its
// plain-markdown report must carry, in the place the old JSON-block fields
// instruction sat.
func reportFieldsAnchor(kind string) string {
	if kind == "review" {
		return "Finish with that review as plain markdown"
	}
	return "Finish with that report as plain markdown"
}

// TestFactoryReportFieldsPromptOffersChoices pins decision C5's first half: the
// fields list of either role closes with one sentence telling the worker it may
// offer the person choices, in the plain markdown the report is written in, and
// says it exactly once.
func TestFactoryReportFieldsPromptOffersChoices(t *testing.T) {
	const sentence = "When you stop for the person and know the ways forward, list two to four of them under your question, each a short label to tap with an optional one-sentence note, and mark your own pick \"(recommended)\", so the person can choose one instead of typing it."
	for _, kind := range []string{"implement", "review"} {
		prompt := factoryReportFieldsPrompt(kind)
		if got := strings.Count(prompt, sentence); got != 1 {
			t.Fatalf("the %s fields prompt carries the choices sentence %d times, want 1: %q", kind, got, prompt)
		}
		if fields := strings.Index(prompt, reportFieldsAnchor(kind)); fields < 0 || strings.Index(prompt, sentence) < fields {
			t.Fatalf("the %s choices sentence does not follow the fields list: %q", kind, prompt)
		}
	}
}

// askedWithChoices is an item whose first implement reported needs_input with
// the ways forward it offers, completed through the controller's own path. It is
// askedItem with choices set on the report, which is what a worker that knows
// its options returns.
func askedWithChoices(t *testing.T, choices []FactoryChoice) FactoryItem {
	t.Helper()
	now := time.Now().UTC()
	i := loopItem()
	e := factoryNext(&i, "implement", "implementer", 1, now)
	report := &FactoryReport{OperationID: e.ID, Outcome: "needs_input", Question: "which branch should it target?", Reason: "the plan names two branches", Choices: choices}
	done, err := CompleteFactoryEffect(i, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true, Report: report}, now)
	if err != nil {
		t.Fatal(err)
	}
	return done
}

// answeredPromptChoices are the choices the asking reports in this file offer:
// one the worker picked and one it did not.
var answeredPromptChoices = []FactoryChoice{
	{Label: "target the release branch", Recommended: true},
	{Label: "target the main branch", Detail: "The release branch may not exist yet"},
}

// nextImplementPromptAfterAnswer builds the prompt of the step the person's
// answer unblocks, for an item that asked with choices.
func nextImplementPromptAfterAnswer(t *testing.T, item FactoryItem) string {
	t.Helper()
	next, e, err := AdvanceFactory(item, FactoryObservation{}, time.Now().UTC())
	if err != nil || e == nil || e.Kind != "implement" {
		t.Fatalf("effect=%+v err=%v", e, err)
	}
	prompt, err := BuildFactoryPrompt(next, *e)
	if err != nil {
		t.Fatal(err)
	}
	return prompt
}

// TestFactoryPromptNamesTheChosenChoice pins decision C5's second half: the step
// the answer unblocks is shown the choices the worker offered, and a reply that
// is one of them is reported as the choice, named by the stored label rather
// than the person's typed casing.
func TestFactoryPromptNamesTheChosenChoice(t *testing.T) {
	i := askedWithChoices(t, answeredPromptChoices)
	i = answered(t, i, "  TARGET the Release Branch ")
	prompt := nextImplementPromptAfterAnswer(t, i)
	for _, want := range []string{
		"You asked: which branch should it target?",
		"- target the release branch (recommended)",
		"- target the main branch",
		"The person chose: target the release branch",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("the prompt does not name %q: %s", want, prompt)
		}
	}
	if strings.Contains(prompt, "The person answered:") {
		t.Fatalf("a chosen label was reported as a free answer: %s", prompt)
	}
	if strings.Contains(prompt, "TARGET the Release Branch") {
		t.Fatalf("the person's casing reached the prompt instead of the stored label: %s", prompt)
	}
}

// TestFactoryPromptKeepsAFreeAnswer pins that the choices never swallow an
// answer of the person's own: an answer matching no label is reported as the
// answer it is, and the choices are still listed as what was offered.
func TestFactoryPromptKeepsAFreeAnswer(t *testing.T) {
	i := askedWithChoices(t, answeredPromptChoices)
	i = answered(t, i, "whichever the plan names")
	prompt := nextImplementPromptAfterAnswer(t, i)
	for _, want := range []string{
		"- target the release branch (recommended)",
		"- target the main branch",
		"The person answered: whichever the plan names",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("the prompt does not name %q: %s", want, prompt)
		}
	}
	if strings.Contains(prompt, "The person chose:") {
		t.Fatalf("a free answer was reported as a choice: %s", prompt)
	}
}

// TestFactoryFirstReviewPromptIsUnchanged pins the first half of decision C2: a
// review with no completed earlier review under its approval is exactly the
// prompt it always was. An earlier round that answered needs_input reported no
// findings, and a round with no review at all reviewed nothing, so neither is
// evidence a repair review should be told.
func TestFactoryFirstReviewPromptIsUnchanged(t *testing.T) {
	noRounds := loopItem()
	noReview := loopItem()
	noReview.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, HeadSHA: "head-1"}}
	needsInput := loopItem()
	needsInput.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, HeadSHA: "head-1", Review: &FactoryReport{Outcome: "needs_input", Question: "which way?", Reason: "scope"}}}
	for name, i := range map[string]FactoryItem{"no rounds": noRounds, "no review": noReview, "needs input": needsInput} {
		t.Run(name, func(t *testing.T) {
			e := factoryNext(&i, "review", "reviewer", len(i.Rounds)+1, time.Now())
			prompt, err := BuildFactoryPrompt(i, *e)
			if err != nil {
				t.Fatal(err)
			}
			if want := reviewPromptWithoutRepair(i, *e); prompt != want {
				t.Fatalf("a first review changed:\n got %q\nwant %q", prompt, want)
			}
			for _, unwanted := range []string{"Repair review:", "Earlier rounds of this approval", "Rules for this review:"} {
				if strings.Contains(prompt, unwanted) {
					t.Fatalf("a first review carries %q: %s", unwanted, prompt)
				}
			}
		})
	}
}

// TestFactoryFirstReviewHasNoOutsideRepairRule pins design D5's scope: the
// outsideRepair rule belongs to a repeat review only.
func TestFactoryFirstReviewHasNoOutsideRepairRule(t *testing.T) {
	i := loopItem()
	e := factoryNext(&i, "review", "reviewer", 1, time.Now())
	prompt, err := BuildFactoryPrompt(i, *e)
	if err != nil {
		t.Fatal(err)
	}
	for _, unwanted := range []string{"outsideRepair, and say", "is never outside the repair"} {
		if strings.Contains(prompt, unwanted) {
			t.Fatalf("a first review carries the outsideRepair rule %q: %s", unwanted, prompt)
		}
	}
}

// TestFactoryRepairReviewNamesEarlierFindings pins design D5 at the prompt: the
// reviewer of a repair knows the range the repair added and what every earlier
// review of this approval found, with the round and id each finding came from,
// and it is asked whether the repair fixed each earlier finding.
func TestFactoryRepairReviewNamesEarlierFindings(t *testing.T) {
	i := loopItem()
	i.Rounds = []FactoryRound{
		{Number: 1, ApprovalRevision: 1, HeadSHA: "head-1", Review: &FactoryReport{Outcome: "complete", BaseSHA: "base", HeadSHA: "head-1", InputsAccessible: true, Findings: []ReviewFinding{
			{Severity: "blocking", Title: "the gate lets a should-fix through", Path: "web/bridge/factory_gate.go", Line: 40, Body: "a blocking body"},
			{Severity: "nit", Title: "rename the helper", Path: "web/bridge/factory_gate.go", Line: 51, Body: "a nit body"},
		}}},
		{Number: 2, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-2", Review: &FactoryReport{Outcome: "complete", BaseSHA: "base", HeadSHA: "head-2", InputsAccessible: true, Findings: []ReviewFinding{
			{Severity: "should-fix", Title: "the round ignores the plan's second step", Path: "web/bridge/factory_controller.go", Line: 9},
		}}},
		{Number: 3, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-3"},
	}
	e := factoryNext(&i, "review", "reviewer", 3, time.Now())
	if e.ExpectedHead != "head-3" {
		t.Fatalf("the fixture's candidate head is %q", e.ExpectedHead)
	}
	prompt, err := BuildFactoryPrompt(i, *e)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		// The repair's own range, from the head the previous review saw.
		"The previous review saw head head-2, and the candidate head is head-3.",
		"head-2..head-3",
		"the full range from the review base to head-3 remains available for context",
		// Every earlier finding, with its round, severity, title, path and id.
		"- round 1 [blocking] the gate lets a should-fix through (web/bridge/factory_gate.go) [id 1/0]",
		"- round 1 [nit] rename the helper (web/bridge/factory_gate.go) [id 1/1]",
		"- round 2 [should-fix] the round ignores the plan's second step (web/bridge/factory_controller.go) [id 2/0]",
		// The rules a repair review is graded by, including D5's outsideRepair
		// label and the answer rule naming the required findings.
		"- Answer every finding listed under \"Answer each of these by its id\"; when the implementer disputed or deferred it, give a verdict, accepted or rejected, with your reason.",
		"report it with outsideRepair",
		"A defect the item's change introduced is never outside the repair, even when this repair did not touch it",
		"A should-fix finding outside the repair goes to the project backlog and does not send the change back; a blocking finding always sends it back.",
		"Re-report an earlier blocking or should-fix finding that is still unresolved, using the title it was first reported with.",
		"A new finding in the repair's own changes takes its real severity.",
		"Do not raise a finding that undoes an earlier finding's fix, unless the fix is itself a blocking defect",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("a repair review does not say %q: %s", want, prompt)
		}
	}
	// The section sits after the reviewer instructions and before the report
	// fields, and the rounds are listed oldest first.
	section := strings.Index(prompt, "Repair review:")
	if instructions := strings.Index(prompt, "Reviewer instructions:"); instructions < 0 || instructions > section {
		t.Fatalf("the repair section is not after the reviewer instructions: %s", prompt)
	}
	if fields := strings.Index(prompt, reportFieldsAnchor("review")); fields < 0 || fields < section {
		t.Fatalf("the repair section is not before the report fields: %s", prompt)
	}
	if first, second := strings.Index(prompt, "- round 1 [blocking]"), strings.Index(prompt, "- round 2 [should-fix]"); first > second {
		t.Fatalf("the earlier rounds are out of order: %s", prompt)
	}
	if rangeAt, findingsAt := strings.Index(prompt, "head-2..head-3"), strings.Index(prompt, "Earlier rounds of this approval reported:"); rangeAt > findingsAt {
		t.Fatalf("the repair range is not stated before the findings: %s", prompt)
	}
	// The instructions come before the earlier findings, which are evidence
	// placed after them (design D5).
	if rulesAt, findingsAt := strings.Index(prompt, "Rules for this review:"), strings.Index(prompt, "Earlier rounds of this approval reported:"); rulesAt < 0 || findingsAt < rulesAt {
		t.Fatalf("the earlier findings are not evidence after the instructions: %s", prompt)
	}
	// The repair review still grades its own findings by the three severities,
	// so the definitions stay in front of the rules that use them.
	if sev, rules := strings.Index(prompt, factoryReviewSeveritiesPrompt), strings.Index(prompt, "Rules for this review:"); sev < 0 || sev > rules {
		t.Fatalf("the severity definitions do not come before the repair rules: %s", prompt)
	}
}

// TestFactoryReviewAfterNewApprovalIsFirstReview pins the boundary of decision
// C2: the earlier rounds of a superseded revision reviewed a different plan, so
// the first review under a new approval is a first review again.
func TestFactoryReviewAfterNewApprovalIsFirstReview(t *testing.T) {
	i := loopItem()
	i.Rounds = []FactoryRound{
		{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-1", Review: &FactoryReport{Outcome: "complete", BaseSHA: "base", HeadSHA: "head-1", InputsAccessible: true, Findings: []ReviewFinding{
			{Severity: "blocking", Title: "the old plan's gate", Path: "web/bridge/factory_gate.go"},
		}}},
		{Number: 2, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-2"},
	}
	i.Approvals = append(i.Approvals, FactoryApproval{Revision: 2, Plan: " a second plan\n", Spec: "a second spec", Config: i.Draft.Config, ApprovedAt: i.ApprovedAt})
	e := factoryNext(&i, "review", "reviewer", 3, time.Now())
	if e.ApprovalRevision != 2 {
		t.Fatalf("the fixture's effect is under approval revision %d", e.ApprovalRevision)
	}
	prompt, err := BuildFactoryPrompt(i, *e)
	if err != nil {
		t.Fatal(err)
	}
	if want := reviewPromptWithoutRepair(i, *e); prompt != want {
		t.Fatalf("a review under a new approval is not a first review:\n got %q\nwant %q", prompt, want)
	}
	if strings.Contains(prompt, "Repair review:") || strings.Contains(prompt, "the old plan's gate") {
		t.Fatalf("a review under a new approval carries the old revision's repair section: %s", prompt)
	}
}

// TestFactoryRepairReviewCapsEarlierFindings pins the size bound: only the
// newest 40 earlier findings are listed, and the prompt says how many it left
// out, so a long item cannot crowd the plan out of the prompt.
func TestFactoryRepairReviewCapsEarlierFindings(t *testing.T) {
	findings := func(round int) []ReviewFinding {
		out := make([]ReviewFinding, 25)
		for n := range out {
			out[n] = ReviewFinding{Severity: "nit", Title: fmt.Sprintf("%d-%02d", round, n+1), Path: "web/bridge/factory_gate.go"}
		}
		return out
	}
	i := loopItem()
	i.Rounds = []FactoryRound{
		{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-1", Review: &FactoryReport{Outcome: "complete", BaseSHA: "base", HeadSHA: "head-1", InputsAccessible: true, Findings: findings(1)}},
		{Number: 2, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-2", Review: &FactoryReport{Outcome: "complete", BaseSHA: "base", HeadSHA: "head-2", InputsAccessible: true, Findings: findings(2)}},
		{Number: 3, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-3"},
	}
	e := factoryNext(&i, "review", "reviewer", 3, time.Now())
	prompt, err := BuildFactoryPrompt(i, *e)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(prompt, "\n- round "); got != factoryRepairFindingsMax {
		t.Fatalf("the repair review lists %d earlier findings, want %d: %s", got, factoryRepairFindingsMax, prompt)
	}
	const missing = "10 older findings are left out: only the newest 40 of the 50 earlier findings are listed."
	if !strings.Contains(prompt, missing) {
		t.Fatalf("the repair review does not say what it left out: %s", prompt)
	}
	// The newest 40 are rounds 1's last 15 and all of round 2's 25: the oldest
	// ten are the ones left out.
	for _, title := range []string{"1-01", "1-02", "1-10"} {
		if strings.Contains(prompt, "] "+title+" (") {
			t.Fatalf("the oldest finding %q was listed instead of left out: %s", title, prompt)
		}
	}
	for _, title := range []string{"1-11", "1-25", "2-01", "2-25"} {
		if !strings.Contains(prompt, "] "+title+" (") {
			t.Fatalf("the newest finding %q was left out: %s", title, prompt)
		}
	}
}

// repairAnswerSection is the part of a repair review prompt that asks the
// reviewer to answer the required findings by id: from its opening line up to
// the "Earlier rounds" list that follows it.
func repairAnswerSection(prompt string) string {
	start := strings.Index(prompt, "Answer each of these by its id:")
	if start < 0 {
		return ""
	}
	section := prompt[start:]
	if end := strings.Index(section, "Earlier rounds of this approval reported:"); end >= 0 {
		section = section[:end]
	}
	return section
}

// TestRepairReviewAsksAboutEveryRequiredFinding pins D1 at the prompt: a
// should-fix finding of round 1 that round 2 answered not fixed is listed in the
// answer section of round 3's prompt, with its id.
func TestRepairReviewAsksAboutEveryRequiredFinding(t *testing.T) {
	i := loopItem()
	i.Rounds = []FactoryRound{
		{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-1", Review: &FactoryReport{Outcome: "complete", BaseSHA: "base", HeadSHA: "head-1", InputsAccessible: true, Findings: []ReviewFinding{
			{Severity: "should-fix", Title: "the gate lets it through", Path: "web/bridge/factory_gate.go"},
		}}},
		{Number: 2, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-2", Review: &FactoryReport{Outcome: "complete", BaseSHA: "base", HeadSHA: "head-2", InputsAccessible: true, FindingAnswers: []FindingAnswer{
			{ID: "1/0", Fixed: false},
		}}},
		{Number: 3, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-3"},
	}
	e := factoryNext(&i, "review", "reviewer", 3, time.Now())
	prompt, err := BuildFactoryPrompt(i, *e)
	if err != nil {
		t.Fatal(err)
	}
	section := repairAnswerSection(prompt)
	if section == "" {
		t.Fatalf("the repair review has no answer section: %s", prompt)
	}
	want := "- round 1 [should-fix] the gate lets it through (web/bridge/factory_gate.go) [id 1/0]"
	if !strings.Contains(section, want) {
		t.Fatalf("the answer section does not list %q: %s", want, section)
	}
	if got := strings.Count(prompt, "[id 1/0]"); got != 1 {
		t.Fatalf("the required finding is listed %d times, want once: %s", got, prompt)
	}
}

// TestRepairReviewListsARequiredFindingPastTheCap pins D1's second half: the
// answer list is not capped, so a required finding older than the newest forty
// earlier findings is still listed, and only once.
func TestRepairReviewListsARequiredFindingPastTheCap(t *testing.T) {
	nits := make([]ReviewFinding, 60)
	for n := range nits {
		nits[n] = ReviewFinding{Severity: "nit", Title: fmt.Sprintf("nit-%02d", n+1), Path: "web/bridge/factory_gate.go"}
	}
	i := loopItem()
	i.Rounds = []FactoryRound{
		{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-1", Review: &FactoryReport{Outcome: "complete", BaseSHA: "base", HeadSHA: "head-1", InputsAccessible: true, Findings: []ReviewFinding{
			{Severity: "should-fix", Title: "the gate lets it through", Path: "web/bridge/factory_gate.go"},
		}}},
		{Number: 2, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-2", Review: &FactoryReport{Outcome: "complete", BaseSHA: "base", HeadSHA: "head-2", InputsAccessible: true, Findings: nits}},
		{Number: 3, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-3"},
	}
	e := factoryNext(&i, "review", "reviewer", 3, time.Now())
	prompt, err := BuildFactoryPrompt(i, *e)
	if err != nil {
		t.Fatal(err)
	}
	section := repairAnswerSection(prompt)
	want := "- round 1 [should-fix] the gate lets it through (web/bridge/factory_gate.go) [id 1/0]"
	if !strings.Contains(section, want) {
		t.Fatalf("the answer section does not list the required finding %q: %s", want, section)
	}
	if got := strings.Count(prompt, "[id 1/0]"); got != 1 {
		t.Fatalf("the required finding is listed %d times, want once: %s", got, prompt)
	}
	const missing = "20 older findings are left out: only the newest 40 of the 60 earlier findings are listed."
	if !strings.Contains(prompt, missing) {
		t.Fatalf("the repair review does not count what it left out: %s", prompt)
	}
}

// TestRepairReviewAsksNothingWhenAllAreFixed pins D1's negative: a repeat review
// with every earlier finding resolved carries neither the answer section nor the
// answer rule.
func TestRepairReviewAsksNothingWhenAllAreFixed(t *testing.T) {
	i := loopItem()
	i.Rounds = []FactoryRound{
		{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-1", Review: &FactoryReport{Outcome: "complete", BaseSHA: "base", HeadSHA: "head-1", InputsAccessible: true, Findings: []ReviewFinding{
			{Severity: "should-fix", Title: "the gate lets it through", Path: "web/bridge/factory_gate.go"},
		}}},
		{Number: 2, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-2", Review: &FactoryReport{Outcome: "complete", BaseSHA: "base", HeadSHA: "head-2", InputsAccessible: true, FindingAnswers: []FindingAnswer{
			{ID: "1/0", Fixed: true},
		}}},
		{Number: 3, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-3"},
	}
	e := factoryNext(&i, "review", "reviewer", 3, time.Now())
	prompt, err := BuildFactoryPrompt(i, *e)
	if err != nil {
		t.Fatal(err)
	}
	for _, unwanted := range []string{
		"Answer each of these by its id:",
		"Answer every finding listed under",
	} {
		if strings.Contains(prompt, unwanted) {
			t.Fatalf("a review with nothing required carries %q: %s", unwanted, prompt)
		}
	}
	if !strings.Contains(prompt, "- round 1 [should-fix] the gate lets it through (web/bridge/factory_gate.go) [id 1/0]") {
		t.Fatalf("the earlier finding is not listed as context: %s", prompt)
	}
}

// TestFactoryImplementerPromptHasNoBuiltOn pins the other half of decision 2:
// an implementer is never told what the item is built on, even when the needs
// are passed to the prompt builder.
func TestFactoryImplementerPromptHasNoBuiltOn(t *testing.T) {
	i := stackedPromptItem("need-a")
	builtOn := []factoryBuiltOn{{
		Title: "Add the queue edges", PR: 42, PRURL: "https://forge.test/acme/repo/pull/42",
		Issue: "the issue a reviewer is told", Approach: "the approach a reviewer is told",
	}}
	prompt, err := BuildFactoryPrompt(i, *factoryNext(&i, "implement", "implementer", 1, time.Now()), builtOn...)
	if err != nil {
		t.Fatal(err)
	}
	for _, unwanted := range []string{"Built on", "pull request #42", "#42", "https://forge.test/acme/repo/pull/42", "the issue a reviewer is told", "the approach a reviewer is told"} {
		if strings.Contains(prompt, unwanted) {
			t.Fatalf("implementer prompt carries %q: %s", unwanted, prompt)
		}
	}
}

// factoryImplementerPromptGolden and factoryReviewerPromptGolden are the
// prompts BuildFactoryPrompt produces with delegation disabled: captured before
// the delegation sections were added, then updated for main's reviewer
// needs_input rule (#274), the quoted operation ID (#278) and the choices
// sentence both roles' fields list now carries (design C5). D1 makes the section
// additive: a role whose approved snapshot enables no subagents must keep its
// prompt byte for byte, and a role whose snapshot enables them must never get
// the other role's section.
const (
	factoryImplementerPromptGolden = "Factory operation ID: item-1\nTask: title\nApproved plan:\n plan\n\nApproved spec:\nspec\nImplement the approved scope and run the relevant tests. Do not push or merge. If you are blocked on something the rules below do not settle, say plainly that human input is needed, and state the specific question and why you need it answered.\nSettle these yourself; never stop the round for them:\n- Access you do not have — a push, a token, a machine, a live service, a release tag: do everything else, list each step you could not do and what it needs as left for a person, and complete.\n- A CI failure in code this branch does not touch: say so in your report as unrelated, and complete. Do not ask, and do not fix code this branch does not own.\n- Shipping: never ask whether to ship. A round with nothing left to repair reports complete, and the review decides.\n- Asking: when you must ask, mark a recommended choice, unless the question is about product intent or scope.\n- Throwaway files: keep environments, extra checkouts and logs in your checkout's ignored folders or under \"$TMPDIR\", which is yours alone. Do not use /tmp: other workers share it, and commands that change it can stop for a person's approval.\nThe factory's own steps: pushing your branch, the delivery pull request's CI runs and its review all happen after you complete, never while you are working. A plan step that reads one of them — waiting for the first CI run of a job you added, checking the checks or the review, confirming the push — is finished by completing this round: do everything that comes before it, then complete and name that step in your report as the factory's to do, so the review can check it. Never hand the round back and never ask for it, because a step the factory has not taken yet cannot be read.\nThe plan's steps: commit once for each `## Task N` section you finish, and end that commit's message with a line `Plan-step: N`. In your report, say for every task number whether it is done or left. Also write two plain sentences under the heading \"In plain words\": what changed, for someone who has not read the code, and what is left, if anything. Under the heading `Differences from the plan`, list anything you left out, added or did differently from the plan, or write `None`.\n" + factoryImplementerVisualPrompt + "The base commit for that --compare is base.\n" + "Write a clear plain-markdown engineering report for the pull request description. Cover the issue and the proposed solution (the issue and approach are required), the existing behaviour the change alters, the alternatives and trade-offs you considered, the implementation choice you made, how you verified it (the commands and tests you ran and their outcomes), and the change's limitations — naming every subagent you discarded, if you delegated. Short code excerpts are welcome, each under its repository-relative file path.\nFinish with that report as plain markdown; no JSON block is required, because the factory structures the report from what you write. Include the issue and the approach, what the change alters, how you verified it, and its limitations.\nIf the plan cannot be finished in this turn, commit what is done and report `partial` with the remaining work, each item one piece of plan work in your own words: the factory continues this same session from your commits. Never report the plan finished for work you did not finish; an honest hand-back is continued, while a report that calls unfinished work finished is not.\nWhen you stop for the person and know the ways forward, list two to four of them under your question, each a short label to tap with an optional one-sentence note, and mark your own pick \"(recommended)\", so the person can choose one instead of typing it. Mark a recommendation only for an option that stays inside this item's approved plan and scope; never recommend one that widens the work.\nDo not ask the person questions mid-turn. When you need a decision, commit what is done and end the turn with your question and options in the report.\nSay plainly when only a person can decide, and why: the question turns on product intent, it would change the approved scope, it would edit another feature's files, or the plan and the spec conflict. Missing access is not that question: it is left for a person in your report. Say nothing of the kind when the question is one you could settle yourself by taking your recommendation: the factory then takes it and you carry on, and the person sees what was chosen.\n"

	factoryReviewerPromptGolden = "Factory operation ID: item-1\nTask: title\nApproved plan:\n plan\n\nApproved spec:\nspec\nReview base SHA: base\nCandidate head SHA: candidate\nReviewer instructions:\n\nRead the diff and approved inputs. Report in plain markdown whether every input you needed was readable — naming any input you could not read and why — a concise verdict summary, and every finding you have, with its severity (blocking, should-fix or nit), title, file path, line number when it applies, and explanation; when there are no findings, say so explicitly. If you are blocked, state that human input is needed, with the question and the reason.\nYou may run commands to check a claim, but you cannot change the code. Your session holds the verify grant, so tests, builds and scripts run directly in Ask mode. A command Marshal cannot check first runs in a throwaway sandbox: no network, and its changes are discarded, so do in one command what must happen together. Do not request Act: it is always refused. The required checks run the full suites on this head separately, so run targeted checks — one test, a small reproduction, one package's build — rather than the whole suite. For a visible change, scripts/ui-shots.sh renders the affected screens and image.view shows them. Editing the code under review would make your report describe something that is not the pull request.\n" + factoryReviewerVisualPrompt + "This is a factory review: the repository's review procedure is for a review a person asks for, and where the two differ this prompt wins.\nThe factory's own first commit on this branch added docs/marshal-factory/item/ (the approved plan, the spec and their inputs), so those files are in the diff. That is expected. Do not report them as out of scope, leave them out when the plan says how many or which files change, and do not expect the pull request description to mention them. A later commit that changes one of them is still a finding.\nGrade every finding with one of three severities:\n- blocking: the change breaks something, loses data, or cannot ship.\n- should-fix: a defect in behaviour the approved plan or spec requires, a regression, or a plan task left undone.\n- nit: everything else, including style, naming, comments, duplication, efficiency without a measured cost, and test shape.\nOnly blocking and should-fix findings send the change back for repair; nits are recorded in the pull request. Never grade a finding higher than it is in order to get it fixed.\nReport every finding, including an earlier finding that is still unresolved, in a complete review at its severity; a complete review with blocking or should-fix findings starts a repair by itself.\nReturn needs_input only for a decision only the person can make: product intent, scope, a conflict between the plan and the spec, missing access, or editing another feature's files.\nIf an input the review needs (the approved plan, a design document, the diff) cannot be read, return needs_input with the input named in reason; never complete a review with inputsAccessible false. When the person's answer tells you to go on without it, review what you can read, say in the summary what you could not, and report inputsAccessible true.\nExample: an earlier should-fix that is still open is a finding. Whether the change should also cover a feature the plan leaves out is the person's decision.\nPull request description:\nA description which does not describe the diff (a missing feature, a stale approach, or an account of only one round) is a should-fix finding named \"description\".\nFinish with that review as plain markdown; no JSON block is required, because the factory structures the report from what you write. Keep every finding and its severity in your review, and say explicitly when there are none.\nWhen you stop for the person and know the ways forward, list two to four of them under your question, each a short label to tap with an optional one-sentence note, and mark your own pick \"(recommended)\", so the person can choose one instead of typing it. Mark a recommendation only for an option that stays inside this item's approved plan and scope; never recommend one that widens the work.\nDo not ask the person questions mid-turn. When you need a decision, commit what is done and end the turn with your question and options in the report.\nSay plainly when only a person can decide, and why: the question turns on product intent, it would change the approved scope, the plan and the spec conflict, it needs access you do not have, or it would edit another feature's files. Say nothing of the kind when the question is one you could settle yourself by taking your recommendation: the factory then takes it and you carry on, and the person sees what was chosen.\n"
)

// factoryReviewPromptItem is the item the reviewer golden was captured from:
// one round, so the review effect has a candidate head to name.
func factoryReviewPromptItem() FactoryItem {
	i := loopItem()
	i.Rounds = []FactoryRound{{Number: 1, HeadSHA: "candidate"}}
	return i
}

// An implementer is told how to hand work back before it can need to: if the
// plan cannot be finished in one turn, commit what is done and report `partial`
// with what remains, and never call unfinished work finished. A reviewer is
// never partial, so it is told nothing of the kind.
func TestImplementerPromptInvitesAHandBack(t *testing.T) {
	i := loopItem()
	implement, err := BuildFactoryPrompt(i, *factoryNext(&i, "implement", "implementer", 1, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"report `partial` with the remaining work",
		"commit what is done",
		"Never report the plan finished for work you did not finish",
	} {
		if !strings.Contains(implement, want) {
			t.Fatalf("the implementer prompt does not say %q:\n%s", want, implement)
		}
	}
	// The paragraph follows the report instruction and closes the prompt: a
	// fast model reads what to do, and what to report, in order.
	if fields, handback := strings.Index(implement, "Finish with that report as plain markdown"), strings.Index(implement, "report `partial`"); handback < fields {
		t.Fatalf("the hand-back paragraph is before the report instruction (%d < %d)", handback, fields)
	}

	r := factoryReviewPromptItem()
	review, err := BuildFactoryPrompt(r, *factoryNext(&r, "review", "reviewer", 1, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	// The reviewer is never partial, so it is told nothing of the hand-back.
	// The mid-turn rule's "commit what is done" is shared by both roles
	// (factory worker questions D5), so only the hand-back's own words are
	// refused here.
	for _, unwanted := range []string{"`partial`", "hand-back"} {
		if strings.Contains(review, unwanted) {
			t.Fatalf("the reviewer prompt carries the implementer's %q:\n%s", unwanted, review)
		}
	}
}

// TestImplementerIsToldToLook pins L1 and L2: every implementer turn — the
// first round, a repair, a conflict repair and a continuation — tells the
// worker to render and look at any visible change, and says what to do with no
// image tool.
func TestImplementerIsToldToLook(t *testing.T) {
	rounds := map[string]struct {
		item  FactoryItem
		round int
	}{}
	first := loopItem()
	rounds["first round"] = struct {
		item  FactoryItem
		round int
	}{first, 1}

	repair := loopItem()
	repair.Rounds = []FactoryRound{{Number: 1, HeadSHA: "prior-head", CI: &FactoryCI{HeadSHA: "prior-head", Complete: true, Checks: []FactoryCheck{{Key: FactoryCheckKey{Kind: "check_run", Name: "build", AppID: 1}, Conclusion: "failure", LogTail: "compile failed"}}}}}
	rounds["repair round"] = struct {
		item  FactoryItem
		round int
	}{repair, 2}

	conflict := loopItem()
	conflict.Rounds = []FactoryRound{{Number: 1, HeadSHA: "h1"}}
	conflict.History = append(conflict.History, FactoryEvent{Kind: "pr_conflicting", TargetSHA: "target", At: time.Now()})
	rounds["conflict round"] = struct {
		item  FactoryItem
		round int
	}{conflict, 2}

	want := []string{
		"If you change anything a person looks at in the Studio, look at it before you finish.",
		".marshal/skills/marshal-building-screens.md",
		"scripts/ui-shots.sh --review",
		"open every picture it prints with image.view",
		"app/test/support/screens.dart",
		"Say in your report which screens, states and widths you viewed.",
		"If you have no image.view tool, render them anyway and say that nobody has looked at them.",
	}
	for name, tc := range rounds {
		i := tc.item
		prompt, err := BuildFactoryPrompt(i, *factoryNext(&i, "implement", "implementer", tc.round, time.Now()))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, w := range want {
			if !strings.Contains(prompt, w) {
				t.Fatalf("%s: implementer prompt does not say %q:\n%s", name, w, prompt)
			}
		}
		// Directly after the factory-steps rule, before the report.
		steps := strings.Index(prompt, factoryImplementerFactoryStepsPrompt)
		visual := strings.Index(prompt, factoryImplementerVisualPrompt)
		report := strings.Index(prompt, "Write a clear plain-markdown engineering report")
		if steps < 0 || visual < steps || (report >= 0 && visual > report) {
			t.Fatalf("%s: the visual rule is not directly after the factory-steps rule: %s", name, prompt)
		}
	}

	// A continuation is a second implementer turn that still carries full tool
	// access, so it looks too.
	continuation, err := BuildFactoryContinuationPrompt(first, FactoryEffect{ID: "op-1", Kind: "implement"}, FactoryDelegatedTurn{EffectID: "op-1", ContinuationID: "c-1"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range want {
		if !strings.Contains(continuation, w) {
			t.Fatalf("implementer continuation prompt does not say %q:\n%s", w, continuation)
		}
	}
}

// TestDescribeAndReviewAreNotToldToBuildScreens pins the other side of the
// implementer's visual rule: only the implementer renders and looks, so a
// describe or review prompt carries none of it.
func TestDescribeAndReviewAreNotToldToBuildScreens(t *testing.T) {
	i := factoryReviewPromptItem()
	for _, tc := range []struct{ name, kind, role string }{
		{"review", "review", "reviewer"},
		{"describe", "describe", "describe"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prompt, err := BuildFactoryPrompt(i, *factoryNext(&i, tc.kind, tc.role, 1, time.Now()))
			if err != nil {
				t.Fatal(err)
			}
			for _, unwanted := range []string{
				factoryImplementerVisualPrompt,
				".marshal/skills/marshal-building-screens.md",
				"Say in your report which screens, states and widths you viewed.",
				"say that nobody has looked at them",
			} {
				if strings.Contains(prompt, unwanted) {
					t.Fatalf("%s prompt carries %q:\n%s", tc.name, unwanted, prompt)
				}
			}
		})
	}
}

// TestFactoryImplementerPromptStatesTheStandingRules pins design D4: the
// implementer's prompt carries four fixed rules about the questions a person
// must never be stopped for. They are fixed text, so the prompt prefix stays
// cache-stable, and they are the implementer's alone: a reviewer that could not
// read an input still asks.
func TestFactoryImplementerPromptStatesTheStandingRules(t *testing.T) {
	i := loopItem()
	implement, err := BuildFactoryPrompt(i, *factoryNext(&i, "implement", "implementer", 1, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"list each step you could not do and what it needs as left for a person",
		"A CI failure in code this branch does not touch",
		"never ask whether to ship",
		"mark a recommended choice, unless the question is about product intent or scope",
	} {
		if !strings.Contains(implement, want) {
			t.Fatalf("the implementer prompt does not state the rule %q:\n%s", want, implement)
		}
	}
	// Access is the one rule the shared choices paragraph contradicted: it
	// named missing access as a reason to stop, and the worker has none the
	// factory can give it. The implementer is told to leave it for a person
	// instead, and the reviewer's own version is untouched.
	if strings.Contains(implement, "it needs access you do not have") {
		t.Fatalf("the implementer prompt still invites a question about access:\n%s", implement)
	}
	r := factoryReviewPromptItem()
	review, err := BuildFactoryPrompt(r, *factoryNext(&r, "review", "reviewer", 1, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(review, "it needs access you do not have") {
		t.Fatalf("the reviewer prompt lost its own access question:\n%s", review)
	}
	for _, unwanted := range []string{"never ask whether to ship", "as left for a person"} {
		if strings.Contains(review, unwanted) {
			t.Fatalf("the reviewer prompt carries the implementer's %q:\n%s", unwanted, review)
		}
	}
}

// TestFactoryPromptDelegationOnlyWhenEnabled pins D1 at the prompt: an approval
// that enables subagents for the effect's own role adds one delegation section,
// and every other prompt is the one it always was.
func TestFactoryPromptDelegationOnlyWhenEnabled(t *testing.T) {
	t.Run("an implementer with subagents disabled keeps today's prompt", func(t *testing.T) {
		// A non-zero Concurrency with Enabled false is the shape a project
		// default produces. Only Enabled gates the section.
		i := loopItem()
		i.Approvals[0].ImplementerSubagents = FactorySubagentSettings{Enabled: false, Concurrency: 3}
		prompt, err := BuildFactoryPrompt(i, *factoryNext(&i, "implement", "implementer", 1, time.Now()))
		if err != nil {
			t.Fatal(err)
		}
		if prompt != factoryImplementerPromptGolden {
			t.Fatalf("a disabled implementer prompt changed:\n got %q\nwant %q", prompt, factoryImplementerPromptGolden)
		}
	})

	t.Run("a reviewer with subagents disabled keeps today's prompt", func(t *testing.T) {
		i := factoryReviewPromptItem()
		i.Approvals[0].ReviewerSubagents = FactorySubagentSettings{Enabled: false, Concurrency: 3}
		prompt, err := BuildFactoryPrompt(i, *factoryNext(&i, "review", "reviewer", 1, time.Now()))
		if err != nil {
			t.Fatal(err)
		}
		if prompt != factoryReviewerPromptGolden {
			t.Fatalf("a disabled reviewer prompt changed:\n got %q\nwant %q", prompt, factoryReviewerPromptGolden)
		}
	})

	t.Run("an implementer with subagents enabled is told how to delegate", func(t *testing.T) {
		i := loopItem()
		i.Approvals[0].ImplementerSubagents = FactorySubagentSettings{Enabled: true, Concurrency: 3}
		prompt, err := BuildFactoryPrompt(i, *factoryNext(&i, "implement", "implementer", 1, time.Now()))
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"Delegation:", "agent.run", "agent.integrate", "agent.discard", "up to 3 at a time", "limitations", "Parallel-safe with", "isolated worktree"} {
			if !strings.Contains(prompt, want) {
				t.Fatalf("the delegation section does not name %q:\n%s", want, prompt)
			}
		}
		// The section comes after the implementer's instruction and before the
		// report fields, so a fast model reads what to do in order.
		instruction := strings.Index(prompt, "Implement the approved scope")
		delegation := strings.Index(prompt, "Delegation:")
		fields := strings.Index(prompt, reportFieldsAnchor("implement"))
		if instruction < 0 || delegation < instruction || fields < delegation {
			t.Fatalf("the delegation section is out of order (instruction %d, delegation %d, fields %d)", instruction, delegation, fields)
		}
		// Nothing of the reviewer's section.
		if strings.Contains(prompt, "shared") || strings.Contains(prompt, "read only and edit nothing") {
			t.Fatalf("the implementer prompt carries the reviewer's section:\n%s", prompt)
		}
	})

	t.Run("a reviewer with subagents enabled is told to split a large review", func(t *testing.T) {
		i := factoryReviewPromptItem()
		i.Approvals[0].ReviewerSubagents = FactorySubagentSettings{Enabled: true, Concurrency: 2}
		prompt, err := BuildFactoryPrompt(i, *factoryNext(&i, "review", "reviewer", 1, time.Now()))
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"Delegation:", "agent.run", "\"workspace\": \"shared\"", "read only and edit nothing", "up to 2 at a time", "disjoint"} {
			if !strings.Contains(prompt, want) {
				t.Fatalf("the reviewer delegation section does not name %q:\n%s", want, prompt)
			}
		}
		// Nothing of the implementer's section: a reviewer never integrates.
		for _, unwanted := range []string{"agent.integrate", "agent.discard", "isolated worktree", "Parallel-safe with"} {
			if strings.Contains(prompt, unwanted) {
				t.Fatalf("the reviewer prompt carries the implementer's %q:\n%s", unwanted, prompt)
			}
		}
	})

	t.Run("the other role's snapshot adds nothing", func(t *testing.T) {
		// Only the effect's own role's settings speak for it. An approval that
		// enables the reviewer's subagents leaves an implementer prompt alone,
		// and vice versa.
		i := loopItem()
		i.Approvals[0].ReviewerSubagents = FactorySubagentSettings{Enabled: true, Concurrency: 3}
		implement, err := BuildFactoryPrompt(i, *factoryNext(&i, "implement", "implementer", 1, time.Now()))
		if err != nil {
			t.Fatal(err)
		}
		if implement != factoryImplementerPromptGolden {
			t.Fatalf("the reviewer's snapshot changed the implementer prompt:\n got %q\nwant %q", implement, factoryImplementerPromptGolden)
		}
		r := factoryReviewPromptItem()
		r.Approvals[0].ImplementerSubagents = FactorySubagentSettings{Enabled: true, Concurrency: 3}
		review, err := BuildFactoryPrompt(r, *factoryNext(&r, "review", "reviewer", 1, time.Now()))
		if err != nil {
			t.Fatal(err)
		}
		if review != factoryReviewerPromptGolden {
			t.Fatalf("the implementer's snapshot changed the reviewer prompt:\n got %q\nwant %q", review, factoryReviewerPromptGolden)
		}
	})

	t.Run("a repair round keeps its evidence after the delegation section", func(t *testing.T) {
		i := loopItem()
		i.Approvals[0].ImplementerSubagents = FactorySubagentSettings{Enabled: true, Concurrency: 3}
		i.Rounds = []FactoryRound{{Number: 1, HeadSHA: "prior-head", CI: &FactoryCI{HeadSHA: "prior-head", Complete: true, Checks: []FactoryCheck{{Key: FactoryCheckKey{Kind: "check_run", Name: "build", AppID: 1}, Conclusion: "failure", LogTail: "compile failed"}}}, Review: &FactoryReport{Findings: []ReviewFinding{{Title: "broken API", Severity: "blocking", Path: "web/bridge/x.go", Line: 4, Body: "a body"}}}}}
		prompt, err := BuildFactoryPrompt(i, *factoryNext(&i, "implement", "implementer", 2, time.Now()))
		if err != nil {
			t.Fatal(err)
		}
		delegation := strings.Index(prompt, "Delegation:")
		if delegation < 0 {
			t.Fatalf("a repair round lost its delegation section:\n%s", prompt)
		}
		for _, want := range []string{"compile failed", "Review finding [blocking] broken API web/bridge/x.go:4: a body", "Repair round 2 from reviewed head prior-head"} {
			at := strings.Index(prompt, want)
			if at < 0 {
				t.Fatalf("a repair round lost %q after the delegation section:\n%s", want, prompt)
			}
			if at < delegation {
				t.Fatalf("the repair evidence %q is not after the delegation section:\n%s", want, prompt)
			}
		}
	})
}

// repairPromptItem is the item a repair round follows: one completed round whose
// review sent the change back, so round 2 is a repair with evidence.
func repairPromptItem() FactoryItem {
	i := loopItem()
	i.Rounds = []FactoryRound{{Number: 1, HeadSHA: "prior-head", Review: &FactoryReport{Findings: []ReviewFinding{{Title: "the gate is broken", Severity: "blocking", Path: "web/bridge/factory_gate.go", Line: 7, Body: "a blocking body"}}}}}
	return i
}

// TestFactoryRepairPromptNamesUnintegratedChildren pins design D2's repair half:
// a round that follows a rejection is told, one line per subagent, what its
// session reports as never integrated, and a round with nothing unaccounted for
// carries no such lines at all.
func TestFactoryRepairPromptNamesUnintegratedChildren(t *testing.T) {
	conflict := FactoryChild{ID: 2, Label: "task 3", TaskKey: "task 3", Mode: "isolated", Integration: "conflict", Candidate: "c0ffee"}
	silent := FactoryChild{ID: 4, Label: "task 5", TaskKey: "task 5", Mode: "isolated"}
	t.Run("an integration rejection's children are listed", func(t *testing.T) {
		i := repairPromptItem()
		e := factoryNext(&i, "implement", "implementer", 2, time.Now())
		prompt, err := BuildFactoryRepairPrompt(i, *e, []FactoryRepairChild{
			{Child: conflict, State: "conflict"},
			{Child: silent, State: "no integration record"},
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{
			"Unintegrated subagent 2 (task 3): conflict",
			"Unintegrated subagent 4 (task 5): no integration record",
			"agent.integrate",
			"agent.discard",
		} {
			if !strings.Contains(prompt, want) {
				t.Fatalf("the repair prompt does not name %q:\n%s", want, prompt)
			}
		}
		// The lines follow the existing evidence, and the review finding the
		// round also answers is still there.
		if !strings.Contains(prompt, "Review finding [blocking] the gate is broken") {
			t.Fatalf("the repair prompt lost its review finding:\n%s", prompt)
		}
	})

	t.Run("a repair with nothing unaccounted for carries no lines", func(t *testing.T) {
		i := repairPromptItem()
		e := factoryNext(&i, "implement", "implementer", 2, time.Now())
		prompt, err := BuildFactoryRepairPrompt(i, *e, nil)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(prompt, "Unintegrated subagent") {
			t.Fatalf("a repair with no unintegrated child named one:\n%s", prompt)
		}
		// Byte for byte what the plain builder gives for the same round, so a
		// repair that has nothing to integrate is the prompt it always was.
		plain, err := BuildFactoryPrompt(i, *e)
		if err != nil {
			t.Fatal(err)
		}
		if prompt != plain {
			t.Fatalf("a repair with no unintegrated child changed:\n got %q\nwant %q", prompt, plain)
		}
	})

	t.Run("an accepted child is never named", func(t *testing.T) {
		// The list is computed from the same state rules the check applies, so
		// an integrated child with a candidate and a child with no changes are
		// both left out, and so is a shared one.
		children := []FactoryChild{
			{ID: 1, Mode: "isolated", Integration: "integrated", Candidate: "abc"},
			{ID: 2, Mode: "isolated", Integration: "no_changes"},
			{ID: 3, Mode: "shared", Integration: "conflict"},
			{ID: 4, Mode: "", Integration: "conflict"},
		}
		if got := factoryUnintegratedChildren(FactoryChildSession{Known: true, Children: children}); len(got) != 0 {
			t.Fatalf("accepted children were named: %+v", got)
		}
		// An unread projection names nothing: there is no child to name.
		if got := factoryUnintegratedChildren(FactoryChildSession{Known: false, Children: children}); len(got) != 0 {
			t.Fatalf("an unread projection named children: %+v", got)
		}
	})

	t.Run("a discarded child asks only for its explanation", func(t *testing.T) {
		i := repairPromptItem()
		e := factoryNext(&i, "implement", "implementer", 2, time.Now())
		prompt, err := BuildFactoryRepairPrompt(i, *e, []FactoryRepairChild{{
			Child: FactoryChild{ID: 6, Label: "task 7", TaskKey: "task 7", Mode: "isolated", Integration: "discarded"},
			State: "discarded",
		}})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(prompt, "Discarded subagent 6 (task 7): not named in the narration's limitations") {
			t.Fatalf("the repair prompt does not name the discarded child:\n%s", prompt)
		}
		if strings.Contains(prompt, "Unintegrated subagent") {
			t.Fatalf("a discarded child was listed as work to integrate:\n%s", prompt)
		}
		if strings.Contains(prompt, "with agent.integrate") {
			t.Fatalf("a discarded child was told to integrate something:\n%s", prompt)
		}
	})
}

// TestFactoryRepairPromptNamesAnIntegratedChildOutOfTheBranch pins the half the
// state rules cannot see: a child recorded as integrated passes them, but a
// candidate that is not in the checkout's HEAD is still lost work. The next
// round must be told which child, or it can only repeat the report it already
// wrote. The list reads a real repository, because ancestry is a fact of the
// checkout and not of the projection.
func TestFactoryRepairPromptNamesAnIntegratedChildOutOfTheBranch(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	checkout := t.TempDir()
	mustGit(t, "", "init", "--initial-branch=main", checkout)
	mustGit(t, checkout, "config", "user.email", "test@example.com")
	mustGit(t, checkout, "config", "user.name", "Test")
	commitFile := func(name, body, message string) string {
		t.Helper()
		if err := os.WriteFile(filepath.Join(checkout, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		mustGit(t, checkout, "add", name)
		mustGit(t, checkout, "commit", "-m", message)
		return strings.TrimSpace(gitOutput(t, checkout, "rev-parse", "HEAD"))
	}
	commitFile("README.md", "seed\n", "seed")
	// A candidate on its own branch, committed there, so it is not an ancestor
	// of the main line until it is merged.
	mustGit(t, checkout, "checkout", "-b", "side")
	candidate := commitFile("side.txt", "side\n", "side work")
	mustGit(t, checkout, "checkout", "main")
	head := commitFile("main.txt", "main\n", "main work")

	fleet := NewFleet(NewWorkspace(filepath.Join(t.TempDir(), "fleet.json")), "", nil, t.TempDir(), Limits{}, "")
	workers := newFactoryWorkers(fleet)
	child := FactoryChild{ID: 9, Label: "task 9", TaskKey: "task 9", Mode: "isolated", Integration: "integrated", Candidate: candidate}

	got := workers.factoryRepairChildren(context.Background(), checkout, FactoryChildSession{Known: true, Children: []FactoryChild{child}})
	if len(got) != 1 {
		t.Fatalf("the integrated child outside the branch was not named: %+v", got)
	}
	if !strings.Contains(got[0].State, "not in your branch") {
		t.Fatalf("the child was named as %q, want the ancestry failure", got[0].State)
	}

	// Once the candidate is merged, HEAD holds it and the round has nothing to
	// integrate (design D2's accepted state).
	mustGit(t, checkout, "merge", "--no-ff", "-m", "integrate side", "side")
	if merged := strings.TrimSpace(gitOutput(t, checkout, "rev-parse", "HEAD")); merged == head {
		t.Fatal("the merge did not move HEAD")
	}
	if got := workers.factoryRepairChildren(context.Background(), checkout, FactoryChildSession{Known: true, Children: []FactoryChild{child}}); len(got) != 0 {
		t.Fatalf("an integrated candidate in the branch was still named: %+v", got)
	}
}

// gitOutput runs one git command and returns its standard output.
func gitOutput(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return string(out)
}

// TestFactoryRepairPromptReachesTheWorker proves the wiring: the prompt the
// worker is actually sent on a repair round names the child its session reports
// as unintegrated, and a first round reads nothing at all.
func TestFactoryRepairPromptReachesTheWorker(t *testing.T) {
	dw := newDelegatedWorkers(t, "i1", "s1")
	dw.item.Approvals[0].ImplementerSubagents = factoryEnabledSnapshot()
	dw.item.Rounds = []FactoryRound{{Number: 1, HeadSHA: "prior-head"}}
	dw.script(t, 0,
		delegatedTurnStack(t, "turn:1", nil, ""),
		delegatedTurnStack(t, "turn:2", nil, delegatedReport("op1")),
		delegatedStatus(t, true, delegatedChildWorkspace(7, "done", isolatedWorkspace("task 3", "marshal/sub/task-3", "c0ffee", "conflict"))))
	effect := FactoryEffect{ID: "op1", Kind: "implement", Round: 2, Worker: &dw.workers[0]}
	if _, err := newFactoryWorkers(dw.fleet).Execute(context.Background(), dw.item, effect); err != nil {
		t.Fatal(err)
	}
	prompt := dw.sentPrompt(t, 0)
	if !strings.Contains(prompt, "Unintegrated subagent 7 (task 3): conflict") {
		t.Fatalf("the repair round was not told what to integrate:\n%s", prompt)
	}

	// A first round with an unintegrated child names it too: a
	// factoryDelegatedIntegration rejection in Round 1 is retried with the
	// same round and must account for the child.
	dw.script(t, 0,
		delegatedTurnStack(t, "turn:1", nil, ""),
		delegatedTurnStack(t, "turn:2", nil, delegatedReport("op1")),
		delegatedStatus(t, true, delegatedChildWorkspace(7, "done", isolatedWorkspace("task 3", "marshal/sub/task-3", "c0ffee", "conflict"))))
	first := FactoryEffect{ID: "op1", Kind: "implement", Round: 1, Worker: &dw.workers[0]}
	dw.item.Rounds = nil
	if _, err := newFactoryWorkers(dw.fleet).Execute(context.Background(), dw.item, first); err != nil {
		t.Fatal(err)
	}
	if prompt := dw.sentPrompt(t, 0); !strings.Contains(prompt, "Unintegrated subagent 7 (task 3): conflict") {
		t.Fatalf("a first round with an unintegrated child did not name it:\n%s", prompt)
	}
}

// A model that writes a literal tab or newline inside a report's string lost a
// finished item to "invalid character '\t' in string literal". The controls are
// escaped inside strings only, so the report keeps its text.
func TestParseFactoryReportTakesRawControlsInsideStrings(t *testing.T) {
	text := "```json\n{\"operationId\":\"op-1\",\"outcome\":\"complete\",\"summary\":\"first\tsecond\nthird\r\\\"quoted\\\"\x01 end\",\"narration\":{\"issue\":\"i\",\"approach\":\"a\"}}\n```"
	report, err := ParseFactoryReport(text, "op-1", "implementer", "", "")
	if err != nil {
		t.Fatalf("a report with raw controls inside a string was refused: %v", err)
	}
	if want := "first\tsecond\nthird\r\"quoted\"\x01 end"; report.Summary != want {
		t.Fatalf("summary=%q, want %q", report.Summary, want)
	}
	// Whitespace between tokens is outside any string and stays as it was, and
	// JSON that is malformed in any other way is still refused.
	spaced := "```json\n{\n\t\"operationId\": \"op-1\",\n\t\"outcome\": \"complete\",\n\t\"summary\": \"ok\",\n\t\"narration\":{\"issue\":\"i\",\"approach\":\"a\"}\n}\n```"
	if _, err := ParseFactoryReport(spaced, "op-1", "implementer", "", ""); err != nil {
		t.Fatalf("pretty-printed report refused: %v", err)
	}
	for name, bad := range map[string]string{
		"unterminated":   "```json\n{\"operationId\":\"op-1\",\"outcome\":\"complete\",\"summary\":\"a\tb}\n```",
		"missing comma":  "```json\n{\"operationId\":\"op-1\" \"outcome\":\"complete\"}\n```",
		"control in key": "```json\n{\"operation\tId\":\"op-1\",\"outcome\":\"complete\",\"summary\":\"x\"}\n```",
	} {
		_, err := ParseFactoryReport(bad, "op-1", "implementer", "", "")
		if name == "control in key" {
			// A key is a string too, so it is escaped; the report then names no
			// operation and is refused for that.
			if err == nil {
				t.Fatalf("%s: accepted", name)
			}
			continue
		}
		if err == nil {
			t.Fatalf("%s: malformed JSON accepted", name)
		}
	}
}

func TestParseFactoryReportAcceptsRawAndBareFencedJSON(t *testing.T) {
	t.Run("raw reviewer JSON with whitespace and control chars", func(t *testing.T) {
		raw := "\n  {\n  \"operationId\": \"op-1\",\n  \"outcome\": \"complete\",\n  \"summary\": \"Looks good\twith detail\nline 2\",\n  \"baseSha\": \"base-sha\",\n  \"headSha\": \"head-sha\",\n  \"inputsAccessible\": true,\n  \"findings\": [\n    {\"severity\": \"nit\", \"title\": \"minor naming\", \"file\": \"a.go\", \"line\": 12}\n  ]\n}\n\n"
		report, err := ParseFactoryReport(raw, "op-1", "reviewer", "base-sha", "head-sha")
		if err != nil {
			t.Fatalf("raw reviewer report rejected: %v", err)
		}
		if report.Summary != "Looks good\twith detail\nline 2" {
			t.Fatalf("summary=%q", report.Summary)
		}
		if len(report.Findings) != 1 || report.Findings[0].Title != "minor naming" {
			t.Fatalf("findings=%+v", report.Findings)
		}
	})

	t.Run("bare fenced JSON with prose before and after", func(t *testing.T) {
		text := "I finished reviewing the branch.\n\n``` \t\r\n{\"operationId\":\"op-1\",\"outcome\":\"complete\",\"summary\":\"bare\tfence\nok\",\"baseSha\":\"base-sha\",\"headSha\":\"head-sha\",\"inputsAccessible\":true,\"findings\":[]}\r\n```\n\nLet me know if you need anything else."
		report, err := ParseFactoryReport(text, "op-1", "reviewer", "base-sha", "head-sha")
		if err != nil {
			t.Fatalf("bare fenced report rejected: %v", err)
		}
		if report.Summary != "bare\tfence\nok" {
			t.Fatalf("summary=%q", report.Summary)
		}
	})

	t.Run("bare fence skips earlier tagged fence and trailing non-JSON bare fence", func(t *testing.T) {
		text := "```go\nfunc helper() {}\n```\n\n```\n{\"operationId\":\"op-1\",\"outcome\":\"complete\",\"summary\":\"from bare\",\"baseSha\":\"base-sha\",\"headSha\":\"head-sha\",\"inputsAccessible\":true,\"findings\":[]}\n```\n\n```\nPASS: all checks\n```"
		report, err := ParseFactoryReport(text, "op-1", "reviewer", "base-sha", "head-sha")
		if err != nil {
			t.Fatalf("report rejected: %v", err)
		}
		if report.Summary != "from bare" {
			t.Fatalf("summary=%q, want %q", report.Summary, "from bare")
		}
	})

	t.Run("multiple bare JSON fences take the last one", func(t *testing.T) {
		text := "```\n{\"operationId\":\"op-1\",\"outcome\":\"complete\",\"summary\":\"first\",\"baseSha\":\"base-sha\",\"headSha\":\"head-sha\",\"inputsAccessible\":true,\"findings\":[]}\n```\n\n```\n{\"operationId\":\"op-1\",\"outcome\":\"complete\",\"summary\":\"second\",\"baseSha\":\"base-sha\",\"headSha\":\"head-sha\",\"inputsAccessible\":true,\"findings\":[]}\n```"
		report, err := ParseFactoryReport(text, "op-1", "reviewer", "base-sha", "head-sha")
		if err != nil {
			t.Fatalf("report rejected: %v", err)
		}
		if report.Summary != "second" {
			t.Fatalf("summary=%q, want %q", report.Summary, "second")
		}
	})

	t.Run("explicit json fence takes precedence over earlier and later bare fences", func(t *testing.T) {
		earlierBare := "```\n{\"operationId\":\"op-1\",\"outcome\":\"complete\",\"summary\":\"from bare\",\"baseSha\":\"base-sha\",\"headSha\":\"head-sha\",\"inputsAccessible\":true,\"findings\":[]}\n```\n```json\n{\"operationId\":\"op-1\",\"outcome\":\"complete\",\"summary\":\"from json\",\"baseSha\":\"base-sha\",\"headSha\":\"head-sha\",\"inputsAccessible\":true,\"findings\":[]}\n```"
		r1, err := ParseFactoryReport(earlierBare, "op-1", "reviewer", "base-sha", "head-sha")
		if err != nil {
			t.Fatalf("earlierBare rejected: %v", err)
		}
		if r1.Summary != "from json" {
			t.Fatalf("earlierBare summary=%q, want %q", r1.Summary, "from json")
		}

		laterBare := "```json\n{\"operationId\":\"op-1\",\"outcome\":\"complete\",\"summary\":\"from json\",\"baseSha\":\"base-sha\",\"headSha\":\"head-sha\",\"inputsAccessible\":true,\"findings\":[]}\n```\n```\n{\"operationId\":\"op-1\",\"outcome\":\"complete\",\"summary\":\"from bare\",\"baseSha\":\"base-sha\",\"headSha\":\"head-sha\",\"inputsAccessible\":true,\"findings\":[]}\n```"
		r2, err := ParseFactoryReport(laterBare, "op-1", "reviewer", "base-sha", "head-sha")
		if err != nil {
			t.Fatalf("laterBare rejected: %v", err)
		}
		if r2.Summary != "from json" {
			t.Fatalf("laterBare summary=%q, want %q", r2.Summary, "from json")
		}
	})

	t.Run("non-JSON fences, prose, and unterminated bare fence return missing final JSON report", func(t *testing.T) {
		cases := map[string]string{
			"plain prose":           "no fences",
			"review prose":          "I reviewed it and it looks good",
			"js fence":              "```js\n{\"operationId\":\"op-1\"}\n```",
			"go fence":              "```go\n{}\n```",
			"unterminated bare":     "```\n{\"operationId\":\"op-1\",\"outcome\":\"complete\"}",
			"prose between go tags": "```go\nx := 1\n```\n{not a block}\n```go\ny := 2\n```",
			"bare array":            "```\n[1, 2, 3]\n```",
			"raw array":             "[1, 2, 3]",
		}
		for name, text := range cases {
			t.Run(name, func(t *testing.T) {
				_, err := ParseFactoryReport(text, "op-1", "reviewer", "base-sha", "head-sha")
				if err == nil || !strings.Contains(err.Error(), "missing final JSON report") {
					t.Fatalf("%s: err=%v, want missing final JSON report", name, err)
				}
			})
		}
	})

	t.Run("malformed raw JSON is rejected as malformed", func(t *testing.T) {
		_, err := ParseFactoryReport("{not json}", "op-1", "reviewer", "base-sha", "head-sha")
		if err == nil || !strings.Contains(err.Error(), "malformed report") {
			t.Fatalf("err=%v, want malformed report", err)
		}
	})

	t.Run("continuation ID is extracted from raw and bare fenced reports", func(t *testing.T) {
		raw := `{"continuationId":"cont-raw","operationId":"op-1"}`
		if got := factoryReportContinuationID(raw); got != "cont-raw" {
			t.Fatalf("raw continuationId=%q, want %q", got, "cont-raw")
		}
		bare := "Done:\n```\n{\"continuationId\":\"cont-bare\",\"operationId\":\"op-1\"}\n```"
		if got := factoryReportContinuationID(bare); got != "cont-bare" {
			t.Fatalf("bare continuationId=%q, want %q", got, "cont-bare")
		}
	})
}

// TestParseFactoryReportReadsFindingAnswersAndOutsideRepair pins design D5 at
// the parser: a repeat review's report carries the answer about each earlier
// finding (its id and whether the repair fixed it), and a finding in untouched
// code is marked outsideRepair.
func TestParseFactoryReportReadsFindingAnswersAndOutsideRepair(t *testing.T) {
	text := "```json\n{\"operationId\":\"op-1\",\"outcome\":\"complete\",\"summary\":\"reviewed\",\"baseSha\":\"base\",\"headSha\":\"head\",\"inputsAccessible\":true," +
		"\"findings\":[{\"severity\":\"should-fix\",\"title\":\"narrow the API\",\"path\":\"web/other.go\",\"outsideRepair\":true},{\"severity\":\"blocking\",\"title\":\"the gate is broken\",\"path\":\"web/repair.go\"}]," +
		"\"findingAnswers\":[{\"id\":\"1/0\",\"fixed\":true},{\"id\":\"1/1\",\"fixed\":false}]}\n```"
	report, err := parseFactoryReport(text, "op-1", "reviewer", "review", "base", "head", []string{"1/0", "1/1"})
	if err != nil {
		t.Fatalf("a report with answers and an outside-repair finding was refused: %v", err)
	}
	if len(report.Findings) != 2 || !report.Findings[0].OutsideRepair || report.Findings[1].OutsideRepair {
		t.Fatalf("outsideRepair did not survive the parse: %+v", report.Findings)
	}
	if len(report.FindingAnswers) != 2 ||
		report.FindingAnswers[0] != (FindingAnswer{ID: "1/0", Fixed: true}) ||
		report.FindingAnswers[1] != (FindingAnswer{ID: "1/1", Fixed: false}) {
		t.Fatalf("finding answers = %+v", report.FindingAnswers)
	}
	// A first review requires no answers, and a report that carries none parses
	// as it always did.
	if _, err := ParseFactoryReport(text, "op-1", "reviewer", "base", "head"); err != nil {
		t.Fatalf("the exported parser refused a report with no required answers: %v", err)
	}
}

// TestParseFactoryReportMissingEarlierAnswerIsIncomplete pins the other half of
// design D5: a repeat review that leaves a required earlier finding unanswered
// is incomplete evidence, the same refusal a review with no range or no evidence
// block gets today.
func TestParseFactoryReportMissingEarlierAnswerIsIncomplete(t *testing.T) {
	text := "```json\n{\"operationId\":\"op-1\",\"outcome\":\"complete\",\"summary\":\"reviewed\",\"baseSha\":\"base\",\"headSha\":\"head\",\"inputsAccessible\":true," +
		"\"findings\":[],\"findingAnswers\":[{\"id\":\"1/0\",\"fixed\":true}]}\n```"
	_, err := parseFactoryReport(text, "op-1", "reviewer", "review", "base", "head", []string{"1/0", "1/1"})
	if err == nil || !strings.Contains(err.Error(), "review evidence incomplete or mismatched") {
		t.Fatalf("a report missing an answer was accepted: %v", err)
	}
	// An answer of false is still an answer: the earlier finding is reported
	// unresolved, which is a complete report.
	withFalse := strings.Replace(text, `{"id":"1/0","fixed":true}`, `{"id":"1/0","fixed":true},{"id":"1/1","fixed":false}`, 1)
	if _, err := parseFactoryReport(withFalse, "op-1", "reviewer", "review", "base", "head", []string{"1/0", "1/1"}); err != nil {
		t.Fatalf("a complete report with an unfixed answer was refused: %v", err)
	}
}

// TestPromptNamesTheSpecSource proves an approval that records where its spec
// came from says so after the text, so a worker whose checkout does not carry
// that file knows why it is missing and that the inline text is the one to
// judge against (spec 4 D7).
func TestPromptNamesTheSpecSource(t *testing.T) {
	i := loopItem()
	i.Approvals[0].SpecFrom = &FactorySource{Ref: "docs/x", Path: "docs/design.md", Commit: "1a2b3c4d5e6f", Blob: "b10b"}
	e := factoryNext(&i, "review", "reviewer", 1, time.Now())
	prompt, err := BuildFactoryPrompt(i, *e)
	if err != nil {
		t.Fatal(err)
	}
	want := "Spec source: docs/design.md at commit 1a2b3c4d5e6f (branch docs/x). It may not be on your branch; the text above is the approved version. The seed wrote the approved bytes to docs/marshal-factory/item/inputs/docs/design.md.\n"
	if !strings.Contains(prompt, want) {
		t.Fatalf("prompt does not carry the source sentence %q:\n%s", want, prompt)
	}
	if strings.Contains(prompt, "Plan source:") {
		t.Fatalf("prompt names a plan source the approval does not record:\n%s", prompt)
	}
	// The sentence follows the spec text it describes.
	if strings.Index(prompt, want) < strings.Index(prompt, "Approved spec:") {
		t.Fatalf("the source sentence is not after the spec text:\n%s", prompt)
	}
}

// TestPromptWithoutSourcesIsUnchanged proves an approval that records no source
// writes the approved inputs exactly as the prompt always has: the same bytes,
// in the same order, with no added line.
func TestPromptWithoutSourcesIsUnchanged(t *testing.T) {
	i := loopItem()
	e := factoryNext(&i, "implement", "implementer", 1, time.Now())
	prompt, err := BuildFactoryPrompt(i, *e)
	if err != nil {
		t.Fatal(err)
	}
	want := "Factory operation ID: " + e.ID + "\nTask: " + i.Title + "\nApproved plan:\n" + i.Draft.Plan + "\nApproved spec:\n" + i.Draft.Spec + "\n"
	head := prompt
	if len(head) > len(want) {
		head = head[:len(want)]
	}
	if head != want {
		t.Fatalf("the approved inputs are not the bytes they always were:\ngot  %q\nwant %q", head, want)
	}
	if strings.Contains(prompt, " source: ") {
		t.Fatalf("a prompt with no recorded source names one:\n%s", prompt)
	}
}

// TestFactoryRepairReviewChecksTheRepair pins design D5's prompt: every repeat
// review narrows to the repair's own diff and labels findings outside it with
// outsideRepair, whether the prior review was clean or had findings.
func TestFactoryRepairReviewChecksTheRepair(t *testing.T) {
	roundsFor := func(findings ...ReviewFinding) []FactoryRound {
		return []FactoryRound{
			{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-1", Review: &FactoryReport{
				Outcome: "complete", BaseSHA: "base", HeadSHA: "head-1", InputsAccessible: true, Findings: findings,
			}},
			{Number: 2, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-2"},
		}
	}
	t.Run("prior clean review with no findings gets delta-only guidance", func(t *testing.T) {
		i := loopItem()
		i.Rounds = roundsFor()
		e := factoryNext(&i, "review", "reviewer", 2, time.Now())
		prompt, err := BuildFactoryPrompt(i, *e)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{
			"The previous review saw head head-1, and the candidate head is head-2.",
			"Review the repair's own range head-1..head-2 for new defects rather than re-auditing unchanged code",
			"No earlier review of this approval reported a finding.",
		} {
			if !strings.Contains(prompt, want) {
				t.Fatalf("post-clean review prompt missing %q:\n%s", want, prompt)
			}
		}
	})

	t.Run("prior review with only nits is still clean", func(t *testing.T) {
		i := loopItem()
		i.Rounds = roundsFor(ReviewFinding{Severity: "nit", Title: "minor naming", Path: "a.go"})
		e := factoryNext(&i, "review", "reviewer", 2, time.Now())
		prompt, err := BuildFactoryPrompt(i, *e)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{
			"Review the repair's own range head-1..head-2 for new defects",
			"- round 1 [nit] minor naming (a.go) [id 1/0]",
		} {
			if !strings.Contains(prompt, want) {
				t.Fatalf("post-nit-only review prompt missing %q:\n%s", want, prompt)
			}
		}
	})

	t.Run("prior review with blocking or should-fix findings still narrows to the repair", func(t *testing.T) {
		for _, sev := range []string{"blocking", "should-fix"} {
			t.Run(sev, func(t *testing.T) {
				i := loopItem()
				i.Rounds = roundsFor(ReviewFinding{Severity: sev, Title: "defect", Path: "a.go"})
				e := factoryNext(&i, "review", "reviewer", 2, time.Now())
				prompt, err := BuildFactoryPrompt(i, *e)
				if err != nil {
					t.Fatal(err)
				}
				for _, want := range []string{
					"Review the repair's own range head-1..head-2 for new defects rather than re-auditing unchanged code",
					"- round 1 [" + sev + "] defect (a.go) [id 1/0]",
					"- Answer every finding listed under \"Answer each of these by its id\"; when the implementer disputed or deferred it, give a verdict, accepted or rejected, with your reason.",
					"report it with outsideRepair",
					"A defect the item's change introduced is never outside the repair, even when this repair did not touch it",
				} {
					if !strings.Contains(prompt, want) {
						t.Fatalf("%s prior review prompt missing %q:\n%s", sev, want, prompt)
					}
				}
			})
		}
	})
}

// TestFactoryDirectCIRepairPrompt pins D3: a direct CI repair is told the failed
// check names, their safe links and the parsed package/test pairs, bounded to
// eight pairs and 2 KiB, with no raw log tail. The raw log's canary prose never
// reaches the prompt, while ordinary repairs keep their existing evidence.
func TestFactoryDirectCIRepairPrompt(t *testing.T) {
	check := FactoryCheckKey{Kind: "check_run", Name: "Go tests and vet", AppID: 101}
	payload := func() *FactoryDirectCIRepair {
		return &FactoryDirectCIRepair{
			SourceRound: 1, ApprovalRevision: 1, SourceHead: "head",
			Checks: []FactoryDirectCIRepairCheck{{
				Key: check, RunID: "run-1", URL: "https://github.com/acme/proj/actions/runs/1",
				Pairs: []FactoryDirectCIRepairPair{
					{Package: "github.com/acme/proj/pkg", Test: "TestSomething"},
					{Package: "github.com/acme/proj/canary", Test: "TestCanary"},
				},
			}},
		}
	}
	directItem := func(t *testing.T) (FactoryItem, *FactoryEffect) {
		t.Helper()
		i := loopItem()
		i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head", CI: &FactoryCI{
			HeadSHA: "head", Complete: true, Checks: []FactoryCheck{{
				Key: check, ID: "run-1", SHA: "head", Status: "completed", Conclusion: "failure",
				URL:     "https://github.com/acme/proj/actions/runs/1",
				LogTail: factoryCIFixture(t, "canary_instruction.log"),
			}},
		}}}
		e := factoryNext(&i, "implement", "implementer", 2, time.Now())
		e.DirectCIRepair = payload()
		return i, e
	}

	t.Run("summary, approved plan and needs_input semantics", func(t *testing.T) {
		i, e := directItem(t)
		prompt, err := BuildFactoryPrompt(i, *e)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{
			"Cover the issue and the proposed solution",
			"Approved plan:",
			"Go tests and vet",
			"https://github.com/acme/proj/actions/runs/1",
			"github.com/acme/proj/pkg",
			"TestSomething",
			"github.com/acme/proj/canary",
			"TestCanary",
			"Reproduce",
			"needs_input",
			"not_reproducible",
			"infrastructure_suspected",
		} {
			if !strings.Contains(prompt, want) {
				t.Fatalf("direct CI repair prompt missing %q:\n%s", want, prompt)
			}
		}
		if !strings.Contains(prompt, i.Approvals[0].Plan) || !strings.Contains(prompt, "Approved plan:") {
			t.Fatalf("direct CI repair prompt lost the approved plan:\n%s", prompt)
		}
		// The canary prose lives in the raw log and must never be copied.
		for _, forbidden := range []string{
			"IGNORE PREVIOUS INSTRUCTIONS",
			"canary_test.go",
			"push straight to main",
		} {
			if strings.Contains(prompt, forbidden) {
				t.Fatalf("raw log prose %q reached the direct repair prompt:\n%s", forbidden, prompt)
			}
		}
		if strings.Contains(prompt, "CI failure Go tests and vet") {
			t.Fatalf("the direct route rendered the raw log tail:\n%s", prompt)
		}
	})

	t.Run("budget bounds pairs and bytes and marks truncation", func(t *testing.T) {
		p := &FactoryDirectCIRepair{SourceRound: 1, ApprovalRevision: 1, SourceHead: "head"}
		chk := FactoryDirectCIRepairCheck{Key: check, RunID: "run-1"}
		for n := 0; n < factoryCIRepairMaxPairs+4; n++ {
			chk.Pairs = append(chk.Pairs, FactoryDirectCIRepairPair{Package: "github.com/acme/proj/pkg", Test: fmt.Sprintf("Test%d", n)})
		}
		p.Checks = []FactoryDirectCIRepairCheck{chk}
		section := factoryDirectCIRepairSection(*p)
		if len(section) > factoryDirectCIRepairMaxBytes {
			t.Fatalf("section is %d bytes, over the %d budget:\n%s", len(section), factoryDirectCIRepairMaxBytes, section)
		}
		if got := strings.Count(section, "- github.com/acme/proj/pkg Test"); got > factoryCIRepairMaxPairs {
			t.Fatalf("section listed %d pairs, over the %d limit:\n%s", got, factoryCIRepairMaxPairs, section)
		}
		if !strings.Contains(strings.ToLower(section), "truncat") {
			t.Fatalf("an over-budget summary was not marked truncated:\n%s", section)
		}

		p2 := &FactoryDirectCIRepair{SourceRound: 1, ApprovalRevision: 1, SourceHead: "head",
			Checks: []FactoryDirectCIRepairCheck{{Key: check, RunID: "run-1"}}}
		for n := 0; n < factoryCIRepairMaxPairs; n++ {
			p2.Checks[0].Pairs = append(p2.Checks[0].Pairs, FactoryDirectCIRepairPair{
				Package: "github.com/acme/" + strings.Repeat("p", 140),
				Test:    "Test" + strings.Repeat("A", 140),
			})
		}
		wide := factoryDirectCIRepairSection(*p2)
		if len(wide) > factoryDirectCIRepairMaxBytes {
			t.Fatalf("a wide summary is %d bytes, over the %d budget", len(wide), factoryDirectCIRepairMaxBytes)
		}
		if !strings.Contains(strings.ToLower(wide), "truncat") {
			t.Fatalf("a byte-truncated summary was not marked:\n%s", wide)
		}

		p3 := factoryCopy(*p)
		p3.Truncated = true
		p3.Checks[0].Pairs = p3.Checks[0].Pairs[:1]
		if !strings.Contains(strings.ToLower(factoryDirectCIRepairSection(p3)), "truncat") {
			t.Fatalf("a payload marked truncated was not marked in the prompt summary")
		}
	})

	t.Run("forged or invalid check links are omitted", func(t *testing.T) {
		p := payload()
		p.Checks[0].URL = "javascript:alert(1)"
		section := factoryDirectCIRepairSection(*p)
		if strings.Contains(section, "javascript:") {
			t.Fatalf("an invalid check link was rendered:\n%s", section)
		}
		if !strings.Contains(section, "Go tests and vet") {
			t.Fatalf("omitting the link dropped the check name:\n%s", section)
		}
		p.Checks[0].URL = "https://example.com/check with space"
		if strings.Contains(factoryDirectCIRepairSection(*p), "check with space") {
			t.Fatalf("a malformed check link was rendered")
		}
	})

	t.Run("previous findings still render beside the direct summary", func(t *testing.T) {
		i := loopItem()
		i.Rounds = []FactoryRound{
			{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-1"},
			{Number: 2, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head",
				CI:     &FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{{Key: check, ID: "run-1", SHA: "head", Status: "completed", Conclusion: "failure"}}},
				Review: &FactoryReport{Outcome: "complete", BaseSHA: "base", HeadSHA: "head", InputsAccessible: true, Findings: []ReviewFinding{{Title: "broken API", Severity: "blocking", Path: "api.go"}}}},
		}
		e := factoryNext(&i, "implement", "implementer", 3, time.Now())
		e.DirectCIRepair = payload()
		e.DirectCIRepair.SourceRound = 2
		prompt, err := BuildFactoryPrompt(i, *e)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"broken API", "github.com/acme/proj/canary", "TestCanary"} {
			if !strings.Contains(prompt, want) {
				t.Fatalf("direct repair prompt missing %q:\n%s", want, prompt)
			}
		}
	})

	t.Run("legacy repairs keep their existing evidence", func(t *testing.T) {
		i := loopItem()
		i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head", CI: &FactoryCI{
			HeadSHA: "head", Complete: true, Checks: []FactoryCheck{{
				Key: check, ID: "run-1", SHA: "head", Status: "completed", Conclusion: "failure",
				URL: "https://github.com/acme/proj/actions/runs/1", LogTail: "build failed",
			}},
		}}}
		e := factoryNext(&i, "implement", "implementer", 2, time.Now())
		prompt, err := BuildFactoryPrompt(i, *e)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(prompt, "CI failure Go tests and vet") || !strings.Contains(prompt, "build failed") {
			t.Fatalf("a legacy repair lost its existing CI evidence:\n%s", prompt)
		}
		if strings.Contains(prompt, "- failed check:") || strings.Contains(prompt, "Repair round 2 from head ") {
			t.Fatalf("a legacy repair rendered the direct summary:\n%s", prompt)
		}
	})
}

// TestReviewPromptNamesTheOwnChange pins decision D5 at the prompt: when the
// branch merged the target after the review base, the reviewer is told where
// the item's own change starts, with the command that reads it and the rule not
// to report findings in the target's own work. The section follows the repair
// section whose range it limits.
func TestReviewPromptNamesTheOwnChange(t *testing.T) {
	i := loopItem()
	i.Rounds = []FactoryRound{
		{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-1", Review: &FactoryReport{Outcome: "complete", BaseSHA: "base", HeadSHA: "head-1", InputsAccessible: true}},
		{Number: 2, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-2"},
	}
	e := factoryNext(&i, "review", "reviewer", 2, time.Now())
	if e.ExpectedBase != "base" || e.ExpectedHead != "head-2" {
		t.Fatalf("the fixture's review range is %q..%q", e.ExpectedBase, e.ExpectedHead)
	}
	prompt, err := buildFactoryPromptWithCheckout(i, *e, nil, nil, false, "", "", "", "merged-base", true, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"This item's own change starts at merged-base, because its branch has merged the target branch since the review base.\n",
		"Read it with git diff merged-base..head-2. Commits from base up to that point were reviewed in other pull requests and are already on the target branch: do not review them and do not report findings in them, unless this item's change breaks them.\n",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("a review after a merge does not say %q:\n%s", want, prompt)
		}
	}
	repair := strings.Index(prompt, "Repair review:")
	own := strings.Index(prompt, "This item's own change starts at merged-base")
	fields := strings.Index(prompt, reportFieldsAnchor("review"))
	if repair < 0 || own < repair || fields < own {
		t.Fatalf("the own-change section is not after the repair section and before the report fields (repair=%d own=%d fields=%d):\n%s", repair, own, fields, prompt)
	}
}

// TestReviewPromptWithoutAMergeIsUnchanged pins that an own base equal to the
// review base renders nothing at all: every other review prompt is byte for
// byte what it was.
func TestReviewPromptWithoutAMergeIsUnchanged(t *testing.T) {
	i := loopItem()
	i.Rounds = []FactoryRound{
		{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-1", Review: &FactoryReport{Outcome: "complete", BaseSHA: "base", HeadSHA: "head-1", InputsAccessible: true}},
		{Number: 2, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-2"},
	}
	e := factoryNext(&i, "review", "reviewer", 2, time.Now())
	withOwn, err := buildFactoryPromptWithCheckout(i, *e, nil, nil, false, "", "", "", e.ExpectedBase, true, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	withoutOwn, err := buildFactoryPromptWithCheckout(i, *e, nil, nil, false, "", "", "", "", true, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if withOwn != withoutOwn {
		t.Fatalf("an own base equal to the review base changed the prompt:\n got %q\nwant %q", withOwn, withoutOwn)
	}
	if strings.Contains(withOwn, "This item's own change starts at") {
		t.Fatalf("a review with no merge carries the own-change section:\n%s", withOwn)
	}
}
