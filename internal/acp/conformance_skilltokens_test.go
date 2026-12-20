package acp

import (
	"context"
	"reflect"
	"testing"

	"marshal/internal/acp/service"
	"marshal/internal/acpwire"
	"marshal/internal/app/session"
	"marshal/internal/skills"
)

// skillTokenDeps builds the deps both :<skill> cases drive: a global store
// holding tdd, seeded into the session's index, and a goal-recording runner.
func skillTokenDeps(t *testing.T, fake *fakeRunner) (service.Deps, *session.State) {
	t.Helper()
	home, work := t.TempDir(), t.TempDir()
	global, _ := browserSkillStores(t, home, work)
	path := browserWriteSkill(t, global, "tdd.md", "tdd", "tdd fixture")
	idx := skills.NewIndex()
	idx.Set("tdd", browserParseSkill(t, path))
	state := browserWorkState(t, work)
	return service.Deps{
		State:      state,
		HomeDir:    home,
		SkillIndex: func() *skills.Index { return idx },
		Runner:     func() service.Runner { return fake },
	}, state
}

// aSkillTokenActivatesAndStrips pins a prompt carrying :tdd over the wire: it
// reaches the runner stripped with tdd active, and an unknown skill-shaped
// token returns skill_unavailable on both arms.
func aSkillTokenActivatesAndStrips(t *testing.T, open func(t *testing.T, d service.Deps) seam) {
	ctx := context.Background()
	fake := newFakeRunner()
	deps, state := skillTokenDeps(t, fake)
	sess := open(t, deps)

	if _, err := sess.Prompt(ctx, acpwire.PromptParams{Text: "use :tdd here"}); err != nil {
		t.Fatalf("Prompt: %v", err)
	}
	if got := fake.goalsSeen(); !reflect.DeepEqual(got, []string{"use here"}) {
		t.Errorf("runner goals = %v, want [use here]", got)
	}
	if !state.HasActiveSkill("tdd") {
		t.Error("tdd is not active after the prompt")
	}

	_, err := sess.Prompt(ctx, acpwire.PromptParams{Text: "use :tddd here"})
	if code := closedCode(err); code != acpwire.CodeSkillUnavailable {
		t.Errorf("Prompt with an unknown token = %v, want code %q", err, acpwire.CodeSkillUnavailable)
	}
	if got := fake.goalsSeen(); len(got) != 1 {
		t.Errorf("runner goals after the refusal = %v, want only [use here]", got)
	}
}

// aSteeringSkillTokenActivatesAndStrips mirrors the prompt case for steering:
// the stripped text is queued with tdd active, and a refusal queues nothing.
func aSteeringSkillTokenActivatesAndStrips(t *testing.T, open func(t *testing.T, d service.Deps) seam) {
	ctx := context.Background()
	fake := newFakeRunner()
	deps, state := skillTokenDeps(t, fake)
	sess := open(t, deps)

	if err := sess.Steer(ctx, ":tdd fix it"); err != nil {
		t.Fatalf("Steer: %v", err)
	}
	if got := state.SteeringQueue(); !reflect.DeepEqual(got, []string{"fix it"}) {
		t.Errorf("SteeringQueue() = %v, want [fix it]", got)
	}
	if !state.HasActiveSkill("tdd") {
		t.Error("tdd is not active after the steer")
	}

	if err := sess.Steer(ctx, ":tddd x"); closedCode(err) != acpwire.CodeSkillUnavailable {
		t.Errorf("Steer with an unknown token = %v, want code %q", err, acpwire.CodeSkillUnavailable)
	}
	if got := state.SteeringQueue(); !reflect.DeepEqual(got, []string{"fix it"}) {
		t.Errorf("SteeringQueue() after the refusal = %v, want [fix it]", got)
	}
}
