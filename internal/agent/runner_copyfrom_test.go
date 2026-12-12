package agent

import (
	"context"
	"sync"
	"testing"
	"time"

	"marshal/internal/agent/agenttest"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/llm/schema"
	"marshal/internal/tools/policy"
	"marshal/internal/tools/registry"
)

// TestCopyFromRefreshesHooks guards the reload path: app.reloadAgentRuntime
// mutates a live runner in place via CopyFrom, so the rebuilt runner's
// session-scoped hooks must be adopted or a config reload silently keeps the
// stale TitleManager/Classifier closures bound to the old route.
func TestCopyFromRefreshesHooks(t *testing.T) {
	classifierCalled := false
	classifier := func(ctx context.Context, goal string) (TaskClass, error) {
		classifierCalled = true
		return ClassEdit, nil
	}

	source := &Runner{
		HookRunner:   fakeHookRunner{},
		TitleManager: fakeTitleManager{},
		Classifier:   classifier,
	}
	target := &Runner{}
	target.CopyFrom(source)

	if target.Classifier == nil {
		t.Fatal("CopyFrom did not transfer Classifier")
	}
	if _, err := target.Classifier(context.Background(), "goal"); err != nil {
		t.Fatalf("transferred Classifier errored: %v", err)
	}
	if !classifierCalled {
		t.Fatal("transferred Classifier closure was not the source's")
	}
	if target.TitleManager == nil {
		t.Fatal("CopyFrom did not transfer TitleManager")
	}
	if target.HookRunner == nil {
		t.Fatal("CopyFrom did not transfer HookRunner")
	}

	// A target that had prior hooks must have them replaced, not preserved.
	source2 := &Runner{}
	target2 := &Runner{Classifier: classifier}
	target2.CopyFrom(source2)
	if target2.Classifier != nil {
		t.Fatal("CopyFrom preserved a stale Classifier when source had nil")
	}
}

// TestCopyFromTransfersVerificationGate guards the reload path for the
// verification-gate fallback: app.reloadAgentRuntime rebuilds the runner and
// mutates the live one in place via CopyFrom, so the global gate flag must
// transfer, and a gate-off source must clear a stale on-value.
func TestCopyFromTransfersVerificationGate(t *testing.T) {
	target := &Runner{}
	target.CopyFrom(&Runner{VerificationGate: true})
	if !target.VerificationGate {
		t.Fatal("CopyFrom did not transfer VerificationGate")
	}

	target2 := &Runner{VerificationGate: true}
	target2.CopyFrom(&Runner{})
	if target2.VerificationGate {
		t.Fatal("CopyFrom preserved a stale VerificationGate when source had false")
	}
}

type blockingTitleManager struct {
	entered chan struct{}
	release chan struct{}
	// onEnter runs once the title call is issued and before it blocks, so a
	// test can inspect state as of that instant.
	onEnter func()
}

func (m *blockingTitleManager) OnUserTurn(ctx context.Context, _ string) TitleOutcome {
	if m.onEnter != nil {
		m.onEnter()
	}
	close(m.entered)
	select {
	case <-m.release:
	case <-ctx.Done():
	}
	return TitleKept
}

func (m *blockingTitleManager) TitleTimeout() time.Duration { return 20 * time.Millisecond }

// TestRunnerPublishesUserMessageBeforeTitleGeneration proves the prompt is
// published before the turn's title call is issued. Titling is off-path now
// (async-title item 1): it is armed at turn start without I/O and issued on
// the main request's first stream event, so what must hold is that the user
// message is already in the transcript when the title call starts — never that
// titling blocks the turn.
func TestRunnerPublishesUserMessageBeforeTitleGeneration(t *testing.T) {
	state := newTestState(t)
	p := &agenttest.ScriptedProvider{
		Responses: scriptRepeats(1, `{"rationale":"done","action":{"type":"final","content":"ok"}}`),
	}
	r := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	var atIssue []session.Message
	mgr := &blockingTitleManager{entered: make(chan struct{}), release: make(chan struct{})}
	mgr.onEnter = func() { atIssue = state.Messages() }
	r.TitleManager = mgr
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := r.RunTask(ctx, "show me immediately")
		done <- err
	}()
	defer func() {
		cancel()
		close(mgr.release)
		<-done
	}()
	select {
	case <-mgr.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("title generation never started")
	}
	if len(atIssue) == 0 || atIssue[0].Role != session.RoleUser || atIssue[0].Content != "show me immediately" {
		t.Fatalf("user message must be published before the title call is issued; got %+v", atIssue)
	}
}

