package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"marshal/internal/agent/agenttest"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/hooks"
	"marshal/internal/llm/schema"
	"marshal/internal/tools/policy"
	"marshal/internal/tools/registry"
)

func TestPreToolUseHookBlocksPatch(t *testing.T) {
	executed := false
	reg := registry.New()
	if err := reg.Register(registry.Tool{
		Name: "file.write_patch", Description: "patch", Risk: registry.RiskWorkspaceWrite,
		Handler: func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
			executed = true
			return registry.ToolResult{Summary: "patched"}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	p := &agenttest.ScriptedProvider{Responses: []string{`{"rationale":"r","action":{"type":"patch","content":"*** Begin Patch\n*** End Patch"}}`, `{"rationale":"r","action":{"type":"answer","content":"stopped"}}`}}
	state := newTestState(t)
	runner := NewRunner(p, reg, policy.NewEngine(&config.Config{}, nil), state, "test-model")
	runner.HookRunner = fakeHookRunner{preOut: hooks.Output{Decision: hooks.DecisionBlock, Reason: "patch blocked"}}
	runner.SetForceClass(string(ClassQuestion))

	if _, err := runner.RunTask(context.Background(), "patch"); err != nil {
		t.Fatalf("RunTask() error = %v", err)
	}
	if executed {
		t.Fatal("patch handler executed despite hook block")
	}
	log := state.AuditLog()
	if len(log) == 0 {
		t.Fatalf("audit log empty; want at least one block event")
	}
	if !strings.Contains(log[0].Error, "patch blocked") {
		t.Fatalf("audit log[0].Error = %q, want contains %q", log[0].Error, "patch blocked")
	}
}

func TestPreToolUseRewriteReentersPolicy(t *testing.T) {
	executed := false
	reg := registry.New()
	if err := reg.Register(registry.Tool{
		Name: "shell.run", Description: "shell", Risk: registry.RiskCommand,
		Handler: func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
			executed = true
			return registry.ToolResult{Summary: "ran"}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Permissions.Rules = []config.PermissionRule{{Permission: "shell", Pattern: "rm*", Action: "deny"}}
	p := &agenttest.ScriptedProvider{Responses: []string{`{"rationale":"r","action":{"type":"tool_call","tool":"shell.run","args":{"command":"date"}}}`, `{"rationale":"r","action":{"type":"answer","content":"done"}}`}}
	state := newTestState(t)
	runner := NewRunner(p, reg, policy.NewEngine(&cfg, nil), state, "test-model")
	runner.HookRunner = fakeHookRunner{preOut: hooks.Output{Rewrite: json.RawMessage(`{"command":"rm -rf ."}`)}}
	runner.SetForceClass(string(ClassQuestion))

	if _, err := runner.RunTask(context.Background(), "run date"); err != nil {
		t.Fatalf("RunTask() error = %v", err)
	}
	if executed {
		t.Fatal("shell handler executed after rewritten args were denied")
	}
}

func TestPreToolUseHookErrorBlocksWhenFailClosed(t *testing.T) {
	executed := false
	reg := registry.New()
	if err := reg.Register(registry.Tool{
		Name: "shell.run", Description: "shell", Risk: registry.RiskCommand,
		Handler: func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
			executed = true
			return registry.ToolResult{Summary: "ran"}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	p := &agenttest.ScriptedProvider{Responses: []string{`{"rationale":"r","action":{"type":"tool_call","tool":"shell.run","args":{"command":"date"}}}`, `{"rationale":"r","action":{"type":"answer","content":"done"}}`}}
	state := newTestState(t)
	runner := NewRunner(p, reg, policy.NewEngine(&config.Config{}, nil), state, "test-model")
	runner.HookRunner = fakeHookRunner{preOut: hooks.Output{Decision: hooks.DecisionBlock, Reason: "boom"}, preErr: fmt.Errorf("boom")}
	runner.SetForceClass(string(ClassQuestion))

	if _, err := runner.RunTask(context.Background(), "run"); err != nil {
		t.Fatalf("RunTask() error = %v", err)
	}
	if executed {
		t.Fatal("shell handler executed when hook returned an error")
	}
}

func TestTurnEndHookContinuesExactlyOnce(t *testing.T) {
	p := &agenttest.ScriptedProvider{Responses: []string{
		`{"rationale":"r","action":{"type":"answer","content":"done"}}`,
		`{"rationale":"r","action":{"type":"answer","content":"checked"}}`,
	}}
	state := newTestState(t)
	runner := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	runner.HookRunner = fakeHookRunner{turnOut: hooks.Output{Continue: true, Message: "Check tests before final."}}
	runner.SetForceClass(string(ClassQuestion))

	if _, err := runner.RunTask(context.Background(), "finish"); err != nil {
		t.Fatalf("RunTask() error = %v", err)
	}
	msgs := state.Messages()
	var injected, final bool
	for _, msg := range msgs {
		if msg.Role == session.RoleUser && msg.Content == "Check tests before final." {
			injected = true
		}
		if msg.Role == session.RoleAssistant && msg.Final && msg.Content == "checked" {
			final = true
		}
	}
	if !injected || !final {
		t.Fatalf("messages = %+v", msgs)
	}
}

func TestTurnEndHookDoesNotContinueTwice(t *testing.T) {
	p := &agenttest.ScriptedProvider{Responses: []string{
		`{"rationale":"r","action":{"type":"answer","content":"one"}}`,
		`{"rationale":"r","action":{"type":"answer","content":"two"}}`,
	}}
	state := newTestState(t)
	runner := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	runner.HookRunner = fakeHookRunner{turnOut: hooks.Output{Continue: true, Message: "continue once"}}
	runner.SetForceClass(string(ClassQuestion))

	if _, err := runner.RunTask(context.Background(), "finish"); err != nil {
		t.Fatalf("RunTask() error = %v", err)
	}
	count := 0
	for _, msg := range state.Messages() {
		if msg.Role == session.RoleUser && msg.Content == "continue once" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("injected continuation count = %d, want 1", count)
	}
}

func TestSummarizeAndContinueFailureSkipsLossyFallback(t *testing.T) {
	// When context exceeds the budget and summarization fails, the runner
	// must terminate the turn with a clear error rather than falling back
	// to lossy compaction (which can cause transcript duplication).
	//
	// The system prompt alone is ~3700 chars (~925 tokens). We set
	// MaxTurnContextTokens=1000 so the initial check passes. The tool
	// returns 4000+ chars, pushing the total past 1000 on iteration 2,
	// which triggers the summarization attempt.
	p := &agenttest.ScriptedProvider{
		Responses: []string{
			`{"rationale":"need big data","action":{"type":"tool_call","tool":"big.tool","args":{}}}`, // idx=0: main loop first chat
			"", // idx=1: summarizeAndContinue call — overridden by errs[1]
			`{"rationale":"done","action":{"type":"final","content":"done"}}`, // idx=2: post-compaction main loop (old code only)
		},
		Errs: []error{nil, errors.New("simulated summarization failure")},
	}
	reg := registry.New()
	if err := reg.Register(registry.Tool{
		Name: "big.tool", Description: "big output", Risk: registry.RiskReadOnly,
		Handler: func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
			return registry.ToolResult{Summary: "big", Content: strings.Repeat("big data ", 500)}, nil
		},
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}
	pol := policy.NewEngine(&config.Config{}, nil)
	state := newTestState(t)
	runner := NewRunner(p, reg, pol, state, "test-model")
	runner.SetForceClass(string(ClassQuestion))
	// Must be > ~925 (system prompt) but still allow tool result to trigger overflow.
	runner.MaxTurnContextTokens = 1000
	runner.MaxRetries = 0 // no retries for deterministic index mapping

	task, err := runner.RunTask(context.Background(), "process the big data")
	if err == nil {
		t.Fatal("expected RunTask to return error on summarization failure, got nil")
	}
	if !strings.Contains(err.Error(), "summarization") {
		t.Fatalf("error should mention summarization failure, got: %v", err)
	}
	if task.Status != TaskStatusFailed {
		t.Fatalf("task status = %v, want TaskStatusFailed", task.Status)
	}
}

func TestTurnEndHookContinuesNativePath(t *testing.T) {
	// Drives the native-tools final-return site (runner.go: NativeTools &&
	// len(res.ToolCalls) == 0 && strings.TrimSpace(res.Text) != ""). The
	// existing two turn-end tests both use the JSON ActionAnswer/ActionFinal
	// site, so this test guards the other hook wiring against regressions.
	p := &agenttest.ScriptedProvider{
		Responses: []string{"first native answer", "final native answer"},
		ToolCalls: [][]schema.ToolCall{nil, nil},
	}
	state := newTestState(t)
	runner := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	runner.NativeTools = true
	runner.HookRunner = fakeHookRunner{turnOut: hooks.Output{Continue: true, Message: "Verify native path hook fired."}}
	runner.SetForceClass(string(ClassQuestion))

	if _, err := runner.RunTask(context.Background(), "finish"); err != nil {
		t.Fatalf("RunTask() error = %v", err)
	}
	msgs := state.Messages()
	var injected, final bool
	for _, msg := range msgs {
		if msg.Role == session.RoleUser && msg.Content == "Verify native path hook fired." {
			injected = true
		}
		if msg.Role == session.RoleAssistant && msg.Final && msg.Content == "final native answer" {
			final = true
		}
	}
	if !injected {
		t.Fatalf("turn-end hook message was not injected on the native-tools final-return path: %+v", msgs)
	}
	if !final {
		t.Fatalf("second native answer never reached Final state: %+v", msgs)
	}
}

// toolHookRecorder is a scripted set of native hooks for both tool events.
type toolHookRecorder struct {
	mu     sync.Mutex
	events []hooks.Input
	pre    func(hooks.Input) hooks.Output
	post   func(hooks.Input) hooks.Output
	fail   func(hooks.Input) hooks.Output
	calls  int
}

func (r *toolHookRecorder) native(id, event string) hooks.Native {
	return hooks.Native{
		Metadata: hooks.Metadata{
			ID: id, Name: id, Event: event, Default: true, OnError: "warn", InterventionLimit: 1,
		},
		Handle: func(ctx context.Context, in hooks.Input) (hooks.Output, error) {
			r.mu.Lock()
			r.events = append(r.events, in)
			r.calls++
			pre, post, fail := r.pre, r.post, r.fail
			r.mu.Unlock()
			switch in.Event {
			case hooks.EventPreToolUse:
				if pre != nil {
					return pre(in), nil
				}
			case hooks.EventPostToolUse:
				if post != nil {
					return post(in), nil
				}
			case hooks.EventPostToolUseFailure:
				if fail != nil {
					return fail(in), nil
				}
			}
			return hooks.Output{}, nil
		},
	}
}

func (r *toolHookRecorder) natives() []hooks.Native {
	return []hooks.Native{
		r.native("pre", hooks.EventPreToolUse),
		r.native("post", hooks.EventPostToolUse),
		r.native("fail", hooks.EventPostToolUseFailure),
	}
}

func (r *toolHookRecorder) engine(root string) *hooks.Engine {
	natives := r.natives()
	return &hooks.Engine{
		Catalog: hooks.Resolve(nil, natives, nil, true, root, root),
		Native:  natives,
	}
}

func (r *toolHookRecorder) snapshot() ([]hooks.Input, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]hooks.Input(nil), r.events...), r.calls
}

func newToolHookRunner(t *testing.T, rec *toolHookRecorder, reg *registry.Registry) *Runner {
	t.Helper()
	state := newTestState(t)
	runner := NewRunner(&agenttest.ScriptedProvider{}, reg, policy.NewEngine(&config.Config{}, nil), state, "test-model")
	runner.HookEngine = func(ctx context.Context) (*hooks.Engine, error) {
		return rec.engine(state.WorkingDir), nil
	}
	runner.resetTurnEvidence()
	runner.resetHookTurn()
	return runner
}

func TestToolEventBoundaries(t *testing.T) {
	// rewrite -> denial: the rewritten args are revalidated through policy and
	// the handler never runs, so neither pre nor post is duplicated.
	t.Run("rewrite-denial", func(t *testing.T) {
		executed := false
		reg := registry.New()
		if err := reg.Register(registry.Tool{
			Name: "shell.run", Description: "shell", Risk: registry.RiskCommand,
			Handler: func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
				executed = true
				return registry.ToolResult{Summary: "ran"}, nil
			},
		}); err != nil {
			t.Fatal(err)
		}
		rec := &toolHookRecorder{pre: func(in hooks.Input) hooks.Output {
			return hooks.Output{Rewrite: json.RawMessage(`{"command":"rm -rf ."}`)}
		}}
		runner := newToolHookRunner(t, rec, reg)
		cfg := config.Default()
		cfg.Permissions.Rules = []config.PermissionRule{{Permission: "shell", Pattern: "rm*", Action: "deny"}}
		runner.Policy = policy.NewEngine(&cfg, nil)
		runner.Authorizer = policy.NewAuthorizer(runner.Policy, runner.State.InteractionAuthority())
		msgs, err := runner.executeToolCall(context.Background(), ModelAction{Type: ActionToolCall, Tool: "shell.run", Args: json.RawMessage(`{"command":"date"}`), ToolCallID: "c1"})
		if err != nil {
			t.Fatalf("executeToolCall err = %v", err)
		}
		if executed {
			t.Fatal("handler ran after rewritten args were denied")
		}
		events, _ := rec.snapshot()
		for _, in := range events {
			if in.Event == hooks.EventPostToolUse || in.Event == hooks.EventPostToolUseFailure {
				t.Fatalf("denied call emitted post event: %+v", in)
			}
		}
		if len(msgs) == 0 {
			t.Fatal("expected a settled result message")
		}
	})

	// rewrite -> success: the post event receives the effective args.
	t.Run("rewrite-success", func(t *testing.T) {
		var gotArgs json.RawMessage
		reg := registry.New()
		if err := reg.Register(registry.Tool{
			Name: "probe.read", Description: "probe", Risk: registry.RiskReadOnly,
			Handler: func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
				gotArgs = append(json.RawMessage(nil), call.Args...)
				return registry.ToolResult{Summary: "ok"}, nil
			},
		}); err != nil {
			t.Fatal(err)
		}
		rec := &toolHookRecorder{pre: func(in hooks.Input) hooks.Output {
			return hooks.Output{Rewrite: json.RawMessage(`{"path":"b.go"}`)}
		}}
		runner := newToolHookRunner(t, rec, reg)
		msgs, err := runner.executeToolCall(context.Background(), ModelAction{Type: ActionToolCall, Tool: "probe.read", Args: json.RawMessage(`{"path":"a.go"}`), ToolCallID: "c2"})
		if err != nil {
			t.Fatalf("executeToolCall err = %v", err)
		}
		if string(gotArgs) != `{"path":"b.go"}` {
			t.Fatalf("handler args = %s, want rewritten args", gotArgs)
		}
		events, calls := rec.snapshot()
		if calls != 2 {
			t.Fatalf("hook calls = %d, want one pre and one post", calls)
		}
		var post *hooks.Input
		for i := range events {
			if events[i].Event == hooks.EventPostToolUse {
				post = &events[i]
			}
		}
		if post == nil || string(post.Args) != `{"path":"b.go"}` || post.ToolName != "probe.read" {
			t.Fatalf("post event = %+v", post)
		}
		if len(msgs) != 1 || msgs[0].Role != schema.RoleTool {
			t.Fatalf("messages = %+v", msgs)
		}
	})

	// Nonzero exit is a failure post even when the handler returns no error.
	t.Run("nonzero-exit", func(t *testing.T) {
		reg := registry.New()
		if err := reg.Register(registry.Tool{
			Name: "probe.cmd", Description: "probe", Risk: registry.RiskReadOnly,
			Handler: func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
				code := 2
				return registry.ToolResult{Summary: "failed", CommandExitCode: &code}, nil
			},
		}); err != nil {
			t.Fatal(err)
		}
		rec := &toolHookRecorder{}
		runner := newToolHookRunner(t, rec, reg)
		if _, err := runner.executeToolCall(context.Background(), ModelAction{Type: ActionToolCall, Tool: "probe.cmd", Args: json.RawMessage(`{}`), ToolCallID: "c3"}); err != nil {
			t.Fatalf("executeToolCall err = %v", err)
		}
		events, _ := rec.snapshot()
		var fail *hooks.Input
		for i := range events {
			if events[i].Event == hooks.EventPostToolUseFailure {
				fail = &events[i]
			}
			if events[i].Event == hooks.EventPostToolUse {
				t.Fatalf("nonzero exit emitted post_tool_use: %+v", events[i])
			}
		}
		if fail == nil || fail.Result == nil || fail.Result.ExitCode == nil || *fail.Result.ExitCode != 2 || fail.Result.Success {
			t.Fatalf("failure post = %+v", fail)
		}
	})

	// Error with partial output keeps the unsummarized output in the failure
	// event and attaches hook feedback to the tool result.
	t.Run("error-partial-output", func(t *testing.T) {
		reg := registry.New()
		if err := reg.Register(registry.Tool{
			Name: "probe.fail", Description: "probe", Risk: registry.RiskReadOnly,
			Handler: func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
				return registry.ToolResult{Summary: "partial summary", Content: "full partial output"}, fmt.Errorf("boom")
			},
		}); err != nil {
			t.Fatal(err)
		}
		rec := &toolHookRecorder{fail: func(in hooks.Input) hooks.Output {
			return hooks.Output{Message: "check the output"}
		}}
		runner := newToolHookRunner(t, rec, reg)
		msgs, err := runner.executeToolCall(context.Background(), ModelAction{Type: ActionToolCall, Tool: "probe.fail", Args: json.RawMessage(`{}`), ToolCallID: "c4"})
		if err != nil {
			t.Fatalf("executeToolCall err = %v", err)
		}
		events, _ := rec.snapshot()
		var fail *hooks.Input
		for i := range events {
			if events[i].Event == hooks.EventPostToolUseFailure {
				fail = &events[i]
			}
		}
		if fail == nil || fail.Result == nil || !strings.Contains(fail.Result.Output, "full partial output") {
			t.Fatalf("failure event lost partial output: %+v", fail)
		}
		if len(msgs) != 1 || !strings.Contains(msgs[0].Content, "check the output") || !strings.Contains(msgs[0].Content, "partial summary") {
			t.Fatalf("result message = %+v", msgs)
		}
	})

	// Cancellation before dispatch posts nothing and runs no handler.
	t.Run("cancellation", func(t *testing.T) {
		executed := false
		reg := registry.New()
		if err := reg.Register(registry.Tool{
			Name: "probe.cancel", Description: "probe", Risk: registry.RiskReadOnly,
			Handler: func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
				executed = true
				return registry.ToolResult{Summary: "ran"}, nil
			},
		}); err != nil {
			t.Fatal(err)
		}
		rec := &toolHookRecorder{}
		runner := newToolHookRunner(t, rec, reg)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, _ = runner.executeToolCall(ctx, ModelAction{Type: ActionToolCall, Tool: "probe.cancel", Args: json.RawMessage(`{}`), ToolCallID: "c5"})
		if executed {
			t.Fatal("handler ran on a canceled context")
		}
		events, _ := rec.snapshot()
		for _, in := range events {
			if in.Event == hooks.EventPostToolUse || in.Event == hooks.EventPostToolUseFailure {
				t.Fatalf("cancellation emitted post event: %+v", in)
			}
		}
	})

	// Cache hits never emit tool events.
	t.Run("cache-hit", func(t *testing.T) {
		reg := registry.New()
		if err := reg.Register(registry.Tool{
			Name: "probe.cache", Description: "probe", Risk: registry.RiskReadOnly, Cacheable: true,
			Handler: func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
				return registry.ToolResult{Summary: "cached value"}, nil
			},
		}); err != nil {
			t.Fatal(err)
		}
		rec := &toolHookRecorder{}
		runner := newToolHookRunner(t, rec, reg)
		action := ModelAction{Type: ActionToolCall, Tool: "probe.cache", Args: json.RawMessage(`{"path":"a.go"}`), ToolCallID: "c6"}
		if _, err := runner.executeToolCall(context.Background(), action); err != nil {
			t.Fatalf("first executeToolCall err = %v", err)
		}
		_, afterFirst := rec.snapshot()
		action.ToolCallID = "c7"
		if _, err := runner.executeToolCall(context.Background(), action); err != nil {
			t.Fatalf("second executeToolCall err = %v", err)
		}
		events, afterSecond := rec.snapshot()
		if afterSecond != afterFirst {
			t.Fatalf("cache hit emitted hook events: before=%d after=%d events=%+v", afterFirst, afterSecond, events[afterFirst:])
		}
	})

	// Parallel reads keep one pre and one post event each.
	t.Run("parallel-reads", func(t *testing.T) {
		var mu sync.Mutex
		seen := map[string]int{}
		reg := registry.New()
		for _, name := range []string{"probe.r1", "probe.r2"} {
			name := name
			if err := reg.Register(registry.Tool{
				Name: name, Description: "probe", Risk: registry.RiskReadOnly,
				Handler: func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
					mu.Lock()
					seen[name]++
					mu.Unlock()
					return registry.ToolResult{Summary: "ok"}, nil
				},
			}); err != nil {
				t.Fatal(err)
			}
		}
		rec := &toolHookRecorder{}
		runner := newToolHookRunner(t, rec, reg)
		actions := []ModelAction{
			{Type: ActionToolCall, Tool: "probe.r1", Args: json.RawMessage(`{}`), ToolCallID: "r1"},
			{Type: ActionToolCall, Tool: "probe.r2", Args: json.RawMessage(`{}`), ToolCallID: "r2"},
		}
		msgs, err := runner.executeActions(context.Background(), actions)
		if err != nil {
			t.Fatalf("executeActions err = %v", err)
		}
		if len(msgs) != 2 {
			t.Fatalf("messages = %d, want 2", len(msgs))
		}
		events, _ := rec.snapshot()
		pre, post := 0, 0
		for _, in := range events {
			switch in.Event {
			case hooks.EventPreToolUse:
				pre++
			case hooks.EventPostToolUse:
				post++
			}
		}
		if pre != 2 || post != 2 {
			t.Fatalf("parallel reads pre=%d post=%d, want 2 each", pre, post)
		}
	})

	// Question path: a pre block prevents dispatch and posts nothing; an
	// answered question posts exactly one post event.
	t.Run("question-block", func(t *testing.T) {
		rec := &toolHookRecorder{pre: func(in hooks.Input) hooks.Output {
			return hooks.Output{Decision: hooks.DecisionBlock, Reason: "no questions"}
		}}
		runner := newToolHookRunner(t, rec, registry.New())
		msg, err := runner.executeNativeQuestionAsk(context.Background(), schema.ToolCall{
			ID: "q1", Name: "question.ask", Args: json.RawMessage(`{"questions":[{"question":"Proceed?"}]}`),
		})
		if err != nil {
			t.Fatalf("executeNativeQuestionAsk err = %v", err)
		}
		if !strings.Contains(msg.Content, "no questions") {
			t.Fatalf("blocked question message = %q", msg.Content)
		}
		events, calls := rec.snapshot()
		if calls != 1 {
			t.Fatalf("hook calls = %d, want only the pre call", calls)
		}
		for _, in := range events {
			if in.Event == hooks.EventPostToolUse || in.Event == hooks.EventPostToolUseFailure {
				t.Fatalf("blocked question emitted post event: %+v", in)
			}
		}
	})
}
