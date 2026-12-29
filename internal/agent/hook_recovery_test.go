package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"marshal/internal/agent/agenttest"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/db"
	"marshal/internal/hooks"
	"marshal/internal/llm/schema"
	"marshal/internal/tools/policy"
	"marshal/internal/tools/registry"
)

type recoveryTestStore struct {
	t         *testing.T
	db        *db.DB
	sessionID string
	root      string
	logger    *slog.Logger
}

func newRecoveryTestStore(t *testing.T) *recoveryTestStore {
	t.Helper()
	conn, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	root := t.TempDir()
	projectID, err := conn.GetOrCreateProject(root, "repo")
	if err != nil {
		t.Fatalf("GetOrCreateProject: %v", err)
	}
	sid := "recovery-session"
	if err := conn.CreateSession(sid, projectID, "hooks", time.Now().UTC()); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	return &recoveryTestStore{
		t:         t,
		db:        conn,
		sessionID: sid,
		root:      root,
		logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

func (f *recoveryTestStore) open() *session.State {
	f.t.Helper()
	return session.New(config.Default(), f.root, time.Unix(100, 0), session.Persistence{
		DB: f.db, SessionID: f.sessionID, Logger: f.logger,
	})
}

func recoveryRegistry(failCommands map[string]bool, failExit int) *registry.Registry {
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
			var args struct {
				Command string `json:"command"`
			}
			_ = json.Unmarshal(call.Args, &args)
			if failCommands == nil || failCommands[args.Command] {
				code := failExit
				return registry.ToolResult{Summary: "tests failed", CommandExitCode: &code}, fmt.Errorf("tests failed")
			}
			code := 0
			return registry.ToolResult{Summary: "tests passed", CommandExitCode: &code}, nil
		},
	})
	return reg
}

type recoveryFailingExecutor struct {
	calls int
	err   error
}

func (e *recoveryFailingExecutor) Run(ctx context.Context, entry hooks.Entry, input []byte) (hooks.Execution, error) {
	e.calls++
	return hooks.Execution{}, e.err
}

type recoveryOKExecutor struct {
	calls int
}

func (e *recoveryOKExecutor) Run(ctx context.Context, entry hooks.Entry, input []byte) (hooks.Execution, error) {
	e.calls++
	return hooks.Execution{Stdout: []byte(`{}`)}, nil
}

