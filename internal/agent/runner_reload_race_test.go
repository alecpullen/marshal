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

	// The loop must be running before the turns start. On a saturated machine
	// this goroutine can go unscheduled until after the turns have finished and
	// stop is closed: then nothing races, the count stays at zero, and the
	// failure names the reload rather than the harness. Waiting for the first
	// install is what makes the race the test is named for actually happen.
	waitForInstalls(t, &reloads, 1)

	for i := 0; i < 3; i++ {
		if _, err := runner.RunTask(context.Background(), fmt.Sprintf("read the files %d", i)); err != nil {
			close(stop)
			wg.Wait()
			t.Fatalf("RunTask %d under a concurrent reload: %v", i, err)
		}
	}
	close(stop)
	wg.Wait()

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

	runner := &Runner{}
	runner.SetRollover(&Rollover{Controller: live, State: state})
	rebuilt := &Runner{}
	rebuilt.SetRollover(&Rollover{Controller: rebuiltCtrl, State: state})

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

// installLanded reports whether the install behind ch has been adopted, without
// blocking.
func installLanded(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// TestInstallReloadSignalsRetirementWhenTheInstallLands pins the ordering a
// reload's cleanup depends on.
//
// A turn in flight keeps the pointers it started with, including the tool
// registry whose MCP handlers dial the clients the reload replaced. Retiring
// those clients at reload time therefore fails every MCP call the turn makes
// afterwards. The install reports when it has actually landed, and the
// retirement waits for that report.
func TestInstallReloadSignalsRetirementWhenTheInstallLands(t *testing.T) {
	reg := registry.New()
	state := newTestState(t)
	state.RestoreGeneration("gen-live", 2, "seed-live", 0)

	runner := NewRunner(nil, reg, policy.NewEngine(&config.Config{}, nil), state, "live-model")
	liveCtrl := newTestController(true)
	liveCtrl.Resume("gen-live", 2, "seed-live", 0, 0)
	runner.SetRollover(&Rollover{Controller: liveCtrl, State: state})

	// An idle install lands before InstallReload returns, so a reload with no
	// turn in flight retires the replaced resources synchronously.
	idle := NewRunner(nil, reg, policy.NewEngine(&config.Config{}, nil), state, "reloaded-model")
	if landed := runner.InstallReload(idle, nil); !installLanded(landed) {
		t.Fatal("an idle install did not report itself landed")
	}
	if got := runner.PendingReloadGeneration(); got != "" {
		t.Fatalf("pending generation after an idle install = %q, want none", got)
	}

	// With a turn in flight the install waits, and so must the retirement.
	rebuiltCtrl := newTestController(true)
	rebuiltCtrl.Resume("gen-live", 2, "seed-live", 0, 0)
	rebuilt := NewRunner(nil, reg, policy.NewEngine(&config.Config{}, nil), state, "second-model")
	rebuilt.SetRollover(&Rollover{Controller: rebuiltCtrl, State: state})

	runner.reloadMu.RLock()
	landed := runner.InstallReload(rebuilt, nil)
	if installLanded(landed) {
		runner.reloadMu.RUnlock()
		t.Fatal("the install reported landing while a turn still held the runner")
	}
	if got := runner.PendingReloadGeneration(); got != "gen-live" {
		runner.reloadMu.RUnlock()
		t.Fatalf("pending generation = %q, want the generation the waiting install archives into", got)
	}
	runner.reloadMu.RUnlock()

	// The turn ends; the install lands there and reports it.
	runner.applyPendingReload()
	select {
	case <-landed:
	case <-time.After(5 * time.Second):
		t.Fatal("the install landed but never reported it")
	}
	if got := runner.Model; got != "second-model" {
		t.Fatalf("model after the boundary = %q, want the waiting install's", got)
	}
	if got := runner.PendingReloadGeneration(); got != "" {
		t.Fatalf("pending generation after the install landed = %q, want none", got)
	}
}

// TestInstallReloadSupersessionReleasesEveryRetirement covers the reload that
// arrives while an earlier install is still waiting.
//
// The newest rebuild is built from the newest config and carries the whole field
// set, so the superseded one is never adopted. Its caller's retirement must still
// be released — at the same boundary as the install that replaced it — or the
// resources it was replacing would never be closed.
func TestInstallReloadSupersessionReleasesEveryRetirement(t *testing.T) {
	reg := registry.New()
	state := newTestState(t)
	runner := NewRunner(nil, reg, policy.NewEngine(&config.Config{}, nil), state, "live-model")

	first := NewRunner(nil, reg, policy.NewEngine(&config.Config{}, nil), state, "first-model")
	second := NewRunner(nil, reg, policy.NewEngine(&config.Config{}, nil), state, "second-model")

	runner.reloadMu.RLock()
	firstLanded := runner.InstallReload(first, nil)
	secondLanded := runner.InstallReload(second, nil)
	runner.reloadMu.RUnlock()

	for name, ch := range map[string]<-chan struct{}{"superseded": firstLanded, "newest": secondLanded} {
		if installLanded(ch) {
			t.Fatalf("the %s install reported landing with no turn boundary", name)
		}
	}

	runner.applyPendingReload()

	for name, ch := range map[string]<-chan struct{}{"superseded": firstLanded, "newest": secondLanded} {
		select {
		case <-ch:
		case <-time.After(5 * time.Second):
			t.Fatalf("the %s install's retirement was never released", name)
		}
	}
	if got := runner.Model; got != "second-model" {
		t.Fatalf("model = %q, want the newest install's configuration", got)
	}
}

// TestGenerationIsInUseSparesTheWaitingInstallsRow covers the decision a failed
// reload makes about the generation its discarded candidate opened.
//
// A reload can turn rollover on while a turn is running: it starts a generation
// row, records it on the session, and hands the rebuild over to be installed at
// the boundary. A second reload that then fails must not end that row — the
// waiting install is about to archive into it. The row it may end is only one
// nobody else holds.
func TestGenerationIsInUseSparesTheWaitingInstallsRow(t *testing.T) {
	reg := registry.New()

	// The live generation is in use, and a row nobody holds is not.
	liveState := newTestState(t)
	liveState.RestoreGeneration("gen-live", 1, "seed-live", 0)
	live := NewRunner(nil, reg, policy.NewEngine(&config.Config{}, nil), liveState, "live-model")
	liveCtrl := newTestController(true)
	liveCtrl.Resume("gen-live", 1, "seed-live", 0, 0)
	live.SetRollover(&Rollover{Controller: liveCtrl, State: liveState})

	if !live.GenerationIsInUse("gen-live") {
		t.Fatal("the live generation was reported as free")
	}
	if live.GenerationIsInUse("gen-abandoned") {
		t.Fatal("a generation nobody holds was reported as in use")
	}
	if live.GenerationIsInUse("") {
		t.Fatal("an empty generation was reported as in use")
	}

	// Rollover was just enabled by a reload whose install is still waiting: the
	// session records the row the rebuild opened, and the runner itself has no
	// controller of its own yet.
	waitingCtrl := newTestController(true)
	rowID, _, _ := waitingCtrl.Current()
	if rowID == "" {
		t.Fatal("the waiting install's rebuild opened no generation")
	}
	state := newTestState(t)
	state.RestoreGeneration(rowID, 0, "", 0)
	runner := NewRunner(nil, reg, policy.NewEngine(&config.Config{}, nil), state, "live-model")

	waiting := NewRunner(nil, reg, policy.NewEngine(&config.Config{}, nil), state, "waiting-model")
	waiting.SetRollover(&Rollover{Controller: waitingCtrl, State: state})

	runner.reloadMu.RLock()
	landed := runner.InstallReload(waiting, nil)
	runner.reloadMu.RUnlock()

	if installLanded(landed) {
		t.Fatal("the install landed before the turn boundary")
	}
	if !runner.GenerationIsInUse(rowID) {
		t.Fatalf("the generation %q a waiting install will adopt was reported as free", rowID)
	}

	// After the boundary the same row is in use because the install is live.
	runner.applyPendingReload()
	<-landed
	if !runner.GenerationIsInUse(rowID) {
		t.Fatalf("the adopted generation %q was reported as free", rowID)
	}
	if runner.GenerationIsInUse("gen-abandoned") {
		t.Fatal("a generation nobody holds was reported as in use")
	}
}

// TestGenerationIsInUseDoesNotRaceWithAdoption drives the reader a failing reload
// makes against the adoption that assigns the rollover controller at a turn
// boundary.
//
// GenerationIsInUse runs while the failing reload already holds the runtime gates
// a turn needs, so it must not take the reload lock: waiting there is the
// deadlock the install handoff exists to avoid. The live controller reaches it
// through an atomically published pointer, and this loop is what -race checks
// that with — reading the plain field reports a race against CopyFrom's copy.
func TestGenerationIsInUseDoesNotRaceWithAdoption(t *testing.T) {
	reg := registry.New()
	state := newTestState(t)
	state.RestoreGeneration("gen-live", 1, "seed-live", 0)
	runner := NewRunner(nil, reg, policy.NewEngine(&config.Config{}, nil), state, "live-model")
	liveCtrl := newTestController(true)
	liveCtrl.Resume("gen-live", 1, "seed-live", 0, 0)
	runner.SetRollover(&Rollover{Controller: liveCtrl, State: state})

	// What a reload adopts: same conversation semantics, a different generation.
	otherState := newTestState(t)
	otherState.RestoreGeneration("gen-other", 2, "seed-other", 0)
	otherCtrl := newTestController(true)
	otherCtrl.Resume("gen-other", 2, "seed-other", 0, 0)
	rebuilt := NewRunner(nil, reg, policy.NewEngine(&config.Config{}, nil), otherState, "rebuilt-model")
	rebuilt.SetRollover(&Rollover{Controller: otherCtrl, State: otherState})

	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			runner.CopyFrom(rebuilt)
		}
	}()
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			runner.GenerationIsInUse("gen-live")
			runner.GenerationIsInUse("gen-other")
			runner.PendingReloadGeneration()
		}
	}()
	time.Sleep(50 * time.Millisecond)
	close(stop)
	wg.Wait()
}

// waitForInstalls blocks until the reload loop has handed at least n installs
// over, and fails if it never does. A loop that never ran would otherwise read
// as a loop that raced cleanly, so this waits rather than letting the test pass
// on nothing; the deadline turns the same starvation into a legible failure
// instead of a hang.
func waitForInstalls(t *testing.T, reloads *int64, n int64) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for atomic.LoadInt64(reloads) < n {
		if time.Now().After(deadline) {
			t.Fatalf("the reload loop handed over %d installs, want at least %d", atomic.LoadInt64(reloads), n)
		}
		time.Sleep(time.Millisecond)
	}
}
