package bridge

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

// factoryChoiceLabels renders a choice list's labels for comparison, so a
// failure names the list rather than its pointers.
func factoryChoiceLabels(choices []FactoryChoice) []string {
	labels := make([]string, 0, len(choices))
	for _, choice := range choices {
		labels = append(labels, choice.Label)
	}
	return labels
}

// needsInputReportText wraps a needs_input report body in the fenced block a
// worker finishes with.
func needsInputReportText(body string) string {
	return "```json\n" + body + "\n```"
}

// TestFactoryCleanChoicesKeepsAGoodList pins that a list already inside every
// bound comes back as it was, its recommendation included.
func TestFactoryCleanChoicesKeepsAGoodList(t *testing.T) {
	in := []FactoryChoice{
		{Label: "Target the release branch", Detail: "The fix ships with the next release.", Recommended: true},
		{Label: "Target the main branch", Detail: "The fix ships as soon as it merges."},
		{Label: "Wait for the release cut"},
	}
	got := factoryCleanChoices(in)
	if !reflect.DeepEqual(got, in) {
		t.Fatalf("a good list changed: %+v, want %+v", got, in)
	}
}

// TestFactoryCleanChoicesDropsEmptyAndRepeatedLabels pins the first two rules
// of design C2: an empty label is dropped, and a label repeating an earlier one
// ignoring case is dropped rather than offered twice.
func TestFactoryCleanChoicesDropsEmptyAndRepeatedLabels(t *testing.T) {
	got := factoryCleanChoices([]FactoryChoice{{Label: "A"}, {Label: " "}, {Label: "a"}, {Label: "B"}})
	if want := []string{"A", "B"}; !reflect.DeepEqual(factoryChoiceLabels(got), want) {
		t.Fatalf("labels=%v, want %v", factoryChoiceLabels(got), want)
	}
}

// TestFactoryCleanChoicesNeedsTwo pins that one choice is not a choice: the
// list is dropped rather than drawn as a single button.
func TestFactoryCleanChoicesNeedsTwo(t *testing.T) {
	if got := factoryCleanChoices([]FactoryChoice{{Label: "Only this"}}); got != nil {
		t.Fatalf("one choice survived: %+v", got)
	}
}

// TestFactoryCleanChoicesKeepsFour pins the cap: six offered choices keep the
// first four, in order.
func TestFactoryCleanChoicesKeepsFour(t *testing.T) {
	got := factoryCleanChoices([]FactoryChoice{
		{Label: "One"}, {Label: "Two"}, {Label: "Three"},
		{Label: "Four"}, {Label: "Five"}, {Label: "Six"},
	})
	if want := []string{"One", "Two", "Three", "Four"}; !reflect.DeepEqual(factoryChoiceLabels(got), want) {
		t.Fatalf("labels=%v, want %v", factoryChoiceLabels(got), want)
	}
}

// TestFactoryCleanChoicesKeepsOneRecommendation pins that only the first
// recommendation keeps its mark, so two marked choices do not both read as the
// worker's pick.
func TestFactoryCleanChoicesKeepsOneRecommendation(t *testing.T) {
	got := factoryCleanChoices([]FactoryChoice{
		{Label: "First", Recommended: true},
		{Label: "Second", Recommended: true},
	})
	if len(got) != 2 || !got[0].Recommended || got[1].Recommended {
		t.Fatalf("recommendations=%+v, want only the first marked", got)
	}
}

