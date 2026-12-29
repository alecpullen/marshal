package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"marshal/internal/agent/agenttest"
	"marshal/internal/hooks"
	"marshal/internal/llm/schema"
	"marshal/internal/tools/registry"
)

// singlePathEngine builds the one registry engine carrying both default
// built-ins plus one custom continuation hook, with the default budget of one.
func singlePathEngine(t *testing.T, r *Runner) *hooks.Engine {
	t.Helper()
	natives := append(BuiltinHooks(), hooks.Native{
		Metadata: hooks.Metadata{
			ID: "custom-continue", Name: "Custom continuation", Event: hooks.EventTurnEnd,
			Behaviour: "corrective", Default: true, OnError: "warn", InterventionLimit: 1,
		},
		Handle: func(ctx context.Context, in hooks.Input) (hooks.Output, error) {
			if in.Event != hooks.EventTurnEnd {
				return hooks.Output{}, nil
			}
			return hooks.Output{Continue: true, Message: "Custom follow-up requested."}, nil
		},
	})
	root := "."
	if r.State != nil && r.State.WorkingDir != "" {
		root = r.State.WorkingDir
	}
	cat := hooks.Resolve(nil, natives, nil, true, root, root)
	return &hooks.Engine{Catalog: cat, Native: natives}
}

// TestSingleHookPath proves both protocol paths share one completion engine:
// both built-in findings plus a custom continuation produce exactly one
// consolidated feedback message and spend exactly one continuation unit.
func TestSingleHookPath(t *testing.T) {
	run := func(t *testing.T, native bool) {
		state := gateState(t)
		var p *agenttest.ScriptedProvider
		if native {
			p = &agenttest.ScriptedProvider{
				Responses: []string{"edited", "tested", "edited again", "Done.", "Still done."},
				ToolCalls: [][]schema.ToolCall{
					{{ID: "c1", Name: "file.write_patch", Args: json.RawMessage(`{"patch":"p1"}`)}},
					{{ID: "c2", Name: "test.run", Args: json.RawMessage(`{"command":"go test ./..."}`)}},
					{{ID: "c3", Name: "file.write_patch", Args: json.RawMessage(`{"patch":"p2"}`)}},
					nil,
					nil,
				},
			}
		} else {
			p = &agenttest.ScriptedProvider{
				Responses: []string{
					`{"rationale":"edit","action":{"type":"patch","content":"p1"}}`,
					`{"rationale":"test","action":{"type":"tool_call","tool":"test.run","args":{"command":"go test ./..."}}}`,
					`{"rationale":"edit","action":{"type":"patch","content":"p2"}}`,
					`{"rationale":"done","action":{"type":"final","content":"Done."}}`,
					`{"rationale":"done","action":{"type":"final","content":"Still done."}}`,
				},
			}
		}
		reg := registry.New()
		for _, tool := range []registry.Tool{
			{Name: "file.read", Risk: registry.RiskReadOnly, Handler: nopHandler},
			{Name: "file.write_patch", Risk: registry.RiskReadOnly, Handler: nopHandler},
			{Name: "test.run", Risk: registry.RiskCommand, Handler: evidenceExit(1, true)},
		} {
			if err := reg.Register(tool); err != nil {
				t.Fatal(err)
			}
		}
		r := NewRunner(p, reg, gatePolicy(), state, "test-model")
		r.NativeTools = native
		r.SetForceClass(string(ClassEdit))
		r.HookEngine = func(ctx context.Context) (*hooks.Engine, error) {
			return singlePathEngine(t, r), nil
		}
		task, err := r.RunTask(context.Background(), "fix and test")
		if err != nil {
			t.Fatalf("RunTask: %v", err)
		}
		if p.Calls != 5 {
			t.Fatalf("model calls = %d, want 5 (two edits, failed test, draft, accepted)", p.Calls)
		}
		if task.Summary != "Still done." || task.Status != TaskStatusCompleted {
			t.Fatalf("task = %q/%q", task.Status, task.Summary)
		}
		notices := 0
		for _, msg := range state.Messages() {
			if msg.Role == "system" && strings.Contains(msg.Content, "harness hook feedback") {
				notices++
				if !strings.Contains(msg.Content, "have not completed a relevant check") ||
					!strings.Contains(msg.Content, "recorded as failing") ||
					!strings.Contains(msg.Content, "Custom follow-up requested.") {
					t.Fatalf("consolidated feedback missing a finding: %q", msg.Content)
				}
			}
		}
		if notices != 1 {
			t.Fatalf("harness feedback messages = %d, want exactly 1", notices)
		}
		st := r.hookStateSnapshot()
		if st.Used != 1 {
			t.Fatalf("continuation units used = %d, want exactly 1", st.Used)
		}
	}
	t.Run("native", func(t *testing.T) { run(t, true) })
	t.Run("envelope", func(t *testing.T) { run(t, false) })
}
