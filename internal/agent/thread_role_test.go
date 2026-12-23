package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"marshal/internal/agent/agenttest"
	"marshal/internal/app/config"
	"marshal/internal/llm/schema"
	"marshal/internal/tools/policy"
	"marshal/internal/tools/registry"
)

// TestThreadRoleMayAsk pins that question.ask reaches the person for the
// thread role in both the native and the envelope protocol, and is still
// refused for the reviewer role.
func TestThreadRoleMayAsk(t *testing.T) {
	t.Run("native", func(t *testing.T) {
		state := newTestState(t)
		p := &agenttest.ScriptedProvider{
			Responses: []string{"Asking.", "Done."},
			ToolCalls: [][]schema.ToolCall{
				{{ID: "call_q", Name: "question.ask", Args: json.RawMessage(`{"questions":[{"question":"Which approach?"}]}`)}},
				nil,
			},
		}
		r := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
		r.NativeTools = true
		r.Role = RoleThread
		r.SetForceClass(string(ClassQuestion))
		questionCh := answerPendingQuestion(state, "B")

		if _, err := r.RunTask(context.Background(), "plan it"); err != nil {
			t.Fatalf("RunTask: %v", err)
		}
		if got := <-questionCh; got != "Which approach?" {
			t.Fatalf("question = %q, want the asked question", got)
		}
	})

	t.Run("envelope", func(t *testing.T) {
		state := newTestState(t)
		p := &agenttest.ScriptedProvider{Responses: []string{
			`{"rationale":"ask","action":{"type":"question.ask","questions":[{"question":"Which approach?"}]}}`,
			`{"rationale":"done","action":{"type":"final","content":"Done."}}`,
		}}
		r := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
		r.Role = RoleThread
		r.SetForceClass(string(ClassQuestion))
		questionCh := answerPendingQuestion(state, "B")

		if _, err := r.RunTask(context.Background(), "plan it"); err != nil {
			t.Fatalf("RunTask: %v", err)
		}
		if got := <-questionCh; got != "Which approach?" {
			t.Fatalf("question = %q, want the asked question", got)
		}
	})

	t.Run("reviewer refused", func(t *testing.T) {
		state := newTestState(t)
		p := &agenttest.ScriptedProvider{
			Responses: []string{"Asking.", "Done."},
			ToolCalls: [][]schema.ToolCall{
				{{ID: "call_q", Name: "question.ask", Args: json.RawMessage(`{"questions":[{"question":"Which approach?"}]}`)}},
				nil,
			},
		}
		r := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
		r.NativeTools = true
		r.Role = RoleReviewer
		r.SetForceClass(string(ClassQuestion))

		if _, err := r.RunTask(context.Background(), "review it"); err != nil {
			t.Fatalf("RunTask: %v", err)
		}
		if state.PendingQuestion() != nil {
			t.Fatal("a reviewer was allowed to ask the person")
		}
		refused := false
		for _, m := range p.Requests[1].Messages {
			if strings.Contains(m.Content, "not available for the reviewer role") {
				refused = true
			}
		}
		if !refused {
			t.Fatal("no refusal message for the reviewer role")
		}
	})
}