// TestFactoryCleanChoicesCutsLongText pins the cut: an over-long label or
// detail is shortened at a word boundary, ends with "…", and fits the bound in
// runes.
func TestFactoryCleanChoicesCutsLongText(t *testing.T) {
	longLabel := strings.TrimSpace(strings.Repeat("word ", 24)) // 119 runes
	longDetail := strings.TrimSpace(strings.Repeat("detail ", 58))
	if n := len([]rune(longLabel)); n <= factoryChoiceLabelMax {
		t.Fatalf("the test label is only %d runes", n)
	}
	if n := len([]rune(longDetail)); n <= factoryChoiceDetailMax {
		t.Fatalf("the test detail is only %d runes", n)
	}
	got := factoryCleanChoices([]FactoryChoice{
		{Label: longLabel, Detail: longDetail},
		{Label: "Keep it as it is"},
	})
	if len(got) != 2 {
		t.Fatalf("the list was dropped: %+v", got)
	}
	for _, tc := range []struct {
		name, text, original string
		max                  int
	}{
		{"label", got[0].Label, longLabel, factoryChoiceLabelMax},
		{"detail", got[0].Detail, longDetail, factoryChoiceDetailMax},
	} {
		if n := len([]rune(tc.text)); n > tc.max {
			t.Fatalf("%s is %d runes, want at most %d: %q", tc.name, n, tc.max, tc.text)
		}
		if !strings.HasSuffix(tc.text, "…") {
			t.Fatalf("%s does not end with an ellipsis: %q", tc.name, tc.text)
		}
		body := strings.TrimSuffix(tc.text, "…")
		if !strings.HasPrefix(tc.original, body) {
			t.Fatalf("%s was not cut from the original: %q", tc.name, tc.text)
		}
		// The word before the ellipsis is whole: in the original it is
		// followed by a space, never by the rest of a split word.
		if rest := strings.TrimPrefix(tc.original, body); !strings.HasPrefix(rest, " ") {
			t.Fatalf("%s cut inside a word: %q", tc.name, tc.text)
		}
	}
}

// TestParseFactoryReportCarriesChoicesOnlyForNeedsInput pins the scope of design
// C1 and C2 at the parser: a question carries its cleaned choices, a completed
// report carries none, and a list the bridge cannot make choices out of costs
// the buttons rather than the question.
func TestParseFactoryReportCarriesChoicesOnlyForNeedsInput(t *testing.T) {
	t.Run("needs_input keeps them", func(t *testing.T) {
		text := needsInputReportText(`{"operationId":"op-1","outcome":"needs_input",` +
			`"question":"Which branch should it target?","reason":"the plan names two branches",` +
			`"choices":[{"label":"Release","detail":"ships later","recommended":true},{"label":"Main"}]}`)
		report, err := ParseFactoryReport(text, "op-1", "implementer", "", "")
		if err != nil {
			t.Fatal(err)
		}
		if len(report.Choices) != 2 {
			t.Fatalf("choices=%+v, want two", report.Choices)
		}
		if report.Choices[0].Label != "Release" || report.Choices[0].Detail != "ships later" || !report.Choices[0].Recommended {
			t.Fatalf("the first choice lost a field: %+v", report.Choices[0])
		}
		if report.Choices[1].Label != "Main" || report.Choices[1].Recommended {
			t.Fatalf("the second choice changed: %+v", report.Choices[1])
		}
	})

	t.Run("complete ignores them", func(t *testing.T) {
		text := "```json\n" + `{"operationId":"op-1","outcome":"complete","summary":"done",` +
			`"choices":[{"label":"Release"},{"label":"Main"}],` +
			`"narration":{"issue":"i","approach":"a"}}` + "\n```"
		report, err := ParseFactoryReport(text, "op-1", "implementer", "", "")
		if err != nil {
			t.Fatal(err)
		}
		if report.Choices != nil {
			t.Fatalf("a complete report kept choices: %+v", report.Choices)
		}
	})

	t.Run("a list with one usable choice drops the list", func(t *testing.T) {
		text := needsInputReportText(`{"operationId":"op-1","outcome":"needs_input",` +
			`"question":"Which branch?","reason":"two branches",` +
			`"choices":[{"label":""},{"label":"Main"}]}`)
		report, err := ParseFactoryReport(text, "op-1", "implementer", "", "")
		if err != nil {
			t.Fatalf("a malformed choice cost the question: %v", err)
		}
		if report.Choices != nil {
			t.Fatalf("one usable choice survived: %+v", report.Choices)
		}
	})

	t.Run("a list that is not a list drops the list", func(t *testing.T) {
		text := needsInputReportText(`{"operationId":"op-1","outcome":"needs_input",` +
			`"question":"Which branch?","reason":"two branches","choices":"Release or Main"}`)
		report, err := ParseFactoryReport(text, "op-1", "implementer", "", "")
		if err != nil {
			t.Fatalf("a malformed choice list cost the question: %v", err)
		}
		if report.Choices != nil {
			t.Fatalf("a non-list decoded: %+v", report.Choices)
		}
	})
}