type fakeTitleManager struct{}

func (fakeTitleManager) OnUserTurn(context.Context, string) TitleOutcome { return TitleKept }
func (fakeTitleManager) TitleTimeout() time.Duration                     { return time.Second }

// seqCounter hands out monotonically increasing sequence numbers so a test
// can assert that one event happened before another without relying on
// timing or goroutine scheduling.
type seqCounter struct {
	mu sync.Mutex
	n  int
}

func (c *seqCounter) next() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.n++
	return c.n
}

// recordingTitleManager records the sequence number and goal of every
// OnUserTurn call.
type recordingTitleManager struct {
	seq *seqCounter

	mu     sync.Mutex
	goals  []string
	orders []int
}

func (m *recordingTitleManager) OnUserTurn(_ context.Context, goal string) TitleOutcome {
	order := m.seq.next()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.goals = append(m.goals, goal)
	m.orders = append(m.orders, order)
	return TitleKept
}

func (m *recordingTitleManager) TitleTimeout() time.Duration { return time.Second }

func (m *recordingTitleManager) snapshot() ([]string, []int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.goals...), append([]int(nil), m.orders...)
}

// seqProvider wraps a scripted provider and records the sequence number of
// every Chat call and of the moment each request's first stream event was
// delivered to the runner, so a test can prove the off-path title was issued
// only once the main request was provably in flight.
type seqProvider struct {
	*agenttest.ScriptedProvider
	seq *seqCounter

	mu          sync.Mutex
	orders      []int
	firstEvents []int
}

func (p *seqProvider) Chat(ctx context.Context, req schema.ChatRequest) (<-chan schema.ChatEvent, error) {
	order := p.seq.next()
	p.mu.Lock()
	p.orders = append(p.orders, order)
	p.mu.Unlock()
	inner, err := p.ScriptedProvider.Chat(ctx, req)
	if err != nil {
		return inner, err
	}
	// Forward through an unbuffered channel so the recorded sequence number
	// happens-before the runner consumes the event: the send cannot complete
	// until the consumer receives it, and dispatch happens after that.
	out := make(chan schema.ChatEvent)
	go func() {
		defer close(out)
		first := true
		for event := range inner {
			if first {
				first = false
				n := p.seq.next()
				p.mu.Lock()
				p.firstEvents = append(p.firstEvents, n)
				p.mu.Unlock()
			}
			out <- event
		}
	}()
	return out, nil
}

// firstEventOrders returns the recorded first-event sequence numbers.
func (p *seqProvider) firstEventOrders() []int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]int(nil), p.firstEvents...)
}

// TestRunnerInvokesTitleManagerOnTurnStart proves the runner drives the
// off-path titler on a real RunTask turn: the manager is invoked with the
// user's goal, but only after that turn's main request is in flight — the
// first stream event has been delivered — never at turn start. It is invoked
// once per turn, including on a second turn.
func TestRunnerInvokesTitleManagerOnTurnStart(t *testing.T) {
	state := newTestState(t)
	seq := &seqCounter{}
	p := &seqProvider{
		ScriptedProvider: &agenttest.ScriptedProvider{
			Responses: scriptRepeats(2, `{"rationale":"done","action":{"type":"final","content":"ok"}}`),
		},
		seq: seq,
	}
	mgr := &recordingTitleManager{seq: seq}
	r := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.TitleManager = mgr

	if _, err := r.RunTask(context.Background(), "first goal"); err != nil {
		t.Fatalf("first RunTask err = %v", err)
	}
	goals, orders := mgr.snapshot()
	if len(goals) != 1 {
		t.Fatalf("title manager invoked %d times after first turn, want 1", len(goals))
	}
	if goals[0] != "first goal" {
		t.Fatalf("title manager goal = %q, want %q", goals[0], "first goal")
	}
	firstEvents := p.firstEventOrders()
	if len(firstEvents) == 0 {
		t.Fatal("main provider's first stream event was never delivered")
	}
	if orders[0] < firstEvents[0] {
		t.Fatalf("title manager ran before the turn's first provider stream event (manager seq %d, first event seq %d)", orders[0], firstEvents[0])
	}

	// Second turn: invoked again, still only after that turn's first event.
	if _, err := r.RunTask(context.Background(), "second goal"); err != nil {
		t.Fatalf("second RunTask err = %v", err)
	}
	goals, orders = mgr.snapshot()
	firstEvents = p.firstEventOrders()
	if len(goals) != 2 {
		t.Fatalf("title manager invoked %d times after second turn, want 2", len(goals))
	}
	if goals[1] != "second goal" {
		t.Fatalf("second title manager goal = %q, want %q", goals[1], "second goal")
	}
	if len(firstEvents) < 2 {
		t.Fatalf("second turn's first stream event was never delivered (got %d)", len(firstEvents))
	}
	if orders[1] < firstEvents[1] {
		t.Fatalf("title manager ran before the second turn's first stream event (manager seq %d, first event seq %d)", orders[1], firstEvents[1])
	}
}

