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
		"after you complete",
		// A span of the rule itself, not a word the prompt already carried:
		// "CI", "review", "complete" and "report" all appear above it in the
		// stops rule and the report paragraph, so they would pass without it.
		"is finished by completing this round: do everything that comes before it, then complete and name that step in your report as the factory's to do",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("the implementer prompt does not carry %q:\n%s", want, prompt)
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

// TestFactoryStepClassifierKeepsTheWorkersOwnWork pins the middle ground the
// classifier must not cross. A remaining item that mentions "review", "checks",
// "the pull request" or "CI" while asking for work of the worker's own is not
// the factory's step: calling it one would tell a round to complete with real
// work left, which is worse than one more hand-back. Only an item that names the
// branch's publication, a CI run or the pull request's review — and reads or
// waits on it — is the factory's.
func TestFactoryStepClassifierKeepsTheWorkersOwnWork(t *testing.T) {
	for _, item := range []string{
		"review the generated code against the API spec",
		"review my diff for leftover debug prints",
		"update the pull request description template",
		"fix the failing CI job",
		"implement the workflow engine the new endpoint needs",
		"add tests for the ingest pipeline",
		"add push notifications to the app",
		"push back on the API proposal in the design doc",
		"address the review findings",
		"task 2: the controller",
		"task 3: the documentation",
		// A CI state the worker makes true, or an artifact it diagnoses, is
		// the worker's own work: reading it is a repair round, not a wait on
		// a run that cannot exist before publication.
		"make the checks green",
		"make the CI green",
		"turn the checks green",
		"make the conformance job green",
		"read the CI logs and fix the flake",
		"check the check-run logs and fix the assertion",
		// Compound items: one clause that names the factory's step does not
		// swallow the worker's own work beside it.
		"fix the flake, then the factory pushes the branch",
		"read the ci logs and fix the flake, then the factory publishes the branch",
		"rewrite the failing test, then the factory pushes the branch",
		"once the checks are green, rewrite the readme to document the flag",
		"read the review of the pull request and revise the design docs to match",
		// Subordinating connectors join the worker's work and the factory's
		// step into one clause: the worker's clause keeps the item the
		// worker's.
		"finish the changelog once the factory publishes the branch",
		"have the contract tests passing before the factory pushes the branch",
		"complete the release notes when the factory opens the delivery pull request",
		"trim the fixture until the delivery pull request's review arrives",
		// A degenerate item that names no factory step at all.
		"push back",
		"pushback",
		"   ",
	} {
		if factoryFactoryStep(item) {
			t.Fatalf("a remaining item of the worker's own work reads as the factory's step: %q", item)
		}
	}
	for _, item := range []string{
		"once the factory publishes the branch, read the Forge conformance job's first CI run",
		"once the factory publishes 8900614a2, read the Forge conformance job's first CI run",
		"read the first CI run once the factory publishes the branch",
		"check the delivery pull request's review",
		"wait for the checks to pass on the delivery pull request's head",
		"confirm the push landed",
		"publish the branch",
		"read the first CI run of the conformance job",
	} {
		if !factoryFactoryStep(item) {
			t.Fatalf("a remaining item that reads the factory's own step does not read as one: %q", item)
		}
	}
}

// TestContinuationOfTheWorkersOwnReviewKeepsTheOrdinarySentence is the same
// middle ground through the prompt the review named: a hand-back whose only
// item is a review of the worker's own code is work the worker does, so the
// round is told to do it rather than to complete.
func TestContinuationOfTheWorkersOwnReviewKeepsTheOrdinarySentence(t *testing.T) {
	i := completeHandBack(t, partialItem(t, 5), "e1", "head1", []string{"review the generated code against the API spec"})
	next, effect, err := AdvanceFactory(i, FactoryObservation{}, i.Rounds[0].StartedAt.Add(2*time.Hour))
	if err != nil || effect == nil {
		t.Fatalf("deriving the continuation: %+v %v", effect, err)
	}
	prompt, err := BuildFactoryPrompt(next, *effect)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, "Finish the remaining items") {
		t.Fatalf("a continuation whose only item is the worker's own review is not told to do it:\n%s", prompt)
	}
	if strings.Contains(prompt, "step the factory takes after you complete") {
		t.Fatalf("a continuation whose only item is the worker's own review is told to complete:\n%s", prompt)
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
