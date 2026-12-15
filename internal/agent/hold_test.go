package agent

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"marshal/internal/agent/agenttest"
	"marshal/internal/app/config"
	"marshal/internal/llm/schema"
	"marshal/internal/tools/policy"
	"marshal/internal/tools/registry"
)

// A hold set while a tool runs lets the agent finish that call, then parks
// it before the next model call until the hold is released.
func TestHoldParksBeforeNextModelCall(t *testing.T) {
	p := &agenttest.ScriptedProvider{
		Responses: []string{
			`{"rationale":"r","action":{"type":"tool_call","tool":"hold.test","args":{}}}`,
			`{"rationale":"r","action":{"type":"final","summary":"done"}}`,
		},
		ToolCalls: [][]schema.ToolCall{{{ID: "tc1", Name: "hold.test", Args: json.RawMessage(`{}`)}}},
	}
	var modelCalls atomic.Int32
	p.OnChat = func(int, schema.ChatRequest) { modelCalls.Add(1) }
	providerCalls := func(*agenttest.ScriptedProvider) int { return int(modelCalls.Load()) }
	reg := registry.New()
	state := newTestState(t)
	reg.Register(registry.Tool{
		Name: "hold.test", Description: "test tool", Risk: registry.RiskReadOnly,
		Handler: func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
			state.SetHold(true)
			return registry.ToolResult{Summary: "ran"}, nil
		},
	})
	runner := NewRunner(p, reg, policy.NewEngine(&config.Config{}, nil), state, "test-model")
	runner.NativeTools = true
	runner.SetForceClass(string(ClassQuestion))

	done := make(chan error, 1)
	go func() { done <- runner.Run(context.Background(), "go") }()

	select {
	case err := <-done:
		t.Fatalf("Run finished while held: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	if calls := providerCalls(p); calls != 1 {
		t.Fatalf("model calls while held = %d, want 1", calls)
	}
	state.SetHold(false)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not resume after release")
	}
	if calls := providerCalls(p); calls != 2 {
		t.Fatalf("model calls after release = %d, want 2", calls)
	}
}

// executeToolCall waits out a hold before touching the tool.
func TestHoldParksToolCall(t *testing.T) {
	reg := registry.New()
	ran := make(chan struct{}, 1)
	reg.Register(registry.Tool{
		Name: "hold.test", Description: "test tool", Risk: registry.RiskReadOnly,
		Handler: func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
			ran <- struct{}{}
			return registry.ToolResult{Summary: "ran"}, nil
		},
	})
	state := newTestState(t)
	runner := NewRunner(&agenttest.ScriptedProvider{}, reg, policy.NewEngine(&config.Config{}, nil), state, "test-model")
	state.SetHold(true)
	done := make(chan struct{})
	go func() {
		_, _ = runner.executeToolCall(context.Background(), ModelAction{Tool: "hold.test", ToolCallID: "tc1", Args: json.RawMessage(`{}`)})
		close(done)
	}()
	select {
	case <-ran:
		t.Fatal("tool ran while held")
	case <-time.After(100 * time.Millisecond):
	}
	state.SetHold(false)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("tool call did not resume after release")
	}
	select {
	case <-ran:
	default:
		t.Fatal("tool never ran")
	}
}

// TestCancelOfAHeldTurnEndsAtACall pins the rule the restart drain's yield
// rests on: a held turn is *between* calls, so ending it there never cuts a
// tool call short (fast restart 5, R5 decision 3).
//
// The batch has two calls. The first completes and sets the hold; the turn then
// parks before the next call. Cancelling it there must leave the first call
// settled and finished, launch nothing further, and make no further model
// request — which is exactly the boundary a yield ends at, without needing a
// separate session/yield.
func TestCancelOfAHeldTurnEndsAtACall(t *testing.T) {
	state := newTestState(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var completed atomic.Int32
	var secondRan atomic.Bool
	held := make(chan struct{}, 1)

	reg := registry.New()
	if err := reg.Register(registry.Tool{
		Name: "hold.first", Description: "settles, then holds the turn",
		Schema: json.RawMessage(`{"type":"object"}`),
		Risk:   registry.RiskReadOnly,
		Handler: func(_ context.Context, _ registry.ToolCall) (registry.ToolResult, error) {
			completed.Add(1)
			state.SetHold(true)
			select {
			case held <- struct{}{}:
			default:
			}
			return registry.ToolResult{Summary: "first ran"}, nil
		},
	}); err != nil {
		t.Fatalf("register hold.first: %v", err)
	}
	// The call the model queued next. It must never start: a hold is a boundary,
	// not a pause in the middle of a batch.
	if err := reg.Register(registry.Tool{
		Name: "hold.second", Description: "the call after the hold",
		Schema: json.RawMessage(`{"type":"object"}`),
		Risk:   registry.RiskReadOnly,
		Handler: func(_ context.Context, _ registry.ToolCall) (registry.ToolResult, error) {
			secondRan.Store(true)
			return registry.ToolResult{Summary: "second ran"}, nil
		},
	}); err != nil {
		t.Fatalf("register hold.second: %v", err)
	}

	p := &agenttest.ScriptedProvider{
		Responses: []string{"working", "never reached"},
		ToolCalls: [][]schema.ToolCall{{
			{ID: "tc0", Name: "hold.first", Args: json.RawMessage(`{}`)},
			{ID: "tc1", Name: "hold.second", Args: json.RawMessage(`{}`)},
		}},
	}
	runner := NewRunner(p, reg, policy.NewEngine(&config.Config{}, nil), state, "test-model")
	runner.NativeTools = true
	runner.SetForceClass(string(ClassQuestion))
	runner.MaxRetries = 0

	done := make(chan error, 1)
	go func() { done <- runner.Run(ctx, "go") }()

	select {
	case <-held:
	case <-time.After(5 * time.Second):
		t.Fatal("the first call never reached its hold")
	}
	if secondRan.Load() {
		t.Fatal("a call after the hold started while the turn was held")
	}

	// Ending the turn here is what the drain's yield does once the turn reports
	// itself held.
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Run = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the held turn did not end when it was cancelled")
	}

	if got := completed.Load(); got != 1 {
		t.Fatalf("the first call completed %d times, want once", got)
	}
	if secondRan.Load() {
		t.Fatal("the queued call ran after the turn was cancelled")
	}
	if p.Calls != 1 {
		t.Fatalf("provider calls = %d, want 1: no request after the cancellation", p.Calls)
	}

	// The only call in the transcript is the one that completed: the cancel
	// landed at a call boundary, never inside a call.
	var tools []string
	for _, item := range state.Transcript() {
		if item.Audit != nil {
			tools = append(tools, item.Audit.ToolName)
		}
	}
	for _, name := range tools {
		if name == "hold.second" {
			t.Fatalf("the transcript records %q, which never completed: %v", name, tools)
		}
	}
}
