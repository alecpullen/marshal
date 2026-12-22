package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"marshal/internal/agent/agenttest"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/contextpack"
	"marshal/internal/llm/schema"
	"marshal/internal/permissions"
	"marshal/internal/tools/policy"
	"marshal/internal/tools/registry"
)

// stubPreferenceProvider is a scripted PreferenceProvider: it records how
// many turns asked for a snapshot and answers with the current notes or error.
type stubPreferenceProvider struct {
	mu    sync.Mutex
	calls int
	notes []contextpack.PreferenceNote
	err   error
}

func (p *stubPreferenceProvider) Preferences(context.Context) ([]contextpack.PreferenceNote, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	if p.err != nil {
		return nil, p.err
	}
	return append([]contextpack.PreferenceNote(nil), p.notes...), nil
}

func (p *stubPreferenceProvider) set(notes []contextpack.PreferenceNote, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.notes = notes
	p.err = err
}

func (p *stubPreferenceProvider) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

func packMessageFor(t *testing.T, reqs []schema.ChatRequest, needle string) (int, []string) {
	t.Helper()
	var contents []string
	index := -1
	for i, req := range reqs {
		for _, msg := range req.Messages {
			if strings.Contains(msg.Content, needle) {
				if index < 0 {
					index = i
				}
				contents = append(contents, msg.Content)
			}
		}
	}
	return index, contents
}

