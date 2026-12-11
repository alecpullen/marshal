package agent

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"marshal/internal/agent/agenttest"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/llm/schema"
	"marshal/internal/tools/policy"
	"marshal/internal/tools/registry"
)

// These tests pin async-title item 1: the turn-start title call is armed
// without I/O, issued on the turn's first provider stream event, and joined
// before RunTask returns.

// TestOffPathTitleIsIssuedAfterFirstMainEvent proves the ordering that makes
// the call off-path: the title manager must run only once the main request is
// provably in flight, which is the first event the stream delivers to the
// runner. The sequence numbers come from seqProvider (runner_copyfrom_test.go),
// which records both the Chat call and the first forwarded event.
func TestOffPathTitleIsIssuedAfterFirstMainEvent(t *testing.T) {
	state := newTestState(t)
	seq := &seqCounter{}
	p := &seqProvider{
		ScriptedProvider: &agenttest.ScriptedProvider{
			Responses: []string{`{"rationale":"done","action":{"type":"final","content":"ok"}}`},
		},
		seq: seq,
	}
	mgr := &recordingTitleManager{seq: seq}
	r := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.TitleManager = mgr

	if _, err := r.RunTask(context.Background(), "what is a parser?"); err != nil {
		t.Fatalf("RunTask err = %v", err)
	}
	_, orders := mgr.snapshot()
	events := p.firstEventOrders()
	if len(orders) != 1 {
		t.Fatalf("title manager invoked %d times, want 1", len(orders))
	}
	if len(events) != 1 {
		t.Fatalf("first stream event recorded %d times, want 1", len(events))
	}
	if orders[0] < events[0] {
		t.Fatalf("title issued before the main request was in flight (title seq %d, first event seq %d)", orders[0], events[0])
	}
}

