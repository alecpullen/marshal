package bridge

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// recommendationFixture is one approved work item stopped on a question that
// offers the person ways forward, with the controller a bridge runs it under.
type recommendationFixture struct {
	t       *testing.T
	store   *FactoryStore
	ctl     *FactoryController
	item    FactoryItem
	now     time.Time
	choices []FactoryChoice
}

// newRecommendationFixture creates an item whose first implement effect
// reported needs_input with the given choices and person-only flag, through the
// controller's own completion path, so the decision it holds is exactly the one
// a worker's report makes.
func newRecommendationFixture(t *testing.T, personOnly bool, choices []FactoryChoice) *recommendationFixture {
	t.Helper()
	now := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	store, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	req := factoryReq()
	req.Config.TargetBranch = "main"
	created, err := store.Create(req, now)
	if err != nil {
		t.Fatal(err)
	}
	ctl := NewFactoryController(store, nil, func() time.Time { return now })
	approved, err := ctl.Command(context.Background(), created.ID, FactoryCommand{RequestID: "approve", Kind: "approve", ExpectedVersion: created.Version})
	if err != nil {
		t.Fatal(err)
	}
	f := &recommendationFixture{t: t, store: store, ctl: ctl, item: approved, now: now, choices: choices}
	f.ask(personOnly, choices)
	return f
}

// ask completes the item's next implement effect with a needs_input report
// offering choices, which parks the item on a question decision.
func (f *recommendationFixture) ask(personOnly bool, choices []FactoryChoice) {
	f.t.Helper()
	current, err := f.store.Get(f.item.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	e := factoryNext(&current, "implement", "implementer", 1, f.now)
	e.Status = "dispatched"
	report := &FactoryReport{
		OperationID: e.ID,
		Outcome:     "needs_input",
		Question:    "Should the guard also cover the batch path?",
		Reason:      "The plan is silent on the batch path.",
		Choices:     choices,
		PersonOnly:  personOnly,
	}
	done, err := CompleteFactoryEffect(current, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true, Report: report}, f.now)
	if err != nil {
		f.t.Fatal(err)
	}
	saved, err := f.store.Update(current.ID, "ask", current.Version, []byte(`{"ask":true}`), func(dst *FactoryItem) error {
		*dst = done
		dst.Version = current.Version
		return nil
	}, f.now)
	if err != nil {
		f.t.Fatal(err)
	}
	f.item = saved
}

