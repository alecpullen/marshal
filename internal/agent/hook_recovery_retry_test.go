package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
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

// recoveryTestSnapshotter computes a stable content revision over the
// workspace, including new, dirty and deleted files.
type recoveryTestSnapshotter struct {
	root   string
	mu     sync.Mutex
	err    error
	empty  bool
	tracks int
}

func (s *recoveryTestSnapshotter) Track(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tracks++
	if s.err != nil {
		return "", s.err
	}
	if s.empty {
		return "", nil
	}
	files, err := scanWorkspaceFiles(s.root)
	if err != nil {
		return "", err
	}
	keys := make([]string, 0, len(files))
	for k := range files {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := sha256.New()
	for _, k := range keys {
		fmt.Fprintf(h, "%d:%s=%s;", len(k), k, files[k])
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (s *recoveryTestSnapshotter) Diff(ctx context.Context, hash string) (string, error) {
	return "", nil
}

func (s *recoveryTestSnapshotter) Restore(ctx context.Context, hash string) error { return nil }

// recoveryScriptExecutor runs a per-call script for an external hook entry.
type recoveryScriptExecutor struct {
	mu      sync.Mutex
	calls   int
	run     func(ctx context.Context, call int, entry hooks.Entry) (hooks.Execution, error)
	command []string
}

func (e *recoveryScriptExecutor) Run(ctx context.Context, entry hooks.Entry, input []byte) (hooks.Execution, error) {
	e.mu.Lock()
	e.calls++
	n := e.calls
	fn := e.run
	e.command = append(e.command, entry.Definition.Command)
	e.mu.Unlock()
	if fn == nil {
		return hooks.Execution{Stdout: []byte(`{}`)}, nil
	}
	return fn(ctx, n, entry)
}

func (e *recoveryScriptExecutor) callCount() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.calls
}

func (e *recoveryScriptExecutor) ranCommand(cmd string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, c := range e.command {
		if c == cmd {
			return true
		}
	}
	return false
}

type recoveryEnv struct {
	store    *recoveryTestStore
	state    *session.State
	provider *agenttest.ScriptedProvider
	exec     *recoveryScriptExecutor
	snap     Snapshotter

	mu     sync.Mutex
	layers []config.HookLayer
}

func (e *recoveryEnv) setLayers(layers []config.HookLayer) {
	e.mu.Lock()
	e.layers = layers
	e.mu.Unlock()
}

func (e *recoveryEnv) newRunner() *Runner {
	runner := NewRunner(e.provider, registry.New(), policy.NewEngine(&config.Config{}, nil), e.state, "test-model")
	runner.NativeTools = true
	runner.SetForceClass(string(ClassQuestion))
	if e.snap != nil {
		runner.Snapshotter = e.snap
	}
	runner.HookEngine = func(ctx context.Context) (*hooks.Engine, error) {
		e.mu.Lock()
		layers := append([]config.HookLayer(nil), e.layers...)
		e.mu.Unlock()
		cat := hooks.Resolve(layers, nil, nil, true, e.store.root, e.store.root)
		return &hooks.Engine{Catalog: cat, Executor: e.exec}, nil
	}
	return runner
}

func gateLayers(command string, enabled bool) []config.HookLayer {
	def := config.HookDefinition{
		ID: "gate", Event: hooks.EventTurnEnd, Command: command, DataAccess: "summary", OnError: "block",
	}
	if !enabled {
		off := false
		def.Enabled = &off
	}
	return []config.HookLayer{
		{Source: "global", MaxContinuations: hookInt(1)},
		{Source: "project", Entries: []config.HookDefinition{def}},
	}
}

func newRecoveryEnv(t *testing.T, responses []string) *recoveryEnv {
	t.Helper()
	store := newRecoveryTestStore(t)
	state := store.open()
	provider := &agenttest.ScriptedProvider{Responses: responses}
	toolCalls := make([][]schema.ToolCall, len(responses))
	provider.ToolCalls = toolCalls
	env := &recoveryEnv{
		store:    store,
		state:    state,
		provider: provider,
		exec:     &recoveryScriptExecutor{},
		snap:     &recoveryTestSnapshotter{root: store.root},
	}
	env.setLayers(gateLayers("gate", true))
	return env
}

func (e *recoveryEnv) blockTurn(t *testing.T) (turnID string, runner *Runner) {
	t.Helper()
	runner = e.newRunner()
	runner.resetTurnEvidence()
	runner.resetHookTurn()
	runner.setHookTurnAnchor()
	if _, err := runner.RunTask(context.Background(), "do the work"); !errors.Is(err, ErrCompletionBlocked) {
		t.Fatalf("RunTask err = %v, want ErrCompletionBlocked", err)
	}
	turnID, _, ok := e.state.LatestHookTurnAnchor()
	if !ok {
		t.Fatal("no turn anchor after block")
	}
	return turnID, runner
}

func finalMessagesWith(state *session.State, content string) int {
	n := 0
	for _, m := range state.Messages() {
		if m.Role == session.RoleAssistant && m.Final && m.Content == content {
			n++
		}
	}
	return n
}

func totalFinalMessages(state *session.State) int {
	n := 0
	for _, m := range state.Messages() {
		if m.Role == session.RoleAssistant && m.Final {
			n++
		}
	}
	return n
}

func failOnce(passAfter bool) func(context.Context, int, hooks.Entry) (hooks.Execution, error) {
	return func(ctx context.Context, call int, entry hooks.Entry) (hooks.Execution, error) {
		if call == 1 {
			return hooks.Execution{}, errors.New("required check failed")
		}
		if passAfter {
			return hooks.Execution{Stdout: []byte(`{}`)}, nil
		}
		return hooks.Execution{}, errors.New("required check failed again")
	}
}

func TestRetryCompletionMatrix(t *testing.T) {
	draft := "the preserved draft"

	t.Run("pass", func(t *testing.T) {
		env := newRecoveryEnv(t, []string{draft})
		env.exec.run = failOnce(true)
		turnID, runner := env.blockTurn(t)
		before := len(env.provider.Requests)

		if err := runner.RetryCompletion(context.Background(), turnID); err != nil {
			t.Fatalf("RetryCompletion err = %v", err)
		}
		if len(env.provider.Requests) != before {
			t.Fatalf("pass spent %d model calls, want 0", len(env.provider.Requests)-before)
		}
		if finalMessagesWith(env.state, draft) != 1 {
			t.Fatalf("accepted final messages = %d, want 1", finalMessagesWith(env.state, draft))
		}
		if env.exec.callCount() != 2 {
			t.Fatalf("hook executions = %d, want original + one retry", env.exec.callCount())
		}
		if _, err := env.state.RestoreHookTurn(turnID); err == nil {
			t.Fatal("private checkpoint survived settlement")
		}
	})

	t.Run("repeated failure", func(t *testing.T) {
		env := newRecoveryEnv(t, []string{draft})
		env.exec.run = failOnce(false)
		turnID, runner := env.blockTurn(t)
		before := len(env.provider.Requests)

		err := runner.RetryCompletion(context.Background(), turnID)
		if !errors.Is(err, ErrCompletionBlocked) {
			t.Fatalf("RetryCompletion err = %v, want ErrCompletionBlocked", err)
		}
		if len(env.provider.Requests) != before {
			t.Fatalf("repeated failure spent model calls")
		}
		if totalFinalMessages(env.state) != 0 {
			t.Fatalf("repeated failure accepted an answer")
		}
		if env.exec.callCount() != 2 {
			t.Fatalf("hook executions = %d, want failed check retried once", env.exec.callCount())
		}
	})

	t.Run("custom correction", func(t *testing.T) {
		env := newRecoveryEnv(t, []string{draft, "corrected answer"})
		env.exec.run = func(ctx context.Context, call int, entry hooks.Entry) (hooks.Execution, error) {
			if call == 1 {
				return hooks.Execution{}, errors.New("required check failed")
			}
			return hooks.Execution{Stdout: []byte(`{"continue":true,"message":"correct the answer"}`)}, nil
		}
		turnID, runner := env.blockTurn(t)
		before := len(env.provider.Requests)

		if err := runner.RetryCompletion(context.Background(), turnID); err != nil {
			t.Fatalf("RetryCompletion err = %v", err)
		}
		if len(env.provider.Requests) != before+1 {
			t.Fatalf("custom correction model calls = %d, want 1", len(env.provider.Requests)-before)
		}
		if finalMessagesWith(env.state, "corrected answer") != 1 {
			t.Fatalf("corrected answer not settled once: %+v", env.state.Messages())
		}
		if totalFinalMessages(env.state) != 1 {
			t.Fatalf("final messages = %d, want 1", totalFinalMessages(env.state))
		}
		if runner.hookStateSnapshot().Used != 1 {
			t.Fatalf("used = %d, want 1", runner.hookStateSnapshot().Used)
		}
	})

	t.Run("disable", func(t *testing.T) {
		env := newRecoveryEnv(t, []string{draft})
		env.exec.run = failOnce(true)
		turnID, runner := env.blockTurn(t)
		before := len(env.provider.Requests)

		env.setLayers(gateLayers("gate", false))
		if err := runner.RetryCompletion(context.Background(), turnID); err != nil {
			t.Fatalf("RetryCompletion err = %v", err)
		}
		if env.exec.callCount() != 1 {
			t.Fatalf("disabled hook still ran on retry: calls = %d", env.exec.callCount())
		}
		if len(env.provider.Requests) != before {
			t.Fatal("disabled requirement spent model calls")
		}
		if finalMessagesWith(env.state, draft) != 1 {
			t.Fatal("disabled requirement did not settle the unchanged draft")
		}
	})

	t.Run("changed command", func(t *testing.T) {
		env := newRecoveryEnv(t, []string{draft})
		remind := func(cmd string) config.HookDefinition {
			return config.HookDefinition{
				ID: "remind", Event: hooks.EventTurnEnd, Command: cmd, DataAccess: "summary", OnError: "warn",
			}
		}
		env.setLayers([]config.HookLayer{
			{Source: "global", MaxContinuations: hookInt(1)},
			{Source: "project", Entries: []config.HookDefinition{
				{ID: "gate", Event: hooks.EventTurnEnd, Command: "gate", DataAccess: "summary", OnError: "block"},
				remind("remind"),
			}},
		})
		env.exec.run = func(ctx context.Context, call int, entry hooks.Entry) (hooks.Execution, error) {
			switch entry.Definition.Command {
			case "gate":
				if call == 1 {
					return hooks.Execution{}, errors.New("required check failed")
				}
				return hooks.Execution{Stdout: []byte(`{}`)}, nil
			case "remind":
				return hooks.Execution{Stdout: []byte(`{"continue":true,"message":"please check"}`)}, nil
			case "remind-v2":
				return hooks.Execution{Stdout: []byte(`{}`)}, nil
			}
			return hooks.Execution{Stdout: []byte(`{}`)}, nil
		}
		turnID, runner := env.blockTurn(t)
		before := len(env.provider.Requests)

		// Change the previously successful reminder's command. Its old
		// successful finding must not be reused: the fresh evaluation passes
		// and the draft settles unchanged without inference.
		env.setLayers([]config.HookLayer{
			{Source: "global", MaxContinuations: hookInt(1)},
			{Source: "project", Entries: []config.HookDefinition{
				{ID: "gate", Event: hooks.EventTurnEnd, Command: "gate", DataAccess: "summary", OnError: "block"},
				remind("remind-v2"),
			}},
		})
		if err := runner.RetryCompletion(context.Background(), turnID); err != nil {
			t.Fatalf("RetryCompletion err = %v", err)
		}
		if !env.exec.ranCommand("remind-v2") {
			t.Fatal("changed command was not evaluated on retry")
		}
		if len(env.provider.Requests) != before {
			t.Fatalf("changed command reused stale finding and spent %d model calls", len(env.provider.Requests)-before)
		}
		if finalMessagesWith(env.state, draft) != 1 {
			t.Fatal("changed command did not settle the unchanged draft")
		}
	})

	t.Run("dirty workspace", func(t *testing.T) {
		env := newRecoveryEnv(t, []string{draft})
		env.exec.run = failOnce(true)
		turnID, runner := env.blockTurn(t)
		before := len(env.provider.Requests)

		if err := os.WriteFile(filepath.Join(env.store.root, "dirty.txt"), []byte("changed"), 0o644); err != nil {
			t.Fatal(err)
		}
		err := runner.RetryCompletion(context.Background(), turnID)
		if !errors.Is(err, ErrCompletionStale) {
			t.Fatalf("RetryCompletion err = %v, want ErrCompletionStale", err)
		}
		if totalFinalMessages(env.state) != 0 {
			t.Fatal("obsolete draft accepted after workspace change")
		}
		if len(env.provider.Requests) != before {
			t.Fatal("dirty workspace spent model calls")
		}
		if _, err := env.state.RestoreHookTurn(turnID); err != nil {
			t.Fatalf("blocked checkpoint lost after stale retry: %v", err)
		}
	})

	t.Run("missing snapshot", func(t *testing.T) {
		env := newRecoveryEnv(t, []string{draft})
		env.exec.run = failOnce(true)
		turnID, runner := env.blockTurn(t)
		before := len(env.provider.Requests)

		runner.Snapshotter = nil
		err := runner.RetryCompletion(context.Background(), turnID)
		if !errors.Is(err, ErrCompletionStale) {
			t.Fatalf("RetryCompletion err = %v, want ErrCompletionStale", err)
		}
		if totalFinalMessages(env.state) != 0 {
			t.Fatal("draft accepted without a comparable workspace")
		}
		if len(env.provider.Requests) != before {
			t.Fatal("missing snapshot spent model calls")
		}
	})

	t.Run("cancelled retry", func(t *testing.T) {
		env := newRecoveryEnv(t, []string{draft})
		ctx, cancel := context.WithCancel(context.Background())
		env.exec.run = func(c context.Context, call int, entry hooks.Entry) (hooks.Execution, error) {
			if call == 1 {
				return hooks.Execution{}, errors.New("required check failed")
			}
			cancel()
			return hooks.Execution{Stdout: []byte(`{}`)}, nil
		}
		turnID, runner := env.blockTurn(t)
		before := len(env.provider.Requests)

		err := runner.RetryCompletion(ctx, turnID)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("RetryCompletion err = %v, want context.Canceled", err)
		}
		if totalFinalMessages(env.state) != 0 {
			t.Fatal("cancelled retry accepted an answer")
		}
		if len(env.provider.Requests) != before {
			t.Fatal("cancelled retry spent model calls")
		}
		restored, rerr := env.state.RestoreHookTurn(turnID)
		if rerr != nil {
			t.Fatalf("cancelled retry lost checkpoint: %v", rerr)
		}
		var cp hookCheckpoint
		if err := json.Unmarshal(restored.Recovery, &cp); err != nil {
			t.Fatalf("decode checkpoint: %v", err)
		}
		if cp.Phase != "blocked" {
			t.Fatalf("cancelled retry phase = %q, want blocked", cp.Phase)
		}
	})

	t.Run("exhausted budget", func(t *testing.T) {
		env := newRecoveryEnv(t, []string{"first draft", "second draft"})
		env.exec.run = func(ctx context.Context, call int, entry hooks.Entry) (hooks.Execution, error) {
			switch call {
			case 1:
				return hooks.Execution{Stdout: []byte(`{"continue":true,"message":"check again"}`)}, nil
			case 2:
				return hooks.Execution{}, errors.New("required check failed")
			default:
				return hooks.Execution{Stdout: []byte(`{}`)}, nil
			}
		}
		turnID, runner := env.blockTurn(t)
		if runner.hookStateSnapshot().Used != 1 {
			t.Fatalf("used before retry = %d, want 1", runner.hookStateSnapshot().Used)
		}
		before := len(env.provider.Requests)

		if err := runner.RetryCompletion(context.Background(), turnID); err != nil {
			t.Fatalf("RetryCompletion err = %v", err)
		}
		if len(env.provider.Requests) != before {
			t.Fatalf("exhausted budget spent %d model calls, want 0", len(env.provider.Requests)-before)
		}
		if finalMessagesWith(env.state, "second draft") != 1 {
			t.Fatalf("second draft not settled unchanged: %+v", env.state.Messages())
		}
	})

	t.Run("reopen keeps activity", func(t *testing.T) {
		env := newRecoveryEnv(t, []string{draft})
		env.exec.run = failOnce(true)
		turnID, _ := env.blockTurn(t)

		beforeView := env.state.HookTurns()[turnID]
		var beforeActivity []hookPublicActivity
		if err := json.Unmarshal(beforeView.Activity, &beforeActivity); err != nil {
			t.Fatalf("decode blocked activity: %v", err)
		}
		if len(beforeActivity) == 0 {
			t.Fatal("blocked turn recorded no activity")
		}

		reopened := env.store.open()
		env.state = reopened
		runner2 := env.newRunner()
		runner2.resetTurnEvidence()
		runner2.resetHookTurn()
		runner2.setHookTurnAnchor()
		if err := runner2.RetryCompletion(context.Background(), turnID); err != nil {
			t.Fatalf("reopen retry err = %v", err)
		}

		afterView, ok := reopened.HookTurns()[turnID]
		if !ok {
			t.Fatalf("settled turn missing from HookTurns: %v", turnID)
		}
		var afterActivity []hookPublicActivity
		if err := json.Unmarshal(afterView.Activity, &afterActivity); err != nil {
			t.Fatalf("decode settled activity: %v", err)
		}
		if len(afterActivity) <= len(beforeActivity) {
			t.Fatalf("reopen retry erased activity: before %d entries, after %d", len(beforeActivity), len(afterActivity))
		}
		for i, want := range beforeActivity {
			got := afterActivity[i]
			if got.TurnID != want.TurnID || got.ID != want.ID || got.Time != want.Time || got.Reason != want.Reason {
				t.Fatalf("activity[%d] changed across reconnect: got %+v want %+v", i, got, want)
			}
		}
	})

	t.Run("live turn ownership", func(t *testing.T) {
		env := newRecoveryEnv(t, []string{draft})
		env.exec.run = failOnce(true)
		turnID, runner := env.blockTurn(t)

		release, claimed := env.state.ClaimRun()
		if !claimed {
			t.Fatal("claiming the free run slot failed")
		}
		err := runner.RetryCompletion(context.Background(), turnID)
		if !errors.Is(err, ErrCompletionBusy) {
			release()
			t.Fatalf("retry during a live run = %v, want ErrCompletionBusy", err)
		}
		release()
		if err := runner.RetryCompletion(context.Background(), turnID); err != nil {
			t.Fatalf("retry after release err = %v", err)
		}
	})
}

func TestRetryCompletionRace(t *testing.T) {
	draft := "race draft"

	t.Run("concurrent clients", func(t *testing.T) {
		env := newRecoveryEnv(t, []string{draft})
		env.exec.run = func(ctx context.Context, call int, entry hooks.Entry) (hooks.Execution, error) {
			if call == 1 {
				return hooks.Execution{}, errors.New("required check failed")
			}
			time.Sleep(25 * time.Millisecond)
			return hooks.Execution{Stdout: []byte(`{}`)}, nil
		}
		turnID, runner := env.blockTurn(t)

		var wg sync.WaitGroup
		errs := make([]error, 2)
		start := make(chan struct{})
		for i := 0; i < 2; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				<-start
				errs[i] = runner.RetryCompletion(context.Background(), turnID)
			}(i)
		}
		close(start)
		wg.Wait()

		successes, busy := 0, 0
		for _, err := range errs {
			switch {
			case err == nil:
				successes++
			case errors.Is(err, ErrCompletionBusy):
				busy++
			default:
				t.Fatalf("unexpected retry error: %v", err)
			}
		}
		if successes != 1 || busy != 1 {
			t.Fatalf("concurrent retry results: %d successes, %d busy; want 1 and 1 (%v)", successes, busy, errs)
		}
		if env.exec.callCount() != 2 {
			t.Fatalf("hook launches = %d, want 2 total (original + one retry)", env.exec.callCount())
		}
		if finalMessagesWith(env.state, draft) != 1 {
			t.Fatalf("final messages = %d, want 1", finalMessagesWith(env.state, draft))
		}
	})

	t.Run("changed leaf", func(t *testing.T) {
		env := newRecoveryEnv(t, []string{draft})
		env.exec.run = failOnce(true)
		turnID, runner := env.blockTurn(t)
		before := len(env.provider.Requests)

		env.state.AddMessage(session.RoleUser, "follow up", session.ContentTypePlain)
		err := runner.RetryCompletion(context.Background(), turnID)
		if !errors.Is(err, ErrCompletionStale) {
			t.Fatalf("RetryCompletion err = %v, want ErrCompletionStale", err)
		}
		if env.exec.callCount() != 1 {
			t.Fatalf("stale leaf retry launched hook commands: calls = %d", env.exec.callCount())
		}
		if len(env.provider.Requests) != before {
			t.Fatal("stale leaf retry spent model calls")
		}
		if totalFinalMessages(env.state) != 0 {
			t.Fatal("stale leaf accepted the old draft")
		}
	})

	t.Run("reopen after append", func(t *testing.T) {
		env := newRecoveryEnv(t, []string{draft})
		env.exec.run = failOnce(true)
		turnID, runner := env.blockTurn(t)
		if err := runner.RetryCompletion(context.Background(), turnID); err != nil {
			t.Fatalf("RetryCompletion err = %v", err)
		}
		if finalMessagesWith(env.state, draft) != 1 {
			t.Fatalf("final messages after retry = %d, want 1", finalMessagesWith(env.state, draft))
		}
		callsAfterRetry := env.exec.callCount()
		requestsAfterRetry := len(env.provider.Requests)

		reopened := env.store.open()
		env.state = reopened
		runner2 := env.newRunner()
		runner2.resetTurnEvidence()
		runner2.resetHookTurn()
		runner2.setHookTurnAnchor()
		if err := runner2.RetryCompletion(context.Background(), turnID); err == nil {
			t.Fatal("retry of an already-settled turn succeeded")
		}
		if env.exec.callCount() != callsAfterRetry {
			t.Fatalf("reopen retry launched hooks: %d -> %d", callsAfterRetry, env.exec.callCount())
		}
		if len(env.provider.Requests) != requestsAfterRetry {
			t.Fatal("reopen retry spent model calls")
		}
		if finalMessagesWith(reopened, draft) != 1 {
			t.Fatalf("reopened final messages = %d, want 1", finalMessagesWith(reopened, draft))
		}
	})

	t.Run("reopen settling reconciles without duplicate", func(t *testing.T) {
		env := newRecoveryEnv(t, []string{draft})
		env.exec.run = failOnce(true)
		turnID, _ := env.blockTurn(t)
		// Simulate a crash after the settling checkpoint and the final append:
		// mark the turn settling with the draft, append the final once, then
		// reopen and retry.
		restored, err := env.state.RestoreHookTurn(turnID)
		if err != nil {
			t.Fatalf("RestoreHookTurn: %v", err)
		}
		var cp hookCheckpoint
		if err := json.Unmarshal(restored.Recovery, &cp); err != nil {
			t.Fatal(err)
		}
		cp.Phase = "settling"
		cp.Draft = draft
		settling, _ := json.Marshal(cp)
		viewKeep := env.state.HookTurns()[turnID]
		if _, err := env.state.StoreHookTurn(db.HookTurn{
			SessionID:     env.store.sessionID,
			TurnID:        turnID,
			UserMessageID: restored.UserMessageID,
			Revision:      restored.Revision,
			Public:        restored.Public,
			Recovery:      settling,
		}, viewKeep); err != nil {
			t.Fatalf("store settling: %v", err)
		}
		env.state.AddMessageFinal(session.RoleAssistant, draft, session.ContentTypeMarkdown)
		callsBefore := env.exec.callCount()

		reopened := env.store.open()
		env.state = reopened
		runner2 := env.newRunner()
		runner2.resetTurnEvidence()
		runner2.resetHookTurn()
		runner2.setHookTurnAnchor()
		if err := runner2.RetryCompletion(context.Background(), turnID); err != nil {
			t.Fatalf("reconcile retry err = %v", err)
		}
		if env.exec.callCount() != callsBefore {
			t.Fatal("settling reconciliation launched hooks")
		}
		if finalMessagesWith(reopened, draft) != 1 {
			t.Fatalf("settling reconciliation duplicated final: %d", finalMessagesWith(reopened, draft))
		}
	})
}