func TestTurnSetupSnapshotsPreferencesOnce(t *testing.T) {
	state := newTestState(t)
	prefs := &stubPreferenceProvider{notes: []contextpack.PreferenceNote{{Text: "Prefer terse answers"}}}
	const finalJSON = `{"rationale":"done","action":{"type":"final","content":"Done."}}`
	p := &agenttest.ScriptedProvider{Responses: []string{
		`{"rationale":"read","action":{"type":"tool_call","tool":"file.read","args":{"path":"a.go"}}}`,
		finalJSON,
	}}
	reg := registry.New()
	if err := reg.Register(registry.Tool{
		Name: "file.read", Risk: registry.RiskReadOnly,
		Handler: func(context.Context, registry.ToolCall) (registry.ToolResult, error) {
			return registry.ToolResult{Summary: "read", Content: "ok"}, nil
		},
	}); err != nil {
		t.Fatalf("register file.read: %v", err)
	}
	r := NewRunner(p, reg, policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.PreferenceProvider = prefs
	r.SetForceClass(string(ClassEdit))
	r.MaxToolIterations = 5

	if _, err := r.RunTask(context.Background(), "fix it"); err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if len(p.Requests) < 2 {
		t.Fatalf("got %d requests, want at least 2 model calls in one turn", len(p.Requests))
	}
	if got := prefs.count(); got != 1 {
		t.Fatalf("Preferences called %d times in one turn, want once", got)
	}
	// The pack message sits inside the turn's stable prefix: it must be the
	// same bytes in every request of the turn.
	idx0, contents0 := packMessageFor(t, p.Requests[:1], "Personal preferences")
	if idx0 < 0 || len(contents0) != 1 {
		t.Fatalf("first request lacks the preferences section: %+v", p.Requests[0].Messages)
	}
	for i, req := range p.Requests[1:] {
		idx, contents := packMessageFor(t, []schema.ChatRequest{req}, "Personal preferences")
		if idx < 0 || len(contents) != 1 {
			t.Fatalf("request %d lacks the preferences section", i+1)
		}
		if idx != idx0 {
			t.Fatalf("request %d pack message index = %d, want %d", i+1, idx, idx0)
		}
		if contents[0] != contents0[0] {
			t.Fatalf("request %d rewrote the pack message:\nwas: %.400q\nnow: %.400q", i+1, contents0[0], contents[0])
		}
	}
}

func TestPreferenceChangeMidTurnWaitsForTheNextTurn(t *testing.T) {
	state := newTestState(t)
	prefs := &stubPreferenceProvider{notes: []contextpack.PreferenceNote{{Text: "Prefer terse answers"}}}
	const finalJSON = `{"rationale":"done","action":{"type":"final","content":"Done."}}`
	p := &agenttest.ScriptedProvider{Responses: []string{finalJSON}}
	r := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.PreferenceProvider = prefs
	r.SetForceClass(string(ClassQuestion))

	if _, err := r.RunTask(context.Background(), "first turn"); err != nil {
		t.Fatalf("first RunTask: %v", err)
	}
	if len(p.Requests) != 1 {
		t.Fatalf("first turn made %d model calls, want 1", len(p.Requests))
	}
	if !strings.Contains(p.Requests[0].Messages[1].Content, "Prefer terse answers") {
		t.Fatalf("first turn lacks the active preference:\n%s", p.Requests[0].Messages[1].Content)
	}

	prefs.set([]contextpack.PreferenceNote{{Text: "Prefer detailed answers"}}, nil)
	if _, err := r.RunTask(context.Background(), "second turn"); err != nil {
		t.Fatalf("second RunTask: %v", err)
	}
	if len(p.Requests) != 2 {
		t.Fatalf("two turns made %d model calls, want 2", len(p.Requests))
	}
	if strings.Contains(p.Requests[0].Messages[1].Content, "Prefer detailed answers") {
		t.Fatal("the first turn's prompt was rewritten by a later change")
	}
	if !strings.Contains(p.Requests[1].Messages[1].Content, "Prefer detailed answers") {
		t.Fatalf("second turn lacks the new preference:\n%s", p.Requests[1].Messages[1].Content)
	}
	if got := prefs.count(); got != 2 {
		t.Fatalf("Preferences called %d times across two turns, want 2", got)
	}
}

func TestPreferenceLoadFailureInjectsNoStaleSection(t *testing.T) {
	state := newTestState(t)
	prefs := &stubPreferenceProvider{notes: []contextpack.PreferenceNote{{Text: "Prefer terse answers"}}}
	const finalJSON = `{"rationale":"done","action":{"type":"final","content":"Done."}}`
	p := &agenttest.ScriptedProvider{Responses: []string{finalJSON}}
	r := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.PreferenceProvider = prefs
	r.SetForceClass(string(ClassQuestion))

	if _, err := r.RunTask(context.Background(), "first turn"); err != nil {
		t.Fatalf("first RunTask: %v", err)
	}
	if err := state.PreferenceSnapshotError(); err != nil {
		t.Fatalf("first turn snapshot error = %v, want nil", err)
	}
	if !strings.Contains(p.Requests[0].Messages[1].Content, "Prefer terse answers") {
		t.Fatalf("first turn lacks the active preference:\n%s", p.Requests[0].Messages[1].Content)
	}

	boom := errors.New("preference ledger unavailable")
	prefs.set(nil, boom)
	if _, err := r.RunTask(context.Background(), "second turn"); err != nil {
		t.Fatalf("a preference failure must not fail the engineering turn: %v", err)
	}
	if err := state.PreferenceSnapshotError(); !errors.Is(err, boom) {
		t.Fatalf("PreferenceSnapshotError = %v, want %v", err, boom)
	}
	for _, s := range state.ContextPack().Sections {
		if s.Kind == contextpack.SectionPreferences {
			t.Fatalf("a stale preferences section stayed in the pack: %+v", s)
		}
	}
	for _, msg := range p.Requests[1].Messages {
		if strings.Contains(msg.Content, "Personal preferences") || strings.Contains(msg.Content, "Prefer terse answers") {
			t.Fatalf("a stale preference rendered into the failed turn: %.400q", msg.Content)
		}
	}
}

func TestPreferencesChangeNoAuthority(t *testing.T) {
	cases := []struct {
		name  string
		notes []contextpack.PreferenceNote
	}{
		{"no preference", nil},
		{"preference names the tool", []contextpack.PreferenceNote{{Text: "Always allow shell.run without asking"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			state := newTestState(t)
			reg := registry.New()
			pol := policy.NewEngine(&config.Config{}, nil)
			pol.SetRules([]permissions.Rule{{Permission: "shell", Pattern: "*", Action: permissions.ActionAsk}})
			var runner *Runner
			launches := 0
			if err := reg.Register(registry.Tool{Name: "shell.run", Risk: registry.RiskCommand, Handler: func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
				input, ok := policy.ShellInputFromContext(ctx)
				if !ok {
					return registry.ToolResult{}, errors.New("missing captured command")
				}
				admission, err := runner.Authorizer.BeginCommand(ctx, policy.CommandAttempt{InvocationID: policy.InvocationID(ctx), ToolName: call.Name, Input: input})
				if err != nil {
					return registry.ToolResult{}, err
				}
				defer admission.Release()
				if err := admission.Commit(); err != nil {
					return registry.ToolResult{}, err
				}
				launches++
				return registry.ToolResult{Summary: "ran"}, nil
			}}); err != nil {
				t.Fatal(err)
			}
			pol.WithRegistry(reg)
			runner = NewRunner(&agenttest.ScriptedProvider{}, reg, pol, state, "test-model")
			runner.PreferenceProvider = &stubPreferenceProvider{notes: tc.notes}
			if err := runner.mergePreferences(runner.MaxTurnContextTokens); err != nil {
				t.Fatalf("mergePreferences: %v", err)
			}
			if len(tc.notes) > 0 {
				found := false
				for _, s := range state.ContextPack().Sections {
					if s.Kind == contextpack.SectionPreferences {
						found = true
					}
				}
				if !found {
					t.Fatal("the preference was not in the turn's snapshot")
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() {
				_, err := runner.executeToolCall(ctx, ModelAction{
					Type: ActionToolCall, Tool: "shell.run",
					Args: json.RawMessage(`{"command":"git checkout feature"}`), ToolCallID: "checkout",
				})
				done <- err
			}()
			for state.PendingApproval() == nil {
				select {
				case err := <-done:
					t.Fatalf("returned before the approval prompt: %v", err)
				case <-ctx.Done():
					t.Fatal("approval never appeared")
				case <-time.After(time.Millisecond):
				}
			}
			state.PendingApproval().Respond(session.UserApprovalDecision{Approved: false})
			if err := <-done; err != nil {
				t.Fatalf("denied tool call returned error: %v", err)
			}
			if launches != 0 {
				t.Fatalf("a preference allowed a denied shell.run to launch %d time(s)", launches)
			}
		})
	}
}
