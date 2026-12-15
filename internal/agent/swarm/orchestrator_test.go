// internal/agent/swarm/orchestrator_test.go
package swarm

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"marshal/internal/agent"
	"marshal/internal/agent/agenttest"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/llm/provider"
	"marshal/internal/llm/schema"
	"marshal/internal/tools/policy"
	"marshal/internal/tools/registry"
)

type factoryCall struct {
	role  agent.AgentRole
	scope RegistryScope
}

type scriptedOrchestrator struct {
	*Orchestrator
	mu    *sync.Mutex
	calls *[]factoryCall
}

func newScriptedOrchestrator(t *testing.T, state *session.State, summaries map[agent.AgentRole][]string) *scriptedOrchestrator {
	t.Helper()
	var mu sync.Mutex
	var calls []factoryCall
	factory := func(role agent.AgentRole, scope RegistryScope) (*agent.Runner, error) {
		mu.Lock()
		calls = append(calls, factoryCall{role: role, scope: scope})
		idx := 0
		for _, c := range calls {
			if c.role == role {
				idx++
			}
		}
		script := summaries[role]
		summary := ""
		if len(script) > 0 {
			if idx <= len(script) {
				summary = script[idx-1]
			} else {
				summary = script[len(script)-1]
			}
		}
		mu.Unlock()

		response := `{"rationale": "done", "action": {"type": "final", "content": "` + strings.ReplaceAll(summary, "\n", "\\n") + `"}}`
		r := agent.NewRunner(&agenttest.ScriptedProvider{Responses: []string{response}}, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
		r.Role = role
		r.SetForceClass("question")
		r.MaxRetries = 0
		return r, nil
	}
	return &scriptedOrchestrator{Orchestrator: New(state, factory), mu: &mu, calls: &calls}
}

func (o *scriptedOrchestrator) callCount(role agent.AgentRole) int {
	o.mu.Lock()
	defer o.mu.Unlock()
	n := 0
	for _, c := range *o.calls {
		if c.role == role {
			n++
		}
	}
	return n
}

// newScriptedFactory returns a RunnerFactory whose runners answer with a
// single scripted final action per role, and records every factory call.
func newScriptedFactory(state *session.State, finals map[agent.AgentRole]string, calls *[]factoryCall, mu *sync.Mutex) RunnerFactory {
	return func(role agent.AgentRole, scope RegistryScope) (*agent.Runner, error) {
		mu.Lock()
		*calls = append(*calls, factoryCall{role: role, scope: scope})
		mu.Unlock()
		response := `{"rationale": "done", "action": {"type": "final", "content": "` + finals[role] + `"}}`
		r := agent.NewRunner(&agenttest.ScriptedProvider{Responses: []string{response}}, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
		r.Role = role
		r.SetForceClass("question")
		return r, nil
	}
}

func TestOrchestratorRunsRolesInSequenceAndPublishesTaskState(t *testing.T) {
	state := newLockTestState(t)
	var mu sync.Mutex
	var calls []factoryCall
	finals := map[agent.AgentRole]string{
		agent.RolePlanner:     "1. reproduce\\n2. fix",
		agent.RoleRepoScout:   "parser.go is the hot spot",
		agent.RoleImplementer: "patched parser.go",
		agent.RoleTester:      "VERDICT: PASS",
		agent.RoleReviewer:    "APPROVE: change is minimal",
	}
	o := New(state, newScriptedFactory(state, finals, &calls, &mu))

	if err := o.Run(context.Background(), "fix the parser"); err != nil {
		t.Fatalf("Run: %v", err)
	}

	wantOrder := []factoryCall{
		{agent.RolePlanner, ScopeReadOnly},
		{agent.RoleRepoScout, ScopeReadOnly},
		{agent.RoleRepoScout, ScopeReadOnly},
		{agent.RoleRepoScout, ScopeReadOnly},
		{agent.RoleImplementer, ScopeFull},
		{agent.RoleTester, ScopeTester},
		{agent.RoleReviewer, ScopeReadOnly},
	}
	if len(calls) != len(wantOrder) {
		t.Fatalf("factory called %d times, want %d: %+v", len(calls), len(wantOrder), calls)
	}
	for i, want := range wantOrder {
		if calls[i] != want {
			t.Fatalf("factory call %d = %+v, want %+v", i, calls[i], want)
		}
	}

	final := swarmSummaryMessage(t, state)
	for _, want := range []string{"Swarm complete", "1. reproduce", "parser.go is the hot spot", "patched parser.go", "APPROVE"} {
		if !strings.Contains(final.Content, want) {
			t.Fatalf("final swarm message missing %q:\n%s", want, final.Content)
		}
	}
}

// barrierProvider blocks every Chat call until `parties` calls have
// arrived, proving the callers run concurrently. If they run sequentially
// the first call never unblocks and the test times out.
type barrierProvider struct {
	mu      sync.Mutex
	arrived int
	parties int
	release chan struct{}
	final   string
}

func (p *barrierProvider) Name() string                                           { return "barrier" }
func (p *barrierProvider) Models(ctx context.Context) ([]schema.ModelInfo, error) { return nil, nil }
func (p *barrierProvider) Capabilities(ctx context.Context) schema.ProviderCapabilities {
	return schema.ProviderCapabilities{}
}
func (p *barrierProvider) Chat(ctx context.Context, req schema.ChatRequest) (<-chan schema.ChatEvent, error) {
	p.mu.Lock()
	p.arrived++
	if p.arrived == p.parties {
		close(p.release)
	}
	p.mu.Unlock()

	select {
	case <-p.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	ch := make(chan schema.ChatEvent, 2)
	ch <- schema.ChatEvent{Type: schema.ChatEventDelta, Delta: p.final}
	ch <- schema.ChatEvent{Type: schema.ChatEventDone}
	close(ch)
	return ch, nil
}

func TestOrchestratorRunsScoutsInParallel(t *testing.T) {
	state := newLockTestState(t)
	scoutBarrier := &barrierProvider{
		parties: len(DefaultScoutFocuses),
		release: make(chan struct{}),
		final:   `{"rationale": "done", "action": {"type": "final", "content": "found"}}`,
	}
	factory := func(role agent.AgentRole, scope RegistryScope) (*agent.Runner, error) {
		var r *agent.Runner
		if role == agent.RoleRepoScout {
			r = agent.NewRunner(scoutBarrier, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
		} else {
			r = agent.NewRunner(&agenttest.ScriptedProvider{Responses: []string{
				`{"rationale": "done", "action": {"type": "final", "content": "ok"}}`,
			}}, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
		}
		r.Role = role
		r.SetForceClass("question")
		r.MaxRetries = 0
		return r, nil
	}
	o := New(state, factory)

	done := make(chan error, 1)
	go func() { done <- o.Run(context.Background(), "goal") }()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("orchestrator deadlocked: scouts did not run in parallel")
	}
}

func TestOrchestratorScoutAtomicHasRealUsage(t *testing.T) {
	state := newLockTestState(t)
	factory := func(role agent.AgentRole, scope RegistryScope) (*agent.Runner, error) {
		response := `{"rationale": "done", "action": {"type": "final", "content": "ok"}}`
		p := &agenttest.ScriptedProvider{Responses: []string{response}}
		r := agent.NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
		r.Role = role
		r.SetForceClass("question")
		r.MaxToolIterations = 2
		r.MaxRetries = 0
		return r, nil
	}
	o := New(state, factory)

	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := o.Run(context.Background(), "goal"); err != nil {
			t.Errorf("Run: %v", err)
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("orchestrator deadlocked: atomic.Bool broke scout pattern")
	}
}

func TestOrchestratorLogsTotalScoutFailure(t *testing.T) {
	state := newLockTestState(t)
	factory := func(role agent.AgentRole, scope RegistryScope) (*agent.Runner, error) {
		if role == agent.RoleRepoScout {
			// All scouts fail: malformed response exhausts iterations.
			p := &agenttest.ScriptedProvider{Responses: []string{"not json at all"}}
			r := agent.NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
			r.Role = role
			r.SetForceClass("question")
			r.MaxToolIterations = 2
			r.MaxRetries = 0
			return r, nil
		}
		response := `{"rationale": "done", "action": {"type": "final", "content": "ok"}}`
		p := &agenttest.ScriptedProvider{Responses: []string{response}}
		r := agent.NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
		r.Role = role
		r.SetForceClass("question")
		r.MaxToolIterations = 2
		r.MaxRetries = 0
		return r, nil
	}
	o := New(state, factory)

	if err := o.Run(context.Background(), "goal"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	final := swarmSummaryMessage(t, state).Content
	if !strings.Contains(final, "scout failed") {
		t.Fatalf("final message should record scout failures:\n%s", final)
	}
}

func TestOrchestratorContinuesWhenAScoutFails(t *testing.T) {
	state := newLockTestState(t)
	scoutCount := 0
	var mu sync.Mutex
	factory := func(role agent.AgentRole, scope RegistryScope) (*agent.Runner, error) {
		response := `{"rationale": "done", "action": {"type": "final", "content": "ok"}}`
		p := &agenttest.ScriptedProvider{Responses: []string{response}}
		if role == agent.RoleRepoScout {
			mu.Lock()
			scoutCount++
			failing := scoutCount == 1
			mu.Unlock()
			if failing {
				// Malformed forever -> RunTask exhausts iterations and errors.
				p = &agenttest.ScriptedProvider{Responses: []string{"not json at all"}}
			}
		}
		r := agent.NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
		r.Role = role
		r.SetForceClass("question")
		r.MaxToolIterations = 2
		r.MaxRetries = 0
		return r, nil
	}
	o := New(state, factory)

	if err := o.Run(context.Background(), "goal"); err != nil {
		t.Fatalf("Run should tolerate scout failure, got: %v", err)
	}
	final := swarmSummaryMessage(t, state).Content
	if !strings.Contains(final, "scout failed") {
		t.Fatalf("final message should record the failed scout:\n%s", final)
	}
}

func swarmSummaryMessage(t *testing.T, state *session.State) session.Message {
	t.Helper()
	for _, msg := range state.Messages() {
		if strings.Contains(msg.Content, "Swarm complete") {
			return msg
		}
	}
	t.Fatal("missing swarm completion summary message")
	return session.Message{}
}

func TestOrchestratorAbortsWhenPlannerFails(t *testing.T) {
	state := newLockTestState(t)
	var mu sync.Mutex
	var calls []factoryCall
	factory := func(role agent.AgentRole, scope RegistryScope) (*agent.Runner, error) {
		mu.Lock()
		calls = append(calls, factoryCall{role: role, scope: scope})
		mu.Unlock()
		r := agent.NewRunner(&agenttest.ScriptedProvider{Responses: []string{"garbage"}}, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
		r.Role = role
		r.SetForceClass("question")
		r.MaxToolIterations = 2
		r.MaxRetries = 0
		return r, nil
	}
	o := New(state, factory)

	if err := o.Run(context.Background(), "goal"); err == nil {
		t.Fatal("Run should fail when the planner fails")
	}
	for _, c := range calls {
		if c.role != agent.RolePlanner {
			t.Fatalf("no role beyond planner should run, but factory built %q", c.role)
		}
	}
}

func TestSwarmLoopStopsOnPass(t *testing.T) {
	state := newLockTestState(t)
	o := newScriptedOrchestrator(t, state, map[agent.AgentRole][]string{
		agent.RolePlanner:     {"1. do the thing"},
		agent.RoleRepoScout:   {"found files"},
		agent.RoleImplementer: {"made the change"},
		agent.RoleTester:      {"ran tests\nVERDICT: PASS"},
		agent.RoleReviewer:    {"APPROVE looks good"},
	})
	o.MaxFixRounds = 3

	if err := o.Run(context.Background(), "add a test"); err != nil {
		t.Fatal(err)
	}
	if got := o.callCount(agent.RoleImplementer); got != 1 {
		t.Errorf("implementer ran %d times, want 1", got)
	}
	if got := o.callCount(agent.RoleTester); got != 1 {
		t.Errorf("tester ran %d times, want 1", got)
	}
}

func TestSwarmLoopRetriesOnFailThenPasses(t *testing.T) {
	state := newLockTestState(t)
	o := newScriptedOrchestrator(t, state, map[agent.AgentRole][]string{
		agent.RolePlanner:     {"plan"},
		agent.RoleRepoScout:   {"scout"},
		agent.RoleImplementer: {"attempt 1", "attempt 2"},
		agent.RoleTester:      {"fail\nVERDICT: FAIL", "pass\nVERDICT: PASS"},
		agent.RoleReviewer:    {"APPROVE"},
	})
	o.MaxFixRounds = 3

	if err := o.Run(context.Background(), "fix bug"); err != nil {
		t.Fatal(err)
	}
	if got := o.callCount(agent.RoleImplementer); got != 2 {
		t.Errorf("implementer ran %d times, want 2", got)
	}
	if got := o.callCount(agent.RoleTester); got != 2 {
		t.Errorf("tester ran %d times, want 2", got)
	}
}

func TestSwarmLoopStopsAtMaxRounds(t *testing.T) {
	state := newLockTestState(t)
	o := newScriptedOrchestrator(t, state, map[agent.AgentRole][]string{
		agent.RolePlanner:     {"plan"},
		agent.RoleRepoScout:   {"scout"},
		agent.RoleImplementer: {"a", "b", "c", "d"},
		agent.RoleTester:      {"f\nVERDICT: FAIL", "f\nVERDICT: FAIL", "f\nVERDICT: FAIL", "f\nVERDICT: FAIL"},
		agent.RoleReviewer:    {"APPROVE"},
	})
	o.MaxFixRounds = 2

	if err := o.Run(context.Background(), "hopeless"); err != nil {
		t.Fatal(err)
	}
	if got := o.callCount(agent.RoleImplementer); got != 2 {
		t.Errorf("implementer ran %d times, want 2", got)
	}
	if got := o.callCount(agent.RoleReviewer); got != 1 {
		t.Errorf("reviewer ran %d times, want 1", got)
	}
}

func TestSwarmUnparseableVerdictStopsLoop(t *testing.T) {
	state := newLockTestState(t)
	o := newScriptedOrchestrator(t, state, map[agent.AgentRole][]string{
		agent.RolePlanner:     {"plan"},
		agent.RoleRepoScout:   {"scout"},
		agent.RoleImplementer: {"change"},
		agent.RoleTester:      {"I could not tell"},
		agent.RoleReviewer:    {"APPROVE"},
	})
	o.MaxFixRounds = 3

	if err := o.Run(context.Background(), "ambiguous"); err != nil {
		t.Fatal(err)
	}
	if got := o.callCount(agent.RoleImplementer); got != 1 {
		t.Errorf("implementer ran %d times, want 1", got)
	}
}

// TestOverBudgetRechecksAfterRole reproduces F-POL-67: a parallel
// scout completing during the implementer role pushes the meter
// over budget; the next overBudget check must observe the new
// total and stop the loop.
func TestOverBudgetRechecksAfterRole(t *testing.T) {
	o := &Orchestrator{MaxTotalTokens: 100}
	m := NewEstimateMeter()
	// Pre-fill to 90, then run a "role" that adds 20.
	m.Observe(agent.RolePlanner, schema.TokenUsage{CompletionTokens: 90})
	if o.overBudget(m) {
		t.Fatal("pre-fill should not be over budget")
	}
	m.Observe(agent.RoleImplementer, schema.TokenUsage{CompletionTokens: 20})
	if !o.overBudget(m) {
		t.Fatal("post-role observation should put us over budget")
	}
}

func TestSwarmPlannerExhaustingCeilingAbortsBeforeImplementation(t *testing.T) {
	state := newLockTestState(t)
	o := newScriptedOrchestrator(t, state, map[agent.AgentRole][]string{
		agent.RolePlanner:     {strings.Repeat("word ", 500)},
		agent.RoleRepoScout:   {"scout"},
		agent.RoleImplementer: {"change"},
		agent.RoleTester:      {"pass\nVERDICT: PASS"},
		agent.RoleReviewer:    {"APPROVE"},
	})
	o.MaxTotalTokens = 10

	// The planner alone exhausts the ceiling, so the run stops before the
	// reviewer and reports the budget as the reason rather than billing
	// another role.
	err := o.Run(context.Background(), "big")
	if err == nil || !strings.Contains(err.Error(), "token budget exhausted") {
		t.Fatalf("Run should stop on the token ceiling with a budget error, got %v", err)
	}
	if got := o.callCount(agent.RoleImplementer); got != 0 {
		t.Errorf("implementer ran %d times, want 0", got)
	}
	if got := o.callCount(agent.RoleReviewer); got != 0 {
		t.Errorf("reviewer ran %d times, want 0", got)
	}
}

func TestSwarmPublishesProgress(t *testing.T) {
	state := newLockTestState(t)
	o := newScriptedOrchestrator(t, state, map[agent.AgentRole][]string{
		agent.RolePlanner:     {"plan"},
		agent.RoleRepoScout:   {"scout"},
		agent.RoleImplementer: {"change"},
		agent.RoleTester:      {"pass\nVERDICT: PASS"},
		agent.RoleReviewer:    {"APPROVE"},
	})
	o.MaxFixRounds = 1

	if err := o.Run(context.Background(), "x"); err != nil {
		t.Fatal(err)
	}
	if state.SwarmProgress().Active {
		t.Error("progress should be cleared after run completes")
	}
}

func TestOrchestratorUsesRealTokenUsage(t *testing.T) {
	state := newLockTestState(t)

	factory := func(role agent.AgentRole, scope RegistryScope) (*agent.Runner, error) {
		response := `{"rationale": "done", "action": {"type": "final", "content": "mock content"}}`
		p := &usageScriptedProvider{
			response: response,
			usage: schema.TokenUsage{
				PromptTokens:     100,
				CompletionTokens: 50,
				TotalTokens:      150,
			},
		}
		r := agent.NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
		r.Role = role
		r.SetForceClass("question")
		r.MaxRetries = 0
		return r, nil
	}

	o := New(state, factory)
	o.MaxFixRounds = 1
	o.MaxTotalTokens = 10000

	if err := o.Run(context.Background(), "run with real tokens"); err != nil {
		t.Fatalf("Run: %v", err)
	}

	msgs := state.Messages()
	var found bool
	for _, m := range msgs {
		if strings.Contains(m.Content, "Token budget:") {
			found = true
			if !strings.Contains(m.Content, "~1050 / 10000") {
				t.Fatalf("expected '~1050 / 10000' in final message, got: %q", m.Content)
			}
		}
	}
	if !found {
		t.Fatal("no token budget message found")
	}
}

type usageScriptedProvider struct {
	response string
	usage    schema.TokenUsage
}

func (p *usageScriptedProvider) Name() string { return "usage-scripted" }
func (p *usageScriptedProvider) Models(ctx context.Context) ([]schema.ModelInfo, error) {
	return nil, nil
}
func (p *usageScriptedProvider) Capabilities(ctx context.Context) schema.ProviderCapabilities {
	return schema.ProviderCapabilities{}
}
func TestSetRoleAnnouncesTerminalTransitionsOnce(t *testing.T) {
	state := session.New(config.Default(), t.TempDir(), time.Unix(100, 0), session.Persistence{})
	state.SetSwarmProgress(session.SwarmProgress{
		Active: true,
		Roles: []session.SwarmRole{
			{Name: "tester", Status: session.SwarmRolePending},
		},
	})
	o := &Orchestrator{State: state}

	o.setRole(nil, "tester", session.SwarmRoleActive, "round 1/2")
	o.setRole(nil, "tester", session.SwarmRoleDone, "round 1/2")
	o.setRole(nil, "tester", session.SwarmRoleDone, "round 2/2")

	var notices []string
	for _, item := range state.Transcript() {
		if item.Message != nil && item.Message.Role == session.RoleSystem {
			notices = append(notices, item.Message.Content)
		}
	}
	if len(notices) != 1 {
		t.Fatalf("expected exactly one role event, got %d: %v", len(notices), notices)
	}
	if !strings.Contains(notices[0], "tester done") || !strings.Contains(notices[0], "round 1/2") {
		t.Fatalf("event text = %q, want `tester done · round 1/2`", notices[0])
	}
	if got := state.SwarmProgress().Roles[0].Detail; got != "round 2/2" {
		t.Fatalf("roster detail = %q, want the latest value %q", got, "round 2/2")
	}
}

func (p *usageScriptedProvider) Chat(ctx context.Context, req schema.ChatRequest) (<-chan schema.ChatEvent, error) {
	ch := make(chan schema.ChatEvent, 2)
	ch <- schema.ChatEvent{Type: schema.ChatEventDelta, Delta: p.response}
	ch <- schema.ChatEvent{Type: schema.ChatEventDone, Usage: &p.usage}
	close(ch)
	return ch, nil
}

// finalActionJSON builds the one-step response a scripted provider answers
// with, so a test can give a role an arbitrary final answer.
func finalActionJSON(content string) string {
	return `{"rationale": "done", "action": {"type": "final", "content": "` + strings.ReplaceAll(content, "\n", "\\n") + `"}}`
}

// panickingProvider fails the way an adapter-level bug does: the provider's
// Chat panics instead of returning an error. Chat is called inline on the
// runner's goroutine, so the panic propagates to whoever called RunTask.
type panickingProvider struct{ msg string }

func (p *panickingProvider) Name() string { return "panicking" }
func (p *panickingProvider) Models(ctx context.Context) ([]schema.ModelInfo, error) {
	return nil, nil
}
func (p *panickingProvider) Capabilities(ctx context.Context) schema.ProviderCapabilities {
	return schema.ProviderCapabilities{}
}
func (p *panickingProvider) Chat(ctx context.Context, req schema.ChatRequest) (<-chan schema.ChatEvent, error) {
	panic(p.msg)
}

// probeProvider answers like a scripted provider and runs onChat on its first
// Chat call, which lets a test observe shared session state at a known point
// in the run (the role that is about to answer has just started).
type probeProvider struct {
	once   sync.Once
	onChat func()
	final  string
}

func (p *probeProvider) Name() string { return "probe" }
func (p *probeProvider) Models(ctx context.Context) ([]schema.ModelInfo, error) {
	return nil, nil
}
func (p *probeProvider) Capabilities(ctx context.Context) schema.ProviderCapabilities {
	return schema.ProviderCapabilities{}
}
func (p *probeProvider) Chat(ctx context.Context, req schema.ChatRequest) (<-chan schema.ChatEvent, error) {
	p.once.Do(func() {
		if p.onChat != nil {
			p.onChat()
		}
	})
	ch := make(chan schema.ChatEvent, 2)
	ch <- schema.ChatEvent{Type: schema.ChatEventDelta, Delta: p.final}
	ch <- schema.ChatEvent{Type: schema.ChatEventDone}
	close(ch)
	return ch, nil
}

// cancelProvider cancels the run's context from inside Chat and returns the
// cancellation, standing in for a user abort that lands during a role.
type cancelProvider struct{ cancel context.CancelFunc }

func (p *cancelProvider) Name() string { return "cancel" }
func (p *cancelProvider) Models(ctx context.Context) ([]schema.ModelInfo, error) {
	return nil, nil
}
func (p *cancelProvider) Capabilities(ctx context.Context) schema.ProviderCapabilities {
	return schema.ProviderCapabilities{}
}
func (p *cancelProvider) Chat(ctx context.Context, req schema.ChatRequest) (<-chan schema.ChatEvent, error) {
	p.cancel()
	return nil, context.Canceled
}

// TestSwarmScoutPanicRecoveredAndReportsTokens pins both halves of the scout
// phase: a panic inside one scout goroutine becomes a failed scout result
// instead of crashing the whole orchestration, and a surviving scout's real
// token usage reaches the roster (total and role row) while the run is still
// going, not only in the closing estimate.
func TestSwarmScoutPanicRecoveredAndReportsTokens(t *testing.T) {
	state := newLockTestState(t)

	// The planner reports 20 tokens and the two surviving scouts 150 and 60,
	// all as real provider usage, so the roster total observed at the
	// implementer's first turn is exactly 230 — a scout that never published
	// its spend leaves it at the planner's 20 — and the scouts row shows the
	// phase's sum (210), not whichever scout reported last.
	const wantTokensAtImplementer = 230
	const wantScoutRowTokens = 210
	var tokensAtImplementer int
	var scoutRowAtImplementer int
	scoutCount := 0

	factory := func(role agent.AgentRole, scope RegistryScope) (*agent.Runner, error) {
		var p provider.Provider
		switch role {
		case agent.RolePlanner:
			p = &usageScriptedProvider{
				response: finalActionJSON("1. harden the scouts"),
				usage:    schema.TokenUsage{PromptTokens: 10, CompletionTokens: 10},
			}
		case agent.RoleRepoScout:
			scoutCount++
			switch scoutCount {
			case 1:
				p = &panickingProvider{msg: "scout boom"}
			case 2:
				p = &usageScriptedProvider{
					response: finalActionJSON("found the files"),
					usage:    schema.TokenUsage{PromptTokens: 100, CompletionTokens: 50},
				}
			default:
				// A second reporting scout: UpdateSwarmRoleTokens assigns, so
				// a row written per scout would end up showing only this one.
				p = &usageScriptedProvider{
					response: finalActionJSON("found the tests"),
					usage:    schema.TokenUsage{PromptTokens: 40, CompletionTokens: 20},
				}
			}
		case agent.RoleImplementer:
			p = &probeProvider{
				final: finalActionJSON("changed it"),
				onChat: func() {
					prog := state.SwarmProgress()
					tokensAtImplementer = prog.TokensUsed
					for _, r := range prog.Roles {
						if r.Name == "scouts" {
							scoutRowAtImplementer = r.Tokens
						}
					}
				},
			}
		case agent.RoleTester:
			p = &agenttest.ScriptedProvider{Responses: []string{finalActionJSON("tests pass\nVERDICT: PASS")}}
		default:
			p = &agenttest.ScriptedProvider{Responses: []string{finalActionJSON("APPROVE")}}
		}
		r := agent.NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
		r.Role = role
		r.SetForceClass("question")
		r.MaxToolIterations = 2
		r.MaxRetries = 0
		return r, nil
	}
	o := New(state, factory)
	o.MaxFixRounds = 1
	// Three scouts: the first panics, the second and third report 150 and 60
	// tokens. Two reporting scouts are what makes the row's sum observable.
	o.ScoutFocuses = DefaultScoutFocuses[:3]

	done := make(chan error, 1)
	go func() { done <- o.Run(context.Background(), "harden the scouts") }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run must survive a panicking scout, got: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a panicking scout took down the orchestration")
	}

	summary := swarmSummaryMessage(t, state).Content
	if !strings.Contains(summary, "scout failed: panic: scout boom") {
		t.Fatalf("the panic should be recorded as a failed scout result:\n%s", summary)
	}
	for _, want := range []string{"changed it", "APPROVE"} {
		if !strings.Contains(summary, want) {
			t.Fatalf("the run did not continue past the panicking scout (missing %q):\n%s", want, summary)
		}
	}
	if tokensAtImplementer != wantTokensAtImplementer {
		t.Fatalf("roster tokens at the implementer = %d, want %d (planner 20 + scout 150)",
			tokensAtImplementer, wantTokensAtImplementer)
	}
	if scoutRowAtImplementer != wantScoutRowTokens {
		t.Fatalf("scouts role row tokens at the implementer = %d, want %d: "+
			"the row must target the roster's \"scouts\" name and accumulate every scout's spend",
			scoutRowAtImplementer, wantScoutRowTokens)
	}
}

// TestSwarmTesterCancelAbortsBeforeReviewer pins that a cancellation during
// the tester role ends the run. Before the fix the tester's error was recorded
// as a fake test finding and the orchestration carried on into the reviewer
// with a dead context, reporting the abort as a test result.
func TestSwarmTesterCancelAbortsBeforeReviewer(t *testing.T) {
	state := newLockTestState(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var mu sync.Mutex
	var calls []factoryCall
	factory := func(role agent.AgentRole, scope RegistryScope) (*agent.Runner, error) {
		mu.Lock()
		calls = append(calls, factoryCall{role: role, scope: scope})
		mu.Unlock()
		var p provider.Provider
		switch role {
		case agent.RoleTester:
			p = &cancelProvider{cancel: cancel}
		case agent.RoleImplementer:
			p = &agenttest.ScriptedProvider{Responses: []string{finalActionJSON("changed it")}}
		default:
			p = &agenttest.ScriptedProvider{Responses: []string{finalActionJSON("ok")}}
		}
		r := agent.NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
		r.Role = role
		r.SetForceClass("question")
		r.MaxToolIterations = 2
		r.MaxRetries = 0
		return r, nil
	}
	o := New(state, factory)
	o.MaxFixRounds = 3

	err := o.Run(ctx, "cancel during testing")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Run = %v, want context.Canceled", err)
	}

	mu.Lock()
	defer mu.Unlock()
	for _, c := range calls {
		if c.role == agent.RoleReviewer {
			t.Fatalf("the reviewer started after a cancelled tester role: %+v", calls)
		}
	}
	for _, msg := range state.Messages() {
		if strings.Contains(msg.Content, "tester failed:") {
			t.Fatalf("the cancellation was recorded as a test finding: %q", msg.Content)
		}
	}
}

// TestSwarmEnforcesMaxTokensBeforeReviewer pins the reviewer budget gate when
// the ceiling is gone before any implementation round: there is no completed
// work to report, so the run says so instead of finishing "Swarm complete"
// over an empty run.
func TestSwarmEnforcesMaxTokensBeforeReviewer(t *testing.T) {
	state := newLockTestState(t)
	var mu sync.Mutex
	var calls []factoryCall
	finals := map[agent.AgentRole]string{
		agent.RolePlanner:     strings.Repeat("word ", 500),
		agent.RoleRepoScout:   "scout",
		agent.RoleImplementer: "change",
		agent.RoleTester:      "pass\nVERDICT: PASS",
		agent.RoleReviewer:    "APPROVE",
	}
	o := New(state, newScriptedFactory(state, finals, &calls, &mu))
	o.MaxTotalTokens = 10

	err := o.Run(context.Background(), "expensive")
	if err == nil || !strings.Contains(err.Error(), "token budget exhausted") {
		t.Fatalf("Run = %v, want a budget error naming the reviewer gate", err)
	}
	if !strings.Contains(err.Error(), "10") {
		t.Fatalf("the budget error should report the ceiling, got %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, c := range calls {
		if c.role == agent.RoleReviewer {
			t.Fatalf("the reviewer started with no budget left: %+v", calls)
		}
	}
	assertRoleSkippedForBudget(t, state, "reviewer")
}

// TestSwarmBudgetStopAfterWorkFinishesWithSummary pins the other half of the
// reviewer budget gate: when the ceiling runs out after the implementer has
// done its work, the reviewer is skipped and the run still finishes with its
// summary. Reporting an error there would turn a finished, tested run into a
// failure for a review it could not afford.
func TestSwarmBudgetStopAfterWorkFinishesWithSummary(t *testing.T) {
	state := newLockTestState(t)
	var mu sync.Mutex
	var calls []factoryCall
	factory := func(role agent.AgentRole, scope RegistryScope) (*agent.Runner, error) {
		mu.Lock()
		calls = append(calls, factoryCall{role: role, scope: scope})
		mu.Unlock()
		var p provider.Provider
		switch role {
		case agent.RolePlanner:
			p = &usageScriptedProvider{
				response: finalActionJSON("1. fix it"),
				usage:    schema.TokenUsage{PromptTokens: 10, CompletionTokens: 10},
			}
		case agent.RoleRepoScout:
			p = &usageScriptedProvider{
				response: finalActionJSON("found it"),
				usage:    schema.TokenUsage{PromptTokens: 5, CompletionTokens: 5},
			}
		case agent.RoleImplementer:
			p = &usageScriptedProvider{
				response: finalActionJSON("changed it"),
				usage:    schema.TokenUsage{PromptTokens: 20, CompletionTokens: 20},
			}
		default:
			p = &usageScriptedProvider{
				response: finalActionJSON("APPROVE"),
				usage:    schema.TokenUsage{PromptTokens: 1, CompletionTokens: 1},
			}
		}
		r := agent.NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
		r.Role = role
		r.SetForceClass("question")
		r.MaxToolIterations = 2
		r.MaxRetries = 0
		return r, nil
	}
	o := New(state, factory)
	o.MaxFixRounds = 1
	o.ScoutFocuses = DefaultScoutFocuses[:1]
	// Planner 20 + scout 10 fit; the implementer's 40 crosses the ceiling.
	o.MaxTotalTokens = 60

	if err := o.Run(context.Background(), "fix it"); err != nil {
		t.Fatalf("Run = %v, want nil: the implementation is complete, so the run finishes with its summary", err)
	}
	mu.Lock()
	implCalls := 0
	for _, c := range calls {
		if c.role == agent.RoleReviewer {
			mu.Unlock()
			t.Fatalf("the reviewer started with no budget left: %+v", calls)
		}
		if c.role == agent.RoleImplementer {
			implCalls++
		}
	}
	mu.Unlock()
	if implCalls == 0 {
		t.Fatal("the implementer never ran; the fixture must produce completed work before the budget runs out")
	}
	assertRoleSkippedForBudget(t, state, "reviewer")
	summary := swarmSummaryMessage(t, state).Content
	if !strings.Contains(summary, "Reviewer skipped") {
		t.Fatalf("the summary must report the skipped reviewer:\n%s", summary)
	}
}

// assertRoleSkippedForBudget checks a roster row was closed out as skipped for
// the token budget rather than left pending as if the role were still coming.
// The roster itself is cleared when Run returns, so the durable form of the
// row update is the announcement setRole emits on the terminal transition.
func assertRoleSkippedForBudget(t *testing.T, state *session.State, name string) {
	t.Helper()
	want := name + " done · skipped (budget)"
	for _, m := range state.Messages() {
		if strings.HasPrefix(m.Content, want) {
			return
		}
	}
	t.Fatalf("no announcement marked the %s row skipped for the budget (want a message starting %q)", name, want)
}

// TestParseTestFailuresAcceptsStringSlice pins the parser against both shapes a
// tester actually emits. A prompt that asked for objects while the parser only
// accepted strings (or the reverse) silently dropped every failure; both are
// accepted now, and the documented object form keeps all of its fields.
func TestParseTestFailuresAcceptsStringSlice(t *testing.T) {
	t.Run("string slice", func(t *testing.T) {
		got := parseTestFailures("ran tests\nTEST_FAILURES_JSON: [\"TestFoo\", \"TestBar\"]\nVERDICT: FAIL")
		if len(got) != 2 {
			t.Fatalf("parsed %d failures, want 2: %+v", len(got), got)
		}
		if got[0].Test != "TestFoo" || got[1].Test != "TestBar" {
			t.Fatalf("string failures mapped to %+v, want the names in Test", got)
		}
	})
	t.Run("object array keeps its fields", func(t *testing.T) {
		got := parseTestFailures(`TEST_FAILURES_JSON: [{"test": "TestFoo", "file": "foo_test.go", "line": 42, "message": "got 1, want 2"}]` + "\nVERDICT: FAIL")
		if len(got) != 1 {
			t.Fatalf("parsed %d failures, want 1: %+v", len(got), got)
		}
		want := TestFailure{File: "foo_test.go", Line: 42, Test: "TestFoo", Message: "got 1, want 2"}
		if got[0] != want {
			t.Fatalf("parsed %+v, want %+v", got[0], want)
		}
	})
	t.Run("empty and malformed", func(t *testing.T) {
		for _, in := range []string{
			"TEST_FAILURES_JSON: []\nVERDICT: PASS",
			"TEST_FAILURES_JSON:\nVERDICT: FAIL",
			"TEST_FAILURES_JSON: [{oops\nVERDICT: FAIL",
			"no marker at all",
		} {
			if got := parseTestFailures(in); got != nil {
				t.Fatalf("parseTestFailures(%q) = %+v, want nil", in, got)
			}
		}
	})
}