// TestRunnerSkipsTitleManagerForSubagent proves the depth-0 gate on the
// turn-start titler: a nested subagent session (depth > 0) must not drive the
// title manager at all, because titling is a top-level-session concern. The
// chat itself must still proceed normally.
func TestRunnerSkipsTitleManagerForSubagent(t *testing.T) {
	state := session.New(config.Default(), t.TempDir(), time.Unix(100, 0), session.Persistence{}, session.WithDepth(1))
	seq := &seqCounter{}
	p := &seqProvider{
		ScriptedProvider: &agenttest.ScriptedProvider{
			Responses: scriptRepeats(1, `{"rationale":"done","action":{"type":"final","content":"ok"}}`),
		},
		seq: seq,
	}
	mgr := &recordingTitleManager{seq: seq}
	r := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.TitleManager = mgr

	if _, err := r.RunTask(context.Background(), "subagent goal"); err != nil {
		t.Fatalf("RunTask err = %v", err)
	}

	if goals, _ := mgr.snapshot(); len(goals) != 0 {
		t.Fatalf("title manager invoked %d times for a depth-%d session, want 0", len(goals), state.SubagentDepth())
	}
	if len(p.orders) == 0 {
		t.Fatal("main provider Chat was never called; the turn did not proceed")
	}
}

// TestCopyFromTransfersExecutionControl guards the reload path for the
// execution-control seam: app.reloadAgentRuntime rebuilds the runner and mutates
// the live one in place via CopyFrom, so the rebuilt seam must transfer — or a
// reloaded runner silently loses the ability to give an explicit stop a target.
func TestCopyFromTransfersExecutionControl(t *testing.T) {
	state := newTestState(t)
	svc := &fakeStopService{}
	state.SetTurnStopService(svc)

	control := NewSessionExecutionControl(state)
	target := &Runner{}
	target.CopyFrom(&Runner{ExecutionControl: control})
	if target.ExecutionControl == nil {
		t.Fatal("CopyFrom did not transfer ExecutionControl")
	}

	// A source without one must clear a stale seam, not preserve it.
	stale := &Runner{ExecutionControl: control}
	stale.CopyFrom(&Runner{})
	if stale.ExecutionControl != nil {
		t.Fatal("CopyFrom preserved a stale ExecutionControl when source had nil")
	}
}

// TestDirectRunnerAllocatesItsOwnStopGroup pins the direct-use path: a runner
// with no parent registration still gets a stop target of its own, so a turn
// driven outside the TUI (a script, a test, an embedded caller) can be stopped.
func TestDirectRunnerAllocatesItsOwnStopGroup(t *testing.T) {
	state := newTestState(t)
	svc := &fakeStopService{}
	state.SetTurnStopService(svc)

	p := &agenttest.ScriptedProvider{
		Responses: []string{`{"rationale":"done","action":{"type":"final","content":"ok"}}`},
	}
	r := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.ExecutionControl = NewSessionExecutionControl(state)

	// While the turn runs, its group is registered and reachable.
	if _, err := r.RunTask(context.Background(), "direct run"); err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if token := state.CurrentTurnStop(); token != nil {
		t.Fatalf("direct runner left its registration behind: %q", token.TurnID())
	}
	if stops, _, _ := svc.snapshot(); len(stops) != 0 {
		t.Fatalf("a normally-finished direct run requested a stop: %v", stops)
	}
}
