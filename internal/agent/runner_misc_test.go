package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"

	"marshal/internal/agent/agenttest"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/interaction"
	"marshal/internal/llm/provider"
	"marshal/internal/llm/provider/modelcache"
	"marshal/internal/llm/routing"
	"marshal/internal/llm/schema"
	"marshal/internal/skills"
	"marshal/internal/tools/policy"
	"marshal/internal/tools/registry"
)

// TestRunAgentRosterIncludesDiscoveredModels verifies the runner enriches
// the system prompt's agent roster with fresh probe data read from the
// modelcache dir held on session.State: a model the provider was probed as
// serving appears even when it is not a configured preset.
func TestRunAgentRosterIncludesDiscoveredModels(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Providers = map[string]config.ProviderConfig{
		"openai": {Type: "openai_compatible", BaseURL: "https://a/v1"},
	}
	cfg.Models.Default = "openai/gpt-4o-mini"
	if err := modelcache.Save(dir, modelcache.Cache{Providers: map[string]modelcache.Entry{
		"openai": {
			ConfigHash: modelcache.HashProvider(cfg.Providers["openai"]),
			Models:     []schema.ModelInfo{{ID: "gpt-5.6-luna"}},
			FetchedAt:  time.Now(),
		},
	}}); err != nil {
		t.Fatal(err)
	}

	reg := registry.New()
	reg.Register(registry.Tool{
		Name: "agent.run", Description: "Dispatch a subagent.", Risk: registry.RiskWorkspaceWrite,
		Handler: func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
			return registry.ToolResult{Summary: "dispatched"}, nil
		},
	})
	pol := policy.NewEngine(&config.Config{}, nil)
	state := newTestState(t)
	state.Config = cfg
	state.SetModelCacheDir(dir)

	p := &agenttest.ScriptedProvider{Responses: []string{
		`{"rationale":"done","action":{"type":"final","content":"ok"}}`,
	}}
	runner := NewRunner(p, reg, pol, state, "test-model")
	runner.NativeTools = true
	if err := runner.Run(context.Background(), "hello"); err != nil {
		t.Fatalf("Run: %v", err)
	}

	var sys string
	for _, req := range p.Requests {
		for _, msg := range req.Messages {
			if msg.Role == schema.RoleSystem {
				sys = msg.Content
			}
		}
	}
	if !strings.Contains(sys, "openai/gpt-5.6-luna") {
		t.Fatalf("system prompt roster missing discovered model:\n%s", sys)
	}
}

func TestRunnerDefaultsAreSensible(t *testing.T) {
	// 0 = unlimited by default; agent.max_tool_iterations opts into a cap.
	if DefaultMaxToolIterations != 0 {
		t.Fatalf("DefaultMaxToolIterations = %d, want 0 (unlimited)", DefaultMaxToolIterations)
	}
	if DefaultMaxRetries != 2 {
		t.Fatalf("DefaultMaxRetries = %d, want 2", DefaultMaxRetries)
	}
}

func TestLengthTruncatedToolCallsAreFailedNotExecuted(t *testing.T) {
	executed := false
	p := &agenttest.ScriptedProvider{
		Responses:     []string{"", "all done"},
		ToolCalls:     [][]schema.ToolCall{{{ID: "tc1", Name: "risky.tool", Args: json.RawMessage(`{"partial":`)}}, nil},
		FinishReasons: []string{"length", "stop"},
		ProviderCaps:  schema.ProviderCapabilities{},
	}
	reg := registry.New()
	reg.Register(registry.Tool{
		Name: "risky.tool", Description: "must not run", Risk: registry.RiskReadOnly,
		Handler: func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
			executed = true
			return registry.ToolResult{Summary: "ran"}, nil
		},
	})
	pol := policy.NewEngine(&config.Config{}, nil)
	state := newTestState(t)
	runner := NewRunner(p, reg, pol, state, "test-model")
	runner.NativeTools = true
	runner.SetForceClass(string(ClassQuestion))

	if err := runner.Run(context.Background(), "do the thing"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if executed {
		t.Fatal("tool call from a length-truncated response was executed")
	}
	// The model must have been told to re-issue: the second request carries a
	// role:tool message for tc1 mentioning truncation.
	second := p.Requests[1]
	found := false
	for _, m := range second.Messages {
		if m.Role == schema.RoleTool && m.ToolCallID == "tc1" && strings.Contains(m.Content, "truncated") {
			found = true
		}
	}
	if !found {
		t.Fatal("no corrective tool result for the truncated tool call")
	}
}

func TestChatOnceRoutesThinkingDeltasToStateAndReturnsAnswerText(t *testing.T) {
	p := &agenttest.ScriptedProvider{
		Thinking:  []string{"considering the question"},
		Responses: []string{`{"rationale":"r","action":{"type":"answer","content":"done"}}`},
	}
	reg := registry.New()
	pol := policy.NewEngine(&config.Config{}, nil)
	state := newTestState(t)
	runner := NewRunner(p, reg, pol, state, "test-model")

	res, err := runner.chatOnce(context.Background(), p, "test-model", []schema.ChatMessage{{Role: schema.RoleUser, Content: "hi"}}, nil, false)
	if err != nil {
		t.Fatalf("chatOnce returned error: %v", err)
	}
	wantText := `{"rationale":"r","action":{"type":"answer","content":"done"}}`
	if res.Text != wantText {
		t.Fatalf("chatOnce returned %q, want %q", res.Text, wantText)
	}
	if got := state.InProgress().Reasoning; got != "considering the question" {
		t.Fatalf("InProgress().Reasoning = %q, want %q", got, "considering the question")
	}
	if state.InProgress().Active {
		t.Fatal("InProgress().Active = true, want false after chatOnce returns")
	}
}

func TestChatOnceEndsStreamingEvenOnProviderError(t *testing.T) {
	p := &agenttest.ScriptedProvider{
		Thinking: []string{"partial thought"},
		Errs:     []error{errors.New("boom")},
	}
	reg := registry.New()
	pol := policy.NewEngine(&config.Config{}, nil)
	state := newTestState(t)
	runner := NewRunner(p, reg, pol, state, "test-model")

	_, err := runner.chatOnce(context.Background(), p, "test-model", []schema.ChatMessage{{Role: schema.RoleUser, Content: "hi"}}, nil, false)
	if err == nil {
		t.Fatal("chatOnce returned nil error, want the provider error")
	}
	if got := state.InProgress().Reasoning; got != "partial thought" {
		t.Fatalf("InProgress().Reasoning = %q, want %q (thinking captured before the error must survive EndStreaming)", got, "partial thought")
	}
	if state.InProgress().Active {
		t.Fatal("InProgress().Active = true after error, want false (EndStreaming must still run)")
	}
}

func TestRunAnswersQuestionWithoutToolCalls(t *testing.T) {
	p := &agenttest.ScriptedProvider{Responses: []string{
		`{"rationale":"simple","action":{"type":"answer","content":"Marshal is a TUI coding agent."}}`,
	}}
	reg := registry.New()
	pol := policy.NewEngine(&config.Config{}, nil)
	state := newTestState(t)
	runner := NewRunner(p, reg, pol, state, "test-model")

	if err := runner.Run(context.Background(), "What does this project do?"); err != nil {
		t.Fatalf("Run returned error: %v", err)
	}

	messages := state.Messages()
	if len(messages) != 2 {
		t.Fatalf("len(messages) = %d, want 2 (user + assistant): %#v", len(messages), messages)
	}
	if messages[0].Role != session.RoleUser || messages[0].Content != "What does this project do?" {
		t.Fatalf("messages[0] = %#v", messages[0])
	}
	if messages[1].Role != session.RoleAssistant || messages[1].Content != "Marshal is a TUI coding agent." {
		t.Fatalf("messages[1] = %#v", messages[1])
	}
}

func TestRunExecutesAllowedToolCallThenAnswers(t *testing.T) {
	var gotArgs json.RawMessage
	reg := registry.New()
	if err := reg.Register(registry.Tool{
		Name:        "demo.read",
		Description: "reads a demo value",
		Risk:        registry.RiskReadOnly,
		Handler: func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
			gotArgs = call.Args
			return registry.ToolResult{Summary: "read ok", Content: "demo content"}, nil
		},
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}

	p := &agenttest.ScriptedProvider{Responses: []string{
		`{"rationale":"need data","action":{"type":"tool_call","tool":"demo.read","args":{"key":"value"}}}`,
		`{"rationale":"done","action":{"type":"final","content":"Read demo content successfully."}}`,
	}}
	pol := policy.NewEngine(&config.Config{}, nil)
	state := newTestState(t)
	runner := NewRunner(p, reg, pol, state, "test-model")

	if err := runner.Run(context.Background(), "Read the demo value"); err != nil {
		t.Fatalf("Run returned error: %v", err)
	}

	if string(gotArgs) != `{"key":"value"}` {
		t.Fatalf("tool handler args = %s, want {\"key\":\"value\"}", gotArgs)
	}

	auditLog := state.AuditLog()
	if len(auditLog) != 1 {
		t.Fatalf("len(auditLog) = %d, want 1: %#v", len(auditLog), auditLog)
	}
	if auditLog[0].Approval != registry.ApprovalNotRequired {
		t.Fatalf("auditLog[0].Approval = %q, want %q", auditLog[0].Approval, registry.ApprovalNotRequired)
	}

	messages := state.Messages()
	last := messages[len(messages)-1]
	if last.Role != session.RoleAssistant || last.Content != "Read demo content successfully." {
		t.Fatalf("final message = %#v", last)
	}
}

