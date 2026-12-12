package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"marshal/internal/agent/agenttest"
	"marshal/internal/app/config"
	"marshal/internal/llm/schema"
	"marshal/internal/tools/policy"
	"marshal/internal/tools/registry"
)

// TestRunnerCopyFromConcurrentWithRunTask is the live-reload race guard.
//
// app.reloadAgentRuntime installs a rebuilt configuration into the live runner
// while a turn may be running: the turn's own goroutine reads the reloadable
// fields and passes the same runner to its parallel tool workers, which read
// them too. This drives both sides at once under -race: three turns, each
// running a batch of read-only tool calls concurrently, against a reload loop
// handing a rebuilt runner to the live one.
//
// Without the reload lock, -race reports races on the runner's fields (provider,
// registry, policy, route resolver, limits, ...). With it, an install lands at
// the turn boundary, which is also the documented contract: a reload changes
// FUTURE turns.
func TestRunnerCopyFromConcurrentWithRunTask(t *testing.T) {
	reg := registry.New()
	registerFakeRead(t, reg, false)
	state := newTestState(t)

	// A batch of read-only calls so the turn really executes tools on several
	// goroutines while the reload loop is folding fields into the runner.
	calls := make([]schema.ToolCall, 6)
	for i := range calls {
		calls[i] = schema.ToolCall{
			ID:   fmt.Sprintf("c%d", i),
			Name: "file.read",
			Args: json.RawMessage(fmt.Sprintf(`{"path":"f%d.go"}`, i)),
		}
	}
	// The provider is shared by the live and rebuilt runners so the reload
	// cannot perturb the scripted response sequence mid-test.
	provider := &agenttest.ScriptedProvider{
		Responses:     []string{"", "", "done"},
		ToolCalls:     [][]schema.ToolCall{calls, calls[:3], nil},
		FinishReasons: []string{"tool_calls", "tool_calls", "stop"},
	}

	runner := NewRunner(provider, reg, policy.NewEngine(&config.Config{}, nil), state, "live-model")
	runner.NativeTools = true

	// The configuration a reload would install: same conversation, new route.
	rebuilt := NewRunner(provider, reg, policy.NewEngine(&config.Config{}, nil), state, "reloaded-model")
	rebuilt.NativeTools = true
	rebuilt.MaxToolIterations = 3

	stop := make(chan struct{})
	var reloads int64
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				runner.InstallReload(rebuilt, nil)
				atomic.AddInt64(&reloads, 1)
			}
		}
	}()

	for i := 0; i < 3; i++ {
		if _, err := runner.RunTask(context.Background(), fmt.Sprintf("read the files %d", i)); err != nil {
			close(stop)
			wg.Wait()
			t.Fatalf("RunTask %d under a concurrent reload: %v", i, err)
		}
	}
	close(stop)
	wg.Wait()

	if atomic.LoadInt64(&reloads) == 0 {
		t.Fatal("the reload loop never handed an install over")
	}

	// The live runner survived the concurrent phase and still runs a turn.
	if _, err := runner.RunTask(context.Background(), "final turn"); err != nil {
		t.Fatalf("RunTask after the concurrent reload phase: %v", err)
	}
	if got := runner.Model; got != "reloaded-model" {
		t.Fatalf("runner model = %q, want the rebuilt runner's (a completed reload must have landed)", got)
	}
}