// current reads the item as the journal holds it now.
func (f *recommendationFixture) current() FactoryItem {
	f.t.Helper()
	i, err := f.store.Get(f.item.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	return i
}

// recommendationHistory returns the journal entries of one kind.
func recommendationHistory(i FactoryItem, kind string) []FactoryEvent {
	var out []FactoryEvent
	for _, ev := range i.History {
		if ev.Kind == kind {
			out = append(out, ev)
		}
	}
	return out
}

// TestFactoryAnswersRecommendedQuestion pins the finding this plan is about: a
// question that offers an in-scope recommendation, and does not say only a
// person can decide, is answered with that choice by the factory on its next
// pass — through the same path a person's answer takes, so the item returns to
// repairing and the step the answer unblocks is told what was chosen. The
// journal says it was the factory's policy, and names the choice.
func TestFactoryAnswersRecommendedQuestion(t *testing.T) {
	f := newRecommendationFixture(t, false, []FactoryChoice{
		{Label: "Leave the batch path alone", Recommended: true},
		{Label: "Cover the batch path too"},
	})
	asked := f.current()
	if asked.Decision == nil || asked.State != "needs_input" {
		t.Fatalf("the item did not park on its question: state=%s decision=%+v", asked.State, asked.Decision)
	}

	if err := f.ctl.answerRecommendedQuestions(context.Background()); err != nil {
		t.Fatalf("the pass failed: %v", err)
	}
	answered := f.current()
	if answered.Decision != nil {
		t.Fatalf("the question is still waiting: %+v", answered.Decision)
	}
	if answered.State != "repairing" {
		t.Fatalf("state = %s, want repairing, the state a person's answer leaves", answered.State)
	}
	// A person's answer journal is untouched: this is a different kind, so a
	// reader can tell what the factory decided itself.
	if person := recommendationHistory(answered, factoryAnswerKind); len(person) != 0 {
		t.Fatalf("the factory's answer was journalled as a person's: %+v", person)
	}
	entries := recommendationHistory(answered, factoryAnswerPolicyKind)
	if len(entries) != 1 {
		t.Fatalf("policy answers = %d, want 1: %+v", len(entries), answered.History)
	}
	if got := entries[0].Message; got != "Leave the batch path alone" {
		t.Fatalf("the history does not name the choice: %q", got)
	}
	if entries[0].EffectID == "" {
		t.Fatalf("the answer does not name the effect that asked: %+v", entries[0])
	}
}

// TestFactoryAnswerReachesTheStepItUnblocks pins that taking the recommendation
// tells the worker what was chosen, exactly as a person's answer does: the
// section the next prompt carries is built from the journal entry, whichever
// side wrote it.
func TestFactoryAnswerReachesTheStepItUnblocks(t *testing.T) {
	f := newRecommendationFixture(t, false, []FactoryChoice{
		{Label: "Leave the batch path alone", Recommended: true},
		{Label: "Cover the batch path too"},
	})
	if err := f.ctl.answerRecommendedQuestions(context.Background()); err != nil {
		t.Fatal(err)
	}
	answered := f.current()
	next := FactoryEffect{ID: "next", Kind: "implement"}
	answered.Effects = append(answered.Effects, next)
	section := factoryAnsweredQuestionSection(answered, next)
	if !strings.Contains(section, "Leave the batch path alone") {
		t.Fatalf("the next step is not told what was chosen: %q", section)
	}
	// The worker is told the factory took its recommendation, never that a
	// person chose something nobody saw.
	if !strings.Contains(section, "The factory took your recommendation:") {
		t.Fatalf("the next step is not told who decided: %q", section)
	}
	if strings.Contains(section, "The person chose:") {
		t.Fatalf("a policy answer was reported as a person's: %q", section)
	}
}

// TestFactoryLeavesAnUnanswerableQuestionWaiting pins the three questions the
// policy must not touch: one the worker said only a person can decide, one with
// no recommendation to take, and one in a project that turned the policy off.
func TestFactoryLeavesAnUnanswerableQuestionWaiting(t *testing.T) {
	for _, tc := range []struct {
		name       string
		personOnly bool
		choices    []FactoryChoice
		policyOff  bool
	}{
		{
			name:       "a person-only question",
			personOnly: true,
			choices: []FactoryChoice{
				{Label: "Leave the batch path alone", Recommended: true},
				{Label: "Cover the batch path too"},
			},
		},
		{
			name: "a question with no recommendation",
			choices: []FactoryChoice{
				{Label: "Leave the batch path alone"},
				{Label: "Cover the batch path too"},
			},
		},
		{
			name:      "a project that turned it off",
			policyOff: true,
			choices: []FactoryChoice{
				{Label: "Leave the batch path alone", Recommended: true},
				{Label: "Cover the batch path too"},
			},
		},
		{
			name: "a question with no choices at all",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newRecommendationFixture(t, tc.personOnly, tc.choices)
			if tc.policyOff {
				off := false
				f.ctl.projectSettings = func(string) (ProjectSettings, bool) {
					return ProjectSettings{FactoryDefaults: &FactoryDefaults{AutoAnswerRecommendation: &off}}, true
				}
			}
			before := f.current()
			if err := f.ctl.answerRecommendedQuestions(context.Background()); err != nil {
				t.Fatalf("the pass failed: %v", err)
			}
			after := f.current()
			if after.Decision == nil || after.State != "needs_input" {
				t.Fatalf("the question did not stay waiting: state=%s decision=%+v", after.State, after.Decision)
			}
			if after.Decision.ID != before.Decision.ID {
				t.Fatalf("the decision changed: %q -> %q", before.Decision.ID, after.Decision.ID)
			}
			if entries := recommendationHistory(after, factoryAnswerPolicyKind); len(entries) != 0 {
				t.Fatalf("an unanswerable question was answered: %+v", entries)
			}
		})
	}
}