func TestRunNativeToolCallFeedsRoleToolThenAnswers(t *testing.T) {
	var gotArgs json.RawMessage
	reg := registry.New()
	if err := reg.Register(registry.Tool{
		Name:        "demo.read",
		Description: "reads a demo value",
		Schema:      json.RawMessage(`{"type":"object","properties":{"key":{"type":"string"}},"required":["key"]}`),
		Risk:        registry.RiskReadOnly,
		Handler: func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
			gotArgs = call.Args
			return registry.ToolResult{Summary: "read ok", Content: "demo content"}, nil
		},
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}

	p := &agenttest.ScriptedProvider{
		Responses: []string{"Reading demo.", "Read demo content successfully."},
		ToolCalls: [][]schema.ToolCall{
			{{ID: "call_1", Name: "demo.read", Args: json.RawMessage(`{"key":"value"}`)}},
			nil,
		},
	}
	state := newTestState(t)
	runner := NewRunner(p, reg, policy.NewEngine(&config.Config{}, nil), state, "test-model")
	runner.NativeTools = true
	runner.SetForceClass(string(ClassQuestion))

	var got *TurnMetrics
	runner.MetricsObserver = func(m TurnMetrics) { got = &m }

	task, err := runner.RunTask(context.Background(), "Read the demo value")
	if err != nil {
		t.Fatalf("RunTask returned error: %v", err)
	}
	if task.Summary != "Read demo content successfully." {
		t.Fatalf("Summary = %q", task.Summary)
	}
	if string(gotArgs) != `{"key":"value"}` {
		t.Fatalf("tool handler args = %s", gotArgs)
	}
	if got == nil || got.ParseFailures != 0 || got.ToolCalls != 1 {
		t.Fatalf("metrics = %+v, want ParseFailures=0 ToolCalls=1", got)
	}
	if len(p.Requests) != 2 {
		t.Fatalf("provider requests = %d, want 2", len(p.Requests))
	}
	if len(p.Requests[0].Tools) != 1 {
		t.Fatalf("len(request tools) = %d, want just demo.read: %+v", len(p.Requests[0].Tools), p.Requests[0].Tools)
	}
	foundToolResult := false
	for _, msg := range p.Requests[1].Messages {
		if msg.Role == schema.RoleTool && msg.ToolCallID == "call_1" && strings.Contains(msg.Content, "demo content") {
			foundToolResult = true
		}
	}
	if !foundToolResult {
		t.Fatalf("second request missing role:tool result for call_1: %#v", p.Requests[1].Messages)
	}
}

func TestRunNativeMultiCallBatchFeedsEachRoleToolInOrder(t *testing.T) {
	var order []string
	reg := registry.New()
	for _, name := range []string{"demo.a", "demo.b"} {
		toolName := name
		if err := reg.Register(registry.Tool{
			Name: toolName,
			Risk: registry.RiskReadOnly,
			Handler: func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
				order = append(order, call.Name)
				return registry.ToolResult{Summary: call.Name + " ok", Content: call.Name + " content"}, nil
			},
		}); err != nil {
			t.Fatalf("Register %s: %v", toolName, err)
		}
	}

	p := &agenttest.ScriptedProvider{
		Responses: []string{"Reading both.", "Done."},
		ToolCalls: [][]schema.ToolCall{
			{
				{ID: "call_a", Name: "demo.a", Args: json.RawMessage(`{}`)},
				{ID: "call_b", Name: "demo.b", Args: json.RawMessage(`{}`)},
			},
		},
	}
	state := newTestState(t)
	runner := NewRunner(p, reg, policy.NewEngine(&config.Config{}, nil), state, "test-model")
	runner.NativeTools = true
	runner.SetForceClass(string(ClassQuestion))

	if _, err := runner.RunTask(context.Background(), "Read both"); err != nil {
		t.Fatalf("RunTask returned error: %v", err)
	}
	if strings.Join(order, ",") != "demo.a,demo.b" {
		t.Fatalf("execution order = %v, want demo.a,demo.b", order)
	}
	var ids []string
	for _, msg := range p.Requests[1].Messages {
		if msg.Role == schema.RoleTool {
			ids = append(ids, msg.ToolCallID)
		}
	}
	if strings.Join(ids, ",") != "call_a,call_b" {
		t.Fatalf("role:tool ids = %v, want call_a,call_b", ids)
	}
}

// The native ask_user tool was retired in the context-diet Tier 2a cut:
// question.ask is the single question channel now, and its native dispatch is
// covered by TestNativeQuestionAskCountsAgainstIterationBudget below.

// TestRunNativeQuestionAskRejectsNonArrayOptionsWithExample drives
// question.ask through the runner with an options field shaped as an
// object rather than an array. The generic schema check would have
// rejected this too, but the rejection the model sees must come from the
// bespoke validator: it names the offending field path and embeds a valid
// example the model can copy.
func TestRunNativeQuestionAskRejectsNonArrayOptionsWithExample(t *testing.T) {
	state := newTestState(t)
	p := &agenttest.ScriptedProvider{
		Responses: []string{"Asking.", "Done."},
		ToolCalls: [][]schema.ToolCall{
			{{ID: "call_q", Name: "question.ask", Args: json.RawMessage(`{"questions":[{"question":"Pick","options":{"label":"a"}}]}`)}},
		},
	}
	r := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.NativeTools = true
	r.SetForceClass(string(ClassQuestion))

	if _, err := r.RunTask(context.Background(), "gather preferences"); err != nil {
		t.Fatalf("RunTask err = %v", err)
	}

	var got string
	for _, msg := range p.Requests[1].Messages {
		if msg.Role == schema.RoleTool && msg.ToolCallID == "call_q" {
			got = msg.Content
		}
	}
	if got == "" {
		t.Fatalf("no tool message for call_q: %#v", p.Requests[1].Messages)
	}
	if !strings.Contains(got, "example:") {
		t.Fatalf("error message missing example payload: %q", got)
	}
	if !strings.Contains(got, "questions[0].options") {
		t.Fatalf("error message missing field path: %q", got)
	}
}

func TestRunNativeTruncatedToolNameResolves(t *testing.T) {
	var gotArgs json.RawMessage
	reg := registry.New()
	if err := reg.Register(registry.Tool{
		Name:        "file.read",
		Description: "reads a file",
		Risk:        registry.RiskReadOnly,
		Handler: func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
			gotArgs = call.Args
			return registry.ToolResult{Summary: "read ok", Content: "file content"}, nil
		},
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}

	p := &agenttest.ScriptedProvider{
		Responses: []string{"Reading.", "Done."},
		ToolCalls: [][]schema.ToolCall{
			{{ID: "call_1", Name: "read", Args: json.RawMessage(`{"path":"main.go"}`)}},
			nil,
		},
	}
	state := newTestState(t)
	runner := NewRunner(p, reg, policy.NewEngine(&config.Config{}, nil), state, "test-model")
	runner.NativeTools = true
	runner.SetForceClass(string(ClassQuestion))

	task, err := runner.RunTask(context.Background(), "Read main.go")
	if err != nil {
		t.Fatalf("RunTask returned error: %v", err)
	}
	if task.Summary != "Done." {
		t.Fatalf("Summary = %q, want Done.", task.Summary)
	}
	if string(gotArgs) != `{"path":"main.go"}` {
		t.Fatalf("tool handler args = %s", gotArgs)
	}
	// Verify the tool result was fed back under the resolved name.
	found := false
	for _, msg := range p.Requests[1].Messages {
		if msg.Role == schema.RoleTool && msg.ToolCallID == "call_1" && strings.Contains(msg.Content, "file content") {
			found = true
		}
	}
	if !found {
		t.Fatalf("tool result not fed back for truncated name: %#v", p.Requests[1].Messages)
	}
}

func TestRunNativeTruncatedToolNameAmbiguousFails(t *testing.T) {
	reg := registry.New()
	for _, name := range []string{"file.read", "db.read"} {
		toolName := name
		if err := reg.Register(registry.Tool{
			Name: toolName,
			Risk: registry.RiskReadOnly,
			Handler: func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
				return registry.ToolResult{Summary: toolName + " ok"}, nil
			},
		}); err != nil {
			t.Fatalf("Register %s: %v", toolName, err)
		}
	}

	p := &agenttest.ScriptedProvider{
		Responses: []string{"Trying read.", "Recovered."},
		ToolCalls: [][]schema.ToolCall{
			{{ID: "call_ambig", Name: "read", Args: json.RawMessage(`{}`)}},
		},
	}
	state := newTestState(t)
	runner := NewRunner(p, reg, policy.NewEngine(&config.Config{}, nil), state, "test-model")
	runner.NativeTools = true
	runner.SetForceClass(string(ClassQuestion))

	if _, err := runner.RunTask(context.Background(), "try ambiguous read"); err != nil {
		t.Fatalf("RunTask err = %v", err)
	}
	// Ambiguous suffix must pass through unchanged -> "unknown tool" error.
	found := false
	for _, msg := range p.Requests[1].Messages {
		if msg.Role == schema.RoleTool && msg.ToolCallID == "call_ambig" && strings.Contains(msg.Content, "unknown tool") {
			found = true
		}
	}
	if !found {
		t.Fatalf("ambiguous truncated name did not produce unknown tool error: %#v", p.Requests[1].Messages)
	}
}

