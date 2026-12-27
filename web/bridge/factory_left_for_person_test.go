package bridge

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

// completeImplement drives one implement effect to a completed report carrying
// the steps the worker left for a person, through the controller's own path.
func completeImplement(t *testing.T, i FactoryItem, round int, head string, leftForPerson []string) FactoryItem {
	t.Helper()
	now := time.Now().UTC()
	e := factoryNext(&i, "implement", "implementer", round, now)
	report := &FactoryReport{
		OperationID:   e.ID,
		Outcome:       "complete",
		Summary:       "the work this round did",
		Narration:     &FactoryNarration{Issue: "the issue", Approach: "the approach"},
		LeftForPerson: leftForPerson,
	}
	done, err := CompleteFactoryEffect(i, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true, HeadSHA: head, Report: report}, now)
	if err != nil {
		t.Fatal(err)
	}
	return done
}

// TestFactoryLeftForPersonIsKeptOnTheItem pins design D4's list: the steps a
// worker could not do are carried on the item, not only on the round, so they
// outlive the round that reported them and reach the pull request's body.
//
// A later round drops one it did by reporting the rest, and one with the same
// text as an entry already there is not listed twice.
func TestFactoryLeftForPersonIsKeptOnTheItem(t *testing.T) {
	push := "push the release tag (needs a push token)"
	fedora := "run the suite on Fedora (needs a Fedora machine)"

	i := completeImplement(t, loopItem(), 1, "head-1", []string{push, fedora})
	if want := []string{push, fedora}; !reflect.DeepEqual(i.LeftForPerson, want) {
		t.Fatalf("the item's left-for-a-person list=%v, want %v", i.LeftForPerson, want)
	}
	// A repair round that did the push reports only what is still left.
	i = completeImplement(t, i, 2, "head-2", []string{fedora})
	if want := []string{fedora}; !reflect.DeepEqual(i.LeftForPerson, want) {
		t.Fatalf("a later round that did a step left %v, want %v", i.LeftForPerson, want)
	}
	// A round that says nothing about left-for-a-person work — a review, or a
	// repair with nothing new to report — does not erase what is still open.
	now := time.Now().UTC()
	review := factoryNext(&i, "review", "reviewer", 2, now)
	reviewed, err := CompleteFactoryEffect(i, review.ID, FactoryOutcome{EffectID: review.ID, Confirmed: true, Report: &FactoryReport{OperationID: review.ID, Outcome: "complete", Summary: "looks right", InputsAccessible: true, Findings: []ReviewFinding{}, BaseSHA: "head-1", HeadSHA: "head-2"}}, now)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{fedora}; !reflect.DeepEqual(reviewed.LeftForPerson, want) {
		t.Fatalf("a review erased the list: %v, want %v", reviewed.LeftForPerson, want)
	}
	// A round that repeats an entry reports one entry, not two.
	i = completeImplement(t, reviewed, 3, "head-3", []string{fedora, fedora})
	if want := []string{fedora}; !reflect.DeepEqual(i.LeftForPerson, want) {
		t.Fatalf("a repeated entry was listed twice: %v", i.LeftForPerson)
	}
}

// TestFactoryCompleteReportWithLeftForPersonIsNotAQuestion pins that a list does
// not turn a finished round into a stop: the work is done, and the list is what
// a person has left to do about it.
func TestFactoryCompleteReportWithLeftForPersonIsNotAQuestion(t *testing.T) {
	i := completeImplement(t, loopItem(), 1, "head-1", []string{"push the release tag (needs a push token)"})
	if i.Decision != nil {
		t.Fatalf("a complete report with a list raised %+v", i.Decision)
	}
	if i.State == "needs_input" {
		t.Fatalf("a complete report with a list stopped the item")
	}
	if len(i.Rounds) != 1 || i.Rounds[0].Implementation == nil || i.Rounds[0].Implementation.Outcome != "complete" {
		t.Fatalf("the round did not record a complete implementation: %+v", i.Rounds)
	}
}