func TestHookBlockedCheckpoint(t *testing.T) {
	store := newRecoveryTestStore(t)
	state := store.open()
	const draft = "DRAFT-SECRET-7f3a: I fixed the two failing packages and everything is green."
	const leaked = "sk-abcdef1234567890ABCDEF"
	secretErr := errors.New("required completion check failed with key " + leaked)

	responses := []string{"", "", "", draft}
	toolCalls := [][]schema.ToolCall{
		{{ID: "w1", Name: "file.write", Args: json.RawMessage(`{"path":"a.go"}`)}},
		{{ID: "t1", Name: "test.run", Args: json.RawMessage(`{"command":"go test ./pkg/a"}`)}},
		{{ID: "t2", Name: "test.run", Args: json.RawMessage(`{"command":"go test ./pkg/b"}`)}},
		nil,
	}
	p := &agenttest.ScriptedProvider{Responses: responses, ToolCalls: toolCalls}
	runner := NewRunner(p, recoveryRegistry(nil, 1), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	runner.NativeTools = true
	runner.SetForceClass(string(ClassQuestion))
	exec := &recoveryFailingExecutor{err: secretErr}
	runner.HookEngine = func(ctx context.Context) (*hooks.Engine, error) {
		layers := []config.HookLayer{
			{Source: "global", MaxContinuations: hookInt(1)},
			{Source: "project", Entries: []config.HookDefinition{{
				ID: "required-check", Event: hooks.EventTurnEnd, Command: "check", DataAccess: "summary", OnError: "block",
			}}},
		}
		cat := hooks.Resolve(layers, BuiltinHooks(), nil, true, store.root, store.root)
		return &hooks.Engine{Catalog: cat, Native: BuiltinHooks(), Executor: exec}, nil
	}

	task, err := runner.RunTask(context.Background(), "fix the packages")
	if !errors.Is(err, ErrCompletionBlocked) {
		t.Fatalf("RunTask err = %v, want ErrCompletionBlocked", err)
	}
	if task.Status != TaskStatusBlocked || task.Summary != "" {
		t.Fatalf("task = status %q summary %q, want blocked with no summary", task.Status, task.Summary)
	}
	if exec.calls == 0 {
		t.Fatal("required completion check never ran")
	}

	// No accepted answer, and the draft never entered conversation history.
	for _, m := range state.Messages() {
		if m.Role == session.RoleAssistant && strings.Contains(m.Content, "DRAFT-SECRET") {
			t.Fatalf("draft published as accepted/message history: %+v", m)
		}
		if m.Role == session.RoleAssistant && m.Final {
			t.Fatalf("blocked turn recorded a final assistant answer: %+v", m)
		}
	}

	turnID, _, ok := state.LatestHookTurnAnchor()
	if !ok {
		t.Fatal("no turn anchor")
	}
	turns := state.HookTurns()
	view, ok := turns[turnID]
	if !ok {
		t.Fatalf("HookTurns missing %s: %+v", turnID, turns)
	}

	// Public evidence records both failed checks.
	var ev hookPublicEvidence
	if err := json.Unmarshal(view.Evidence, &ev); err != nil {
		t.Fatalf("decode evidence: %v (%s)", err, view.Evidence)
	}
	if ev.Summary != statusFailed {
		t.Fatalf("evidence summary = %q, want failed", ev.Summary)
	}
	if len(ev.Checks) != 2 {
		t.Fatalf("public checks = %d, want 2: %s", len(ev.Checks), view.Evidence)
	}
	for _, c := range ev.Checks {
		if c.Outcome != outcomeFailed || c.ExitCode == nil || *c.ExitCode != 1 {
			t.Fatalf("public check = %+v, want failed exit 1", c)
		}
		if c.DisplayCommand == "" || c.Identity == "" {
			t.Fatalf("public check missing display/identity: %+v", c)
		}
	}

	// Blocked view carries the full draft and retry marker.
	var blocked hookPublicBlocked
	if err := json.Unmarshal(view.Blocked, &blocked); err != nil {
		t.Fatalf("decode blocked: %v (%s)", err, view.Blocked)
	}
	if blocked.Draft != draft || !blocked.CanRetry || blocked.TurnID != turnID {
		t.Fatalf("blocked view = %+v", blocked)
	}
	foundFailed := false
	for _, f := range blocked.Failed {
		if f.Source == "project" && f.ID == "required-check" {
			foundFailed = true
		}
	}
	if !foundFailed {
		t.Fatalf("blocked failed list = %+v, want project:required-check", blocked.Failed)
	}

	// Activity is redacted and never carries output, arguments or the draft.
	var activity []hookPublicActivity
	if err := json.Unmarshal(view.Activity, &activity); err != nil {
		t.Fatalf("decode activity: %v (%s)", err, view.Activity)
	}
	if len(activity) == 0 {
		t.Fatal("activity is empty")
	}
	if strings.Contains(string(view.Activity), leaked) {
		t.Fatalf("activity leaked secret: %s", view.Activity)
	}
	if strings.Contains(string(view.Activity), "DRAFT-SECRET") {
		t.Fatalf("activity exposed draft: %s", view.Activity)
	}
	if !strings.Contains(string(view.Activity), "[REDACTED]") {
		t.Fatalf("activity reason not redacted: %s", view.Activity)
	}
	for _, a := range activity {
		if a.TurnID != turnID || a.Time == "" || a.Event != hooks.EventTurnEnd {
			t.Fatalf("activity record = %+v", a)
		}
	}

	// Private checkpoint holds draft, failures, retained budget and the pending
	// built-in reminder finding.
	restored, err := state.RestoreHookTurn(turnID)
	if err != nil {
		t.Fatalf("RestoreHookTurn: %v", err)
	}
	var cp hookCheckpoint
	if err := json.Unmarshal(restored.Recovery, &cp); err != nil {
		t.Fatalf("decode recovery: %v", err)
	}
	if cp.Draft != draft || cp.Phase != "blocked" {
		t.Fatalf("checkpoint = phase %q draft %q", cp.Phase, cp.Draft)
	}
	if cp.State.Used != 0 {
		t.Fatalf("blocked completion spent budget: used = %d, want 0", cp.State.Used)
	}
	if len(cp.Ledger.Checks) != 2 {
		t.Fatalf("checkpoint ledger checks = %d, want 2", len(cp.Ledger.Checks))
	}
	pendingReminder := false
	for _, f := range cp.Findings {
		if f.Key.ID == "unresolved-verification-failures" {
			pendingReminder = true
		}
	}
	if !pendingReminder {
		t.Fatalf("checkpoint findings missing pending reminder: %+v", cp.Findings)
	}
	if len(cp.Failed) == 0 {
		t.Fatal("checkpoint lost failed hook IDs")
	}

	// Reopening restores the same blocked state and full draft.
	reopened := store.open()
	reopenedTurns := reopened.HookTurns()
	reopenedView, ok := reopenedTurns[turnID]
	if !ok {
		t.Fatalf("reopened HookTurns missing %s", turnID)
	}
	var reopenedBlocked hookPublicBlocked
	if err := json.Unmarshal(reopenedView.Blocked, &reopenedBlocked); err != nil {
		t.Fatalf("decode reopened blocked: %v", err)
	}
	if reopenedBlocked.Draft != draft || !reopenedBlocked.CanRetry {
		t.Fatalf("reopened blocked view = %+v", reopenedBlocked)
	}
	restoredAgain, err := reopened.RestoreHookTurn(turnID)
	if err != nil {
		t.Fatalf("reopened RestoreHookTurn: %v", err)
	}
	var cpAgain hookCheckpoint
	if err := json.Unmarshal(restoredAgain.Recovery, &cpAgain); err != nil {
		t.Fatalf("decode reopened recovery: %v", err)
	}
	if cpAgain.Draft != draft || cpAgain.State.Used != 0 {
		t.Fatalf("reopened checkpoint = %+v", cpAgain)
	}
}

func TestHookEvidenceWithoutHandlers(t *testing.T) {
	store := newRecoveryTestStore(t)
	state := store.open()
	// Master switch off: no hook handler is active, yet observation records
	// both the passed check and the later change that makes it stale.
	responses := []string{"", "", "", "", "done"}
	toolCalls := [][]schema.ToolCall{
		{{ID: "w1", Name: "file.write", Args: json.RawMessage(`{"path":"a.go"}`)}},
		{{ID: "t1", Name: "test.run", Args: json.RawMessage(`{"command":"go test ./..."}`)}},
		{{ID: "w2", Name: "file.write", Args: json.RawMessage(`{"path":"a.go"}`)}},
		{{ID: "w3", Name: "file.write", Args: json.RawMessage(`{"path":"b.go"}`)}},
		nil,
	}
	p := &agenttest.ScriptedProvider{Responses: responses, ToolCalls: toolCalls}
	runner := NewRunner(p, recoveryRegistry(map[string]bool{}, 0), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	runner.NativeTools = true
	runner.SetForceClass(string(ClassQuestion))
	runner.HookEngine = func(ctx context.Context) (*hooks.Engine, error) {
		off := false
		cat := hooks.Resolve([]config.HookLayer{{Source: "global", Enabled: &off}}, BuiltinHooks(), nil, true, store.root, store.root)
		return &hooks.Engine{Catalog: cat, Native: BuiltinHooks()}, nil
	}

	task, err := runner.RunTask(context.Background(), "change and check")
	if err != nil {
		t.Fatalf("RunTask err = %v", err)
	}
	if task.Status != TaskStatusCompleted {
		t.Fatalf("task status = %q, want completed", task.Status)
	}

	turnID, _, ok := state.LatestHookTurnAnchor()
	if !ok {
		t.Fatal("no turn anchor")
	}
	view, ok := state.HookTurns()[turnID]
	if !ok {
		t.Fatalf("HookTurns missing %s with hooks disabled", turnID)
	}
	var ev hookPublicEvidence
	if err := json.Unmarshal(view.Evidence, &ev); err != nil {
		t.Fatalf("decode evidence: %v (%s)", err, view.Evidence)
	}
	if len(ev.Checks) != 1 {
		t.Fatalf("public checks = %d, want 1: %s", len(ev.Checks), view.Evidence)
	}
	if ev.Checks[0].Outcome != outcomePassed {
		t.Fatalf("check outcome = %q, want passed", ev.Checks[0].Outcome)
	}
	if ev.Freshness != "stale" {
		t.Fatalf("freshness = %q, want stale after a later change", ev.Freshness)
	}
	if ev.Summary != statusUnverified {
		t.Fatalf("summary = %q, want unverified", ev.Summary)
	}
	if len(ev.ChangesSince) == 0 {
		t.Fatalf("changesSince empty: %s", view.Evidence)
	}
}