func TestRunNativeUnknownToolAnswersToolCallIDWithError(t *testing.T) {
	p := &agenttest.ScriptedProvider{
		Responses: []string{"Trying unknown.", "Recovered."},
		ToolCalls: [][]schema.ToolCall{
			{{ID: "call_bad", Name: "missing.tool", Args: json.RawMessage(`{}`)}},
		},
	}
	state := newTestState(t)
	r := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.NativeTools = true
	r.SetForceClass(string(ClassQuestion))

	if _, err := r.RunTask(context.Background(), "try a tool"); err != nil {
		t.Fatalf("RunTask err = %v", err)
	}
	found := false
	for _, msg := range p.Requests[1].Messages {
		if msg.Role == schema.RoleTool && msg.ToolCallID == "call_bad" && strings.Contains(msg.Content, "unknown tool") {
			found = true
		}
	}
	if !found {
		t.Fatalf("unknown tool error not fed back as role:tool: %#v", p.Requests[1].Messages)
	}
}

func TestBuildToolDefinitionsOmitsAskUserForSwarmRoles(t *testing.T) {
	reg := registry.New()
	if err := reg.Register(registry.Tool{
		Name:        "demo.read",
		Description: "read",
		Risk:        registry.RiskReadOnly,
		Handler: func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
			return registry.ToolResult{}, nil
		},
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}
	r := NewRunner(&agenttest.ScriptedProvider{}, reg, policy.NewEngine(&config.Config{}, nil), newTestState(t), "test-model")
	r.Role = RoleRepoScout

	defs := r.buildToolDefinitions()
	for _, def := range defs {
		if def.Name == "ask_user" {
			t.Fatalf("ask_user should be omitted for swarm role: %+v", defs)
		}
	}
	if len(defs) != 1 || defs[0].Name != "demo_read" {
		t.Fatalf("defs = %+v, want only demo_read (the dotless alias for demo.read)", defs)
	}
}

func TestRunRetriesOnProviderErrorThenSucceeds(t *testing.T) {
	p := &agenttest.ScriptedProvider{
		Errs:      []error{errors.New("connection reset"), nil},
		Responses: []string{"", `{"rationale":"ok","action":{"type":"answer","content":"recovered"}}`},
	}
	reg := registry.New()
	pol := policy.NewEngine(&config.Config{}, nil)
	state := newTestState(t)
	runner := NewRunner(p, reg, pol, state, "test-model")

	if err := runner.Run(context.Background(), "What is this?"); err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if p.Calls != 2 {
		t.Fatalf("provider called %d times, want 2 (1 failure + 1 retry)", p.Calls)
	}
}

func TestRunFailsAfterExhaustingRetries(t *testing.T) {
	failure := errors.New("connection reset")
	p := &agenttest.ScriptedProvider{Errs: []error{failure, failure, failure}}
	reg := registry.New()
	pol := policy.NewEngine(&config.Config{}, nil)
	state := newTestState(t)
	runner := NewRunner(p, reg, pol, state, "test-model")
	runner.MaxRetries = 2

	err := runner.Run(context.Background(), "What is this?")
	if err == nil {
		t.Fatal("expected an error after exhausting retries, got nil")
	}
	if _, ok := state.Notice(); !ok {
		t.Fatal("expected a notice to be set")
	}
}

func TestRunStopsAfterMaxToolIterationsWithoutFinalAnswer(t *testing.T) {
	// The model always tool-calls and never answers, exhausting the tool
	// budget. Since finalize's own model call can still be reached (the
	// provider does not error), the loop salvages a completed task instead
	// of failing outright. See TestExhaustionSalvageFailureReturnsError for
	// the case where the salvage call itself errors.
	reg := registry.New()
	if err := reg.Register(registry.Tool{
		Name: "demo.read",
		Risk: registry.RiskReadOnly,
		Handler: func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
			return registry.ToolResult{Summary: "ok"}, nil
		},
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}
	p := &agenttest.ScriptedProvider{Responses: []string{
		`{"rationale":"loop","action":{"type":"tool_call","tool":"demo.read","args":{}}}`,
	}}
	pol := policy.NewEngine(&config.Config{}, nil)
	state := newTestState(t)
	runner := NewRunner(p, reg, pol, state, "test-model")
	runner.MaxToolIterations = 2

	task, err := runner.RunTask(context.Background(), "Loop forever")
	if err != nil {
		t.Fatalf("RunTask err = %v, want nil (salvaged)", err)
	}
	if task.Status != TaskStatusCompleted || task.SalvagedReason == "" {
		t.Fatalf("task = %+v, want completed+salvaged", task)
	}
	if len(state.AuditLog()) != 2 {
		t.Fatalf("len(auditLog) = %d, want 2 (bounded by MaxToolIterations)", len(state.AuditLog()))
	}
}

func TestExhaustionSalvagesInsteadOfFailing(t *testing.T) {
	// Model always calls a tool with distinct args (never repeating, so the
	// hard-stall path never fires), and never answers -> the loop runs to
	// exhaustion. finalize (scripted to answer on the next call) must then
	// salvage the turn instead of failing it.
	state := newTestState(t)
	prov := &agenttest.ScriptedProvider{Responses: []string{
		`{"rationale":"loop","action":{"type":"tool_call","tool":"file.read","args":{"path":"a.go"}}}`,
		`{"rationale":"loop","action":{"type":"tool_call","tool":"file.read","args":{"path":"b.go"}}}`,
		`{"rationale":"loop","action":{"type":"tool_call","tool":"file.read","args":{"path":"c.go"}}}`,
		`{"rationale":"done","action":{"type":"final","content":"Salvaged answer."}}`,
	}}
	r := NewRunner(prov, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.MaxToolIterations = 3
	r.MaxRetries = 0
	r.SetForceClass(string(ClassQuestion))

	task, err := r.RunTask(context.Background(), "inspect a.go")
	if err != nil {
		t.Fatalf("RunTask err = %v, want nil (salvaged)", err)
	}
	if task.Status != TaskStatusCompleted || task.SalvagedReason == "" {
		t.Fatalf("task = %+v, want completed+salvaged", task)
	}
}

func TestExhaustionWithoutValidActionFailsHard(t *testing.T) {
	// A model that never emits a parseable action produced nothing to
	// salvage. After maxConsecutiveParseFailures consecutive unparseable
	// responses the loop exits via ErrModelOutputMalformed rather than
	// ErrMaxIterationsExceeded (the model is broken, not merely slow).
	state := newTestState(t)
	prov := &agenttest.ScriptedProvider{Responses: []string{"not json at all"}}
	r := NewRunner(prov, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.MaxToolIterations = 2
	r.MaxRetries = 0
	r.SetForceClass(string(ClassQuestion))

	_, err := r.RunTask(context.Background(), "inspect a.go")
	if !errors.Is(err, ErrModelOutputMalformed) {
		t.Fatalf("err = %v, want ErrModelOutputMalformed", err)
	}
}

// TestExhaustionSalvageFailureReturnsError pins that a finalize call that fails
// on its own account is reported as that failure. Returning
// ErrMaxIterationsExceeded here claimed the model merely ran out of budget and
// hid the transport error that actually ended the turn, which sent users looking
// for a budget setting instead of at the provider.
func TestExhaustionSalvageFailureReturnsError(t *testing.T) {
	state := newTestState(t)
	boom := errors.New("boom")
	prov := &agenttest.ScriptedProvider{
		Responses: []string{
			`{"rationale":"loop","action":{"type":"tool_call","tool":"file.read","args":{"path":"a.go"}}}`,
			`{"rationale":"loop","action":{"type":"tool_call","tool":"file.read","args":{"path":"b.go"}}}`,
			`{"rationale":"loop","action":{"type":"tool_call","tool":"file.read","args":{"path":"c.go"}}}`,
		},
		Errs: []error{nil, nil, nil, boom},
	}
	r := NewRunner(prov, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.MaxToolIterations = 3
	r.MaxRetries = 0
	r.SetForceClass(string(ClassQuestion))

	task, err := r.RunTask(context.Background(), "inspect a.go")
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the finalize failure (%v) surfaced", err, boom)
	}
	if task.Status != TaskStatusFailed {
		t.Fatalf("task status = %q, want failed", task.Status)
	}
}

func TestChatOnceTimesOutPerRequest(t *testing.T) {
	reg := registry.New()
	pol := policy.NewEngine(&config.Config{}, nil)
	state := newTestState(t)
	runner := NewRunner(&blockingProvider{}, reg, pol, state, "test-model")
	runner.IdleTimeout = 50 * time.Millisecond

	start := time.Now()
	_, err := runner.chatOnce(context.Background(), &blockingProvider{}, "test-model", []schema.ChatMessage{{Role: schema.RoleUser, Content: "hi"}}, nil, false)
	elapsed := time.Since(start)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("chatOnce returned %v, want context.DeadlineExceeded", err)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("chatOnce took too long to time out: %v", elapsed)
	}
}

// TestChatOnceBoundedByRequestCeiling is the regression test for the timeout
// conflation bug: a short approval/question wait ceiling must never cut off
// a slower-but-working chat completion. RequestCeiling is the only field that
// should bound chatOnce.
func TestChatOnceBoundedByRequestCeiling(t *testing.T) {
	reg := registry.New()
	pol := policy.NewEngine(&config.Config{}, nil)
	state := newTestState(t)
	prov := &delayedProvider{delay: 100 * time.Millisecond}
	runner := NewRunner(prov, reg, pol, state, "test-model")
	runner.RequestCeiling = 500 * time.Millisecond

	_, err := runner.chatOnce(context.Background(), prov, "test-model", []schema.ChatMessage{{Role: schema.RoleUser, Content: "hi"}}, nil, false)
	if err != nil {
		t.Fatalf("chatOnce err = %v, want success within RequestCeiling", err)
	}
}

// TestChatOnceDefaultsRequestCeilingWhenUnset covers the ad-hoc subagent path
// (internal/app/app.go's agent.run child runner), which never sets a timeout
// at all. chatOnce must still apply a bounded default rather than blocking
// forever on a stuck connection.
func TestChatOnceDefaultsRequestCeilingWhenUnset(t *testing.T) {
	reg := registry.New()
	pol := policy.NewEngine(&config.Config{}, nil)
	state := newTestState(t)
	runner := NewRunner(&blockingProvider{}, reg, pol, state, "test-model")

	if got := runner.effectiveRequestCeiling(); got <= 0 {
		t.Fatalf("effectiveRequestCeiling() = %v, want a positive default when RequestCeiling is unset", got)
	}
}

func TestRunResolvesQuestionRouteAndUpdatesModel(t *testing.T) {
	p := &agenttest.ScriptedProvider{Responses: []string{
		`{"rationale":"simple","action":{"type":"answer","content":"ok"}}`,
	}}
	reg := registry.New()
	pol := policy.NewEngine(&config.Config{}, nil)
	state := newTestState(t)
	resolver := &scriptedRouteResolver{
		routes: []routing.Route{{
			Role:    routing.RoleRepoScout,
			Preset:  routing.ModelSpec{Provider: "ollama", Model: "fast-model", LocalOnly: true},
		}},
		providers: []provider.Provider{p},
	}
	runner := NewRunner(p, reg, pol, state, "fallback-model")
	runner.RouteResolver = resolver

	if err := runner.Run(context.Background(), "What does this project do?"); err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if len(resolver.tasks) != 1 || resolver.tasks[0] != "question" {
		t.Fatalf("resolved tasks = %#v", resolver.tasks)
	}
	if p.Requests[0].Model != "fast-model" {
		t.Fatalf("request model = %q, want fast-model", p.Requests[0].Model)
	}
	route := state.ActiveRoute()
	if route.Role != routing.RoleRepoScout || route.Model != "fast-model" || !route.Active {
		t.Fatalf("ActiveRoute = %#v", route)
	}
}

func TestNormalizeArgsIsStableAcrossKeyOrder(t *testing.T) {
	a, err := normalizeArgs(json.RawMessage(`{"b":1,"a":2}`))
	if err != nil {
		t.Fatalf("normalizeArgs error: %v", err)
	}
	b, err := normalizeArgs(json.RawMessage(`{"a":2,"b":1}`))
	if err != nil {
		t.Fatalf("normalizeArgs error: %v", err)
	}
	if string(a) != string(b) {
		t.Fatalf("keys ordered differently produced different normalization: %q vs %q", a, b)
	}
	if string(a) != `{"a":2,"b":1}` {
		t.Fatalf("unexpected normalized form: %q", a)
	}
}

func TestRunnerChatOnceSetsThinkingActivity(t *testing.T) {
	p := &agenttest.ScriptedProvider{
		Thinking:  []string{"thinking about it"},
		Responses: []string{`{"rationale":"r","action":{"type":"answer","content":"done"}}`},
	}
	reg := registry.New()
	pol := policy.NewEngine(&config.Config{}, nil)
	state := newTestState(t)
	runner := NewRunner(p, reg, pol, state, "test-model")

	_, err := runner.chatOnce(context.Background(), p, "test-model", []schema.ChatMessage{{Role: schema.RoleUser, Content: "hi"}}, nil, false)
	if err != nil {
		t.Fatalf("chatOnce returned error: %v", err)
	}

	act := state.Activity()
	if act.Kind != session.ActivityIdle {
		t.Fatalf("activity after chatOnce = %q, want idle", act.Kind)
	}

	if got := state.InProgress().Reasoning; got == "" {
		t.Fatalf("thinking was not captured")
	}
}

func TestRunnerSetsActivityDuringToolExecute(t *testing.T) {
	p := &agenttest.ScriptedProvider{
		Responses: []string{
			`{"rationale":"let me check","action":{"type":"tool_call","tool":"file.read","args":{"path":"main.go"}}}`,
			`{"rationale":"done","action":{"type":"answer","content":"done"}}`,
		},
	}
	reg := registry.New()
	reg.Register(registry.Tool{
		Name: "file.read",
		Risk: registry.RiskReadOnly,
		Handler: func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
			return registry.ToolResult{Summary: "ok"}, nil
		},
	})
	pol := policy.NewEngine(&config.Config{}, nil)
	state := newTestState(t)
	runner := NewRunner(p, reg, pol, state, "test-model")
	runner.MaxToolIterations = 2

	err := runner.Run(context.Background(), "hi")
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}

	act := state.Activity()
	if act.Kind != session.ActivityIdle {
		t.Fatalf("activity after run = %q, want idle", act.Kind)
	}
}