// TestOffPathTitleIssuedOncePerTurn proves the latch: a turn with two provider
// steps (a tool call, then the answer) dispatches the title exactly once.
func TestOffPathTitleIssuedOncePerTurn(t *testing.T) {
	state := newTestState(t)
	reg := registry.New()
	if err := reg.Register(registry.Tool{
		Name:        "probe.read",
		Description: "probe",
		Risk:        registry.RiskReadOnly,
		Handler: func(context.Context, registry.ToolCall) (registry.ToolResult, error) {
			return registry.ToolResult{Content: "probe ok", Summary: "probe"}, nil
		},
	}); err != nil {
		t.Fatalf("Register probe.read: %v", err)
	}
	p := &agenttest.ScriptedProvider{
		Responses: []string{
			`{"rationale":"act","action":{"type":"tool_call","tool":"probe.read","args":{}}}`,
			`{"rationale":"done","action":{"type":"final","content":"ok"}}`,
		},
	}
	title := &countingTitleManager{}
	r := NewRunner(p, reg, policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.TitleManager = title

	if _, err := r.RunTask(context.Background(), "use the probe"); err != nil {
		t.Fatalf("RunTask err = %v", err)
	}
	if p.Calls < 2 {
		t.Fatalf("provider calls = %d, want at least 2 (one tool step, one answer)", p.Calls)
	}
	if title.calls != 1 {
		t.Fatalf("title manager invoked %d times in a two-step turn, want exactly 1", title.calls)
	}
}

// TestOffPathTitleNotArmedForSubagent proves the depth gate: a nested session
// arms nothing, so no title call is ever issued.
func TestOffPathTitleNotArmedForSubagent(t *testing.T) {
	state := session.New(config.Default(), t.TempDir(), time.Unix(100, 0), session.Persistence{}, session.WithDepth(1))
	title := &countingTitleManager{}
	r := NewRunner(&agenttest.ScriptedProvider{
		Responses: []string{`{"rationale":"done","action":{"type":"final","content":"ok"}}`},
	}, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.TitleManager = title

	if _, err := r.RunTask(context.Background(), "subagent goal"); err != nil {
		t.Fatalf("RunTask err = %v", err)
	}
	if title.calls != 0 {
		t.Fatalf("title manager invoked %d times for a depth-%d session, want 0", title.calls, state.SubagentDepth())
	}
}

// chatErrorProvider fails the request before any stream exists, which is the
// provider-error case: no first event, so no title.
type chatErrorProvider struct{ err error }

func (p *chatErrorProvider) Name() string { return "chat-error" }
func (p *chatErrorProvider) Models(context.Context) ([]schema.ModelInfo, error) {
	return nil, nil
}
func (p *chatErrorProvider) Chat(context.Context, schema.ChatRequest) (<-chan schema.ChatEvent, error) {
	return nil, p.err
}
func (p *chatErrorProvider) Capabilities(context.Context) schema.ProviderCapabilities {
	return schema.ProviderCapabilities{}
}

// TestOffPathTitleNotIssuedWhenProviderFailsBeforeFirstEvent proves a failed
// request issues nothing and leaves nothing running: the latch is cleared at
// turn end and the group is empty, so the join returns immediately.
func TestOffPathTitleNotIssuedWhenProviderFailsBeforeFirstEvent(t *testing.T) {
	state := newTestState(t)
	title := &countingTitleManager{}
	r := NewRunner(&chatErrorProvider{err: errors.New("boom")},
		registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.TitleManager = title
	r.MaxRetries = 0

	if _, err := r.RunTask(context.Background(), "this will fail"); err == nil {
		t.Fatal("RunTask returned nil error for a failing provider")
	}
	if title.calls != 0 {
		t.Fatalf("title manager invoked %d times, want 0 (no event means no dispatch)", title.calls)
	}
	if r.offPath != nil {
		t.Fatal("off-path group survived the turn")
	}
	if arm := r.titleArm.Load(); arm != nil {
		t.Fatal("title arm survived the turn; a later call could fire a stale goal")
	}
}

// joinedTitleManager blocks until its context is cancelled — the shape of a
// title request queued behind a single-backend main request. It records that
// its goroutine returned, so a test can prove the turn joined it.
type joinedTitleManager struct {
	entered chan struct{}
	timeout time.Duration
	exited  atomic.Bool
}

func (m *joinedTitleManager) OnUserTurn(ctx context.Context, _ string) {
	close(m.entered)
	<-ctx.Done()
	m.exited.Store(true)
}

func (m *joinedTitleManager) TitleTimeout() time.Duration { return m.timeout }

// TestOffPathTitleCancelledByInterruptedTurn proves an interrupt cancels the
// title through the turn's context rather than making RunTask wait out the
// grace: the grace is long, yet the turn returns promptly.
func TestOffPathTitleCancelledByInterruptedTurn(t *testing.T) {
	state := newTestState(t)
	mgr := &joinedTitleManager{entered: make(chan struct{}), timeout: 30 * time.Second}
	r := NewRunner(&agenttest.ScriptedProvider{
		Responses: []string{`{"rationale":"done","action":{"type":"final","content":"ok"}}`},
	}, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.TitleManager = mgr

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := r.RunTask(ctx, "long turn")
		done <- err
	}()
	select {
	case <-mgr.entered:
	case <-time.After(2 * time.Second):
		cancel()
		t.Fatal("title call never started")
	}
	start := time.Now()
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("RunTask did not return after the interrupt; the grace was waited out")
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("RunTask took %s after the interrupt, want well under the %s grace", elapsed, mgr.timeout)
	}
	if !mgr.exited.Load() {
		t.Fatal("the title goroutine had not returned when RunTask did")
	}
}

// TestOffPathTitleJoinedBeforeRunTaskReturns proves the turn waits for the
// title goroutine: the grace expires, the call is cancelled, and only then does
// RunTask return — the goroutine writes session state, so it must not outlive
// the turn.
func TestOffPathTitleJoinedBeforeRunTaskReturns(t *testing.T) {
	state := newTestState(t)
	mgr := &joinedTitleManager{entered: make(chan struct{}), timeout: 20 * time.Millisecond}
	r := NewRunner(&agenttest.ScriptedProvider{
		Responses: []string{`{"rationale":"done","action":{"type":"final","content":"ok"}}`},
	}, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.TitleManager = mgr

	start := time.Now()
	if _, err := r.RunTask(context.Background(), "quick turn"); err != nil {
		t.Fatalf("RunTask err = %v", err)
	}
	if elapsed := time.Since(start); elapsed < mgr.timeout {
		t.Fatalf("RunTask returned after %s, before the %s grace could be applied", elapsed, mgr.timeout)
	}
	if !mgr.exited.Load() {
		t.Fatal("RunTask returned while the title goroutine was still running")
	}
}

// sleepingTitleManager models a title call that takes longer than the join
// grace but is only ever stopped by cancellation.
type sleepingTitleManager struct {
	delay   time.Duration
	timeout time.Duration
	applied atomic.Bool
}

func (m *sleepingTitleManager) OnUserTurn(ctx context.Context, _ string) {
	select {
	case <-time.After(m.delay):
		m.applied.Store(true)
	case <-ctx.Done():
	}
}

func (m *sleepingTitleManager) TitleTimeout() time.Duration { return m.timeout }

// slowStreamProvider delivers its first event at once, then keeps the stream
// open for delay, modelling a main turn that outlasts the title's grace.
type slowStreamProvider struct {
	content string
	delay   time.Duration
}

func (p *slowStreamProvider) Name() string { return "slow" }
func (p *slowStreamProvider) Models(context.Context) ([]schema.ModelInfo, error) {
	return nil, nil
}
func (p *slowStreamProvider) Capabilities(context.Context) schema.ProviderCapabilities {
	return schema.ProviderCapabilities{}
}
func (p *slowStreamProvider) Chat(ctx context.Context, _ schema.ChatRequest) (<-chan schema.ChatEvent, error) {
	ch := make(chan schema.ChatEvent)
	go func() {
		defer close(ch)
		ch <- schema.ChatEvent{Type: schema.ChatEventDelta, Delta: p.content}
		select {
		case <-time.After(p.delay):
		case <-ctx.Done():
			return
		}
		ch <- schema.ChatEvent{Type: schema.ChatEventDone, FinishReason: "stop"}
	}()
	return ch, nil
}

// TestOffPathTitleStillLandsWhenMainTurnOutlastsTheGrace is the queue case a
// call-time deadline would have broken: the title needs longer than the grace,
// but the main turn is still running, so the join finds the call finished
// rather than cancelling it.
func TestOffPathTitleStillLandsWhenMainTurnOutlastsTheGrace(t *testing.T) {
	state := newTestState(t)
	mgr := &sleepingTitleManager{delay: 200 * time.Millisecond, timeout: 50 * time.Millisecond}
	r := NewRunner(&slowStreamProvider{
		content: `{"rationale":"done","action":{"type":"final","content":"ok"}}`,
		delay:   600 * time.Millisecond,
	}, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.TitleManager = mgr

	if _, err := r.RunTask(context.Background(), "slow turn"); err != nil {
		t.Fatalf("RunTask err = %v", err)
	}
	if !mgr.applied.Load() {
		t.Fatal("title call was cancelled by the grace while the main turn was still running")
	}
}

// TestOffPathTitleGroupRefusesWorkAfterClose proves the group's own guard: once
// closed, goRun starts nothing and hands the cancel back to the caller, so a
// late dispatch cannot outlive the turn it belongs to.
func TestOffPathTitleGroupRefusesWorkAfterClose(t *testing.T) {
	g := newOffPathGroup(10 * time.Millisecond)
	g.closeAndWait()

	var ran atomic.Bool
	// The caller's own cancel must stay usable: the group hands it back
	// unexercised rather than starting anything.
	cancel := func() {}
	if ok := g.goRun(cancel, func() { ran.Store(true) }); ok {
		t.Fatal("goRun accepted work after closeAndWait")
	}
	// The caller keeps its own cancel; nothing may have run.
	time.Sleep(20 * time.Millisecond)
	if ran.Load() {
		t.Fatal("work ran after the group was closed")
	}
}

// TestOffPathGroupCloseAndWaitCancelsExpiredWork proves the join's second half:
// a call that ignores the grace is cancelled and still waited for.
func TestOffPathGroupCloseAndWaitCancelsExpiredWork(t *testing.T) {
	g := newOffPathGroup(20 * time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	exited := make(chan struct{})
	if !g.goRun(cancel, func() {
		defer wg.Done()
		<-ctx.Done()
		close(exited)
	}) {
		t.Fatal("goRun refused work on a fresh group")
	}
	g.closeAndWait()
	wg.Wait()
	select {
	case <-exited:
	default:
		t.Fatal("closeAndWait returned before the cancelled goroutine exited")
	}
}
