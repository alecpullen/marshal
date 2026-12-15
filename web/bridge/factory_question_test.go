package bridge

import (
	"strings"
	"testing"
	"time"
)

// askedItem is an item whose first effect of the given kind reported
// needs_input, completed through the controller's own path, so the decision it
// holds is exactly the one a worker's report makes.
func askedItem(t *testing.T, kind, role string) (FactoryItem, FactoryEffect) {
	t.Helper()
	now := time.Now().UTC()
	i := loopItem()
	e := factoryNext(&i, kind, role, 1, now)
	report := &FactoryReport{OperationID: e.ID, Outcome: "needs_input", Question: "which branch should it target?", Reason: "the plan names two branches"}
	done, err := CompleteFactoryEffect(i, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true, Report: report}, now)
	if err != nil {
		t.Fatal(err)
	}
	return done, *e
}

// TestFactoryNeedsInputKeepsQuestionAndReason pins that a needs_input report
// becomes a decision holding the worker's question and, apart from it, the
// worker's own reason; and that the journal keeps both.
func TestFactoryNeedsInputKeepsQuestionAndReason(t *testing.T) {
	for _, tc := range []struct{ kind, role string }{{"implement", "implementer"}, {"review", "reviewer"}} {
		t.Run(tc.kind, func(t *testing.T) {
			done, e := askedItem(t, tc.kind, tc.role)
			d := done.Decision
			if d == nil || d.Kind != "question" || done.State != "needs_input" || d.EffectID != e.ID {
				t.Fatalf("decision=%+v state=%s", d, done.State)
			}
			if d.Question != "which branch should it target?" || d.Reason != "the plan names two branches" {
				t.Fatalf("question=%q reason=%q", d.Question, d.Reason)
			}
			var asked *FactoryEvent
			for n := range done.History {
				if done.History[n].Kind == "question" {
					asked = &done.History[n]
				}
			}
			if asked == nil || !strings.Contains(asked.Message, d.Question) || !strings.Contains(asked.Message, d.Reason) {
				t.Fatalf("history lost one of the two texts: %+v", done.History)
			}
		})
	}
}

// answered applies the person's answer to the item's open decision.
func answered(t *testing.T, i FactoryItem, answer string) FactoryItem {
	t.Helper()
	if err := factoryApplyCommand(&i, FactoryCommand{Kind: "answer", DecisionID: i.Decision.ID, Answer: answer}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	return i
}

// TestFactoryAnswerReachesTheNextImplement pins that the implement the answer
// resumes into carries the question that was asked and the person's answer.
func TestFactoryAnswerReachesTheNextImplement(t *testing.T) {
	done, _ := askedItem(t, "implement", "implementer")
	done = answered(t, done, "target the release branch")
	next, e, err := AdvanceFactory(done, FactoryObservation{}, time.Now().UTC())
	if err != nil || e == nil || e.Kind != "implement" {
		t.Fatalf("effect=%+v err=%v", e, err)
	}
	prompt, err := BuildFactoryPrompt(next, *e)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"You asked: which branch should it target?", "The person answered: target the release branch"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt lacks %q: %s", want, prompt)
		}
	}
	if strings.Index(prompt, "The person answered:") > strings.Index(prompt, reportFieldsAnchor("implement")) {
		t.Fatalf("the answer comes after the report instructions: %s", prompt)
	}
	// A retry of the same effect is the same step: it is told again.
	if again, _ := BuildFactoryPrompt(next, *e); !strings.Contains(again, "The person answered:") {
		t.Fatal("a second dispatch of the same effect lost the answer")
	}
}

// TestFactoryAnswerReachesTheNextReview pins the same for a reviewer that asked.
func TestFactoryAnswerReachesTheNextReview(t *testing.T) {
	done, _ := askedItem(t, "review", "reviewer")
	done = answered(t, done, "the second branch")
	e := factoryNext(&done, "review", "reviewer", 1, time.Now().UTC())
	prompt, err := BuildFactoryPrompt(done, *e)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"You asked: which branch should it target?", "The person answered: the second branch"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("review prompt lacks %q: %s", want, prompt)
		}
	}
}

// TestFactoryAnswerIsShownOnlyToTheStepItUnblocks pins the scope: the first
// implement or review after the asker, and nothing else.
func TestFactoryAnswerIsShownOnlyToTheStepItUnblocks(t *testing.T) {
	// An unanswered question, and an item that never asked, add nothing.
	open, _ := askedItem(t, "implement", "implementer")
	e := factoryNext(&open, "implement", "implementer", 2, time.Now().UTC())
	if prompt, err := BuildFactoryPrompt(open, *e); err != nil || strings.Contains(prompt, "You asked") {
		t.Fatalf("an unanswered question reached a prompt: %v %s", err, prompt)
	}
	plain := loopItem()
	pe := factoryNext(&plain, "implement", "implementer", 1, time.Now().UTC())
	if prompt, err := BuildFactoryPrompt(plain, *pe); err != nil || strings.Contains(prompt, "You asked") || strings.Contains(prompt, "The person answered") {
		t.Fatalf("an item that asked nothing was told an answer: %v %s", err, prompt)
	}

	// The step after the one the answer unblocked is not shown it again.
	done, _ := askedItem(t, "implement", "implementer")
	done = answered(t, done, "the release branch")
	first := factoryNext(&done, "implement", "implementer", 2, time.Now().UTC())
	if prompt, _ := BuildFactoryPrompt(done, *first); !strings.Contains(prompt, "The person answered: the release branch") {
		t.Fatalf("the unblocked step lacks the answer: %s", prompt)
	}
	done.Effects[len(done.Effects)-1].Status = "completed"
	done.Effects[len(done.Effects)-1].Outcome = &FactoryOutcome{EffectID: first.ID, Confirmed: true, Report: &FactoryReport{Outcome: "complete"}}
	later := factoryNext(&done, "review", "reviewer", 2, time.Now().UTC())
	if prompt, _ := BuildFactoryPrompt(done, *later); strings.Contains(prompt, "You asked") {
		t.Fatalf("a later step was told the old answer: %s", prompt)
	}
}

// TestFactoryReviewerPromptKeepsFindingsOutOfNeedsInput pins the reviewer's rule
// and that the implementer's own needs_input sentence is untouched.
func TestFactoryReviewerPromptKeepsFindingsOutOfNeedsInput(t *testing.T) {
	i := loopItem()
	review, err := BuildFactoryPrompt(i, *factoryNext(&i, "review", "reviewer", 1, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"including an earlier finding that is still unresolved, in a complete review at its severity",
		"Return needs_input only for a decision only the person can make: product intent, scope, a conflict between the plan and the spec, missing access, or editing another feature's files.",
		"Example: an earlier should-fix that is still open is a finding.",
	} {
		if !strings.Contains(review, want) {
			t.Fatalf("reviewer prompt lacks %q: %s", want, review)
		}
	}
	implement, err := BuildFactoryPrompt(i, *factoryNext(&i, "implement", "implementer", 1, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(implement, "If you are blocked on something the rules below do not settle, say plainly that human input is needed, and state the specific question and why you need it answered.") {
		t.Fatalf("the implementer's blocked rule changed: %s", implement)
	}
	if strings.Contains(implement, "Return needs_input only for") || strings.Contains(implement, "still unresolved") {
		t.Fatalf("the reviewer rule leaked into the implementer prompt: %s", implement)
	}
}
