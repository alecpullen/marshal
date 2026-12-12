package app

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"marshal/internal/agent"
	"marshal/internal/agent/agenttest"
	"marshal/internal/app/session"
	"marshal/internal/llm/schema"
)

// TestCloseWhenLandedRetiresOnlyAfterTheInstall pins the ordering that keeps a
// turn in flight on working MCP servers.
//
// A reload hands its rebuilt configuration to the live runner, which adopts it at
// the turn boundary; until then the turn keeps reading the registry the reload
// replaced, and that registry's MCP handlers dial the manager the reload is
// holding. Closing the manager at reload time therefore poisons every MCP call the
// turn makes for the rest of it, so the retirement waits for the install.
func TestCloseWhenLandedRetiresOnlyAfterTheInstall(t *testing.T) {
	var closes int32
	retired := make(chan struct{})

	landed := make(chan struct{})
	if err := closeWhenLanded("MCP manager", landed, func() error {
		atomic.AddInt32(&closes, 1)
		close(retired)
		return nil
	}); err != nil {
		t.Fatalf("closeWhenLanded: %v", err)
	}
	select {
	case <-retired:
		t.Fatal("the manager was retired while the install was still waiting for the turn")
	default:
	}
	if n := atomic.LoadInt32(&closes); n != 0 {
		t.Fatalf("retirements before the install landed = %d, want 0", n)
	}

	// The turn ends, the install lands there, and the retirement follows it.
	close(landed)
	select {
	case <-retired:
	case <-time.After(5 * time.Second):
		t.Fatal("the manager was never retired after the install landed")
	}

	// No install pending at all (no live runner to hand one to): the close happens
	// before this returns, and its error is the caller's to report.
	atomic.StoreInt32(&closes, 0)
	if err := closeWhenLanded("no live runner", nil, func() error {
		atomic.AddInt32(&closes, 1)
		return nil
	}); err != nil {
		t.Fatalf("closeWhenLanded with no install: %v", err)
	}
	wantErr := errors.New("close failed")
	if err := closeWhenLanded("synchronous failure", nil, func() error { return wantErr }); !errors.Is(err, wantErr) {
		t.Fatalf("closeWhenLanded error = %v, want %v", err, wantErr)
	}

	// An install that landed before the reload finished (an idle reload) closes
	// before returning too: there is nothing left to wait for.
	alreadyLanded := make(chan struct{})
	close(alreadyLanded)
	if err := closeWhenLanded("already landed", alreadyLanded, func() error {
		atomic.AddInt32(&closes, 1)
		return nil
	}); err != nil {
		t.Fatalf("closeWhenLanded on a landed install: %v", err)
	}

	if got := atomic.LoadInt32(&closes); got != 2 {
		t.Fatalf("synchronous retirements = %d, want 2", got)
	}
}

// TestChannelClosedDoesNotBlock covers the probe the synchronous path uses: it
// must answer for both a closed and an open channel without waiting.
func TestChannelClosedDoesNotBlock(t *testing.T) {
	open := make(chan struct{})
	if channelClosed(open) {
		t.Fatal("an open channel was reported closed")
	}
	closed := make(chan struct{})
	close(closed)
	if !channelClosed(closed) {
		t.Fatal("a closed channel was reported open")
	}
}

// recordingMCPCloser stands in for the MCP manager a reload replaces. Close is
// what the pre-reload registry's tool handlers lose, so counting it is how this
// test observes when the retirement actually happened.
type recordingMCPCloser struct {
	mu     sync.Mutex
	closes int
}

func (c *recordingMCPCloser) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closes++
	return nil
}

func (c *recordingMCPCloser) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closes
}

// TestReloadKeepsTheReplacedMCPManagerUntilTheTurnEnds is the wiring guard for
// the retirement: it drives the real reloadAgentRuntime against a turn in
// flight and checks the manager the reload captured is still open when the
// reload returns.
//
// The unit tests cover closeWhenLanded and InstallReload separately, and a
// reload that closed the manager directly would satisfy both while poisoning
// every MCP call the running turn makes. Only this test fails then: the turn
// holds the runner for reading (from RunTaskWithImages entry), the reload hands
// its rebuild over instead of installing it, and the capture below fires on the
// provider call that happens after that read lock is taken.
func TestReloadKeepsTheReplacedMCPManagerUntilTheTurnEnds(t *testing.T) {
	ctx := context.Background()
	cfg := reloadableAgentConfig("prov")
	state := session.New(cfg, t.TempDir(), time.Unix(100, 0), session.Persistence{})
	runner, reg, swarmRunner, mcpMgr, _, jobMgr, _, _, _, _, _, _, err := buildAgentRunner(ctx, cfg, state, nil, 0, nil, "", nil, nil, nil, "")
	if err != nil {
		t.Fatalf("buildAgentRunner: %v", err)
	}
	if mcpMgr != nil {
		defer mcpMgr.Close()
	}

	// The provider holds the turn open inside Chat, which the runner calls while
	// it holds its reload read lock: close(entered) therefore means the read side
	// is held, and the install cannot land until release closes.
	entered := make(chan struct{})
	release := make(chan struct{})
	scripted := &agenttest.ScriptedProvider{
		Responses: []string{"done"},
		OnChat: func(idx int, _ schema.ChatRequest) {
			if idx != 0 {
				return
			}
			close(entered)
			<-release
		},
	}
	route, _, err := runner.RouteResolver.Resolve("question")
	if err != nil {
		t.Fatalf("resolve route: %v", err)
	}
	route.Preset.Model = "test-model"
	runner.Provider = scripted
	runner.Model = "test-model"
	runner.RouteResolver = &staticRouteResolver{route: route, provider: scripted}
	runner.NativeTools = true
	runner.SetForceClass(string(agent.ClassQuestion))
	// The seams that reach the database and the workspace are not under test, and
	// buildAgentRunner was given neither: with a nil *db.DB they panic on use, and
	// a snapshot would make the turn touch the workspace before the provider.
	runner.MemoryProvider = nil
	runner.MetricsObserver = nil
	runner.Snapshotter = nil
	runner.SnapshotRecorder = nil

	oldMCP := &recordingMCPCloser{}
	rt := &Runtime{
		Runner:       runner,
		ToolRegistry: reg,
		SwarmRunner:  swarmRunner,
		MCPManager:   oldMCP,
		JobManager:   jobMgr,
		State:        state,
		workCtx:      ctx,
	}

	turnDone := make(chan struct{})
	go func() {
		defer close(turnDone)
		_, _ = runner.RunTask(ctx, "hello")
	}()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the turn never reached the provider")
	}

	if err := reloadAgentRuntime(ctx, cfg, rt); err != nil {
		t.Fatalf("reloadAgentRuntime: %v", err)
	}
	if n := oldMCP.count(); n != 0 {
		t.Fatalf("the replaced MCP manager was closed %d times while a turn was still running, want 0: "+
			"the turn still dials that manager through the registry it started with", n)
	}

	// The turn ends, the rebuild installs at that boundary, and the retirement
	// follows the install rather than the reload.
	close(release)
	select {
	case <-turnDone:
	case <-time.After(10 * time.Second):
		t.Fatal("the turn did not finish after the provider was released")
	}
	deadline := time.Now().Add(5 * time.Second)
	for oldMCP.count() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the replaced MCP manager was never closed after the turn ended")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if n := oldMCP.count(); n != 1 {
		t.Fatalf("retirements = %d, want exactly 1", n)
	}
}