func TestRunnerSetsActivityDuringApproval(t *testing.T) {
	p := &agenttest.ScriptedProvider{
		Responses: []string{
			`{"rationale":"need to run","action":{"type":"tool_call","tool":"shell.run","args":{"command":"go test"}}}`,
			`{"rationale":"done","action":{"type":"answer","content":"done"}}`,
		},
	}
	reg := registry.New()
	reg.Register(registry.Tool{
		Name: "shell.run",
		Risk: registry.RiskCommand,
		Handler: func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
			return registry.ToolResult{Summary: "ok"}, nil
		},
	})
	// The new classifier allows a routine build like `go test` outright, so
	// pin a confirm rule to keep this test exercising the approval activity.
	// The pattern matches the executable, so `go` covers `go test`.
	cfg := config.Config{}
	cfg.Tools.Shell.Confirm.Commands = []string{"go *"}
	pol := policy.NewEngine(&cfg, nil)
	state := newTestState(t)
	runner := NewRunner(p, reg, pol, state, "test-model")
	runner.MaxToolIterations = 2

	const approvalWait = 5 * time.Second

	ctx, cancel := context.WithCancel(context.Background())
	// Cancelling on cleanup keeps a failed assertion from stranding the
	// runner goroutine.
	t.Cleanup(cancel)

	resCh := make(chan error, 1)
	go func() {
		resCh <- runner.Run(ctx, "hi")
	}()

	// Registration precedes publication of the activity, so wait for both:
	// polling only the pending slot would race the activity update. The
	// runner result is monitored too, so an early exit fails here instead of
	// hanging until the deadline.
	var (
		act session.Activity
		tc  *session.PendingToolCall
	)
	deadline := time.Now().Add(approvalWait)
	for {
		act = state.Activity()
		tc = state.PendingApproval()
		if act.Kind == session.ActivityApproval && tc != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %s waiting for the approval prompt: pending=%v activity=%q label=%q",
				approvalWait, tc != nil, act.Kind, act.Label)
		}
		select {
		case err := <-resCh:
			if err != nil {
				t.Fatalf("Run exited before publishing the approval activity: %v (activity=%q)", err, act.Kind)
			}
			t.Fatalf("Run exited before publishing the approval activity (activity=%q)", act.Kind)
		case <-time.After(time.Millisecond):
		}
	}

	if tc == nil {
		t.Fatalf("expected pending approval")
	}
	if act.Kind != session.ActivityApproval {
		t.Fatalf("activity during approval = %q, want %q", act.Kind, session.ActivityApproval)
	}

	tc.Respond(session.UserApprovalDecision{Approved: false})

	select {
	case err := <-resCh:
		if err != nil {
			t.Fatalf("Run returned error after denial: %v", err)
		}
	case <-time.After(approvalWait):
		t.Fatal("Run did not return after the approval decision")
	}

	act = state.Activity()
	if act.Kind != session.ActivityIdle {
		t.Fatalf("activity after approval = %q, want idle", act.Kind)
	}
}

func TestRunnerSetsPlanAfterPlanningPhase(t *testing.T) {
	p := &agenttest.ScriptedProvider{
		Responses: []string{
			"Refactor the layout\nAdd tests\nupdate docs",
			`{"rationale":"done","action":{"type":"answer","content":"done"}}`,
		},
	}
	reg := registry.New()
	pol := policy.NewEngine(&config.Config{}, nil)
	state := newTestState(t)
	runner := NewRunner(p, reg, pol, state, "test-model")
	runner.PlanFirst = true
	runner.MaxToolIterations = 2

	err := runner.Run(context.Background(), "build a feature")
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}

	plan := state.Plan()
	if len(plan) != 3 {
		t.Fatalf("Plan() length = %d, want 3: %v", len(plan), plan)
	}
	if plan[0] != "Refactor the layout" || plan[1] != "Add tests" || plan[2] != "update docs" {
		t.Fatalf("Plan() = %v", plan)
	}
}

