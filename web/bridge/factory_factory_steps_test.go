package bridge

import (
	"strings"
	"testing"
	"time"
)

// TestImplementerPromptNamesTheFactorysOwnSteps pins the rule that stops the
// freeze this plan is about (design D4, self-resolving stops 6): pushing the
// branch, the delivery pull request's CI runs and its review are steps the
// factory takes after the worker completes, so a plan step that reads one of
// them can never be finished by a worker that waits for it. The implementer is
// told, in fixed text, that such a step is finished by completing, and that it
// names the step in its report so the review can check the factory did it.
func TestImplementerPromptNamesTheFactorysOwnSteps(t *testing.T) {
	i := loopItem()
	prompt, err := BuildFactoryPrompt(i, *factoryNext(&i, "implement", "implementer", 1, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"pushing your branch",
		"CI",
		"review",
		"after you complete",
		"complete",
		"report",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("the implementer prompt does not name %q:\n%s", want, prompt)
		}
	}
	// The rule is the factory's steps, not the reviewer's: a review prompt is
	// built from the plan, the spec, the range and the findings, and the
	// implementer's completion rules have no business in it.
	review, err := BuildFactoryPrompt(i, *factoryNext(&i, "review", "reviewer", 1, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(review, factoryImplementerFactoryStepsPrompt) {
		t.Fatalf("the reviewer's prompt carries the implementer's completion rule:\n%s", review)
	}
}

// TestContinuationOfOnlyFactoryStepsTellsTheWorkerToComplete pins the second
// half of the rule: a round whose predecessor handed the rest of the plan back
// is normally told to finish the remaining items, but when every item it named
// is a step the factory takes itself, there is nothing for the worker to
// finish. It is told to complete and to name them, rather than being sent to
// wait on the factory's own push, its CI run or its review.
func TestContinuationOfOnlyFactoryStepsTellsTheWorkerToComplete(t *testing.T) {
	i := completeHandBack(t, partialItem(t, 5), "e1", "head1", []string{
		"once the factory publishes the branch, read the Forge conformance job's first CI run",
		"check the delivery pull request's review",
	})
	next, effect, err := AdvanceFactory(i, FactoryObservation{}, i.Rounds[0].StartedAt.Add(2*time.Hour))
	if err != nil || effect == nil {
		t.Fatalf("deriving the continuation: %+v %v", effect, err)
	}
	if effect.Kind != "implement" || effect.Round != 2 {
		t.Fatalf("continuation = %+v, want implement round 2", effect)
	}
	prompt, err := BuildFactoryPrompt(next, *effect)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, "step the factory takes after you complete") {
		t.Fatalf("the continuation does not say the work left is the factory's:\n%s", prompt)
	}
	if strings.Contains(prompt, "Finish the remaining items") {
		t.Fatalf("a continuation with nothing left of its own is told to finish the plan:\n%s", prompt)
	}
}

// TestContinuationOfRealWorkKeepsTheOrdinarySentence is the other side of it: a
// hand-back that names work the worker could do itself keeps the ordinary
// continuation wording, so the new rule never tells a round to complete with
// real work left.
func TestContinuationOfRealWorkKeepsTheOrdinarySentence(t *testing.T) {
	i := completeHandBack(t, partialItem(t, 5), "e1", "head1", []string{"task 2: the controller", "task 3: the documentation"})
	next, effect, err := AdvanceFactory(i, FactoryObservation{}, i.Rounds[0].StartedAt.Add(2*time.Hour))
	if err != nil || effect == nil {
		t.Fatalf("deriving the continuation: %+v %v", effect, err)
	}
	prompt, err := BuildFactoryPrompt(next, *effect)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, "Finish the remaining items") {
		t.Fatalf("a continuation with real work left is not told to finish it:\n%s", prompt)
	}
	if strings.Contains(prompt, "step the factory takes after you complete") {
		t.Fatalf("a continuation with real work left is told to complete:\n%s", prompt)
	}
}