// TestInstallReloadDoesNotWaitForTheTurn pins the fix for the reload deadlock.
//
// A turn can sit waiting for an access decision, and resolving that decision
// takes the runtime gates a reload holds. A reload that waited for the turn
// while holding them deadlocked with the prompt still on screen. InstallReload
// therefore never waits: the turn in flight finishes under the configuration it
// started with, and the install lands at the boundary it created.
func TestInstallReloadDoesNotWaitForTheTurn(t *testing.T) {
	reg := registry.New()
	state := newTestState(t)
	runner := NewRunner(nil, reg, policy.NewEngine(&config.Config{}, nil), state, "live-model")
	rebuilt := NewRunner(nil, reg, policy.NewEngine(&config.Config{}, nil), state, "reloaded-model")

	// Stand in for the turn in flight: RunTaskWithImages holds this for reading
	// for the whole turn, including while it waits for an approval.
	runner.reloadMu.RLock()
	installed := make(chan struct{})
	go func() {
		defer close(installed)
		runner.InstallReload(rebuilt, nil)
	}()
	select {
	case <-installed:
	case <-time.After(10 * time.Second):
		runner.reloadMu.RUnlock()
		t.Fatal("InstallReload waited for the turn in flight; that wait is the reload deadlock")
	}

	// The turn must read one consistent configuration for its whole duration.
	if got := runner.Model; got != "live-model" {
		runner.reloadMu.RUnlock()
		t.Fatalf("model while the turn runs = %q, want the configuration the turn started with", got)
	}
	runner.reloadMu.RUnlock()

	// The turn ends; the install it was waiting for lands there.
	runner.applyPendingReload()
	if got := runner.Model; got != "reloaded-model" {
		t.Fatalf("model after the turn boundary = %q, want the reloaded one", got)
	}

	// A second install with no turn running applies before it returns, so an
	// idle reload takes effect immediately.
	final := NewRunner(nil, reg, policy.NewEngine(&config.Config{}, nil), state, "idle-model")
	runner.InstallReload(final, nil)
	if got := runner.Model; got != "idle-model" {
		t.Fatalf("model after an idle install = %q, want the reloaded one", got)
	}
}

// TestCopyFromCarriesLiveRolloverProgress pins that adopting a rebuilt runner
// does not restart the generation's archive numbering or turn count.
//
// A rebuild's controller is attached to the generation as the rebuild found it.
// By the time it is adopted, the turn that was in flight may have archived into
// the generation and completed turns. Carrying the rebuild's captured position
// would number the next archived message onto a sequence the generation already
// used, and generation_turns has no uniqueness to catch it.
func TestCopyFromCarriesLiveRolloverProgress(t *testing.T) {
	state := newTestState(t)
	state.RestoreGeneration("gen-live", 1, "seed-live", 0)

	// The live controller has archived three wire messages and finished two
	// turns since the rebuild below was built.
	live := newTestController(true)
	if err := live.Archive(context.Background(), []schema.ChatMessage{
		{Role: schema.RoleUser, Content: "a"},
		{Role: schema.RoleAssistant, Content: "b"},
		{Role: schema.RoleUser, Content: "c"},
	}); err != nil {
		t.Fatalf("Archive: %v", err)
	}
	live.EndTurn()
	live.EndTurn()

	// The rebuild captured the generation with nothing archived yet.
	rebuiltCtrl := newTestController(true)
	rebuiltCtrl.Resume("gen-live", 1, "seed-live", 0, 0)

	runner := &Runner{Rollover: &Rollover{Controller: live, State: state}}
	rebuilt := &Runner{Rollover: &Rollover{Controller: rebuiltCtrl, State: state}}

	runner.CopyFrom(rebuilt)

	if runner.Rollover.Controller != rebuiltCtrl {
		t.Fatal("the rebuilt controller was not adopted")
	}
	turns, next := rebuiltCtrl.Progress()
	if turns != 2 || next != 3 {
		t.Fatalf("adopted controller progress = (%d, %d), want (2, 3) carried from the live one", turns, next)
	}
	if id, seq, seed := rebuiltCtrl.Current(); id != "gen-live" || seq != 1 || seed != "seed-live" {
		t.Fatalf("adopted controller generation = (%q, %d, %q), want the live session generation", id, seq, seed)
	}

	// The numbering continues where the live controller left off.
	if err := rebuiltCtrl.Archive(context.Background(), []schema.ChatMessage{{Role: schema.RoleUser, Content: "d"}}); err != nil {
		t.Fatalf("Archive on the adopted controller: %v", err)
	}
	if _, next := rebuiltCtrl.Progress(); next != 4 {
		t.Fatalf("archive position after adopting = %d, want 4", next)
	}
}
