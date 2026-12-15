package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/db"
	"marshal/internal/llm/pricing"
	"marshal/internal/llm/schema"
	"marshal/internal/subagentwork"
	"marshal/internal/tools/registry"
	"marshal/internal/worktree"
)

// TestSubagentDepthLimit verifies that a session whose own nesting depth
// has already hit the cap is rejected by the depth guard before any child
// runner is constructed. We construct a depth-2 session directly (the
// factory never gets a chance to "build" it into a parent).
func TestSubagentDepthLimit(t *testing.T) {
	called := false
	factory := func(_ SubagentRequest) (*Runner, *session.State, error) {
		called = true
		return &Runner{}, nil, nil
	}
	state := session.New(config.Config{}, t.TempDir(), time.Now(), session.Persistence{}, session.WithDepth(2))

	tool := NewSubagentTool(factory, nil, registry.New(), state)
	if tool.Name != "agent.run" {
		t.Fatalf("Name = %q, want %q", tool.Name, "agent.run")
	}
	// The schema must expose temperature and thinking so the model can
	// use per-subagent overrides. Without them in the schema (and with
	// additionalProperties:false), the model cannot send these fields.
	var parsed map[string]any
	if err := json.Unmarshal(tool.Schema, &parsed); err != nil {
		t.Fatalf("schema is not valid JSON: %v", err)
	}
	props, ok := parsed["properties"].(map[string]any)
	if !ok {
		t.Fatal("schema missing properties object")
	}
	for _, field := range []string{"temperature", "thinking", "system"} {
		if _, ok := props[field]; !ok {
			t.Fatalf("schema must expose %q property, got properties: %v", field, props)
		}
	}

	_, err := tool.Handler(t.Context(), registry.ToolCall{Args: []byte(`{"prompt":"x","description":"y"}`)})
	if err == nil {
		t.Fatal("expected depth-limit error, got nil")
	}
	if !errors.Is(err, session.ErrSubagentDepthLimit) {
		t.Fatalf("error = %v, want session.ErrSubagentDepthLimit", err)
	}
	if called {
		t.Fatal("factory must not be invoked when depth guard rejects")
	}
}

// TestAgentRunSystemFlagWithoutParent pins the upward-only rule: a child can
// never be granted system access the parent does not already have. The
// handler rejects before admission, so the refusal costs no concurrency slot
// and spawns no child.
func TestAgentRunSystemFlagWithoutParent(t *testing.T) {
	state := session.New(config.Config{}, t.TempDir(), time.Now(), session.Persistence{})
	if state.SystemAccess() {
		t.Fatal("precondition: parent must not have system access")
	}
	factoryCalls := 0
	factory := func(_ SubagentRequest) (*Runner, *session.State, error) {
		factoryCalls++
		return &Runner{}, state, nil
	}
	tool := NewSubagentTool(factory, nil, registry.New(), state)
	_, err := tool.Handler(t.Context(), registry.ToolCall{Args: []byte(`{"prompt":"x","description":"y","system":true}`)})
	if err == nil {
		t.Fatal("expected a tool error when the parent lacks system access")
	}
	if !strings.Contains(err.Error(), "system access requested but this session does not have it") {
		t.Fatalf("error = %v, want the system-access refusal", err)
	}
	if factoryCalls != 0 {
		t.Fatalf("factory invocations = %d, want 0 (no child may be spawned)", factoryCalls)
	}
	if got := state.SubagentConcurrency(); got != 0 {
		t.Fatalf("concurrency = %d, want 0 (the refusal must not take a slot)", got)
	}
}

// TestAgentRunSystemFlagPropagatesToFactory pins the agent-side half of the
// contract: when the parent has system access and the call asks for it, the
// flag reaches the factory in the SubagentRequest. The factory (app.go) is
// what ANDs it with the parent's own flag at child construction.
func TestAgentRunSystemFlagPropagatesToFactory(t *testing.T) {
	state := session.New(config.Config{}, t.TempDir(), time.Now(), session.Persistence{})
	state.SetSystemAccess(true)
	var got SubagentRequest
	factory := func(req SubagentRequest) (*Runner, *session.State, error) {
		got = req
		return &Runner{}, state, nil
	}
	tool := NewSubagentTool(factory, nil, registry.New(), state,
		WithSubagentExec(func(context.Context, *Runner, string) (string, string, error) {
			return "done", "", nil
		}),
	)
	runAsyncSubagent(t, tool, state, `{"prompt":"x","description":"y","system":true}`)
	if !got.System {
		t.Fatal("SubagentRequest.System = false, want true")
	}
}

// TestSubagentConcurrencyLimit exercises the concurrency guard end-to-end:
// a parent at depth=0 admits two in-flight subagents under a configured cap
// of 2, then rejects a third with ErrSubagentConcurrencyLimit (not
// ErrSubagentDepthLimit). We spawn the first two via direct
// EnterSubagent/ExitSubagent calls in goroutines blocked on a release
// channel, then attempt a third admission via the normal agent.run handler.
func TestSubagentConcurrencyLimit(t *testing.T) {
	state := session.New(config.Config{}, t.TempDir(), time.Now(), session.Persistence{}, session.WithSubagentMaxConcurrency(2))
	if got := state.SubagentDepth(); got != 0 {
		t.Fatalf("initial depth = %d, want 0", got)
	}

	release := make(chan struct{})
	entered := make(chan struct{}, 2)

	var wg sync.WaitGroup
	wg.Add(2)
	for range 2 {
		go func() {
			defer wg.Done()
			if err := state.EnterSubagent(); err != nil {
				t.Errorf("first/second EnterSubagent returned %v, want nil", err)
				return
			}
			defer state.ExitSubagent()
			entered <- struct{}{}
			<-release
		}()
	}

	<-entered
	<-entered
	if got := state.SubagentConcurrency(); got != 2 {
		t.Fatalf("concurrency after 2 admissions = %d, want 2", got)
	}

	factoryCalls := 0
	factory := func(_ SubagentRequest) (*Runner, *session.State, error) {
		factoryCalls++
		return &Runner{}, nil, nil
	}
	tool := NewSubagentTool(factory, nil, registry.New(), state)
	_, err := tool.Handler(t.Context(), registry.ToolCall{Args: []byte(`{"prompt":"x","description":"y"}`)})
	if err == nil {
		t.Fatal("expected concurrency-limit error, got nil")
	}
	if !errors.Is(err, session.ErrSubagentConcurrencyLimit) {
		t.Fatalf("error = %v, want session.ErrSubagentConcurrencyLimit", err)
	}
	if errors.Is(err, session.ErrSubagentDepthLimit) {
		t.Fatalf("error = %v leaked depth-limit sentinel inside a concurrency-limit test", err)
	}
	if factoryCalls != 0 {
		t.Fatalf("factory invocations = %d, want 0", factoryCalls)
	}

	close(release)
	wg.Wait()
	if got := state.SubagentConcurrency(); got != 0 {
		t.Fatalf("concurrency after release = %d, want 0", got)
	}
}

func TestSubagentToolDescriptionStatesConfiguredCap(t *testing.T) {
	state := session.New(config.Config{}, t.TempDir(), time.Now(), session.Persistence{}, session.WithSubagentMaxConcurrency(5))
	factory := func(_ SubagentRequest) (*Runner, *session.State, error) { return &Runner{}, nil, nil }
	tool := NewSubagentTool(factory, nil, registry.New(), state)
	if !strings.Contains(tool.Description, "Up to 5 run at once") {
		t.Fatalf("description does not state the configured cap:\n%s", tool.Description)
	}
	if strings.Contains(tool.Description, "Up to 3 run at once") {
		t.Fatal("description still carries the default cap, not the configured one")
	}
}