func TestPlanningStepSkippedByDefault(t *testing.T) {
	p := &agenttest.ScriptedProvider{Responses: []string{
		`{"rationale":"done","action":{"type":"final","content":"edited"}}`,
	}}
	reg := registry.New()
	pol := policy.NewEngine(&config.Config{}, nil)
	state := newTestState(t)
	runner := NewRunner(p, reg, pol, state, "test-model")
	runner.SetForceClass(string(ClassEdit)) // non-question class used to force planning

	if err := runner.Run(context.Background(), "rename the function"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	// No separate planning round-trip: the single edit-class final with zero
	// tool calls is nudged once (grounding), then accepted-but-flagged
	// unverified. ScriptedProvider repeats the last response, so Calls = 2.
	if p.Calls != 2 {
		t.Fatalf("provider called %d times, want 2 (final + grounding nudge repeat)", p.Calls)
	}
	if len(state.Plan()) != 0 {
		t.Fatalf("plan was set without PlanFirst: %v", state.Plan())
	}
}

func TestPlanningStepRunsWhenPlanFirstEnabled(t *testing.T) {
	p := &agenttest.ScriptedProvider{Responses: []string{
		"1. Read the file\n2. Edit it",
		`{"rationale":"done","action":{"type":"final","content":"edited"}}`,
	}}
	reg := registry.New()
	pol := policy.NewEngine(&config.Config{}, nil)
	state := newTestState(t)
	runner := NewRunner(p, reg, pol, state, "test-model")
	runner.PlanFirst = true
	runner.SetForceClass(string(ClassEdit))

	if err := runner.Run(context.Background(), "rename the function"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	// plan + answer, then the zero-tool-call edit final is nudged once and
	// the repeated answer is accepted-but-flagged unverified.
	if p.Calls != 3 {
		t.Fatalf("provider called %d times, want 3 (plan + answer + nudge repeat)", p.Calls)
	}
	if len(state.Plan()) == 0 {
		t.Fatal("PlanFirst=true did not set a plan")
	}
}

func TestActionsReadOnlyViolationAdvancesIteration(t *testing.T) {
	reg := registry.New()
	reg.Register(registry.Tool{
		Name: "file.write_patch", Risk: registry.RiskWorkspaceWrite,
		Handler: func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
			return registry.ToolResult{Summary: "ran"}, nil
		},
	})
	p := &agenttest.ScriptedProvider{Responses: []string{
		`{"rationale":"bad","actions":[{"type":"tool_call","tool":"file.write_patch","args":{}}]}`,
		`{"rationale":"done","action":{"type":"final","content":"Done."}}`,
	}}
	pol := policy.NewEngine(&config.Config{}, nil)
	state := newTestState(t)
	r := NewRunner(p, reg, pol, state, "test-model")
	r.SetForceClass(string(ClassQuestion))
	r.MaxToolIterations = 5
	r.MaxRetries = 0

	var got *TurnMetrics
	r.MetricsObserver = func(m TurnMetrics) { got = &m }

	task, err := r.RunTask(context.Background(), "test goal")
	if err != nil {
		t.Fatalf("RunTask err = %v", err)
	}
	if task.Status != TaskStatusCompleted {
		t.Fatalf("task.Status = %q, want completed", task.Status)
	}
	if got == nil {
		t.Fatal("no TurnMetrics emitted")
	}
	// Without the F-SEC-11 fix, the violation branch does not increment
	// iteration, so Iterations would be 2 (initial parse + final answer).
	// With the fix, the violation branch increments iteration, making it 3.
	if got.Iterations < 3 {
		t.Fatalf("Iterations = %d, want at least 3 (read-only violation must advance iteration budget)", got.Iterations)
	}
	if got.ParseFailures != 1 {
		t.Fatalf("ParseFailures = %d, want 1 (read-only violation counts as parse failure)", got.ParseFailures)
	}
}

func TestRunRejectsNonReadOnlyActions(t *testing.T) {
	reg := registry.New()
	if err := reg.Register(registry.Tool{
		Name: "demo.write",
		Risk: registry.RiskCommand, // not read-only
		Handler: func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
			return registry.ToolResult{Summary: "written", Content: "ok"}, nil
		},
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}

	p := &agenttest.ScriptedProvider{Responses: []string{
		`{"rationale":"bad parallel","actions":[{"type":"tool_call","tool":"demo.write","args":{}}]}`,
		`{"rationale":"corrected","action":{"type":"final","content":"Done."}}`,
	}}
	state := newTestState(t)
	runner := NewRunner(p, reg, policy.NewEngine(&config.Config{}, nil), state, "test-model")

	if err := runner.Run(context.Background(), "Try parallel write"); err != nil {
		t.Fatalf("Run returned error: %v", err)
	}

	found := false
	for _, req := range p.Requests {
		for _, m := range req.Messages {
			if strings.Contains(m.Content, "read-only") {
				found = true
				break
			}
		}
	}
	if !found {
		t.Fatalf("missing correction message in provider requests: %#v", p.Requests)
	}
}

// TestModeRequestIsSerialGated verifies mode.request is in the serial deny
// list. It blocks on the single State.PendingApproval slot, so two calls in
// one actions[] batch would clobber each other and the first would hang
// until the turn was cancelled.
func TestModeRequestIsSerialGated(t *testing.T) {
	if !requiresSerialTool("mode.request") {
		t.Fatal("mode.request must be serial-gated: it blocks on the single PendingApproval slot")
	}
	for _, name := range []string{"question.ask", "skill.load"} {
		if !requiresSerialTool(name) {
			t.Fatalf("%s must remain serial-gated", name)
		}
	}
	if requiresSerialTool("file.read") {
		t.Fatal("file.read must not be serial-gated")
	}
}

// TestBatchSafeReadOnlyNamesExcludesSerialAndStatefulTools verifies the
// list advertised in the system prompt never names a tool that
// executeActions would serialise or that mutates session state a sibling
// call may be reading.
func TestBatchSafeReadOnlyNamesExcludesSerialAndStatefulTools(t *testing.T) {
	tools := []registry.Tool{
		{Name: "file.read", Risk: registry.RiskReadOnly},
		{Name: "repo.search", Risk: registry.RiskReadOnly},
		{Name: "question.ask", Risk: registry.RiskReadOnly},
		{Name: "mode.request", Risk: registry.RiskReadOnly},
		{Name: "skill.load", Risk: registry.RiskReadOnly},
		{Name: "tools.select", Risk: registry.RiskReadOnly},
		{Name: "shell.run", Risk: registry.RiskCommand},
	}
	got := batchSafeReadOnlyNames(tools)
	want := []string{"file.read", "repo.search"}
	if len(got) != len(want) {
		t.Fatalf("batchSafeReadOnlyNames = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("batchSafeReadOnlyNames = %v, want %v", got, want)
		}
	}
}

// TestAllReadOnlyEnumeratesEveryOffender verifies that one rejection names
// every non-read-only entry in the batch (not just the first) and lists the
// live read-only tool set so the model can correct the whole batch at once.
func TestAllReadOnlyEnumeratesEveryOffender(t *testing.T) {
	handler := func(context.Context, registry.ToolCall) (registry.ToolResult, error) {
		return registry.ToolResult{}, nil
	}
	reg := registry.New()
	for _, tool := range []registry.Tool{
		{Name: "file.read", Schema: json.RawMessage(`{"type":"object"}`), Risk: registry.RiskReadOnly, Handler: handler},
		{Name: "shell.run", Schema: json.RawMessage(`{"type":"object"}`), Risk: registry.RiskCommand, Handler: handler},
		{Name: "file.write", Schema: json.RawMessage(`{"type":"object"}`), Risk: registry.RiskWorkspaceWrite, Handler: handler},
	} {
		if err := reg.Register(tool); err != nil {
			t.Fatalf("Register(%q): %v", tool.Name, err)
		}
	}

	r := NewRunner(nil, reg, nil, newTestState(t), "test-model")
	err := r.allReadOnly([]ModelAction{
		{Type: ActionToolCall, Tool: "file.read", Args: json.RawMessage(`{}`)},
		{Type: ActionToolCall, Tool: "shell.run", Args: json.RawMessage(`{}`)},
		{Type: ActionToolCall, Tool: "file.write", Args: json.RawMessage(`{}`)},
	})
	if err == nil {
		t.Fatal("expected allReadOnly to reject shell.run and file.write")
	}
	msg := err.Error()
	// Assert on the rejected: segment specifically. file.read also appears
	// in the appended allowed-list, so a bare Contains(msg, "file.read")
	// would pass even if file.read had been wrongly rejected.
	const rejectedPrefix = "rejected: "
	i := strings.Index(msg, rejectedPrefix)
	if i < 0 {
		t.Fatalf("error %q must contain a %q segment", msg, rejectedPrefix)
	}
	rejected := msg[i+len(rejectedPrefix):]
	if end := strings.Index(rejected, ". Read-only tools:"); end >= 0 {
		rejected = rejected[:end]
	}
	for _, want := range []string{"shell.run", "file.write"} {
		if !strings.Contains(rejected, want) {
			t.Fatalf("rejected segment %q must name %q", rejected, want)
		}
	}
	if strings.Contains(rejected, "file.read") {
		t.Fatalf("rejected segment %q must not name the read-only tool file.read", rejected)
	}
	if !strings.Contains(msg, "Read-only tools:") || !strings.Contains(msg, "file.read") {
		t.Fatalf("error %q must list the read-only tool set", msg)
	}
}

func TestRunnerSetsAndClearsActiveToolCall(t *testing.T) {
	state := newTestState(t)
	reg := registry.New()
	reg.Register(registry.Tool{
		Name: "file.read",
		Risk: registry.RiskReadOnly,
		Handler: func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
			atc, ok := state.ActiveToolCall()
			if !ok {
				t.Error("ActiveToolCall not set during tool handler execution")
			}
			if atc.Name != "file.read" {
				t.Errorf("ActiveToolCall.Name = %q, want file.read", atc.Name)
			}
			return registry.ToolResult{Summary: "read ok", Content: "file contents"}, nil
		},
	})

	p := &agenttest.ScriptedProvider{
		Responses: []string{
			`{"rationale":"need file","action":{"type":"tool_call","tool":"file.read","args":{"path":"/repo/main.go"}}}`,
			`{"rationale":"done","action":{"type":"answer","content":"done"}}`,
		},
	}
	runner := NewRunner(p, reg, policy.NewEngine(&config.Config{}, nil), state, "test-model")

	if err := runner.Run(context.Background(), "read the file"); err != nil {
		t.Fatalf("Run failed: %v", err)
	}

	_, ok := state.ActiveToolCall()
	if ok {
		t.Error("ActiveToolCall still set after Run completed, want cleared")
	}
}

