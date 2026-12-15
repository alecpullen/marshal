package bridge

import (
	"strings"
	"testing"
	"time"
)

// owedConflictItem is an item whose journal records a delivery pull request
// conflict no merge has answered: the resume the pr_conflicting event names
// carries the target commit the repair merges. The conflict is the journal's own
// record of it, so it is owed whatever the effects beside the implement are.
func owedConflictItem(target string) FactoryItem {
	i := loopItem()
	i.Rounds = []FactoryRound{{Number: 1, BaseSHA: "base", HeadSHA: "head", TreeSHA: "tree"}}
	i.Effects = []FactoryEffect{
		{ID: "implement-1", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1},
		{ID: "publish-1", Kind: "publish", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1},
		{ID: "resume-conflict", Kind: "resume", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, ExpectedBase: target},
	}
	i.History = []FactoryEvent{
		{At: time.Now(), Kind: "effect_completed", EffectID: "publish-1", Message: "publish"},
		{At: time.Now(), Kind: "pr_conflicting", EffectID: "resume-conflict", Message: "delivery PR #1 conflicts with main; resuming the implementer to merge " + target},
	}
	return i
}

// interruptedItem is an item whose newest implement turn ended with no report:
// a restart, a recovery or a confirmed-stopped worker settled it, so the round
// it opened stands with nothing published and nothing reviewed.
func interruptedItem(t *testing.T) FactoryItem {
	t.Helper()
	i := loopItem()
	i.State = "repairing"
	i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", ImplementEffectID: "implement-1", StartedAt: time.Now().Add(-time.Hour)}}
	e := FactoryEffect{ID: "implement-1", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1,
		Outcome: &FactoryOutcome{EffectID: "implement-1", Error: "operator attested previous worker stopped: impl-1; its process was taken by a restart"}}
	i.Effects = []FactoryEffect{e}
	return i
}

// TestFactoryRoundPromptNamesItsCause pins design D4 at the prompt: the round
// names each reason it exists, and a round with no reason it can state names
// none.
func TestFactoryRoundPromptNamesItsCause(t *testing.T) {
	now := time.Now()

	t.Run("an owed conflict is named with the target it merges", func(t *testing.T) {
		i := owedConflictItem("0123abcd")
		e := factoryNext(&i, "implement", "implementer", 2, now)
		prompt, err := BuildFactoryPrompt(i, *e)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"conflicts with", "git merge 0123abcd"} {
			if !strings.Contains(prompt, want) {
				t.Fatalf("the prompt does not name the conflict it answers (%q):\n%s", want, prompt)
			}
		}
	})

	t.Run("an interrupted implement is named", func(t *testing.T) {
		i := interruptedItem(t)
		e := factoryNext(&i, "implement", "implementer", 2, now)
		prompt, err := BuildFactoryPrompt(i, *e)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"ended without a report", "operator attested previous worker stopped"} {
			if !strings.Contains(prompt, want) {
				t.Fatalf("the prompt does not name the interrupted turn (%q):\n%s", want, prompt)
			}
		}
	})

	t.Run("a hand-back is named", func(t *testing.T) {
		i := loopItem()
		i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head",
			Implementation: &FactoryReport{Outcome: "partial", Summary: "half the plan", Remaining: []string{"the second half"}}}}
		e := factoryNext(&i, "implement", "implementer", 2, now)
		prompt, err := BuildFactoryPrompt(i, *e)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"Continue the approved plan", "the second half"} {
			if !strings.Contains(prompt, want) {
				t.Fatalf("the prompt does not name the hand-back (%q):\n%s", want, prompt)
			}
		}
	})
}

// TestFactoryRoundPromptNamesEveryCauseItHas is the several-causes case: a round
// that continues a hand-back, answers a conflict and failed check, and carries
// an answered question names all of them rather than the first one alone.
func TestFactoryRoundPromptNamesEveryCauseItHas(t *testing.T) {
	finding := ReviewFinding{Title: "the gate is broken", Severity: "blocking", Path: "web/bridge/factory_gate.go", Line: 7, Body: "a blocking body"}
	i := loopItem()
	i.Rounds = []FactoryRound{{
		Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head", TreeSHA: "tree",
		Implementation: &FactoryReport{Outcome: "partial", Summary: "half the plan", Remaining: []string{"the second half"}},
		CI: &FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
			{Key: FactoryCheckKey{Kind: "check_run", Name: "build", AppID: 1}, Conclusion: "failure", LogTail: "compile failed"},
		}},
		Review: &FactoryReport{Outcome: "complete", HeadSHA: "head", Findings: []ReviewFinding{finding}},
	}}
	// The journal owes a conflict no publish has answered, and the question the
	// asker asked was answered.
	i.Effects = []FactoryEffect{
		{ID: "implement-1", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1},
		{ID: "resume-conflict", Kind: "resume", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, ExpectedBase: "0123abcd"},
	}
	i.History = []FactoryEvent{
		{Kind: "effect_completed", EffectID: "publish-1", Message: "publish"},
		{Kind: "pr_conflicting", EffectID: "resume-conflict", Message: "delivery PR #1 conflicts with main"},
	}
	e := factoryNext(&i, "implement", "implementer", 2, time.Now())
	prompt, err := BuildFactoryPrompt(i, *e)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Continue the approved plan",
		"the second half",
		"git merge 0123abcd",
		"CI failure build",
		"compile failed",
		"Review finding [blocking] the gate is broken",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("a round with several causes does not name %q:\n%s", want, prompt)
		}
	}
}

// TestFactoryRoundCausesComeFromTheJournal pins that the causes are derived in
// one place from the journal: the same journal answers a round the same way
// whatever effect the prompt is built for, and an answered conflict is owed by
// nothing.
func TestFactoryRoundCausesComeFromTheJournal(t *testing.T) {
	i := owedConflictItem("0123abcd")
	e := factoryNext(&i, "implement", "implementer", 2, time.Now())
	causes := factoryRoundCausesOf(i, e.Round, len(i.Effects)-1)
	if causes.Conflict != "0123abcd" {
		t.Fatalf("the conflict cause is %q, want the target head", causes.Conflict)
	}
	if !causes.any() {
		t.Fatal("a round with a cause reported none")
	}

	// A publish answers the conflict, so a later round is not the round it
	// asked for.
	answered := i
	answered.History = append(answered.History, FactoryEvent{Kind: "effect_completed", EffectID: "publish-2", Message: "publish"})
	if causes := factoryRoundCausesOf(answered, 3, len(answered.Effects)-1); causes.Conflict != "" {
		t.Fatalf("a published merge left the conflict owed: %+v", causes)
	}

	// A first round repairs nothing, so it states no cause.
	first := factoryRoundCausesOf(i, 1, len(i.Effects)-1)
	if first.any() {
		t.Fatalf("a first round stated a cause: %+v", first)
	}
}