func TestSubagentCancelPropagatesToExec(t *testing.T) {
	state := session.New(config.Config{}, t.TempDir(), time.Now(), session.Persistence{})
	tool := NewSubagentTool(
		func(req SubagentRequest) (*Runner, *session.State, error) {
			return &Runner{}, state, nil
		},
		nil,
		registry.New(),
		state,
		WithSubagentExec(func(ctx context.Context, child *Runner, prompt string) (string, string, error) {
			<-ctx.Done()
			return "", "", ctx.Err()
		}),
	)

	res, err := tool.Handler(context.Background(), registry.ToolCall{Args: []byte(`{"prompt":"x","description":"y"}`)})
	if err != nil {
		t.Fatalf("handler: %v", err)
	}
	if !strings.Contains(res.Summary, "started as subagent") {
		t.Fatalf("summary = %q, want a started handle", res.Summary)
	}

	views := state.Subagents()
	if len(views) != 1 {
		t.Fatalf("expected one subagent view, got %d", len(views))
	}
	if !state.CancelSubagent(views[0].ID) {
		t.Fatal("CancelSubagent returned false")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	view, err := state.WaitSubagent(ctx, views[0].ID)
	if err != nil {
		t.Fatalf("WaitSubagent: %v", err)
	}
	if view.Status != session.SubagentFailed {
		t.Fatalf("status = %v, want SubagentFailed", view.Status)
	}
	if !strings.Contains(view.Error, "context canceled") {
		t.Fatalf("view.Error = %q, want context.Canceled text", view.Error)
	}
	// The failure is also delivered to the model via the subagent report
	// queue (separate from the human steering queue so a turn-cancel
	// cannot drop it).
	q := state.SubagentReports()
	if len(q) != 1 || !strings.Contains(q[0], "failed") {
		t.Fatalf("subagent report queue = %v, want one failure message", q)
	}
}

func TestSubagentUsageObserverComposesAndUpdatesCard(t *testing.T) {
	state := session.New(config.Config{}, t.TempDir(), time.Now(), session.Persistence{})
	parentUsage := 0
	child := NewRunner(nil, registry.New(), nil, session.New(config.Config{}, t.TempDir(), time.Now(), session.Persistence{}), "test")
	child.UsageObserver = func(u schema.TokenUsage) {
		parentUsage += u.PromptTokens + u.CompletionTokens
	}
	tool := NewSubagentTool(
		func(req SubagentRequest) (*Runner, *session.State, error) {
			return child, child.State, nil
		},
		nil,
		registry.New(),
		state,
		WithSubagentExec(func(ctx context.Context, child *Runner, prompt string) (string, string, error) {
			if child.UsageObserver != nil {
				child.UsageObserver(schema.TokenUsage{PromptTokens: 10, CompletionTokens: 5})
			}
			return "done", "", nil
		}),
	)
	_, view := runAsyncSubagent(t, tool, state, `{"prompt":"x","description":"y"}`)
	if parentUsage != 15 {
		t.Fatalf("parent usage observer got %d, want 15", parentUsage)
	}
	if view.TokensUsed != 15 {
		t.Fatalf("card TokensUsed = %d, want 15", view.TokensUsed)
	}
}

func TestSubagentSalvageSurfacesInResultAndCard(t *testing.T) {
	state := session.New(config.Config{}, t.TempDir(), time.Now(), session.Persistence{})
	tool := NewSubagentTool(
		func(req SubagentRequest) (*Runner, *session.State, error) {
			return &Runner{}, state, nil
		},
		nil,
		registry.New(),
		state,
		WithSubagentExec(func(ctx context.Context, child *Runner, prompt string) (string, string, error) {
			return "partial report", "exhausted", nil
		}),
	)
	res, view := runAsyncSubagent(t, tool, state, `{"prompt":"x","description":"y"}`)
	// The immediate result is a handle; the salvage detail travels with the
	// completion delivery.
	if !strings.Contains(res.Summary, "started as subagent") {
		t.Fatalf("immediate summary = %q, want a started handle", res.Summary)
	}
	if view.SalvagedReason != "exhausted" {
		t.Fatalf("SalvagedReason = %q, want exhausted", view.SalvagedReason)
	}
	q := state.SubagentReports()
	if len(q) != 1 {
		t.Fatalf("subagent report queue = %v, want exactly one completion message", q)
	}
	if !strings.Contains(q[0], "salvaged: exhausted") {
		t.Fatalf("report message = %q, want salvaged marker", q[0])
	}
	if !strings.Contains(q[0], "partial report") {
		t.Fatalf("report message missing report: %q", q[0])
	}
	if !strings.Contains(q[0], "raise [agent] subtask_iterations") {
		t.Fatalf("report message missing remedy hint: %q", q[0])
	}
}

func TestSubagentGuardCountersRoundTrip(t *testing.T) {
	top := session.New(config.Config{}, t.TempDir(), time.Now(), session.Persistence{}, session.WithDepth(0))
	if got := top.SubagentDepth(); got != 0 {
		t.Fatalf("top depth = %d, want 0", got)
	}
	if got := top.SubagentConcurrency(); got != 0 {
		t.Fatalf("top concurrency = %d, want 0", got)
	}
	top.SetSubagentConcurrency(1)
	if got := top.SubagentConcurrency(); got != 1 {
		t.Fatalf("after SetSubagentConcurrency(1) = %d, want 1", got)
	}

	child := session.New(config.Config{}, t.TempDir(), time.Now(), session.Persistence{}, session.WithDepth(1))
	if got := child.SubagentDepth(); got != 1 {
		t.Fatalf("child depth = %d, want 1", got)
	}
	if got := child.SubagentConcurrency(); got != 0 {
		t.Fatalf("child concurrency = %d, want 0", got)
	}

	if err := child.EnterSubagent(); !errors.Is(err, session.ErrSubagentDepthLimit) {
		t.Fatalf("child EnterSubagent = %v, want ErrSubagentDepthLimit (depth guard, not concurrency)", err)
	}
	if got := child.SubagentConcurrency(); got != 0 {
		t.Fatalf("child concurrency after rejected EnterSubagent = %d, want 0", got)
	}
}

func TestSubtaskScopeViewFiltersTools(t *testing.T) {
	reg := registry.New()
	mustReg := func(tool *registry.Tool) {
		t.Helper()
		if err := reg.Register(*tool); err != nil {
			t.Fatalf("register %s: %v", tool.Name, err)
		}
	}
	mustReg(&registry.Tool{Name: "file.read", Description: "read", Schema: []byte(`{}`), Risk: registry.RiskReadOnly, Handler: stubAgentRunHandler})
	mustReg(&registry.Tool{Name: "agent.run", Description: "delegate", Schema: []byte(`{}`), Risk: registry.RiskReadOnly, Handler: stubAgentRunHandler})
	mustReg(&registry.Tool{Name: "agent.await", Description: "wait", Schema: []byte(`{}`), Risk: registry.RiskReadOnly, Handler: stubAgentRunHandler})
	mustReg(&registry.Tool{Name: "agent.kill", Description: "cancel", Schema: []byte(`{}`), Risk: registry.RiskReadOnly, Handler: stubAgentRunHandler})
	mustReg(&registry.Tool{Name: "agent.steer", Description: "steer", Schema: []byte(`{}`), Risk: registry.RiskReadOnly, Handler: stubAgentRunHandler})
	mustReg(&registry.Tool{Name: "web.fetch", Description: "fetch", Schema: []byte(`{}`), Risk: registry.RiskNetwork, Handler: stubAgentRunHandler})
	mustReg(&registry.Tool{Name: "shell.run", Description: "shell", Schema: []byte(`{}`), Risk: registry.RiskCommand, Handler: stubAgentRunHandler})
	mustReg(&registry.Tool{Name: "diagnostics.check", Description: "diag", Schema: []byte(`{}`), Risk: registry.RiskReadOnly, Deferred: true, Handler: stubAgentRunHandler})
	mustReg(&registry.Tool{Name: "question.ask", Description: "ask", Schema: []byte(`{}`), Risk: registry.RiskReadOnly, Handler: stubAgentRunHandler})

	view := SubtaskScopeView(reg)
	names := make(map[string]bool, len(view.List()))
	for _, tool := range view.List() {
		names[tool.Name] = true
	}
	if !names["file.read"] {
		t.Fatal("subtask view missing file.read")
	}
	if !names["web.fetch"] {
		t.Fatal("subtask view missing web.fetch (network must be allowed)")
	}
	if names["agent.run"] {
		t.Fatal("subtask view must NOT contain agent.run (no nested subagents)")
	}
	if names["agent.kill"] {
		t.Fatal("subtask view must NOT contain agent.kill (children cannot cancel subagents)")
	}
	if _, ok := view.Lookup("agent.kill"); ok {
		t.Fatal("Lookup(agent.kill) must fail in subtask view")
	}
	if names["agent.await"] {
		t.Fatal("subtask view must NOT contain agent.await (children cannot wait on subagents)")
	}
	if names["agent.steer"] {
		t.Fatal("subtask view must NOT contain agent.steer (children cannot steer siblings)")
	}
	if _, ok := view.Lookup("agent.await"); ok {
		t.Fatal("Lookup(agent.await) must fail in subtask view")
	}
	if _, ok := view.Lookup("agent.steer"); ok {
		t.Fatal("Lookup(agent.steer) must fail in subtask view")
	}
	if !names["shell.run"] {
		t.Fatal("subtask view missing shell.run (implementation tools must be visible to child)")
	}
	if names["diagnostics.check"] {
		t.Fatal("subtask view must NOT contain deferred tools (no MCP autoloading)")
		// diagnostics.check is RiskReadOnly AND not Deferred for native, but our test
		// set Deferred=true to keep the rule general; a future deferred read tool
		// stays out of the subtask view.
	}
	if _, ok := view.Lookup("agent.run"); ok {
		t.Fatal("Lookup(agent.run) must fail in subtask view")
	}
	// A subtask runs in its own orphaned child session.State that no ACP
	// client (or the TUI) ever sees — there is no live user who could
	// possibly answer a question.ask call. The prompt already tells the
	// model "you cannot prompt the user"; the registry must actually
	// enforce it, or the call would block forever waiting for an answer
	// that structurally cannot arrive.
	if names["question.ask"] {
		t.Fatal("subtask view must NOT contain question.ask (no user to answer it)")
	}
	if _, ok := view.Lookup("question.ask"); ok {
		t.Fatal("Lookup(question.ask) must fail in subtask view")
	}
}

func TestNewSubagentToolAgentArgResolves(t *testing.T) {
	called := ""
	factory := func(req SubagentRequest) (*Runner, *session.State, error) {
		called = req.Agent
		r := &Runner{RunTaskFunc: func(context.Context, string) (*Task, error) {
			return &Task{Summary: "ok"}, nil
		}}
		return r, nil, nil
	}
	state := session.New(config.Default(), t.TempDir(), time.Now(), session.Persistence{})
	tool := NewSubagentTool(factory, nil, registry.New(), state)
	res, _ := runAsyncSubagent(t, tool, state, `{"prompt":"do it","description":"d","agent":"my-scout"}`)
	if called != "my-scout" {
		t.Fatalf("factory called with %q, want my-scout", called)
	}
	if !strings.Contains(res.Summary, "started as subagent") {
		t.Fatalf("summary = %q, want a started handle", res.Summary)
	}
}

func TestNewSubagentToolNoAgentArgStillWorks(t *testing.T) {
	factory := func(req SubagentRequest) (*Runner, *session.State, error) {
		if req.Agent != "" {
			t.Fatalf("factory called with %q, want empty", req.Agent)
		}
		return &Runner{RunTaskFunc: func(context.Context, string) (*Task, error) {
			return &Task{Summary: "ok"}, nil
		}}, nil, nil
	}
	tool := NewSubagentTool(factory, nil, registry.New(), session.New(config.Default(), t.TempDir(), time.Now(), session.Persistence{}))
	if _, err := tool.Handler(context.Background(), registry.ToolCall{
		Args: json.RawMessage(`{"prompt":"do it","description":"d"}`),
	}); err != nil {
		t.Fatalf("handler: %v", err)
	}
}

// TestNewSubagentToolForwardsExplicitModel verifies that an explicit
// "provider/model" pair passed in the JSON payload is forwarded to the
// factory as SubagentRequest.Model alongside the named agent.
func TestNewSubagentToolForwardsExplicitModel(t *testing.T) {
	var got SubagentRequest
	factory := func(req SubagentRequest) (*Runner, *session.State, error) {
		got = req
		return &Runner{RunTaskFunc: func(context.Context, string) (*Task, error) {
			return &Task{Summary: "ok"}, nil
		}}, nil, nil
	}
	tool := NewSubagentTool(factory, nil, registry.New(), session.New(config.Default(), t.TempDir(), time.Now(), session.Persistence{}))
	if _, err := tool.Handler(context.Background(), registry.ToolCall{
		Args: json.RawMessage(`{"prompt":"do it","description":"d","agent":"my-scout","model":"openai/gpt-4o-mini"}`),
	}); err != nil {
		t.Fatalf("handler: %v", err)
	}
	if got.Agent != "my-scout" {
		t.Fatalf("req.Agent = %q, want my-scout", got.Agent)
	}
	if got.Model != "openai/gpt-4o-mini" {
		t.Fatalf("req.Model = %q, want openai/gpt-4o-mini", got.Model)
	}
}

// TestAgentRunRequestCarriesActorIdentity verifies that the agent.run handler
// stamps the child's end-gate WorkID and a human writer label onto the factory
// request, so a child's writes are attributed to that child rather than to an
// unnamed writer.
func TestAgentRunRequestCarriesActorIdentity(t *testing.T) {
	var got SubagentRequest
	state := session.New(config.Default(), t.TempDir(), time.Now(), session.Persistence{})
	factory := func(req SubagentRequest) (*Runner, *session.State, error) {
		got = req
		return &Runner{State: state}, state, nil
	}
	tool := NewSubagentTool(factory, nil, registry.New(), state,
		WithSubagentExec(func(context.Context, *Runner, string) (string, string, error) {
			return "done", "", nil
		}),
	)
	if _, err := tool.Handler(t.Context(), registry.ToolCall{
		Args: json.RawMessage(`{"prompt":"review","description":"branch review"}`),
	}); err != nil {
		t.Fatalf("handler: %v", err)
	}
	if got.ActorID == "" {
		t.Fatal("req.ActorID is empty, want the child's end-gate WorkID")
	}
	if got.ActorLabel != "a subagent (branch review)" {
		t.Fatalf("req.ActorLabel = %q, want %q", got.ActorLabel, "a subagent (branch review)")
	}
}

// TestNewSubagentToolRecordsMetaFromRunner verifies that the handler records
// the child runner's resolved model and provider onto the registered
// SubagentView via RegisterSubagentWithMeta, so the TUI card can display
// what model actually ran the subagent.
func TestNewSubagentToolRecordsMetaFromRunner(t *testing.T) {
	state := session.New(config.Default(), t.TempDir(), time.Now(), session.Persistence{})
	factory := func(req SubagentRequest) (*Runner, *session.State, error) {
		r := &Runner{
			Model:    "gpt-4o-mini",
			Provider: &stubProvider{name: "ollama"},
			RunTaskFunc: func(context.Context, string) (*Task, error) {
				return &Task{Summary: "ok"}, nil
			},
		}
		return r, nil, nil
	}
	tool := NewSubagentTool(factory, nil, registry.New(), state)
	if _, err := tool.Handler(context.Background(), registry.ToolCall{
		Args: json.RawMessage(`{"prompt":"do it","description":"d","model":"ollama/gpt-4o-mini"}`),
	}); err != nil {
		t.Fatalf("handler: %v", err)
	}
	subs := state.Subagents()
	if len(subs) != 1 {
		t.Fatalf("registered subagents = %d, want 1", len(subs))
	}
	if subs[0].Model != "gpt-4o-mini" {
		t.Fatalf("view.Model = %q, want gpt-4o-mini", subs[0].Model)
	}
	if subs[0].Provider != "ollama" {
		t.Fatalf("view.Provider = %q, want ollama", subs[0].Provider)
	}
}

// stubProvider is a minimal provider.Provider implementation for tests that
// need the metadata-recording path to observe a non-nil provider.
type stubProvider struct{ name string }

func (s *stubProvider) Name() string { return s.name }
func (s *stubProvider) Models(context.Context) ([]schema.ModelInfo, error) {
	return nil, nil
}
func (s *stubProvider) Chat(context.Context, schema.ChatRequest) (<-chan schema.ChatEvent, error) {
	return nil, nil
}
func (s *stubProvider) Capabilities(context.Context) schema.ProviderCapabilities {
	return schema.ProviderCapabilities{}
}

// TestNewSubagentToolModelDefaultsWhenOmitted verifies that omitting the
// model in the JSON payload forwards an empty Model to the factory (the
// default model selection), preserving existing ad-hoc behavior.
func TestNewSubagentToolModelDefaultsWhenOmitted(t *testing.T) {
	var got SubagentRequest
	factory := func(req SubagentRequest) (*Runner, *session.State, error) {
		got = req
		return &Runner{RunTaskFunc: func(context.Context, string) (*Task, error) {
			return &Task{Summary: "ok"}, nil
		}}, nil, nil
	}
	tool := NewSubagentTool(factory, nil, registry.New(), session.New(config.Default(), t.TempDir(), time.Now(), session.Persistence{}))
	if _, err := tool.Handler(context.Background(), registry.ToolCall{
		Args: json.RawMessage(`{"prompt":"do it","description":"d"}`),
	}); err != nil {
		t.Fatalf("handler: %v", err)
	}
	if got.Agent != "" {
		t.Fatalf("req.Agent = %q, want empty (ad-hoc)", got.Agent)
	}
	if got.Model != "" {
		t.Fatalf("req.Model = %q, want empty (default model)", got.Model)
	}
}

// TestNewSubagentToolFactoryErrorPreventsRegistration verifies that when
// the factory returns an error (e.g. an invalid provider/model pair), the
// handler surfaces that error and does NOT register a subagent view.
func TestNewSubagentToolFactoryErrorPreventsRegistration(t *testing.T) {
	state := session.New(config.Default(), t.TempDir(), time.Now(), session.Persistence{})
	factory := func(SubagentRequest) (*Runner, *session.State, error) {
		return nil, nil, errors.New("invalid provider/model pair")
	}
	tool := NewSubagentTool(factory, nil, registry.New(), state)
	_, err := tool.Handler(context.Background(), registry.ToolCall{
		Args: json.RawMessage(`{"prompt":"do it","description":"d","model":"bogus/nope"}`),
	})
	if err == nil {
		t.Fatal("expected factory error, got nil")
	}
	if !strings.Contains(err.Error(), "invalid provider/model pair") {
		t.Fatalf("error = %v, want it to surface the factory error", err)
	}
	if got := len(state.Subagents()); got != 0 {
		t.Fatalf("registered subagent views = %d, want 0", got)
	}
}

func stubAgentRunHandler(_ context.Context, _ registry.ToolCall) (registry.ToolResult, error) {
	return registry.ToolResult{Summary: "stub"}, nil
}

func TestSubagentModelConsentGate(t *testing.T) {
	state := session.New(config.Default(), t.TempDir(), time.Now(), session.Persistence{})
	factoryCalled := false
	factory := func(req SubagentRequest) (*Runner, *session.State, error) {
		factoryCalled = true
		return &Runner{RunTaskFunc: func(context.Context, string) (*Task, error) {
			return &Task{Summary: "ok"}, nil
		}}, nil, nil
	}
	// Resolver returns a paid model; parent is a known-free local model.
	resolver := func(req SubagentRequest) (SubagentModelPreview, error) {
		return SubagentModelPreview{
			Model:        "gpt-4o",
			Provider:     "openai",
			Pricing:      pricing.ModelPricing{InputPerMTokCents: 250, OutputPerMTokCents: 1000},
			PricingKnown: true,
		}, nil
	}
	tool := NewSubagentTool(factory, resolver, registry.New(), state,
		WithSubagentParentModel("local-model", pricing.ModelPricing{}),
		WithSubagentParentPricingKnown(true),
	)
	// Auto-approve the consent in a goroutine.
	go func() {
		time.Sleep(10 * time.Millisecond)
		if tc := state.PendingApproval(); tc != nil {
			tc.Respond(session.UserApprovalDecision{Approved: true})
		}
	}()
	_, err := tool.Handler(context.Background(), registry.ToolCall{
		Args: json.RawMessage(`{"prompt":"do it","description":"d","model":"openai/gpt-4o"}`),
	})
	if err != nil {
		t.Fatalf("handler: %v", err)
	}
	if !factoryCalled {
		t.Fatal("factory should have been called after consent approval")
	}
}

func TestSubagentModelConsentDenied(t *testing.T) {
	state := session.New(config.Default(), t.TempDir(), time.Now(), session.Persistence{})
	factoryCalled := false
	factory := func(req SubagentRequest) (*Runner, *session.State, error) {
		factoryCalled = true
		return &Runner{RunTaskFunc: func(context.Context, string) (*Task, error) {
			return &Task{Summary: "ok"}, nil
		}}, nil, nil
	}
	resolver := func(req SubagentRequest) (SubagentModelPreview, error) {
		return SubagentModelPreview{
			Model:        "gpt-4o",
			Provider:     "openai",
			Pricing:      pricing.ModelPricing{InputPerMTokCents: 250, OutputPerMTokCents: 1000},
			PricingKnown: true,
		}, nil
	}
	tool := NewSubagentTool(factory, resolver, registry.New(), state,
		WithSubagentParentModel("local-model", pricing.ModelPricing{}),
		WithSubagentParentPricingKnown(true),
	)
	go func() {
		time.Sleep(10 * time.Millisecond)
		if tc := state.PendingApproval(); tc != nil {
			tc.Respond(session.UserApprovalDecision{Approved: false})
		}
	}()
	_, err := tool.Handler(context.Background(), registry.ToolCall{
		Args: json.RawMessage(`{"prompt":"do it","description":"d","model":"openai/gpt-4o"}`),
	})
	if err == nil {
		t.Fatal("expected denial error, got nil")
	}
	if !strings.Contains(err.Error(), "denied") {
		t.Fatalf("error = %v, want 'denied'", err)
	}
	if factoryCalled {
		t.Fatal("factory must not be called when consent is denied")
	}
}

func TestSubagentModelConsentSkippedForSameModel(t *testing.T) {
	state := session.New(config.Default(), t.TempDir(), time.Now(), session.Persistence{})
	factoryCalled := false
	factory := func(req SubagentRequest) (*Runner, *session.State, error) {
		factoryCalled = true
		return &Runner{RunTaskFunc: func(context.Context, string) (*Task, error) {
			return &Task{Summary: "ok"}, nil
		}}, nil, nil
	}
	resolver := func(req SubagentRequest) (SubagentModelPreview, error) {
		return SubagentModelPreview{
			Model:    "local-model",
			Provider: "ollama",
			Pricing:  pricing.ModelPricing{},
		}, nil
	}
	tool := NewSubagentTool(factory, resolver, registry.New(), state,
		WithSubagentParentModel("local-model", pricing.ModelPricing{}),
	)
	_, err := tool.Handler(context.Background(), registry.ToolCall{
		Args: json.RawMessage(`{"prompt":"do it","description":"d"}`),
	})
	if err != nil {
		t.Fatalf("handler: %v", err)
	}
	if !factoryCalled {
		t.Fatal("factory should have been called (same model, no consent)")
	}
	if state.PendingApproval() != nil {
		t.Fatal("pending approval should not have been set for same model")
	}
}

// TestSubagentModelConsentProviderSwitch verifies that switching providers
// triggers consent even when both providers have equal or unknown (zero)
// pricing. Before the fix, modelChangeNeedsConsent only compared model
// strings and pricing, so a provider switch with equal/unknown pricing
// bypassed approval entirely.
func TestSubagentModelConsentProviderSwitch(t *testing.T) {
	state := session.New(config.Default(), t.TempDir(), time.Now(), session.Persistence{})
	factoryCalled := false
	factory := func(req SubagentRequest) (*Runner, *session.State, error) {
		factoryCalled = true
		return &Runner{RunTaskFunc: func(context.Context, string) (*Task, error) {
			return &Task{Summary: "ok"}, nil
		}}, nil, nil
	}
	// Child resolves to a different provider with identical (zero) pricing.
	resolver := func(req SubagentRequest) (SubagentModelPreview, error) {
		return SubagentModelPreview{
			Model:    "some-model",
			Provider: "other-provider",
			Pricing:  pricing.ModelPricing{},
		}, nil
	}
	tool := NewSubagentTool(factory, resolver, registry.New(), state,
		WithSubagentParentModel("parent-model", pricing.ModelPricing{}),
		WithSubagentParentProvider("parent-provider"),
	)

	// Signal when a pending approval appears, so we can assert consent was
	// actually requested (not just that the handler eventually returned).
	approvalSeen := make(chan struct{})
	go func() {
		for {
			if tc := state.PendingApproval(); tc != nil {
				close(approvalSeen)
				tc.Respond(session.UserApprovalDecision{Approved: true})
				return
			}
			time.Sleep(time.Millisecond)
		}
	}()

	_, err := tool.Handler(context.Background(), registry.ToolCall{
		Args: json.RawMessage(`{"prompt":"do it","description":"d","model":"other-provider/some-model"}`),
	})
	if err != nil {
		t.Fatalf("handler: %v", err)
	}
	select {
	case <-approvalSeen:
		// consent was requested and approved
	default:
		t.Fatal("expected a consent approval to be requested for a provider switch")
	}
	if !factoryCalled {
		t.Fatal("factory should have been called after consent approval")
	}
}

// TestModelChangeNeedsConsent pins the consent rules, including the one that
// fixes a live false positive: a factory reviewer on an unpriced subscription
// model (ollama-cloud/deepseek-v4.1-flash, no [.pricing] block) spawning a
// sibling with a stated [.pricing] block (ollama-cloud/glm-5.4) parked on an
// approval nobody expected, because a zero rate was read as "free". Both run
// on one flat-fee provider: there is no marginal per-token bill, so an
// unpriced model states nothing about cost and must not trigger consent.
func TestModelChangeNeedsConsent(t *testing.T) {
	const provider = "ollama-cloud"
	cheap := modelPrice{rates: pricing.ModelPricing{InputPerMTokCents: 100, OutputPerMTokCents: 200}, known: true}
	pricey := modelPrice{rates: pricing.ModelPricing{InputPerMTokCents: 500, OutputPerMTokCents: 1000}, known: true}
	within2x := modelPrice{rates: pricing.ModelPricing{InputPerMTokCents: 150, OutputPerMTokCents: 300}, known: true}
	knownFree := modelPrice{rates: pricing.ModelPricing{}, known: true}
	unknown := modelPrice{}

	tests := []struct {
		name          string
		parentModel   string
		parentProv    string
		childModel    string
		childProv     string
		parent, child modelPrice
		want          bool
	}{
		{
			// The live false positive: an unpriced parent is not a free parent.
			name:        "unknown parent and priced child",
			parentModel: "deepseek-v4.1-flash",
			parentProv:  provider,
			childModel:  "glm-5.4",
			childProv:   provider,
			parent:      unknown,
			child:       pricey,
			want:        false,
		},
		{
			name:        "known-free parent and priced child",
			parentModel: "local-model",
			parentProv:  provider,
			childModel:  "glm-5.4",
			childProv:   provider,
			parent:      knownFree,
			child:       pricey,
			want:        true,
		},
		{
			name:        "known-free parent and unknown child",
			parentModel: "local-model",
			parentProv:  provider,
			childModel:  "glm-5.4",
			childProv:   provider,
			parent:      knownFree,
			child:       unknown,
			want:        false,
		},
		{
			name:        "different providers, both unpriced",
			parentModel: "deepseek-v4.1-flash",
			parentProv:  provider,
			childModel:  "some-model",
			childProv:   "other-provider",
			parent:      unknown,
			child:       unknown,
			want:        true,
		},
		{
			name:        "same provider, child more than 2x the parent",
			parentModel: "cheap-model",
			parentProv:  provider,
			childModel:  "pricey-model",
			childProv:   provider,
			parent:      cheap,
			child:       pricey,
			want:        true,
		},
		{
			name:        "same provider, both priced within 2x",
			parentModel: "cheap-model",
			parentProv:  provider,
			childModel:  "slightly-pricier-model",
			childProv:   provider,
			parent:      cheap,
			child:       within2x,
			want:        false,
		},
		{
			name:        "same model on the same provider",
			parentModel: "glm-5.4",
			parentProv:  provider,
			childModel:  "glm-5.4",
			childProv:   provider,
			parent:      pricey,
			child:       pricey,
			want:        false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := modelChangeNeedsConsent(tt.parentModel, tt.parentProv, tt.childModel, tt.childProv, tt.parent, tt.child); got != tt.want {
				t.Fatalf("modelChangeNeedsConsent = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestSubagentModelConsentUnknownParentDoesNotAsk covers the live false
// positive end to end through agent.run: a subscription provider's unpriced
// parent model spawning a priced sibling must dispatch without a consent
// prompt. Before the fix the parent's zero price was read as "free", so this
// dispatch parked a factory run on an approval nobody was expecting.
func TestSubagentModelConsentUnknownParentDoesNotAsk(t *testing.T) {
	state := session.New(config.Default(), t.TempDir(), time.Now(), session.Persistence{})
	factoryCalled := false
	factory := func(req SubagentRequest) (*Runner, *session.State, error) {
		factoryCalled = true
		return &Runner{RunTaskFunc: func(context.Context, string) (*Task, error) {
			return &Task{Summary: "ok"}, nil
		}}, nil, nil
	}
	resolver := func(req SubagentRequest) (SubagentModelPreview, error) {
		return SubagentModelPreview{
			Model:        "glm-5.4",
			Provider:     "ollama-cloud",
			Pricing:      pricing.ModelPricing{InputPerMTokCents: 100, OutputPerMTokCents: 200},
			PricingKnown: true,
		}, nil
	}
	tool := NewSubagentTool(factory, resolver, registry.New(), state,
		WithSubagentParentModel("deepseek-v4.1-flash", pricing.ModelPricing{}),
		WithSubagentParentPricingKnown(false),
		WithSubagentParentProvider("ollama-cloud"),
	)
	_, err := tool.Handler(context.Background(), registry.ToolCall{
		Args: json.RawMessage(`{"prompt":"do it","description":"d","model":"ollama-cloud/glm-5.4"}`),
	})
	if err != nil {
		t.Fatalf("handler: %v", err)
	}
	if !factoryCalled {
		t.Fatal("factory should have been called without a consent prompt")
	}
	if state.PendingApproval() != nil {
		t.Fatal("an unpriced parent model must not ask for cost consent")
	}
}

// TestSubagentModelConsentSerialized guards the single State.PendingApproval
// slot against concurrent agent.run calls that both need model-cost consent.
// Before the fix, two parallel calls would both call SetPendingApproval and
// clobber each other's ResponseChan, stranding the first caller. The consent
// mutex on the shared tool config serializes them so each is answered in turn.
func TestSubagentModelConsentSerialized(t *testing.T) {
	state := session.New(config.Default(), t.TempDir(), time.Now(), session.Persistence{})
	factory := func(req SubagentRequest) (*Runner, *session.State, error) {
		return &Runner{RunTaskFunc: func(context.Context, string) (*Task, error) {
			return &Task{Summary: "ok"}, nil
		}}, nil, nil
	}
	resolver := func(req SubagentRequest) (SubagentModelPreview, error) {
		return SubagentModelPreview{
			Model:        "gpt-4o",
			Provider:     "openai",
			Pricing:      pricing.ModelPricing{InputPerMTokCents: 250, OutputPerMTokCents: 1000},
			PricingKnown: true,
		}, nil
	}
	tool := NewSubagentTool(factory, resolver, registry.New(), state,
		WithSubagentParentModel("local-model", pricing.ModelPricing{}),
		WithSubagentParentPricingKnown(true),
	)

	// Answer every pending approval as it appears. Dedup by ResponseChan
	// (unique per approval): a stale read of the same PendingToolCall must
	// not count as a second answer.
	done := make(chan struct{})
	go func() {
		defer close(done)
		answered := 0
		var lastChan chan session.UserApprovalDecision
		for answered < 2 {
			ptc := state.PendingApproval()
			if ptc == nil || ptc.ResponseChan == lastChan {
				time.Sleep(time.Millisecond)
				continue
			}
			// Small delay so a race would have time to overwrite the slot.
			time.Sleep(20 * time.Millisecond)
			ptc.Respond(session.UserApprovalDecision{Approved: true})
			lastChan = ptc.ResponseChan
			answered++
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = tool.Handler(ctx, registry.ToolCall{
				Args: json.RawMessage(`{"prompt":"do it","description":"d","model":"openai/gpt-4o"}`),
			})
		}(i)
	}
	wg.Wait()
	<-done

	for i, err := range errs {
		if err != nil {
			t.Fatalf("handler %d: %v", i, err)
		}
	}
}

// runAsyncSubagent invokes the agent.run handler and blocks until the
// spawned child finishes, returning the immediate tool result and the
// finished view. Registration is synchronous, so the view exists as soon
// as the handler returns.
func runAsyncSubagent(t *testing.T, tool registry.Tool, state *session.State, args string) (registry.ToolResult, session.SubagentView) {
	t.Helper()
	res, err := tool.Handler(context.Background(), registry.ToolCall{Args: json.RawMessage(args)})
	if err != nil {
		t.Fatalf("handler: %v", err)
	}
	views := state.Subagents()
	if len(views) == 0 {
		t.Fatal("no subagent view registered")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	view, err := state.WaitSubagent(ctx, views[len(views)-1].ID)
	if err != nil {
		t.Fatalf("WaitSubagent: %v", err)
	}
	return res, view
}

// TestAgentRunReturnsImmediately guards the async contract: the handler
// returns a handle while the child is still running, holds the concurrency
// slot for the child's whole life, and releases it on completion.
func TestAgentRunReturnsImmediately(t *testing.T) {
	state := session.New(config.Config{}, t.TempDir(), time.Now(), session.Persistence{})
	release := make(chan struct{})
	// M1: release the child on any early failure so the spawned goroutine
	// does not leak (it blocks on <-release). Guarded so the normal
	// close(release) below and the cleanup cannot double-close.
	var releaseOnce sync.Once
	releaseChild := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseChild)
	tool := NewSubagentTool(
		func(req SubagentRequest) (*Runner, *session.State, error) { return &Runner{}, state, nil },
		nil,
		registry.New(),
		state,
		WithSubagentExec(func(ctx context.Context, child *Runner, prompt string) (string, string, error) {
			select {
			case <-release:
				return "done", "", nil
			case <-ctx.Done():
				return "", "", ctx.Err()
			}
		}),
	)

	type outcome struct {
		res registry.ToolResult
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		res, err := tool.Handler(context.Background(), registry.ToolCall{Args: []byte(`{"prompt":"x","description":"y"}`)})
		done <- outcome{res, err}
	}()
	select {
	case out := <-done:
		if out.err != nil {
			t.Fatalf("handler: %v", out.err)
		}
		if !strings.Contains(out.res.Summary, "started as subagent") {
			t.Fatalf("summary = %q, want a started handle", out.res.Summary)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("handler blocked on the child; agent.run must return immediately")
	}

	if got := state.SubagentConcurrency(); got != 1 {
		t.Fatalf("concurrency while child runs = %d, want 1", got)
	}
	releaseChild()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	view, err := state.WaitSubagent(ctx, state.Subagents()[0].ID)
	if err != nil {
		t.Fatalf("WaitSubagent: %v", err)
	}
	if view.Status != session.SubagentDone {
		t.Fatalf("status = %v, want SubagentDone", view.Status)
	}
	if got := state.SubagentConcurrency(); got != 0 {
		t.Fatalf("concurrency after completion = %d, want 0", got)
	}
}

// TestSubagentSurvivesToolCallContextCancel guards the context parentage:
// the child derives from the session context, so the end of the parent
// turn (or Esc cancelling it) must not kill a running background child.
func TestSubagentSurvivesToolCallContextCancel(t *testing.T) {
	state := session.New(config.Config{}, t.TempDir(), time.Now(), session.Persistence{})
	release := make(chan struct{})
	tool := NewSubagentTool(
		func(req SubagentRequest) (*Runner, *session.State, error) { return &Runner{}, state, nil },
		nil,
		registry.New(),
		state,
		WithSubagentExec(func(ctx context.Context, child *Runner, prompt string) (string, string, error) {
			select {
			case <-release:
				return "done", "", nil
			case <-ctx.Done():
				return "", "", ctx.Err()
			}
		}),
	)

	callCtx, cancelCall := context.WithCancel(context.Background())
	res, err := tool.Handler(callCtx, registry.ToolCall{Args: []byte(`{"prompt":"x","description":"y"}`)})
	if err != nil {
		t.Fatalf("handler: %v", err)
	}
	if !strings.Contains(res.Summary, "started as subagent") {
		t.Fatalf("summary = %q, want a started handle", res.Summary)
	}

	cancelCall() // the parent turn ended or was Esc-cancelled
	time.Sleep(50 * time.Millisecond)
	views := state.Subagents()
	if len(views) != 1 {
		t.Fatalf("registered subagents = %d, want 1", len(views))
	}
	if views[0].Status != session.SubagentRunning {
		t.Fatalf("status = %v after tool-call cancel; the background child must survive", views[0].Status)
	}

	close(release)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	view, err := state.WaitSubagent(ctx, views[0].ID)
	if err != nil {
		t.Fatalf("WaitSubagent: %v", err)
	}
	if view.Status != session.SubagentDone || view.Summary != "done" {
		t.Fatalf("view = %+v, want done/%q", view, "done")
	}
}

// TestSubagentCompletionDeliversNoticeAndSteering guards completion
// delivery: a system notice in the transcript for the user, and a steering
// message for the model (the only channel that reaches the wire from both
// a busy turn and an idle session — RoleSystem messages never replay).
func TestSubagentCompletionDeliversNoticeAndSteering(t *testing.T) {
	state := session.New(config.Config{}, t.TempDir(), time.Now(), session.Persistence{})
	tool := NewSubagentTool(
		func(req SubagentRequest) (*Runner, *session.State, error) { return &Runner{}, state, nil },
		nil,
		registry.New(),
		state,
		WithSubagentExec(func(ctx context.Context, child *Runner, prompt string) (string, string, error) {
			return "the report", "", nil
		}),
	)
	_, view := runAsyncSubagent(t, tool, state, `{"prompt":"x","description":"y"}`)
	if view.Summary != "the report" {
		t.Fatalf("view.Summary = %q, want %q", view.Summary, "the report")
	}

	q := state.SubagentReports()
	if len(q) != 1 {
		t.Fatalf("subagent report queue = %v, want exactly one completion message", q)
	}
	want := fmt.Sprintf("[subagent %d finished] the report", view.ID)
	if q[0] != want {
		t.Fatalf("report message = %q, want %q", q[0], want)
	}

	msgs := state.Messages()
	// The completion goroutine adds a RoleSystem notice (for the TUI)
	// and a RoleUser message (the durable report for the model wire).
	// The RoleUser message is last because it is added after the
	// RoleSystem notice.
	last := msgs[len(msgs)-1]
	if last.Role != session.RoleUser {
		t.Fatalf("last transcript message role = %q, want RoleUser (durable report)", last.Role)
	}
	if !strings.Contains(last.Content, "[subagent") || !strings.Contains(last.Content, "finished") {
		t.Fatalf("durable report = %q, want a [subagent N finished] message", last.Content)
	}
	// The RoleSystem notice is the second-to-last message.
	notice := msgs[len(msgs)-2]
	if notice.Role != session.RoleSystem {
		t.Fatalf("second-to-last message role = %q, want system notice", notice.Role)
	}
	if !strings.Contains(notice.Content, "✓") || !strings.Contains(notice.Content, "subagent") {
		t.Fatalf("notice = %q, want a ✓ completion notice", notice.Content)
	}
}

// TestSubagentCompletionPersistsRoleUser guards I-1: the completion report
// is persisted as a RoleUser message so it survives rollover/restart and
// is replayed by buildHistoryMessages (which only replays RoleUser and
// final RoleAssistant, never RoleSystem).
func TestSubagentCompletionPersistsRoleUser(t *testing.T) {
	state := session.New(config.Config{}, t.TempDir(), time.Now(), session.Persistence{})
	tool := NewSubagentTool(
		func(req SubagentRequest) (*Runner, *session.State, error) { return &Runner{}, state, nil },
		nil,
		registry.New(),
		state,
		WithSubagentExec(func(ctx context.Context, child *Runner, prompt string) (string, string, error) {
			return "durable result", "", nil
		}),
	)
	_, view := runAsyncSubagent(t, tool, state, `{"prompt":"x","description":"y"}`)

	msgs := state.Messages()
	var userReport *session.Message
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == session.RoleUser && strings.Contains(msgs[i].Content, "[subagent") {
			userReport = &msgs[i]
			break
		}
	}
	if userReport == nil {
		t.Fatal("no RoleUser message with the report found in transcript")
	}
	want := fmt.Sprintf("[subagent %d finished] durable result", view.ID)
	if !strings.Contains(userReport.Content, want) {
		t.Fatalf("persisted report = %q, want to contain %q", userReport.Content, want)
	}
}

// TestSubagentReportQueueClearedAtTurnEnd guards I-2: the report queue
// is cleared at turn end so a late-finishing child's report is not
// double-delivered in the next turn (the persisted RoleUser message is
// the durable copy that buildHistoryMessages replays).
func TestSubagentReportQueueClearedAtTurnEnd(t *testing.T) {
	state := session.New(config.Config{}, t.TempDir(), time.Now(), session.Persistence{})
	// Simulate a report pushed after the turn's final loop-top drain.
	state.PushSubagentReport("[subagent 1 finished] late report")
	if got := state.SubagentReports(); len(got) != 1 {
		t.Fatalf("queue before clear = %v, want 1", got)
	}
	// ClearSubagentReports is called by the runner's defer at turn end.
	state.ClearSubagentReports()
	if got := state.SubagentReports(); len(got) != 0 {
		t.Fatalf("queue after clear = %v, want empty", got)
	}
}

// The report must still replay into model context — the whole reason the
// RoleUser copy exists. Changing only its content type must not break that.
func TestSubagentReportStillReplaysIntoHistory(t *testing.T) {
	s := session.New(config.Config{}, t.TempDir(), time.Now(), session.Persistence{})
	s.AddMessage(session.RoleUser, "do the thing", session.ContentTypePlain)
	s.AddMessage(session.RoleUser, "[subagent 1 finished] found two issues", session.ContentTypeSubagentReport)

	msgs := buildHistoryMessages(s.Messages(), 8000, s.Generation(), map[int64][]db.ToolAuditEntry{}, "")
	var found bool
	for _, m := range msgs {
		if strings.Contains(m.Content, "[subagent 1 finished]") {
			found = true
		}
	}
	if !found {
		t.Fatal("the durable subagent report must still replay into model context")
	}
}

// The parent.ask registration tests that lived here were removed with the
// subagent question channel in the context-diet Tier 2a cut.

// newPersistedState returns a session backed by a fresh on-disk database with a
// created session row, so message appends receive real persisted DB ids and a
// subagent report can be bound to a durable reference. It also returns the
// database so a test can read the report back by id.
func newPersistedState(t *testing.T, sessionID string) (*session.State, *db.DB) {
	t.Helper()
	database := openTestDB(t)
	dir := t.TempDir()
	projectID, err := database.GetOrCreateProject(dir, "repo")
	if err != nil {
		t.Fatalf("GetOrCreateProject: %v", err)
	}
	if err := database.CreateSession(sessionID, projectID, "work", time.Now().UTC()); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	state := session.New(config.Config{}, dir, time.Now(),
		session.Persistence{DB: database, SessionID: sessionID, Logger: logger})
	return state, database
}

// TestAgentWorkReportIndexPrecedesAwaitCompletion pins Task 8's happens-before:
// the completion path binds the durable report to the retained work index
// immediately after it appends the report, before FinishSubagent closes the
// done channel an agent.await caller unblocks on. Once await returns, the
// view's reference must already name exactly one real persisted report, and the
// dispatch result must carry the registered view's canonical work notice.
func TestAgentWorkReportIndexPrecedesAwaitCompletion(t *testing.T) {
	state, database := newPersistedState(t, "work-await-parent")
	childState, _ := newPersistedState(t, "work-await-child")

	run := NewSubagentTool(
		func(req SubagentRequest) (*Runner, *session.State, error) { return &Runner{}, childState, nil },
		nil, registry.New(), state,
		WithSubagentExec(func(ctx context.Context, child *Runner, prompt string) (string, string, error) {
			return "the indexed report", "", nil
		}),
	)
	await := NewSubagentAwaitTool(state)

	origin := session.ExecutionOrigin{TurnID: "turn-9", StepID: "3", ToolCallID: "origin-call"}
	res, err := run.Handler(
		session.WithExecutionOrigin(context.Background(), origin),
		registry.ToolCall{ID: "call-42", Name: "agent.run", Args: json.RawMessage(`{"prompt":"x","description":"y"}`)},
	)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	viewID := state.Subagents()[0].ID

	ref, ok := res.Notice.SubagentWork()
	if !ok {
		t.Fatalf("dispatch notice = %+v, want a subagent work reference", res.Notice)
	}
	if ref.AgentID != viewID || ref.TaskKey == "" || ref.RuntimeEpoch == "" {
		t.Fatalf("notice ref = %+v, want the registered view's key/epoch/id", ref)
	}
	if ref.ChildSessionID != childState.SessionID() || ref.ChildSessionID == "" {
		t.Fatalf("notice ChildSessionID = %q, want the real child session %q", ref.ChildSessionID, childState.SessionID())
	}

	if _, err := await.Handler(context.Background(), registry.ToolCall{Args: json.RawMessage(fmt.Sprintf(`{"id": %d}`, viewID))}); err != nil {
		t.Fatalf("await: %v", err)
	}

	view, ok := state.Subagent(viewID)
	if !ok {
		t.Fatal("subagent view missing after await")
	}
	if view.Origin != (session.SubagentOrigin{TurnID: "turn-9", StepID: "3", ToolCallID: "call-42"}) {
		t.Fatalf("view.Origin = %+v, want turn-9/3/call-42", view.Origin)
	}
	if view.Report.MessageID == 0 {
		t.Fatalf("view.Report = %+v, want a persisted message id (bound before await unblocked)", view.Report)
	}
	if view.Report.ChildSessionID != childState.SessionID() {
		t.Fatalf("view.Report.ChildSessionID = %q, want %q", view.Report.ChildSessionID, childState.SessionID())
	}
	body, err := database.WorkReport(state.SessionID(), view.Report.MessageID)
	if err != nil {
		t.Fatalf("WorkReport: %v", err)
	}
	if !strings.Contains(body, "the indexed report") {
		t.Fatalf("persisted report = %q, want the subagent report body", body)
	}
	var reports int
	for _, m := range state.Messages() {
		if m.ContentType == session.ContentTypeSubagentReport {
			reports++
		}
	}
	if reports != 1 {
		t.Fatalf("subagent-report messages = %d, want exactly 1", reports)
	}
}

// TestAgentWorkPanicReportHasReference pins Task 8's panic path: a child that
// panics still binds its durable failure report to the retained index before
// completion is announced.
func TestAgentWorkPanicReportHasReference(t *testing.T) {
	state, database := newPersistedState(t, "work-panic-parent")
	childState, _ := newPersistedState(t, "work-panic-child")

	run := NewSubagentTool(
		func(req SubagentRequest) (*Runner, *session.State, error) { return &Runner{}, childState, nil },
		nil, registry.New(), state,
		WithSubagentExec(func(ctx context.Context, child *Runner, prompt string) (string, string, error) {
			panic("boom in the child")
		}),
	)
	if _, err := run.Handler(context.Background(), registry.ToolCall{
		ID: "call-panic", Name: "agent.run", Args: json.RawMessage(`{"prompt":"x","description":"y"}`),
	}); err != nil {
		t.Fatalf("run: %v", err)
	}
	viewID := state.Subagents()[0].ID

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	view, err := state.WaitSubagent(ctx, viewID)
	if err != nil {
		t.Fatalf("WaitSubagent: %v", err)
	}
	if view.Status != session.SubagentFailed {
		t.Fatalf("status = %v, want SubagentFailed", view.Status)
	}
	if view.Report.MessageID == 0 {
		t.Fatalf("view.Report = %+v, want a persisted panic-report id", view.Report)
	}
	body, err := database.WorkReport(state.SessionID(), view.Report.MessageID)
	if err != nil {
		t.Fatalf("WorkReport: %v", err)
	}
	if !strings.Contains(body, "panicked") {
		t.Fatalf("persisted panic report = %q, want the panic text", body)
	}
}

// TestAgentWorkBindingFailurePreservesDelivery pins Task 8's failure posture: a
// bind that cannot find a durable report (here, because the database write
// fails) records an unavailable reference and is logged as evidence, but the
// report is still appended to the transcript and pushed to the model queue.
func TestAgentWorkBindingFailurePreservesDelivery(t *testing.T) {
	state, database := newPersistedState(t, "work-bindfail-parent")
	childState, _ := newPersistedState(t, "work-bindfail-child")

	run := NewSubagentTool(
		func(req SubagentRequest) (*Runner, *session.State, error) { return &Runner{}, childState, nil },
		nil, registry.New(), state,
		WithSubagentExec(func(ctx context.Context, child *Runner, prompt string) (string, string, error) {
			return "the report that cannot be indexed", "", nil
		}),
	)
	// Break persistence: the appended report falls back to a transient id
	// (DBID 0), so BindSubagentReport finds no durable row and returns an error.
	if err := database.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}

	if _, err := run.Handler(context.Background(), registry.ToolCall{
		ID: "call-bindfail", Name: "agent.run", Args: json.RawMessage(`{"prompt":"x","description":"y"}`),
	}); err != nil {
		t.Fatalf("run: %v", err)
	}
	viewID := state.Subagents()[0].ID

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	view, err := state.WaitSubagent(ctx, viewID)
	if err != nil {
		t.Fatalf("WaitSubagent: %v", err)
	}
	if view.Status != session.SubagentDone {
		t.Fatalf("status = %v, want SubagentDone", view.Status)
	}
	// The reference is explicitly unavailable, never fabricated.
	if view.Report.MessageID != 0 {
		t.Fatalf("view.Report.MessageID = %d, want 0 (unavailable)", view.Report.MessageID)
	}
	// Delivery is preserved regardless: the report was appended and queued.
	q := state.SubagentReports()
	if len(q) != 1 || !strings.Contains(q[0], "the report that cannot be indexed") {
		t.Fatalf("report queue = %v, want the delivered report", q)
	}
	var found bool
	for _, m := range state.Messages() {
		if m.ContentType == session.ContentTypeSubagentReport {
			found = true
		}
	}
	if !found {
		t.Fatal("the durable report message was not appended to the transcript")
	}
}

// parkedTransferrer holds a finishing child's goroutine in its post-completion
// watch transfer, which runs after the child is announced finished and before
// the goroutine returns. That is exactly the window a following
// agent.integrate/agent.discard races: it takes the exclusive target lock the
// child's shared workspace lease refuses.
type parkedTransferrer struct {
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func newParkedTransferrer() *parkedTransferrer {
	return &parkedTransferrer{entered: make(chan struct{}), release: make(chan struct{})}
}

func (p *parkedTransferrer) TransferFromSubagent(string) {
	p.once.Do(func() { close(p.entered) })
	<-p.release
}

// TestSubagentAwaitThenImmediateIntegrateDoesNotHitTargetBusy pins the lease
// ordering: the child's shared workspace lease must be released BEFORE the
// child is announced finished. Otherwise an agent.await that returns and
// immediately runs agent.integrate/agent.discard (the exclusive target lock)
// can be refused with ErrTargetBusy for a child that is already done.
//
// The regression is made deterministic rather than racy by parking the child's
// goroutine after its announcement (a blocking WatchTransferrer): with the
// lease released last, the lock is still held here and the acquisition fails.
func TestSubagentAwaitThenImmediateIntegrateDoesNotHitTargetBusy(t *testing.T) {
	repo := newDispatchRepo(t)
	cfg := config.Default()
	state := session.New(cfg, repo, time.Now(), session.Persistence{SessionID: "lease-order"})
	store := subagentwork.NewMemoryStore()
	svc := subagentwork.NewService(store, worktree.CLIGitOps{})

	transferred := newParkedTransferrer()
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(transferred.release) }) })

	run := NewSubagentTool(
		// The child runner blocks in its watch transfer, after FinishSubagent
		// closed the done channel the awaiter is waiting on.
		func(req SubagentRequest) (*Runner, *session.State, error) {
			child := session.New(cfg, req.Binding.Root, time.Now(), session.Persistence{SessionID: "child-" + req.TaskKey})
			child.BindIsolatedWorkspace(req.Binding.Root)
			return &Runner{State: child, WatchTransferrer: transferred}, child, nil
		},
		nil, registry.New(), state,
		WithSubagentExec(func(context.Context, *Runner, string) (string, string, error) {
			return "done", "", nil
		}),
		WithSubagentWorkspaceService(svc),
		WithIsolatedWorktreeSupport(true),
	)

	res, err := run.Handler(dispatchOrigin("t1", "s1", "c1"), registry.ToolCall{
		ID: "call", Name: "agent.run", Args: json.RawMessage(`{"prompt":"x","description":"lease order"}`),
	})
	if err != nil {
		t.Fatalf("agent.run: %v", err)
	}
	ref := workReference(t, res)

	// agent.await: returns as soon as the child's done channel closes.
	waitCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if _, err := state.WaitSubagent(waitCtx, ref.AgentID); err != nil {
		t.Fatalf("agent.await: %v", err)
	}
	// The child has announced completion and is now parked in the window a
	// following integrate would run in.
	select {
	case <-transferred.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the child never reached its post-completion watch transfer")
	}

	rec, err := svc.Inspect(context.Background(), state.SessionID(), ref.TaskKey)
	if err != nil {
		t.Fatalf("Inspect: %v", err)
	}
	unlock, err := worktree.AcquireTargetLock(context.Background(), rec.Binding.Repository, rec.Binding.Root)
	if err != nil {
		t.Fatalf("agent.integrate right after agent.await: %v (the child's workspace lease must be released before its completion is announced)", err)
	}
	unlock()

	releaseOnce.Do(func() { close(transferred.release) })
}

// TestSubagentLeaseFailureDoesNotLeakRunningView pins the refusal path of the
// child's workspace lease: agent.run registers the card before it takes the
// lease, so a failed acquisition must settle that card (status + done channel +
// stop group) instead of leaving a zombie SubagentRunning view that agent.await
// would block on until the session ends.
func TestSubagentLeaseFailureDoesNotLeakRunningView(t *testing.T) {
	repo := newDispatchRepo(t)
	cfg := config.Default()
	state := session.New(cfg, repo, time.Now(), session.Persistence{SessionID: "lease-failure"})
	store := subagentwork.NewMemoryStore()
	svc := subagentwork.NewService(store, worktree.CLIGitOps{})

	// Occupy the target-lock directory's own path with a regular file: every
	// lease on this repository then fails in the "prepare the lock dir" step,
	// deterministically and without waiting on a live holder.
	identity, err := worktree.CaptureCheckoutIdentity(worktree.CLIGitOps{}, repo)
	if err != nil {
		t.Fatalf("CaptureCheckoutIdentity: %v", err)
	}
	poison := filepath.Join(identity.Repository, worktree.TargetLocksDirName)
	if err := os.WriteFile(poison, []byte("not a directory\n"), 0o644); err != nil {
		t.Fatalf("occupy the target lock dir: %v", err)
	}

	var execCalls atomic.Int32
	run := NewSubagentTool(
		func(req SubagentRequest) (*Runner, *session.State, error) {
			child := session.New(cfg, req.Binding.Root, time.Now(), session.Persistence{SessionID: "child-" + req.TaskKey})
			child.BindIsolatedWorkspace(req.Binding.Root)
			return &Runner{State: child}, child, nil
		},
		nil, registry.New(), state,
		WithSubagentExec(func(context.Context, *Runner, string) (string, string, error) {
			execCalls.Add(1)
			return "done", "", nil
		}),
		WithSubagentWorkspaceService(svc),
		WithIsolatedWorktreeSupport(true),
	)

	// A shared child binds the parent checkout, whose lease is the one that
	// fails here; no worktree is created, so nothing else can mask the refusal.
	if _, err := run.Handler(dispatchOrigin("t1", "s1", "c1"), registry.ToolCall{
		ID: "call", Name: "agent.run", Args: json.RawMessage(`{"prompt":"x","description":"lease failure","workspace":"shared"}`),
	}); err == nil {
		t.Fatal("agent.run succeeded, want the workspace lease refusal")
	} else if !strings.Contains(err.Error(), "lease the child workspace") {
		t.Fatalf("agent.run error = %v, want the lease refusal", err)
	}
	if got := execCalls.Load(); got != 0 {
		t.Fatalf("child model calls = %d, want 0 for a refused dispatch", got)
	}

	views := state.Subagents()
	if len(views) != 1 {
		t.Fatalf("registered cards = %d, want the one card the dispatch registered", len(views))
	}
	if views[0].Status == session.SubagentRunning {
		t.Fatal("the refused dispatch left a zombie running view")
	}
	if views[0].Status != session.SubagentFailed {
		t.Fatalf("card status = %v, want SubagentFailed", views[0].Status)
	}
	if !strings.Contains(views[0].Error, "lease the child workspace") {
		t.Fatalf("card error = %q, want the lease refusal", views[0].Error)
	}
	// The done channel was closed with the card, so agent.await returns at once
	// instead of blocking until the session ends.
	waitCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	view, err := state.WaitSubagent(waitCtx, views[0].ID)
	if err != nil {
		t.Fatalf("agent.await after a refused lease: %v (the done channel must close with the card)", err)
	}
	if view.Status != session.SubagentFailed {
		t.Fatalf("awaited status = %v, want SubagentFailed", view.Status)
	}
	if got := state.SubagentConcurrency(); got != 0 {
		t.Fatalf("concurrency after the refusal = %d, want 0", got)
	}
}

// TestSubagentConsentRequestsGetDistinctIDs: the ID is the permission's
// toolCallId on the wire, so two agents' consent asks (or one agent's two
// asks in turn) must not share it. The risk stays the stable thing to match.
func TestSubagentConsentRequestsGetDistinctIDs(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 3; i++ {
		state := session.New(config.Default(), t.TempDir(), time.Now(), session.Persistence{})
		got := make(chan *session.PendingToolCall, 1)
		go func() {
			for {
				if tc := state.PendingApproval(); tc != nil {
					got <- tc
					tc.Respond(session.UserApprovalDecision{Approved: true})
					return
				}
				time.Sleep(time.Millisecond)
			}
		}()
		approved, _, _ := requestSubagentConsent(context.Background(), state, "why")
		if !approved {
			t.Fatalf("request %d not approved", i)
		}
		tc := <-got
		if tc.Risk != "model-cost-consent" || tc.Name != "agent.run" {
			t.Fatalf("request %d: risk %q, name %q", i, tc.Risk, tc.Name)
		}
		if !strings.HasPrefix(tc.ID, subagentConsentIDPrefix) || tc.ID == subagentConsentIDPrefix {
			t.Fatalf("request %d: ID %q lacks a unique suffix", i, tc.ID)
		}
		if seen[tc.ID] {
			t.Fatalf("request %d reused ID %q", i, tc.ID)
		}
		seen[tc.ID] = true
	}
}

// TestSubagentConsentIsACanonicalPrompt: the ACP layer cancels the permission
// request it sent the bridge when the prompt settles, but only for a prompt
// with a key. A consent answered on another screen (the TUI on the same
// agent) must therefore settle a keyed prompt, or the bridge keeps the ask.
func TestSubagentConsentIsACanonicalPrompt(t *testing.T) {
	state := session.New(config.Default(), t.TempDir(), time.Now(), session.Persistence{})
	type seen struct {
		key     session.PromptKey
		settled <-chan struct{}
	}
	got := make(chan seen, 1)
	go func() {
		for {
			if tc := state.PendingApproval(); tc != nil {
				got <- seen{tc.Key, state.PromptSettled(tc.Key)}
				tc.Respond(session.UserApprovalDecision{Approved: false})
				return
			}
			time.Sleep(time.Millisecond)
		}
	}()
	approved, denied, _ := requestSubagentConsent(context.Background(), state, "why")
	if approved || !denied {
		t.Fatalf("approved=%v denied=%v, want a denial", approved, denied)
	}
	s := <-got
	if s.key.ID == "" || s.settled == nil {
		t.Fatalf("consent has no prompt key (%+v): nothing tells the bridge it was answered elsewhere", s.key)
	}
	select {
	case <-s.settled:
	case <-time.After(time.Second):
		t.Fatal("the prompt did not settle when the consent was answered")
	}
	if state.PendingApproval() != nil {
		t.Fatal("the consent is still the pending approval after it was answered")
	}
}
