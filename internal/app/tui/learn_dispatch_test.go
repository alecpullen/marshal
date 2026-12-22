package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	"marshal/internal/acp/service"
	"marshal/internal/acpclient"
	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/app/tui/skills"
)

type learnSession struct {
	acpclient.Session
	calls  int
	params acpwire.LearnParams
	result acpwire.LearnResult
	err    error
}

func (r *learnSession) Learn(_ context.Context, params acpwire.LearnParams) (acpwire.LearnResult, error) {
	r.calls++
	r.params = params
	return r.result, r.err
}

func (r *learnSession) Unwrap() acpclient.Session { return r.Session }

var _ = skills.NewPanel
var _ = session.New
var _ = config.Default
var _ = time.Unix

func TestLearnRefusesWhileBusy(t *testing.T) {
	m := busyCommandModel(t)
	rec := &learnSession{Session: m.sess}
	m.sess = rec
	m.input.SetValue("")
	before := len(stateOf(m).Messages())

	updated, cmd := m.dispatchCommand("/learn")
	m = asModel(t, updated)

	if cmd != nil {
		t.Fatalf("a busy /learn returned a cmd (%T), want nil", cmd)
	}
	if rec.calls != 0 {
		t.Fatalf("a busy /learn called Learn %d times, want 0", rec.calls)
	}
	msgs := stateOf(m).Messages()
	if len(msgs) != before+1 {
		t.Fatalf("a busy /learn added %d notes, want exactly one", len(msgs)-before)
	}
	note := msgs[len(msgs)-1].Content
	for _, want := range []string{"/learn", "a learning run", "a turn is running"} {
		if !strings.Contains(note, want) {
			t.Errorf("busy refusal missing %q: %q", want, note)
		}
	}
	if got := m.input.Value(); got != "/learn" {
		t.Errorf("composer = %q after a busy refusal, want the submitted /learn", got)
	}
}

func TestLearnCallsTheSession(t *testing.T) {
	state := session.New(config.Default(), t.TempDir(), time.Unix(100, 0), session.Persistence{SessionID: unnamedSessionID})
	m := testModelWith(t, service.Deps{State: state, Commands: setupCmdReg(t), Auth: newMemAuth()})
	rec := &learnSession{
		Session: m.sess,
		result: acpwire.LearnResult{Drafts: []acpwire.SkillDraft{{
			ID: 1, Kind: "new", TypeLabel: "Troubleshooting", Status: "pending",
		}}},
	}
	m.sess = rec
	m.resize(80, 24)

	updated, cmd := m.dispatchCommand("/learn skill types")
	m = asModel(t, updated)
	if cmd == nil {
		t.Fatal("/learn returned no command")
	}
	m = settleCalls(t, m, cmd)
	if rec.calls != 1 {
		t.Fatalf("Learn calls = %d, want 1", rec.calls)
	}
	if rec.params.Topic != "skill types" {
		t.Fatalf("Learn topic = %q, want skill types", rec.params.Topic)
	}
}