// TestFactoryLeftForPersonIsCleaned pins the reading of a list that reaches the
// bridge: an entry is trimmed, an empty one is dropped, and one repeating an
// earlier entry's text (ignoring case and spacing) is not carried twice.
func TestFactoryLeftForPersonIsCleaned(t *testing.T) {
	got := factoryCleanLeftForPerson([]string{"  push the tag  ", "", "   ", "Push  the tag", "run on Fedora"})
	if want := []string{"push the tag", "run on Fedora"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("cleaned list=%v, want %v", got, want)
	}
}

func TestFactoryOwnStepDropsTheFactorysSteps(t *testing.T) {
	for _, entry := range []string{
		"Pushing the branch.",
		"Push, delivery PR CI and review are the factory's steps.",
		"the delivery PR's CI and review",
		"Pushing the branch and the delivery pull request's CI/review are the factory's own steps after this round.",
		"The delivery PR's CI run and its review happen after this round.",
		"The delivery PR’s CI run and its review happen after this round.",
	} {
		if !factoryOwnStep(entry) {
			t.Errorf("factoryOwnStep(%q) = false, want true", entry)
		}
	}
}

func TestFactoryOwnStepKeepsAPersonsStep(t *testing.T) {
	for _, entry := range []string{
		"push the tag",
		"push the release tag; needs a token",
		"Merge the pull request",
		"Re-run the Argos check after the push",
		"Confirm the review notification on an installed iPhone app",
		"run on Fedora",
	} {
		if factoryOwnStep(entry) {
			t.Errorf("factoryOwnStep(%q) = true, want false", entry)
		}
	}
}

// TestParseFactoryReportCarriesLeftForPerson pins that the structured report a
// worker may still write carries the list, cleaned the way every other list is.
func TestParseFactoryReportCarriesLeftForPerson(t *testing.T) {
	text := "```json\n" + `{"operationId":"op-1","outcome":"complete","summary":"done",` +
		`"narration":{"issue":"i","approach":"a"},` +
		`"leftForPerson":["push the tag","","push the tag","run on Fedora"]}` + "\n```"
	report, err := ParseFactoryReport(text, "op-1", "implementer", "base", "head")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"push the tag", "run on Fedora"}; !reflect.DeepEqual(report.LeftForPerson, want) {
		t.Fatalf("report.LeftForPerson=%v, want %v", report.LeftForPerson, want)
	}
}

// TestSynthesizedReportCarriesLeftForPerson pins the same list through the
// synthesizer, which is how a worker's plain markdown reaches the report.
func TestSynthesizedReportCarriesLeftForPerson(t *testing.T) {
	res := factorySynthResponse{
		Outcome:       "complete",
		Summary:       "done",
		LeftForPerson: []string{" push the tag ", "run on Fedora"},
		Narration:     &factorySynthNarration{Issue: "i", Approach: "a"},
	}
	report, err := factoryReportFromSynthesis(res, FactoryEffect{ID: "op-1"}, "implementer", "")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"push the tag", "run on Fedora"}; !reflect.DeepEqual(report.LeftForPerson, want) {
		t.Fatalf("report.LeftForPerson=%v, want %v", report.LeftForPerson, want)
	}
}

// TestFactoryPRBodyNamesLeftForPerson pins that the pull request's description
// carries the steps a person still has to take, under their own heading, and
// that a round with none renders no such section.
func TestFactoryPRBodyNamesLeftForPerson(t *testing.T) {
	list := []string{"push the release tag (needs a push token)", "run the suite on Fedora (needs a Fedora machine)"}
	body, err := composeFactoryPRBody([]FactoryRound{prBodyRound(fullNarration())}, nil, "", list...)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(body, "## Left for a person") {
		t.Fatalf("the body has no left-for-a-person section:\n%s", body)
	}
	for _, want := range list {
		if !strings.Contains(body, want) {
			t.Fatalf("the body does not name %q:\n%s", want, body)
		}
	}
	// The section follows the narration's limitations and precedes the notes a
	// person reads about the round, so it is read as what remains to be done.
	if strings.Index(body, "## Left for a person") < strings.Index(body, "## Limitations") {
		t.Fatalf("the left-for-a-person section is before the limitations:\n%s", body)
	}

	empty, err := composeFactoryPRBody([]FactoryRound{prBodyRound(fullNarration())}, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(empty, "Left for a person") {
		t.Fatalf("a round with no list rendered the section:\n%s", empty)
	}
}