// TestFactoryAnsweredQuestionIsNotANeedsYouWait pins that a question the
// factory answers never reaches the person as work: the item's waiting state
// after the pass is the worker's, not the person's, and the needs-you queue
// leaves it out.
func TestFactoryAnsweredQuestionIsNotANeedsYouWait(t *testing.T) {
	f := newRecommendationFixture(t, false, []FactoryChoice{
		{Label: "Leave the batch path alone", Recommended: true},
		{Label: "Cover the batch path too"},
	})
	before := f.current()
	if waiting, _ := f.ctl.factoryQueueWaiting(before); waiting != "person" {
		t.Fatalf("before the pass the item waits for %q, want person", waiting)
	}
	if err := f.ctl.answerRecommendedQuestions(context.Background()); err != nil {
		t.Fatal(err)
	}
	after := f.current()
	if waiting, _ := f.ctl.factoryQueueWaiting(after); waiting == "person" {
		t.Fatal("an answered question still waits for the person")
	}
	for _, entry := range f.ctl.Queue().Items {
		if entry.ItemID != after.ID {
			continue
		}
		if entry.Waiting == "person" {
			t.Fatalf("the queue still reports a person wait: %+v", entry)
		}
	}
}

// TestProjectSettingsLookupFeedsTheRecommendationPolicy pins the wiring rather
// than the decision: the factory's per-project policy is the one the Studio's
// project settings write, so a controller handed the workspace's lookup must
// read the document the settings route stores. A seam nobody installs is the
// default — on — whatever the project said, which is the bug this covers.
func TestProjectSettingsLookupFeedsTheRecommendationPolicy(t *testing.T) {
	ws := NewWorkspace(filepath.Join(t.TempDir(), "workspace.json"))
	if _, err := ws.Load(); err != nil {
		t.Fatal(err)
	}
	off := false
	f := newRecommendationFixture(t, false, []FactoryChoice{
		{Label: "Leave the batch path alone", Recommended: true},
		{Label: "Cover the batch path too"},
	})
	root := f.current().ProjectRoot
	if err := ws.PutProjectSettings(root, ProjectSettings{FactoryDefaults: &FactoryDefaults{AutoAnswerRecommendation: &off}}); err != nil {
		t.Fatal(err)
	}
	f.ctl.SetProjectSettings(ProjectSettingsLookup(ws))

	if f.ctl.answersRecommendation(root) {
		t.Fatal("the controller answers with the policy the project turned off")
	}
	if err := f.ctl.answerRecommendedQuestions(context.Background()); err != nil {
		t.Fatalf("the pass failed: %v", err)
	}
	after := f.current()
	if after.Decision == nil {
		t.Fatal("a project that turned the policy off had its question answered")
	}
	if entries := recommendationHistory(after, factoryAnswerPolicyKind); len(entries) != 0 {
		t.Fatalf("a question the project left to the person was answered: %+v", entries)
	}
}

// TestProjectSettingsLookupHoldsTheDefaultForAnUnsetProject pins the other half:
// the same lookup, over a project the workspace holds nothing for, is the
// documented default — on — so wiring the workspace changes nothing for the
// projects that never set the policy.
func TestProjectSettingsLookupHoldsTheDefaultForAnUnsetProject(t *testing.T) {
	ws := NewWorkspace(filepath.Join(t.TempDir(), "workspace.json"))
	if _, err := ws.Load(); err != nil {
		t.Fatal(err)
	}
	f := newRecommendationFixture(t, false, []FactoryChoice{
		{Label: "Leave the batch path alone", Recommended: true},
		{Label: "Cover the batch path too"},
	})
	f.ctl.SetProjectSettings(ProjectSettingsLookup(ws))
	if !f.ctl.answersRecommendation(f.current().ProjectRoot) {
		t.Fatal("a project with no settings does not answer its worker's recommendation")
	}
	if err := f.ctl.answerRecommendedQuestions(context.Background()); err != nil {
		t.Fatal(err)
	}
	if after := f.current(); after.Decision != nil {
		t.Fatalf("the question was left waiting: %+v", after.Decision)
	}
}
