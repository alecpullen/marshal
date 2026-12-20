package service

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"marshal/internal/acpclient"
	"marshal/internal/acpwire"
	"marshal/internal/app/session"
	"marshal/internal/skills"
)

// skillTokenSession builds a session over home and work whose index holds tdd
// and review, with a runner that records every goal it gets.
func skillTokenSession(t *testing.T, home, work string) (*Session, *session.State, *fakeRunner, *skills.Index) {
	t.Helper()
	global, _ := skillStores(t, home, work)
	idx := skills.NewIndex()
	for _, name := range []string{"tdd", "review"} {
		path := writeSkillEntry(t, global, name+".md", name, name+" skill")
		idx.Set(name, parseSkill(t, path))
	}
	fake := newFakeRunner()
	sess, state := newSkillSession(t, home, work, Deps{
		Runner:     func() Runner { return fake },
		SkillIndex: func() *skills.Index { return idx },
	})
	return sess, state, fake, idx
}

// skillCode returns the acpwire code a refusal carries, failing when it has none.
func skillCode(t *testing.T, err error) acpwire.ErrorCode {
	t.Helper()
	code, ok := acpclient.CodeOf(err)
	if !ok {
		t.Fatalf("err = %v, want a coded acpwire error", err)
	}
	return code
}

func TestPromptActivatesSkillTokens(t *testing.T) {
	ctx := context.Background()

	t.Run("strips the token and activates the skill", func(t *testing.T) {
		home, work := t.TempDir(), t.TempDir()
		sess, state, fake, _ := skillTokenSession(t, home, work)
		res, err := sess.Prompt(ctx, acpwire.PromptParams{Text: "use :tdd here"})
		if err != nil {
			t.Fatalf("Prompt: %v", err)
		}
		if res.StopReason != acpwire.StopReasonEndTurn {
			t.Errorf("StopReason = %q, want %q", res.StopReason, acpwire.StopReasonEndTurn)
		}
		if got := fake.goalsSeen(); !reflect.DeepEqual(got, []string{"use here"}) {
			t.Errorf("runner goals = %v, want [use here]", got)
		}
		if !state.HasActiveSkill("tdd") {
			t.Error("tdd is not active after the prompt")
		}
		var body, tag bool
		for _, m := range state.Messages() {
			if m.ContentType == session.ContentTypeSkillBody && strings.Contains(m.Content, "skill_name: tdd") {
				body = true
			}
			if m.ContentType == session.ContentTypeSkill && m.Content == "tdd" {
				tag = true
			}
		}
		if !body {
			t.Error("no ContentTypeSkillBody body block for tdd was added")
		}
		if !tag {
			t.Error("no ContentTypeSkill tag row for tdd was added")
		}
	})

	t.Run("a token-only message carries the synthesized line", func(t *testing.T) {
		home, work := t.TempDir(), t.TempDir()
		sess, state, fake, _ := skillTokenSession(t, home, work)
		if _, err := sess.Prompt(ctx, acpwire.PromptParams{Text: ":tdd"}); err != nil {
			t.Fatalf("Prompt: %v", err)
		}
		if got := fake.goalsSeen(); !reflect.DeepEqual(got, []string{"Follow the loaded skill: tdd."}) {
			t.Errorf("runner goals = %v, want [Follow the loaded skill: tdd.]", got)
		}
		if !state.HasActiveSkill("tdd") {
			t.Error("tdd is not active")
		}
	})

	t.Run("several tokens leave the rest of the message", func(t *testing.T) {
		home, work := t.TempDir(), t.TempDir()
		sess, state, fake, _ := skillTokenSession(t, home, work)
		if _, err := sess.Prompt(ctx, acpwire.PromptParams{Text: ":tdd :review fix it"}); err != nil {
			t.Fatalf("Prompt: %v", err)
		}
		if got := fake.goalsSeen(); !reflect.DeepEqual(got, []string{"fix it"}) {
			t.Errorf("runner goals = %v, want [fix it]", got)
		}
		if !state.HasActiveSkill("tdd") || !state.HasActiveSkill("review") {
			t.Errorf("active skills = %v, want tdd and review", state.ActiveSkills())
		}
	})

	t.Run("several token-only names follow activation order", func(t *testing.T) {
		home, work := t.TempDir(), t.TempDir()
		sess, _, fake, _ := skillTokenSession(t, home, work)
		if _, err := sess.Prompt(ctx, acpwire.PromptParams{Text: ":tdd :review"}); err != nil {
			t.Fatalf("Prompt: %v", err)
		}
		want := []string{"Follow the loaded skills: tdd, review."}
		if got := fake.goalsSeen(); !reflect.DeepEqual(got, want) {
			t.Errorf("runner goals = %v, want %v", got, want)
		}
	})

	t.Run("an unknown skill-shaped name refuses and loads nothing", func(t *testing.T) {
		home, work := t.TempDir(), t.TempDir()
		sess, state, fake, _ := skillTokenSession(t, home, work)
		_, err := sess.Prompt(ctx, acpwire.PromptParams{Text: "use :tddd here"})
		if got := skillCode(t, err); got != acpwire.CodeSkillUnavailable {
			t.Errorf("Prompt code = %q, want %q", got, acpwire.CodeSkillUnavailable)
		}
		if !strings.Contains(err.Error(), "unknown skill :tddd") {
			t.Errorf("Prompt err = %v, want it to name the unknown skill", err)
		}
		if goals := fake.goalsSeen(); len(goals) != 0 {
			t.Errorf("runner goals = %v, want none", goals)
		}
		if active := state.ActiveSkills(); len(active) != 0 {
			t.Errorf("active skills = %v, want none", active)
		}
	})

	t.Run("a valid token before an offending one still loads nothing", func(t *testing.T) {
		home, work := t.TempDir(), t.TempDir()
		sess, state, fake, _ := skillTokenSession(t, home, work)
		_, err := sess.Prompt(ctx, acpwire.PromptParams{Text: ":tdd :tddd"})
		if got := skillCode(t, err); got != acpwire.CodeSkillUnavailable {
			t.Errorf("Prompt code = %q, want %q", got, acpwire.CodeSkillUnavailable)
		}
		if state.HasActiveSkill("tdd") {
			t.Error("tdd is active after a refused message")
		}
		if goals := fake.goalsSeen(); len(goals) != 0 {
			t.Errorf("runner goals = %v, want none", goals)
		}
	})

	t.Run("literal words stay literal text", func(t *testing.T) {
		for _, text := range []string{":D", ":100:", ":)"} {
			t.Run(text, func(t *testing.T) {
				home, work := t.TempDir(), t.TempDir()
				sess, state, fake, _ := skillTokenSession(t, home, work)
				if _, err := sess.Prompt(ctx, acpwire.PromptParams{Text: text}); err != nil {
					t.Fatalf("Prompt(%q): %v", text, err)
				}
				if got := fake.goalsSeen(); !reflect.DeepEqual(got, []string{text}) {
					t.Errorf("runner goals = %v, want [%s]", got, text)
				}
				if active := state.ActiveSkills(); len(active) != 0 {
					t.Errorf("active skills = %v, want none", active)
				}
			})
		}
	})

	t.Run("an escaped colon stays literal", func(t *testing.T) {
		home, work := t.TempDir(), t.TempDir()
		sess, state, fake, _ := skillTokenSession(t, home, work)
		if _, err := sess.Prompt(ctx, acpwire.PromptParams{Text: `\:tdd`}); err != nil {
			t.Fatalf("Prompt: %v", err)
		}
		if got := fake.goalsSeen(); !reflect.DeepEqual(got, []string{":tdd"}) {
			t.Errorf("runner goals = %v, want [:tdd]", got)
		}
		if active := state.ActiveSkills(); len(active) != 0 {
			t.Errorf("active skills = %v, want none", active)
		}
	})

	t.Run("the load gate is never consulted", func(t *testing.T) {
		home, work := t.TempDir(), t.TempDir()
		sess, state, fake, _ := skillTokenSession(t, home, work)
		state.Config.Skills.MaxActive = 2
		state.Config.Skills.LoadGateThresholdTokens = 131072
		state.SkillGateSetEnabled(true)
		if _, err := sess.Prompt(ctx, acpwire.PromptParams{Text: ":tdd x"}); err != nil {
			t.Fatalf("Prompt: %v", err)
		}
		if !state.HasActiveSkill("tdd") {
			t.Error("tdd is not active")
		}
		if got := fake.goalsSeen(); !reflect.DeepEqual(got, []string{"x"}) {
			t.Errorf("runner goals = %v, want [x]", got)
		}
		if state.PendingSkillGate() != nil {
			t.Error("PendingSkillGate = non-nil, want no gate prompt")
		}
	})

	t.Run("an already-active skill is a success", func(t *testing.T) {
		home, work := t.TempDir(), t.TempDir()
		sess, state, fake, idx := skillTokenSession(t, home, work)
		if err := skills.LoadSkillIntoSession(idx, state, "tdd"); err != nil {
			t.Fatalf("load tdd: %v", err)
		}
		if _, err := sess.Prompt(ctx, acpwire.PromptParams{Text: ":tdd x"}); err != nil {
			t.Fatalf("Prompt: %v", err)
		}
		if got := fake.goalsSeen(); !reflect.DeepEqual(got, []string{"x"}) {
			t.Errorf("runner goals = %v, want [x]", got)
		}
	})

	t.Run("a session with no index names the missing index", func(t *testing.T) {
		home, work := t.TempDir(), t.TempDir()
		fake := newFakeRunner()
		sess, _ := newSkillSession(t, home, work, Deps{Runner: func() Runner { return fake }})
		_, err := sess.Prompt(ctx, acpwire.PromptParams{Text: ":tdd x"})
		if got := skillCode(t, err); got != acpwire.CodeSkillUnavailable {
			t.Errorf("Prompt code = %q, want %q", got, acpwire.CodeSkillUnavailable)
		}
		if !strings.Contains(err.Error(), "no skill index") {
			t.Errorf("Prompt err = %v, want it to name the missing index", err)
		}
	})
}