func TestRunnerMarksFinalAnswer(t *testing.T) {
	state := newTestState(t)
	p := &agenttest.ScriptedProvider{
		Responses: []string{
			`{"rationale":"simple","action":{"type":"answer","content":"here is the answer"}}`,
		},
	}
	runner := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")

	if err := runner.Run(context.Background(), "what is 2+2?"); err != nil {
		t.Fatalf("Run failed: %v", err)
	}

	msgs := state.Messages()
	var answer session.Message
	found := false
	for _, m := range msgs {
		if m.Role == session.RoleAssistant && m.Content == "here is the answer" {
			answer = m
			found = true
		}
	}
	if !found {
		t.Fatal("final answer message not found in state")
	}
	if !answer.Final {
		t.Fatal("answer message Final = false, want true")
	}
}

// TestRunInstallsThenLoadsSkillViaToolCalls was removed with the
// skill.install tool in the context-diet Tier 2a cut: installation is now a
// user-initiated action (skill.install no longer exists as a tool), so there
// is no install-then-load agent flow left to cover. The install/hot-insert
// mechanics themselves are still covered by install_test.go.

func TestRunLoadsSkillViaToolCall(t *testing.T) {
	idx := skills.NewIndex()
	idx.Set("debug", skills.Skill{
		Name:        "debug",
		Description: "Debugging workflow",
		Body:        "# Debug\n\nSteps: reproduce, isolate, fix, verify.\n",
	})

	reg := registry.New()
	state := newTestState(t)
	// The skill load gate would block this test's unattended skill.load on
	// the pending prompt (default threshold 131072, unknown window); this
	// test covers loading mechanics, not gating — disable the gate.
	state.Config.Skills.LoadGateThresholdTokens = 0

	pol := policy.NewEngine(&config.Config{}, nil)
	skills.RegisterTool(reg, idx, state, skills.SkillsToolOptions{HomeDir: t.TempDir(), WorkingDir: t.TempDir()})

	p := &agenttest.ScriptedProvider{Responses: []string{
		`{"rationale":"need debugging workflow","action":{"type":"tool_call","tool":"skill.load","args":{"name":"debug"}}}`,
		`{"rationale":"done","action":{"type":"final","content":"Debug skill loaded and used."}}`,
	}}
	runner := NewRunner(p, reg, pol, state, "test-model")
	runner.SkillIndex = idx

	if err := runner.Run(context.Background(), "Debug this"); err != nil {
		t.Fatalf("Run returned error: %v", err)
	}

	if !state.HasActiveSkill("debug") {
		t.Fatal("HasActiveSkill(debug) = false, want true")
	}

	msgs := state.Messages()
	foundBody := false
	for _, m := range msgs {
		if strings.Contains(m.Content, "# Debug\n\nSteps: reproduce, isolate, fix, verify.\n") {
			foundBody = true
			break
		}
	}
	if !foundBody {
		t.Fatalf("skill body not found in messages: %#v", msgs)
	}

	var systemPromptMsgs []string
	for _, req := range p.Requests {
		for _, msg := range req.Messages {
			if msg.Role == schema.RoleSystem {
				systemPromptMsgs = append(systemPromptMsgs, msg.Content)
			}
		}
	}
	if len(systemPromptMsgs) < 2 {
		t.Fatalf("expected at least 2 provider requests with system messages, got %d", len(systemPromptMsgs))
	}
	if !strings.Contains(systemPromptMsgs[0], "`debug`") {
		t.Fatal("first system prompt should list debug skill")
	}
	if !strings.Contains(systemPromptMsgs[0], "Debugging workflow") {
		t.Fatal("first system prompt should include skill description")
	}
	if !strings.Contains(systemPromptMsgs[1], "ACTIVE") {
		t.Fatal("second system prompt should mark the debug skill active")
	}
}

// The system prompt marks a loaded skill "ACTIVE — body already in
// context", so the body must actually be on the wire. The session-state
// copy is transcript-only and history replay drops system messages, so
// without appendSkillBodies the model was told to follow a loaded skill it
// had never been shown.
func TestRunSendsSkillBodyToProviderAfterLoad(t *testing.T) {
	const body = "# Debug\n\nSteps: reproduce, isolate, fix, verify.\n"

	idx := skills.NewIndex()
	idx.Set("debug", skills.Skill{
		Name:        "debug",
		Description: "Debugging workflow",
		Body:        body,
	})

	reg := registry.New()
	state := newTestState(t)
	// The skill load gate would block this test's unattended skill.load on
	// the pending prompt (default threshold 131072, unknown window); this
	// test covers loading mechanics, not gating — disable the gate.
	state.Config.Skills.LoadGateThresholdTokens = 0
	pol := policy.NewEngine(&config.Config{}, nil)
	skills.RegisterTool(reg, idx, state, skills.SkillsToolOptions{HomeDir: t.TempDir(), WorkingDir: t.TempDir()})

	p := &agenttest.ScriptedProvider{Responses: []string{
		`{"rationale":"need debugging workflow","action":{"type":"tool_call","tool":"skill.load","args":{"name":"debug"}}}`,
		`{"rationale":"done","action":{"type":"final","content":"Debug skill loaded and used."}}`,
	}}
	runner := NewRunner(p, reg, pol, state, "test-model")
	runner.SkillIndex = idx

	if err := runner.Run(context.Background(), "Debug this"); err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if len(p.Requests) < 2 {
		t.Fatalf("expected at least 2 provider requests, got %d", len(p.Requests))
	}

	countBodies := func(req schema.ChatRequest) int {
		n := 0
		for _, msg := range req.Messages {
			if strings.Contains(msg.Content, body) {
				n++
			}
		}
		return n
	}

	if n := countBodies(p.Requests[0]); n != 0 {
		t.Fatalf("skill body on the wire before skill.load: %d occurrences", n)
	}
	if n := countBodies(p.Requests[1]); n != 1 {
		t.Fatalf("skill body occurrences on the request after load = %d, want 1", n)
	}
}

