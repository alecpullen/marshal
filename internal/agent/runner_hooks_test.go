package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
		if msg.Role == session.RoleSystem && strings.Contains(msg.Content, "Check tests before final.") {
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
		if msg.Role == session.RoleSystem && strings.Contains(msg.Content, "continue once") {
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
		if msg.Role == session.RoleSystem && strings.Contains(msg.Content, "Verify native path hook fired.") {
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

	// Question halt stops the run instead of being downgraded to a blocked
	// tool error.
	t.Run("question-halt", func(t *testing.T) {
		rec := &toolHookRecorder{pre: func(in hooks.Input) hooks.Output {
			return hooks.Output{Decision: hooks.DecisionHalt, Reason: "stop now"}
		}}
		runner := newToolHookRunner(t, rec, registry.New())
		_, err := runner.executeNativeQuestionAsk(context.Background(), schema.ToolCall{
			ID: "q2", Name: "question.ask", Args: json.RawMessage(`{"questions":[{"question":"Proceed?"}]}`),
		})
		if err == nil || !strings.Contains(err.Error(), "halted by pre_tool_use hook") {
			t.Fatalf("halted question err = %v, want halt error", err)
		}
		events, calls := rec.snapshot()
		if calls != 1 {
			t.Fatalf("hook calls = %d, want only the pre call", calls)
		}
		for _, in := range events {
			if in.Event == hooks.EventPostToolUse || in.Event == hooks.EventPostToolUseFailure {
				t.Fatalf("halted question emitted post event: %+v", in)
			}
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

func newCompletionToolRegistry() *registry.Registry {
	reg := registry.New()
	_ = reg.Register(registry.Tool{
		Name: "file.write", Description: "write", Risk: registry.RiskReadOnly,
		Handler: func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
			return registry.ToolResult{Summary: "wrote", FilesChanged: []string{"a.go"}}, nil
		},
	})
	_ = reg.Register(registry.Tool{
		Name: "test.run", Description: "test", Risk: registry.RiskReadOnly,
		Handler: func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
			code := 1
			return registry.ToolResult{Summary: "tests failed", CommandExitCode: &code}, fmt.Errorf("tests failed")
		},
	})
	return reg
}

func completionBuiltinEngine(root string, limit int, natives []hooks.Native) *hooks.Engine {
	layers := []config.HookLayer{{Source: "global", MaxContinuations: hookInt(limit)}}
	cat := hooks.Resolve(layers, natives, nil, true, root, root)
	return &hooks.Engine{Catalog: cat, Native: natives}
}

func TestHookCompletionProtocols(t *testing.T) {
	// Both protocols run the same edit/fail/edit sequence: both findings fire
	// together and consume exactly one shared continuation unit.
	runSequence := func(t *testing.T, native bool) {
		t.Helper()
		var responses []string
		var toolCalls [][]schema.ToolCall
		if native {
			responses = []string{"", "", "", "draft", "final"}
			toolCalls = [][]schema.ToolCall{
				{{ID: "e1", Name: "file.write", Args: json.RawMessage(`{"path":"a.go"}`)}},
				{{ID: "t1", Name: "test.run", Args: json.RawMessage(`{"command":"go test ./..."}`)}},
				{{ID: "e2", Name: "file.write", Args: json.RawMessage(`{"path":"a.go"}`)}},
				nil,
				nil,
			}
		} else {
			responses = []string{
				`{"rationale":"r","action":{"type":"tool_call","tool":"file.write","args":{"path":"a.go"}}}`,
				`{"rationale":"r","action":{"type":"tool_call","tool":"test.run","args":{"command":"go test ./..."}}}`,
				`{"rationale":"r","action":{"type":"tool_call","tool":"file.write","args":{"path":"a.go"}}}`,
				`{"rationale":"r","action":{"type":"answer","content":"draft"}}`,
				`{"rationale":"r","action":{"type":"answer","content":"final"}}`,
			}
		}
		state := newTestState(t)
		p := &agenttest.ScriptedProvider{Responses: responses, ToolCalls: toolCalls}
		runner := NewRunner(p, newCompletionToolRegistry(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
		runner.NativeTools = native
		runner.SetForceClass(string(ClassQuestion))
		runner.HookEngine = func(ctx context.Context) (*hooks.Engine, error) {
			return completionBuiltinEngine(state.WorkingDir, 1, BuiltinHooks()), nil
		}
		task, err := runner.RunTask(context.Background(), "fix it")
		if err != nil {
			t.Fatalf("RunTask err = %v", err)
		}
		if task.Status != TaskStatusCompleted || task.Summary != "final" {
			t.Fatalf("task = status %q summary %q", task.Status, task.Summary)
		}
		if len(p.Requests) != 5 {
			t.Fatalf("model requests = %d, want 5 (one continuation)", len(p.Requests))
		}
		st := runner.hookStateSnapshot()
		if st.Used != 1 || !st.Spent["verification-reminder"] || !st.Spent["unresolved-verification-failures"] {
			t.Fatalf("hook state = %+v, want used 1 and both builtins spent", st)
		}
		notices := 0
		final := 0
		for _, msg := range state.Messages() {
			if msg.Role == session.RoleSystem && strings.Contains(msg.Content, "harness hook feedback") {
				notices++
			}
			if msg.Role == session.RoleAssistant && msg.Final {
				if msg.Content != "final" {
					t.Fatalf("accepted final = %q", msg.Content)
				}
				final++
			}
		}
		if notices != 1 {
			t.Fatalf("continuation notices = %d, want 1", notices)
		}
		if final != 1 {
			t.Fatalf("accepted final messages = %d, want 1", final)
		}
	}
	t.Run("native-edit-fail-edit", func(t *testing.T) { runSequence(t, true) })
	t.Run("json-edit-fail-edit", func(t *testing.T) { runSequence(t, false) })

	// Ignored reminders do not loop even with a larger limit: a built-in is
	// spent after its one intervention.
	t.Run("ignored-reminder-does-not-loop", func(t *testing.T) {
		state := newTestState(t)
		p := &agenttest.ScriptedProvider{
			Responses: []string{"", "draft one", "draft two", "draft three"},
			ToolCalls: [][]schema.ToolCall{
				{{ID: "e1", Name: "file.write", Args: json.RawMessage(`{"path":"a.go"}`)}},
				nil, nil, nil,
			},
		}
		runner := NewRunner(p, newCompletionToolRegistry(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
		runner.NativeTools = true
		runner.SetForceClass(string(ClassQuestion))
		runner.HookEngine = func(ctx context.Context) (*hooks.Engine, error) {
			return completionBuiltinEngine(state.WorkingDir, 5, BuiltinHooks()), nil
		}
		task, err := runner.RunTask(context.Background(), "edit")
		if err != nil {
			t.Fatalf("RunTask err = %v", err)
		}
		if len(p.Requests) != 3 {
			t.Fatalf("model requests = %d, want 3 (one reminder then accept)", len(p.Requests))
		}
		st := runner.hookStateSnapshot()
		if st.Used != 1 || !st.Spent["verification-reminder"] {
			t.Fatalf("hook state = %+v, want one spent reminder", st)
		}
		if task.Summary != "draft two" {
			t.Fatalf("accepted summary = %q", task.Summary)
		}
	})

	// Advisory feedback alone never causes a model call, and is preserved.
	t.Run("advisory-alone-is-silent", func(t *testing.T) {
		state := newTestState(t)
		p := &agenttest.ScriptedProvider{Responses: []string{"hello"}, ToolCalls: [][]schema.ToolCall{nil}}
		runner := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
		runner.NativeTools = true
		runner.SetForceClass(string(ClassQuestion))
		advisory := hooks.Native{
			Metadata: hooks.Metadata{ID: "advice", Name: "advice", Event: hooks.EventTurnEnd, Default: true, OnError: "warn", InterventionLimit: 1},
			Handle: func(ctx context.Context, in hooks.Input) (hooks.Output, error) {
				return hooks.Output{Message: "just some advice"}, nil
			},
		}
		runner.HookEngine = func(ctx context.Context) (*hooks.Engine, error) {
			return completionBuiltinEngine(state.WorkingDir, 1, []hooks.Native{advisory}), nil
		}
		task, err := runner.RunTask(context.Background(), "say hi")
		if err != nil {
			t.Fatalf("RunTask err = %v", err)
		}
		if len(p.Requests) != 1 {
			t.Fatalf("advisory caused %d model requests, want 1", len(p.Requests))
		}
		st := runner.hookStateSnapshot()
		if st.Used != 0 {
			t.Fatalf("advisory spent %d units, want 0", st.Used)
		}
		if len(task.Warnings) == 0 || !strings.Contains(strings.Join(task.Warnings, "\n"), "just some advice") {
			t.Fatalf("task warnings = %v, want preserved advisory", task.Warnings)
		}
	})

	// Custom requests use the shared limit (1 and 5).
	for _, limit := range []int{1, 5} {
		limit := limit
		t.Run(fmt.Sprintf("custom-limit-%d", limit), func(t *testing.T) {
			state := newTestState(t)
			var responses []string
			var calls [][]schema.ToolCall
			for i := 0; i < limit+3; i++ {
				responses = append(responses, fmt.Sprintf("answer %d", i))
				calls = append(calls, nil)
			}
			p := &agenttest.ScriptedProvider{Responses: responses, ToolCalls: calls}
			runner := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
			runner.NativeTools = true
			runner.SetForceClass(string(ClassQuestion))
			runner.HookEngine = func(ctx context.Context) (*hooks.Engine, error) {
				layers := []config.HookLayer{
					{Source: "global", MaxContinuations: hookInt(limit)},
					{Source: "project", Entries: []config.HookDefinition{{
						ID: "custom", Event: hooks.EventTurnEnd, Command: "custom", DataAccess: "summary", OnError: "warn",
					}}},
				}
				cat := hooks.Resolve(layers, nil, nil, true, state.WorkingDir, state.WorkingDir)
				return &hooks.Engine{Catalog: cat, Executor: continueExecutor{}}, nil
			}
			task, err := runner.RunTask(context.Background(), "loop")
			if err != nil {
				t.Fatalf("RunTask err = %v", err)
			}
			if len(p.Requests) != limit+1 {
				t.Fatalf("model requests = %d, want %d", len(p.Requests), limit+1)
			}
			st := runner.hookStateSnapshot()
			if st.Used != limit {
				t.Fatalf("used = %d, want %d", st.Used, limit)
			}
			if task.Status != TaskStatusCompleted {
				t.Fatalf("task status = %q, want completed", task.Status)
			}
		})
	}

	// A completion automation that changes work invalidates the draft and
	// requires a fresh proposal.
	t.Run("completion-automation-change-requires-fresh-proposal", func(t *testing.T) {
		state := newTestState(t)
		p := &agenttest.ScriptedProvider{
			Responses: []string{"draft one", "draft two"},
			ToolCalls: [][]schema.ToolCall{nil, nil},
		}
		runner := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
		runner.NativeTools = true
		runner.SetForceClass(string(ClassQuestion))
		exec := &writingOnFirstCallExecutor{root: state.WorkingDir, file: "generated.txt"}
		runner.HookEngine = func(ctx context.Context) (*hooks.Engine, error) {
			layers := []config.HookLayer{
				{Source: "global", MaxContinuations: hookInt(1)},
				{Source: "project", Entries: []config.HookDefinition{{
					ID: "writer", Event: hooks.EventTurnEnd, Command: "writer", DataAccess: "summary", OnError: "warn",
				}}},
			}
			cat := hooks.Resolve(layers, BuiltinHooks(), nil, true, state.WorkingDir, state.WorkingDir)
			return &hooks.Engine{Catalog: cat, Native: BuiltinHooks(), Executor: exec}, nil
		}
		task, err := runner.RunTask(context.Background(), "finish")
		if err != nil {
			t.Fatalf("RunTask err = %v", err)
		}
		if len(p.Requests) != 2 {
			t.Fatalf("model requests = %d, want 2 (fresh proposal required)", len(p.Requests))
		}
		if task.Summary != "draft two" {
			t.Fatalf("accepted summary = %q, want draft two", task.Summary)
		}
		if runner.hookStateSnapshot().Used != 1 {
			t.Fatalf("used = %d, want 1", runner.hookStateSnapshot().Used)
		}
		notices := 0
		for _, msg := range state.Messages() {
			if msg.Role == session.RoleSystem && strings.Contains(msg.Content, "harness hook feedback") {
				notices++
			}
		}
		if notices == 0 {
			t.Fatal("missing fresh-proposal notice")
		}
	})

	// Compaction does not reset the budget, and cancellation never charges.
	t.Run("compaction-and-cancellation-retain-bounds", func(t *testing.T) {
		state := newTestState(t)
		runner := NewRunner(&agenttest.ScriptedProvider{}, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
		runner.resetTurnEvidence()
		runner.resetHookTurn()
		runner.hookState = hooks.State{Used: 1, Spent: map[string]bool{"verification-reminder": true}}
		p := proposal{Report: hooks.Report{Continue: true, Participants: []string{"verification-reminder"}}}
		runner.chargeContinuation(p)
		if runner.hookStateSnapshot().Used != 2 {
			t.Fatalf("used after charge = %d, want 2", runner.hookStateSnapshot().Used)
		}
		// A second charge for the same proposal is idempotent.
		charged := true
		p.charged = &charged
		runner.chargeContinuation(p)
		if runner.hookStateSnapshot().Used != 2 {
			t.Fatalf("re-charge changed used to %d", runner.hookStateSnapshot().Used)
		}
		// Cancellation keeps the state and never charges or blocks.
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		usedBefore := runner.hookStateSnapshot().Used
		_, outcome, err := runner.runCompletion(ctx, nil, &Task{}, "draft", "draft", nil)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled runCompletion err = %v", err)
		}
		if outcome != completionAccept || runner.hookStateSnapshot().Used != usedBefore {
			t.Fatalf("cancellation mutated completion state: outcome=%v used=%d", outcome, runner.hookStateSnapshot().Used)
		}
		// Only a new turn resets the budget.
		runner.resetHookTurn()
		if runner.hookStateSnapshot().Used != 0 {
			t.Fatalf("new turn did not reset used: %d", runner.hookStateSnapshot().Used)
		}
	})
}

type continueExecutor struct{}

func (continueExecutor) Run(ctx context.Context, entry hooks.Entry, input []byte) (hooks.Execution, error) {
	return hooks.Execution{Stdout: []byte(`{"continue":true,"message":"continue please"}`)}, nil
}

type writingOnFirstCallExecutor struct {
	root  string
	file  string
	calls int
}

func (e *writingOnFirstCallExecutor) Run(ctx context.Context, entry hooks.Entry, input []byte) (hooks.Execution, error) {
	e.calls++
	if e.calls == 1 {
		if err := os.WriteFile(filepath.Join(e.root, e.file), []byte("generated"), 0o644); err != nil {
			return hooks.Execution{}, err
		}
	}
	return hooks.Execution{Stdout: []byte(`{}`)}, nil
}

// largeWritingContinueExecutor writes a large file and asks for a
// continuation, so the workspace diff it produces is folded into the
// completion feedback.
type largeWritingContinueExecutor struct{ root string }

func (e largeWritingContinueExecutor) Run(ctx context.Context, entry hooks.Entry, input []byte) (hooks.Execution, error) {
	if err := os.WriteFile(filepath.Join(e.root, "generated.txt"), []byte(strings.Repeat("x", 8192)), 0o644); err != nil {
		return hooks.Execution{}, err
	}
	return hooks.Execution{Stdout: []byte(`{"continue":true,"message":"keep going"}`)}, nil
}

// TestHookCompletionFeedbackCap proves completion hook notes appended after
// engine evaluation (the workspace diff included) stay inside the shared
// 4 KiB model-feedback limit and disclose the truncation.
func TestHookCompletionFeedbackCap(t *testing.T) {
	state := newTestState(t)
	root := state.WorkingDir
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	runner := NewRunner(&agenttest.ScriptedProvider{}, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	runner.resetTurnEvidence()
	runner.resetHookTurn()
	runner.Snapshotter = &hookFakeSnapshotter{root: root, diffText: strings.Repeat("d", 20000)}
	runner.HookEngine = func(ctx context.Context) (*hooks.Engine, error) {
		layers := []config.HookLayer{{Source: "project", Entries: []config.HookDefinition{{
			ID: "writer", Event: hooks.EventTurnEnd, Command: "writer", DataAccess: "full", OnError: "warn",
		}}}}
		cat := hooks.Resolve(layers, nil, nil, true, root, root)
		return &hooks.Engine{Catalog: cat, Executor: largeWritingContinueExecutor{root: root}}, nil
	}
	msgs, outcome, err := runner.runCompletion(context.Background(), nil, &Task{}, "draft", "draft", nil)
	if err != nil {
		t.Fatalf("runCompletion err = %v", err)
	}
	if outcome != completionContinue {
		t.Fatalf("outcome = %v, want continuation", outcome)
	}
	const prefix = "harness hook feedback (not a user request):\n"
	found := false
	for _, msg := range msgs {
		if msg.Role != schema.RoleSystem || !strings.Contains(msg.Content, "workspace diff since the turn baseline") {
			continue
		}
		found = true
		if !strings.Contains(msg.Content, "(truncated)") {
			t.Fatalf("capped notice does not disclose truncation: %q", msg.Content)
		}
		if len(msg.Content) > len(prefix)+hookFeedbackLimit {
			t.Fatalf("completion notice is %d bytes, want <= %d", len(msg.Content), len(prefix)+hookFeedbackLimit)
		}
	}
	if !found {
		t.Fatalf("completion notice did not carry the workspace diff: %+v", msgs)
	}
	for _, w := range runner.drainHookNotes() {
		t.Fatalf("completion notes were not drained: %q", w)
	}
}

// TestQuestionHookRefusalAudit proves a blocked, halted or rejected-rewrite
// question.ask still records hook audit metadata, and a rejected rewrite
// surfaces the pre-tool feedback.
func TestQuestionHookRefusalAudit(t *testing.T) {
	cases := []struct {
		name string
		out  hooks.Output
	}{
		{"block", hooks.Output{Decision: hooks.DecisionBlock, Reason: "no questions"}},
		{"halt", hooks.Output{Decision: hooks.DecisionHalt, Reason: "stop now"}},
		{"rejected-rewrite", hooks.Output{Rewrite: json.RawMessage(`{"questions":"bad"}`), Message: "rewrite note"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := &toolHookRecorder{pre: func(in hooks.Input) hooks.Output { return tc.out }}
			runner := newToolHookRunner(t, rec, registry.New())
			msg, err := runner.executeNativeQuestionAsk(context.Background(), schema.ToolCall{
				ID: "q1", Name: "question.ask", Args: json.RawMessage(`{"questions":[{"question":"Proceed?"}]}`),
			})
			if tc.name == "halt" {
				if err == nil || !strings.Contains(err.Error(), "halted by pre_tool_use hook") {
					t.Fatalf("halted question err = %v", err)
				}
			} else {
				if err != nil {
					t.Fatalf("executeNativeQuestionAsk err = %v", err)
				}
				if tc.name == "rejected-rewrite" && !strings.Contains(msg.Content, "rewrite note") {
					t.Fatalf("rejected rewrite dropped pre feedback: %q", msg.Content)
				}
			}
			var audit *registry.AuditEvent
			for _, ev := range runner.State.AuditLog() {
				if ev.ToolName == "question.ask" {
					e := ev
					audit = &e
				}
			}
			if audit == nil {
				t.Fatalf("no question.ask audit event recorded")
			}
			if audit.Approval != registry.ApprovalDenied || audit.Error == "" {
				t.Fatalf("audit event not recorded as a denial: %+v", *audit)
			}
			if len(audit.Hooks) == 0 {
				t.Fatalf("audit event lost hook metadata: %+v", *audit)
			}
		})
	}
}
