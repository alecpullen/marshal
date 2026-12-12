// web/bridge/factory_review_inputs_inaccessible_test.go — a review that could
// not read an input says so as a question, not as rejected evidence.
package bridge

import (
	"strings"
	"testing"
	"time"
)

func reviewReport(extra string) string {
	return "```json\n{\"operationId\":\"op-1\",\"outcome\":\"complete\",\"summary\":\"could not finish\",\"baseSha\":\"base\",\"headSha\":\"head\"," + extra + "}\n```"
}

// TestFactoryReviewerInaccessibleInputsBecomeAQuestion is the live incident: a
// reviewer finished and honestly reported inputsAccessible false, with the
// design document it could not reach as its reason, and the factory refused the
// report as "review evidence incomplete or mismatched", which named nothing.
func TestFactoryReviewerInaccessibleInputsBecomeAQuestion(t *testing.T) {
	const reason = "the approved design doc docs/direct-models/design.md is not in this checkout"
	for name, findings := range map[string]string{"empty findings": `"findings":[]`, "no findings": `"x":1`} {
		t.Run(name, func(t *testing.T) {
			report, err := ParseFactoryReport(reviewReport(`"inputsAccessible":false,"reason":"`+reason+`",`+findings), "op-1", "reviewer", "base", "head")
			if err != nil {
				t.Fatalf("an honest report of inaccessible inputs was refused: %v", err)
			}
			if report.Outcome != "needs_input" || report.Reason != reason || strings.TrimSpace(report.Question) == "" {
				t.Fatalf("report = %+v, want a question carrying the reviewer's own reason", report)
			}
			if report.InputsAccessible {
				t.Fatal("the report claims accessible inputs")
			}
		})
	}
}

// The question reaches the person as the decision the controller raises for any
// worker's needs_input, with the reviewer's reason beside it.
func TestFactoryReviewerInaccessibleInputsRaiseTheDecision(t *testing.T) {
	report, err := ParseFactoryReport(reviewReport(`"inputsAccessible":false,"reason":"design doc unreachable","findings":[]`), "op-1", "reviewer", "base", "head")
	if err != nil {
		t.Fatal(err)
	}
	i := loopItem()
	e := factoryNext(&i, "review", "reviewer", 1, time.Now())
	report.OperationID = e.ID
	done, err := CompleteFactoryEffect(i, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true, Report: &report}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	d := done.Decision
	if d == nil || d.Kind != "question" || d.Reason != "design doc unreachable" || d.Question == "" {
		t.Fatalf("decision = %+v", d)
	}
}

// Without a reason the person has nothing to answer, so the report is refused
// in words that name the cause instead of the evidence rule.
func TestFactoryReviewerInaccessibleInputsWithoutAReasonNamesTheCause(t *testing.T) {
	_, err := ParseFactoryReport(reviewReport(`"inputsAccessible":false,"findings":[]`), "op-1", "reviewer", "base", "head")
	if err == nil || !strings.Contains(err.Error(), "inputsAccessible false") || strings.Contains(err.Error(), "mismatched") {
		t.Fatalf("err = %v", err)
	}
}

// The rejection stays for what it was for: evidence that does not match the
// head under review, or a complete review that carries no findings.
func TestFactoryReviewerEvidenceRejectionsRemain(t *testing.T) {
	for name, extra := range map[string]string{
		"missing findings":     `"inputsAccessible":true`,
		"inputs unsaid":        `"findings":[]`,
		"mismatched head":      `"inputsAccessible":true,"findings":[]`,
		"mismatched base head": `"inputsAccessible":true,"findings":[]`,
	} {
		t.Run(name, func(t *testing.T) {
			text := reviewReport(extra)
			switch name {
			case "mismatched head":
				text = strings.Replace(text, `"headSha":"head"`, `"headSha":"other"`, 1)
			case "mismatched base head":
				text = strings.Replace(text, `"baseSha":"base"`, `"baseSha":"other"`, 1)
			}
			_, err := ParseFactoryReport(text, "op-1", "reviewer", "base", "head")
			if err == nil || !strings.Contains(err.Error(), "review evidence incomplete or mismatched") {
				t.Fatalf("err = %v, want the evidence rejection", err)
			}
		})
	}
}

// The reviewer is told, before it reports, that an input it cannot read is a
// question, and what to do once the person has answered it.
func TestFactoryReviewerPromptSaysInaccessibleInputsAreAQuestion(t *testing.T) {
	i := loopItem()
	e := factoryNext(&i, "review", "reviewer", 1, time.Now())
	prompt, err := BuildFactoryPrompt(i, *e)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"cannot be read, return needs_input", "never complete a review with inputsAccessible false"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("the reviewer prompt lacks %q:\n%s", want, prompt)
		}
	}
}