func TestRunnerUsesConfiguredRoleInSystemPrompt(t *testing.T) {
	p := &agenttest.ScriptedProvider{Responses: []string{
		`{"rationale": "done", "action": {"type": "final", "content": "review complete"}}`,
	}}
	state := newTestState(t)
	runner := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	runner.Role = RoleReviewer
	runner.SetForceClass("question")

	if err := runner.Run(context.Background(), "review the diff"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(p.Requests) == 0 {
		t.Fatal("provider was never called")
	}
	system := p.Requests[0].Messages[0].Content
	if !strings.Contains(system, "You are a reviewer") {
		t.Fatalf("system prompt did not use reviewer role:\n%s", system)
	}
}

func TestMaxTurnContextTokensUsesSmallerOfConfiguredAndDerived(t *testing.T) {
	// D1: r.MaxTurnContextTokens is now a hard ceiling, no longer mutated
	// per-call. The derived value flows through effectiveTurnThreshold.
	state := newTestState(t)
	r := NewRunner(nil, nil, nil, state, "test-model")
	r.MaxTurnContextTokens = 100_000 // generous user config
	r.RouteResolver = &staticResolver{route: routing.Route{
		Preset: routing.ModelSpec{Model: "tiny", ContextWindow: 32_000, MaxOutputTokens: 4096},
	}}

	_, _, route := r.resolveRoute(context.Background(), &Task{Class: ClassQuestion})
	got, _, _ := r.effectiveTurnThreshold(route.Window, route.MaxOutput, r.MaxTurnContextTokens)
	// 0.85 * 32000 - 4096 = 23104; the configured ceiling (100000) wins
	// because configured > 0 is a hard ceiling that never exceeds user config.
	if got != 100_000 {
		t.Fatalf("effectiveTurnThreshold = %d, want 100000 (configured ceiling)", got)
	}
}

func TestMaxTurnContextTokensUsesConfiguredWhenLarger(t *testing.T) {
	state := newTestState(t)
	r := NewRunner(nil, nil, nil, state, "test-model")
	r.MaxTurnContextTokens = 100_000
	r.RouteResolver = &staticResolver{route: routing.Route{
		Preset: routing.ModelSpec{Model: "huge", ContextWindow: 200_000, MaxOutputTokens: 8192},
	}}

	_, _, route := r.resolveRoute(context.Background(), &Task{Class: ClassQuestion})
	got, _, _ := r.effectiveTurnThreshold(route.Window, route.MaxOutput, r.MaxTurnContextTokens)
	// 0.85 * 200000 - 8192 = 161808; ceiling keeps the user's 100000.
	if got != 100_000 {
		t.Fatalf("effectiveTurnThreshold = %d, want 100000 (configured ceiling)", got)
	}
}

// TestThinkingNotLoggedWhenProviderStreamsNoReasoning pins that a model
// exposing no reasoning leaves no KindThinking transcript item. The turn
// spinner is driven by State.Activity, not the thinking log.
func TestThinkingNotLoggedWhenProviderStreamsNoReasoning(t *testing.T) {
	p := &agenttest.ScriptedProvider{
		Responses: []string{
			`{"rationale":"r","action":{"type":"tool_call","tool":"file.read","args":{"path":"test.txt"}}}`,
		},
		ToolCalls: [][]schema.ToolCall{
			{{ID: "call1", Name: "file.read", Args: json.RawMessage(`{"path":"test.txt"}`)}},
		},
	}
	reg := registry.New()
	pol := policy.NewEngine(&config.Config{}, nil)
	state := newTestState(t)
	runner := NewRunner(p, reg, pol, state, "test-model")
	runner.NativeTools = true

	if err := runner.Run(context.Background(), "do the thing"); err != nil {
		t.Fatalf("Run returned error: %v", err)
	}

	for _, item := range state.Transcript() {
		if item.Kind == session.KindThinking {
			t.Fatalf("unexpected KindThinking transcript item with empty reasoning: %+v", item.Thinking)
		}
	}
}

func TestChangedFilesForToolFileWrite(t *testing.T) {
	got := changedFilesForTool("file.write", map[string]interface{}{"path": "a.go", "content": "x"})
	if !reflect.DeepEqual(got, []string{"a.go"}) {
		t.Fatalf("file.write changed files = %#v, want [a.go]", got)
	}
	// Missing/empty path -> nil.
	if got := changedFilesForTool("file.write", map[string]interface{}{}); got != nil {
		t.Fatalf("file.write with no path = %#v, want nil", got)
	}
	// Other tools unchanged.
	if got := changedFilesForTool("file.read", map[string]interface{}{"path": "a.go"}); got != nil {
		t.Fatalf("file.read changed files = %#v, want nil", got)
	}
}

func TestReferencedPathsForTool(t *testing.T) {
	if got := referencedPathsForTool("file.read", map[string]interface{}{"path": "a.go"}); len(got) != 1 || got[0] != "a.go" {
		t.Fatalf("file.read = %v, want [a.go]", got)
	}
	if got := referencedPathsForTool("file.read", map[string]interface{}{}); got != nil {
		t.Fatalf("file.read no path = %v, want nil", got)
	}
	if got := referencedPathsForTool("file.write", map[string]interface{}{"path": "c.go", "content": "x"}); len(got) != 1 || got[0] != "c.go" {
		t.Fatalf("file.write = %v, want [c.go] (delegates to changedFilesForTool)", got)
	}
	if got := referencedPathsForTool("shell.run", map[string]interface{}{"command": "ls"}); got != nil {
		t.Fatalf("shell.run = %v, want nil", got)
	}
}

func TestThinkingGatedOnProviderCapability(t *testing.T) {
	// A preset thinking value must be sent only when the provider reports a
	// reasoning capability; otherwise it is dropped before the wire request.
	p := &agenttest.ScriptedProvider{
		Responses: []string{`{"rationale":"r","action":{"type":"answer","content":"done"}}`},
		ProviderCaps: schema.ProviderCapabilities{
			Reasoning: true,
		},
	}
	reg := registry.New()
	pol := policy.NewEngine(&config.Config{}, nil)
	state := newTestState(t)
	runner := NewRunner(p, reg, pol, state, "test-model")
	runner.RouteResolver = &staticResolver{route: routing.Route{
		Preset: routing.ModelSpec{Model: "reasoning", Thinking: "high"},
	}}

	if err := runner.Run(context.Background(), "do the thing"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(p.Requests) == 0 {
		t.Fatal("provider was never called")
	}
	if p.Requests[0].Thinking != "high" {
		t.Fatalf("request Thinking = %q, want high (provider reports reasoning)", p.Requests[0].Thinking)
	}

	// Same preset, but the provider reports no reasoning capability: the
	// thinking value must be dropped.
	p2 := &agenttest.ScriptedProvider{
		Responses:    []string{`{"rationale":"r","action":{"type":"answer","content":"done"}}`},
		ProviderCaps: schema.ProviderCapabilities{},
	}
	runner2 := NewRunner(p2, reg, pol, newTestState(t), "test-model")
	runner2.RouteResolver = &staticResolver{route: routing.Route{
		Preset: routing.ModelSpec{Model: "plain", Thinking: "high"},
	}}
	if err := runner2.Run(context.Background(), "do the thing"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(p2.Requests) == 0 {
		t.Fatal("provider was never called")
	}
	if p2.Requests[0].Thinking != "" {
		t.Fatalf("request Thinking = %q, want empty (provider lacks reasoning capability)", p2.Requests[0].Thinking)
	}
}

// TestChatOnceLogsDroppedThinkingEffort pins the observability contract for
// the capability gate: when a preset effort is dropped because the provider
// reports no reasoning support, the session log must say so. This is the
// "silent failure" audit trail — a misconfigured preset on a non-reasoning
// backend must be diagnosable from the log file alone.
func TestChatOnceLogsDroppedThinkingEffort(t *testing.T) {
	var logBuf bytes.Buffer
	p := &agenttest.ScriptedProvider{
		Responses:    []string{`{"rationale":"r","action":{"type":"answer","content":"done"}}`},
		ProviderCaps: schema.ProviderCapabilities{},
	}
	reg := registry.New()
	pol := policy.NewEngine(&config.Config{}, nil)
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))
	state := session.New(config.Default(), t.TempDir(), time.Unix(100, 0), session.Persistence{Logger: logger})
	runner := NewRunner(p, reg, pol, state, "test-model")
	runner.RouteResolver = &staticResolver{route: routing.Route{
		Preset: routing.ModelSpec{Model: "plain", Thinking: "high"},
	}}

	if err := runner.Run(context.Background(), "do the thing"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	logs := logBuf.String()
	if !strings.Contains(logs, "thinking effort dropped") {
		t.Fatalf("expected a 'thinking effort dropped' log line, got:\n%s", logs)
	}
	if !strings.Contains(logs, "effort=high") || !strings.Contains(logs, "provider=scripted") {
		t.Fatalf("drop log must name the effort and provider, got:\n%s", logs)
	}

	// No drop when the provider supports reasoning: no log line.
	logBuf.Reset()
	p2 := &agenttest.ScriptedProvider{
		Responses: []string{`{"rationale":"r","action":{"type":"answer","content":"done"}}`},
		ProviderCaps: schema.ProviderCapabilities{
			Reasoning: true,
		},
	}
	runner2 := NewRunner(p2, reg, pol, newTestState(t), "test-model")
	runner2.RouteResolver = &staticResolver{route: routing.Route{
		Preset: routing.ModelSpec{Model: "reasoning", Thinking: "high"},
	}}
	if err := runner2.Run(context.Background(), "do the thing"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if strings.Contains(logBuf.String(), "thinking effort dropped") {
		t.Fatalf("supported effort must not be logged as dropped:\n%s", logBuf.String())
	}
}

func TestChatOnceSendsPresetTemperature(t *testing.T) {
	temp := 0.2
	p := &agenttest.ScriptedProvider{
		Responses: []string{`{"rationale":"r","action":{"type":"answer","content":"done"}}`},
	}
	reg := registry.New()
	pol := policy.NewEngine(&config.Config{}, nil)
	runner := NewRunner(p, reg, pol, newTestState(t), "test-model")
	runner.RouteResolver = &staticResolver{route: routing.Route{
		Preset: routing.ModelSpec{Model: "m", Temperature: &temp},
	}}

	if err := runner.Run(context.Background(), "do the thing"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(p.Requests) == 0 {
		t.Fatal("provider was never called")
	}
	if p.Requests[0].Temperature == nil || *p.Requests[0].Temperature != 0.2 {
		t.Fatalf("request Temperature = %v, want 0.2", p.Requests[0].Temperature)
	}

	// Unset preset temperature sends nothing — the provider default applies.
	p2 := &agenttest.ScriptedProvider{
		Responses: []string{`{"rationale":"r","action":{"type":"answer","content":"done"}}`},
	}
	runner2 := NewRunner(p2, reg, pol, newTestState(t), "test-model")
	runner2.RouteResolver = &staticResolver{route: routing.Route{
		Preset: routing.ModelSpec{Model: "m"},
	}}
	if err := runner2.Run(context.Background(), "do the thing"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(p2.Requests) == 0 {
		t.Fatal("provider was never called")
	}
	if p2.Requests[0].Temperature != nil {
		t.Fatalf("request Temperature = %v, want nil", *p2.Requests[0].Temperature)
	}
}

func TestChatOnceSendsRunnerSamplingOverrides(t *testing.T) {
	presetTemp := 0.2
	overrideTemp := 0.9
	p := &agenttest.ScriptedProvider{
		Responses: []string{`{"rationale":"r","action":{"type":"answer","content":"done"}}`},
		ProviderCaps: schema.ProviderCapabilities{
			Reasoning: true,
		},
	}
	reg := registry.New()
	pol := policy.NewEngine(&config.Config{}, nil)
	runner := NewRunner(p, reg, pol, newTestState(t), "test-model")
	runner.RouteResolver = &staticResolver{route: routing.Route{
		Preset: routing.ModelSpec{Model: "m", Temperature: &presetTemp, Thinking: "high"},
	}}
	runner.TemperatureOverride = &overrideTemp
	runner.ThinkingOverride = "low"

	if err := runner.Run(context.Background(), "do the thing"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(p.Requests) == 0 {
		t.Fatal("provider was never called")
	}
	if p.Requests[0].Temperature == nil || *p.Requests[0].Temperature != 0.9 {
		t.Fatalf("request Temperature = %v, want override 0.9", p.Requests[0].Temperature)
	}
	if p.Requests[0].Thinking != "low" {
		t.Fatalf("request Thinking = %q, want override low", p.Requests[0].Thinking)
	}

	// nil/"" overrides leave the route preset's values in place.
	p2 := &agenttest.ScriptedProvider{
		Responses: []string{`{"rationale":"r","action":{"type":"answer","content":"done"}}`},
		ProviderCaps: schema.ProviderCapabilities{
			Reasoning: true,
		},
	}
	runner2 := NewRunner(p2, reg, pol, newTestState(t), "test-model")
	runner2.RouteResolver = &staticResolver{route: routing.Route{
		Preset: routing.ModelSpec{Model: "m", Temperature: &presetTemp, Thinking: "high"},
	}}
	if err := runner2.Run(context.Background(), "do the thing"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(p2.Requests) == 0 {
		t.Fatal("provider was never called")
	}
	if p2.Requests[0].Temperature == nil || *p2.Requests[0].Temperature != 0.2 {
		t.Fatalf("request Temperature = %v, want preset 0.2", p2.Requests[0].Temperature)
	}
	if p2.Requests[0].Thinking != "high" {
		t.Fatalf("request Thinking = %q, want preset high", p2.Requests[0].Thinking)
	}
}

func TestLengthTruncatedJSONActionIsRefusedNotExecuted(t *testing.T) {
	executed := false
	p := &agenttest.ScriptedProvider{
		Responses: []string{
			`{"rationale":"r","action":{"type":"tool_call","tool":"risky.tool","args":{}}}`,
			`{"rationale":"r","action":{"type":"answer","content":"done"}}`,
		},
		FinishReasons: []string{"length", "stop"},
	}
	reg := registry.New()
	reg.Register(registry.Tool{
		Name: "risky.tool", Description: "must not run", Risk: registry.RiskReadOnly,
		Handler: func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
			executed = true
			return registry.ToolResult{Summary: "ran"}, nil
		},
	})
	pol := policy.NewEngine(&config.Config{}, nil)
	state := newTestState(t)
	runner := NewRunner(p, reg, pol, state, "test-model")

	if err := runner.Run(context.Background(), "do the thing"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if executed {
		t.Fatal("tool call from a length-truncated response was executed")
	}
	found := false
	for _, m := range p.Requests[1].Messages {
		if m.Role == schema.RoleUser && strings.Contains(m.Content, "truncated") {
			found = true
		}
	}
	if !found {
		t.Fatal("no corrective user message for the truncated action")
	}
}

// A truncated batch is refused whole: allReadOnly already restricts batches
// to read-only tools, but truncated file.read args are still wrong data.
func TestLengthTruncatedBatchIsRefusedWhole(t *testing.T) {
	p := &agenttest.ScriptedProvider{
		Responses: []string{
			`{"rationale":"r","actions":[{"type":"tool_call","tool":"file.read","args":{"path":"a.txt"}},{"type":"tool_call","tool":"file.read","args":{"path":"b.txt"}}]}`,
			`{"rationale":"r","action":{"type":"answer","content":"done"}}`,
		},
		FinishReasons: []string{"length", "stop"},
	}
	reg := registry.New()
	pol := policy.NewEngine(&config.Config{}, nil)
	state := newTestState(t)
	runner := NewRunner(p, reg, pol, state, "test-model")

	if err := runner.Run(context.Background(), "read two files"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if events := state.AuditLog(); len(events) != 0 {
		t.Fatalf("got %d audit events, want 0 — the whole batch must be refused", len(events))
	}
	found := false
	for _, m := range p.Requests[1].Messages {
		if m.Role == schema.RoleUser && strings.Contains(m.Content, "truncated") && strings.Contains(m.Content, "file.read") {
			found = true
		}
	}
	if !found {
		t.Fatal("no corrective user message naming the refused batch")
	}
}

func TestRunTaskReturnsCompletedTaskWithSummary(t *testing.T) {
	p := &agenttest.ScriptedProvider{Responses: []string{
		`{"rationale": "done", "action": {"type": "final", "content": "all findings recorded"}}`,
	}}
	state := newTestState(t)
	runner := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	runner.SetForceClass("question")

	task, err := runner.RunTask(context.Background(), "scout the repo")
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if task.Status != TaskStatusCompleted {
		t.Fatalf("task.Status = %q, want %q", task.Status, TaskStatusCompleted)
	}
	if task.Summary != "all findings recorded" {
		t.Fatalf("task.Summary = %q, want final content", task.Summary)
	}
}

// A file read in one turn must not be re-executed when the next turn
// asks for the same thing: the cached content goes back on the wire
// instead. The cache was cleared at the top of every RunTask, so the
// agent paid a tool call to re-read what it had already read.
func TestToolCacheSurvivesAcrossTurns(t *testing.T) {
	calls := 0
	reg := registry.New()
	if err := reg.Register(registry.Tool{
		Name: "demo.read", Description: "reads", Risk: registry.RiskReadOnly, Cacheable: true,
		Handler: func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
			calls++
			return registry.ToolResult{Summary: "read ok", Content: "demo content"}, nil
		},
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}

	p := &agenttest.ScriptedProvider{Responses: []string{
		`{"rationale":"read","action":{"type":"tool_call","tool":"demo.read","args":{"key":"v"}}}`,
		`{"rationale":"done","action":{"type":"final","content":"turn one"}}`,
		`{"rationale":"read again","action":{"type":"tool_call","tool":"demo.read","args":{"key":"v"}}}`,
		`{"rationale":"done","action":{"type":"final","content":"turn two"}}`,
	}}
	state := newTestState(t)
	runner := NewRunner(p, reg, policy.NewEngine(&config.Config{}, nil), state, "test-model")

	if err := runner.Run(context.Background(), "read it"); err != nil {
		t.Fatalf("turn one: %v", err)
	}
	if err := runner.Run(context.Background(), "read it again"); err != nil {
		t.Fatalf("turn two: %v", err)
	}

	if calls != 1 {
		t.Fatalf("tool handler ran %d times, want 1 (second turn must hit the cache)", calls)
	}

	last := p.Requests[len(p.Requests)-1]
	found := false
	for _, m := range last.Messages {
		if strings.Contains(m.Content, "demo content") && strings.Contains(m.Content, "(cached)") {
			found = true
		}
	}
	if !found {
		t.Fatal("cached content did not reach the wire on the second turn")
	}
}

// A write between two identical reads must invalidate: serving the
// pre-write content as current is a correctness bug.
func TestWriteInvalidatesToolCache(t *testing.T) {
	reads := 0
	reg := registry.New()
	if err := reg.Register(registry.Tool{
		Name: "demo.read", Description: "reads", Risk: registry.RiskReadOnly, Cacheable: true,
		Handler: func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
			reads++
			return registry.ToolResult{Summary: "read ok", Content: "demo content"}, nil
		},
	}); err != nil {
		t.Fatalf("Register read: %v", err)
	}
	if err := reg.Register(registry.Tool{
		Name: "demo.write", Description: "writes", Risk: registry.RiskWorkspaceWrite,
		Handler: func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
			return registry.ToolResult{Summary: "wrote"}, nil
		},
	}); err != nil {
		t.Fatalf("Register write: %v", err)
	}

	p := &agenttest.ScriptedProvider{Responses: []string{
		`{"rationale":"read","action":{"type":"tool_call","tool":"demo.read","args":{"key":"v"}}}`,
		`{"rationale":"write","action":{"type":"tool_call","tool":"demo.write","args":{}}}`,
		`{"rationale":"read again","action":{"type":"tool_call","tool":"demo.read","args":{"key":"v"}}}`,
		`{"rationale":"done","action":{"type":"final","content":"done"}}`,
	}}
	state := newTestState(t)
	auto := true
	if _, err := state.ApplyInteraction(interaction.Patch{Auto: &auto}); err != nil {
		t.Fatalf("seed Auto: %v", err)
	}
	pol := policy.NewEngine(&config.Config{}, nil)
	runner := NewRunner(p, reg, pol, state, "test-model")

	if err := runner.Run(context.Background(), "read, write, read"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if reads != 2 {
		t.Fatalf("read handler ran %d times, want 2 (the write must invalidate the cache)", reads)
	}
}

// TestNativeToolCallEmptyIDGetsSyntheticID pins the ID repair for providers that
// omit tool_call ids. Without it the runner keys the tool results by "", and the
// provider rejects the next request because its assistant tool_calls and tool
// messages no longer pair.
func TestNativeToolCallEmptyIDGetsSyntheticID(t *testing.T) {
	state := newTestState(t)
	reg := registry.New()
	if err := reg.Register(registry.Tool{
		Name: "noop", Risk: registry.RiskReadOnly,
		Handler: func(context.Context, registry.ToolCall) (registry.ToolResult, error) {
			return registry.ToolResult{Summary: "ran", Content: "ok"}, nil
		},
	}); err != nil {
		t.Fatalf("register noop: %v", err)
	}
	p := &agenttest.ScriptedProvider{
		Responses: []string{"working", "Done."},
		ToolCalls: [][]schema.ToolCall{
			{{ID: "", Name: "noop", Args: json.RawMessage(`{}`)}},
			nil,
		},
	}
	r := NewRunner(p, reg, policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.NativeTools = true
	r.MaxToolIterations = 5
	r.SetForceClass(string(ClassQuestion))

	if _, err := r.RunTask(context.Background(), "use the tool"); err != nil {
		t.Fatalf("RunTask err = %v", err)
	}
	// The second request carries both the assistant tool_call and its result.
	if len(p.Requests) < 2 {
		t.Fatalf("provider calls = %d, want the tool round trip", len(p.Requests))
	}
	msgs := p.Requests[1].Messages
	callID := ""
	for _, m := range msgs {
		for _, tc := range m.ToolCalls {
			if tc.Name != "noop" {
				continue
			}
			if strings.TrimSpace(tc.ID) == "" {
				t.Fatal("a native tool call reached the wire with an empty ID")
			}
			callID = tc.ID
		}
	}
	if callID == "" {
		t.Fatal("no noop tool call found on the replayed wire")
	}
	paired := false
	for _, m := range msgs {
		if m.Role == schema.RoleTool && m.ToolCallID == callID {
			paired = true
		}
	}
	if !paired {
		t.Fatalf("no tool result paired with the synthetic call ID %q", callID)
	}
}