// TestParseFactoryReportCarriesPersonOnly pins the flag factory reliability
// finding 9 adds at the parser: a report that offered an in-scope
// recommendation and said nothing about who can decide carries no flag, so the
// factory may take its recommendation, and a report that said only a person
// can decide carries the flag. It travels with the choices it qualifies: a
// question with no list has nothing to take, so a flag beside one is not kept.
func TestParseFactoryReportCarriesPersonOnly(t *testing.T) {
	question := `{"operationId":"op-1","outcome":"needs_input"` +
		`,"question":"Should the guard also cover the batch path?","reason":"the plan is silent"`

	t.Run("an in-scope recommendation needs nobody", func(t *testing.T) {
		text := needsInputReportText(question +
			`,"choices":[{"label":"Leave the batch path alone","recommended":true},{"label":"Cover it too"}]}`)
		report, err := ParseFactoryReport(text, "op-1", "implementer", "", "")
		if err != nil {
			t.Fatal(err)
		}
		if report.PersonOnly {
			t.Fatal("an offer with an in-scope recommendation was marked person-only")
		}
		if len(report.Choices) != 2 || !report.Choices[0].Recommended {
			t.Fatalf("the recommendation was lost: %+v", report.Choices)
		}
	})

	t.Run("a question only a person can decide carries the flag", func(t *testing.T) {
		text := needsInputReportText(question +
			`,"personOnly":true` +
			`,"choices":[{"label":"Leave the batch path alone","recommended":true},{"label":"Cover it too"}]}`)
		report, err := ParseFactoryReport(text, "op-1", "implementer", "", "")
		if err != nil {
			t.Fatal(err)
		}
		if !report.PersonOnly {
			t.Fatalf("the person-only flag was dropped: %+v", report)
		}
	})

	t.Run("a flag with no choices is dropped", func(t *testing.T) {
		text := needsInputReportText(question + `,"personOnly":true}`)
		report, err := ParseFactoryReport(text, "op-1", "implementer", "", "")
		if err != nil {
			t.Fatal(err)
		}
		if report.PersonOnly {
			t.Fatal("a question with no ways forward was marked person-only")
		}
	})

	t.Run("a complete report never carries it", func(t *testing.T) {
		text := "```json\n" + `{"operationId":"op-1","outcome":"complete","summary":"done","personOnly":true,` +
			`"narration":{"issue":"i","approach":"a"}}` + "\n```"
		report, err := ParseFactoryReport(text, "op-1", "implementer", "", "")
		if err != nil {
			t.Fatal(err)
		}
		if report.PersonOnly {
			t.Fatal("a completed report carried the person-only flag")
		}
	})
}

// TestFactoryQuestionDecisionCarriesPersonOnly pins that the flag reaches the
// decision with the choices, because that is where the controller reads it to
// decide whether it may answer the question itself.
func TestFactoryQuestionDecisionCarriesPersonOnly(t *testing.T) {
	now := time.Now().UTC()
	i := loopItem()
	e := factoryNext(&i, "implement", "implementer", 1, now)
	report := &FactoryReport{
		OperationID: e.ID,
		Outcome:     "needs_input",
		Question:    "Which branch should it target?",
		Reason:      "the plan names two branches",
		Choices:     []FactoryChoice{{Label: "Release", Recommended: true}, {Label: "Main"}},
		PersonOnly:  true,
	}
	done, err := CompleteFactoryEffect(i, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true, Report: report}, now)
	if err != nil {
		t.Fatal(err)
	}
	if done.Decision == nil || !done.Decision.PersonOnly {
		t.Fatalf("the decision lost the person-only flag: %+v", done.Decision)
	}
}

// TestFactoryQuestionDecisionCarriesChoices pins design C3: the question
// decision a needs_input report raises carries the choices the report offered.
func TestFactoryQuestionDecisionCarriesChoices(t *testing.T) {
	now := time.Now().UTC()
	i := loopItem()
	e := factoryNext(&i, "implement", "implementer", 1, now)
	report := &FactoryReport{
		OperationID: e.ID,
		Outcome:     "needs_input",
		Question:    "Which branch should it target?",
		Reason:      "the plan names two branches",
		Choices: []FactoryChoice{
			{Label: "Target the release branch", Detail: "The fix ships with the next release."},
			{Label: "Target the main branch", Recommended: true},
		},
	}
	done, err := CompleteFactoryEffect(i, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true, Report: report}, now)
	if err != nil {
		t.Fatal(err)
	}
	decision := done.Decision
	if decision == nil || decision.Kind != "question" {
		t.Fatalf("decision=%+v", decision)
	}
	if !reflect.DeepEqual(decision.Choices, report.Choices) {
		t.Fatalf("the decision lost the choices: %+v", decision.Choices)
	}
}