func TestSteerActivatesSkillTokens(t *testing.T) {
	ctx := context.Background()

	t.Run("queues the stripped text and activates the skill", func(t *testing.T) {
		home, work := t.TempDir(), t.TempDir()
		sess, state, _, _ := skillTokenSession(t, home, work)
		if err := sess.Steer(ctx, ":tdd fix it"); err != nil {
			t.Fatalf("Steer: %v", err)
		}
		if got := state.SteeringQueue(); !reflect.DeepEqual(got, []string{"fix it"}) {
			t.Errorf("SteeringQueue() = %v, want [fix it]", got)
		}
		if !state.HasActiveSkill("tdd") {
			t.Error("tdd is not active after the steer")
		}
	})

	t.Run("a refusal pushes nothing", func(t *testing.T) {
		home, work := t.TempDir(), t.TempDir()
		sess, state, _, _ := skillTokenSession(t, home, work)
		err := sess.Steer(ctx, ":tddd x")
		if got := skillCode(t, err); got != acpwire.CodeSkillUnavailable {
			t.Errorf("Steer code = %q, want %q", got, acpwire.CodeSkillUnavailable)
		}
		if _, ok := state.PopSteering(); ok {
			t.Error("PopSteering() found queued text after a refused steer")
		}
		if active := state.ActiveSkills(); len(active) != 0 {
			t.Errorf("active skills = %v, want none", active)
		}
	})

	t.Run("a prompt with no runner requeues the parsed text", func(t *testing.T) {
		home, work := t.TempDir(), t.TempDir()
		global, _ := skillStores(t, home, work)
		idx := skills.NewIndex()
		path := writeSkillEntry(t, global, "tdd.md", "tdd", "tdd skill")
		idx.Set("tdd", parseSkill(t, path))
		sess, state := newSkillSession(t, home, work, Deps{
			SkillIndex: func() *skills.Index { return idx },
		})
		_, err := sess.Prompt(ctx, acpwire.PromptParams{Text: ":tdd x", Queued: true})
		if !errors.Is(err, errNoRunner) {
			t.Fatalf("Prompt err = %v, want errNoRunner", err)
		}
		got, ok := state.PopSteering()
		if !ok {
			t.Fatal("PopSteering() found no requeued text")
		}
		if got != "x" {
			t.Errorf("PopSteering() = %q, want the parsed text x", got)
		}
	})
}
