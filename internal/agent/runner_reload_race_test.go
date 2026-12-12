package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"marshal/internal/agent/agenttest"
	"marshal/internal/app/config"
	"marshal/internal/llm/schema"
	"marshal/internal/tools/policy"
	"marshal/internal/tools/registry"
)

// TestRunnerCopyFromConcurrentWithRunTask is the live-reload race guard.
//
// app.reloadAgentRuntime mutates the live runner in place with CopyFrom while a
// turn may be running: the turn's own goroutine reads the reloadable fields and
// passes the same runner to its parallel tool workers, which read them too. This
// drives both sides at once under -race: three turns, each running a batch of
// read-only tool calls concurrently, against a reload loop folding a rebuilt
// runner into the live one.
//
// Without the reload lock, -race reports races on the runner's fields (provider,
// registry, policy, route resolver, limits, ...). With it, a reload waits for the
// turn in flight and applies at the turn boundary, which is also the documented
// contract: a reload changes FUTURE turns.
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

	// The configuration a reload would install: same conversations, new caps.
	rebuilt := NewRunner(provider, reg, policy.NewEngine(&config.Config{}, nil), state, "reloaded-model")
	rebuilt.NativeTools = true
	rebuilt.MaxToolIterations = 3
	rebuilt.HistoryBudgetTokens = 1234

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
				runner.CopyFrom(rebuilt)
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
		t.Fatal("the reload loop never completed a copy")
	}

	// The live runner survived the concurrent phase and still runs a turn.
	if _, err := runner.RunTask(context.Background(), "final turn"); err != nil {
		t.Fatalf("RunTask after the concurrent reload phase: %v", err)
	}
	if got := runner.Model; got != "reloaded-model" {
		t.Fatalf("runner model = %q, want the rebuilt runner's (a completed reload must have landed)", got)
	}
}
