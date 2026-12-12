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

// gatedStreamProvider delivers its first event at once, then holds the stream
// open until the title call has been issued (or a deadline passes). Holding it
// open is what pins the dispatch's position: a dispatch moved to a later event,
// below the drain guards, or after the stream loop can only fire once the
// provider releases the stream, so it is no longer issued while the request is
// in flight.
type gatedStreamProvider struct {
	content string
	seq     *seqCounter
	gate    <-chan struct{}

	firstSeq   atomic.Int64
	issuedOpen atomic.Bool
	// closedOpen records the release reason so a failure can say whether the
	// stream shut on the gate or on the deadline.
	closedOpen atomic.Bool
}

func (p *gatedStreamProvider) Name() string { return "gated" }
func (p *gatedStreamProvider) Models(context.Context) ([]schema.ModelInfo, error) {
	return nil, nil
}
func (p *gatedStreamProvider) Capabilities(context.Context) schema.ProviderCapabilities {
	return schema.ProviderCapabilities{}
}
func (p *gatedStreamProvider) Chat(ctx context.Context, _ schema.ChatRequest) (<-chan schema.ChatEvent, error) {
	ch := make(chan schema.ChatEvent)
	go func() {
		defer close(ch)
		// Recorded before the send, which happens-before the runner's receive
		// and therefore before any dispatch the receive triggers.
		p.firstSeq.Store(int64(p.seq.next()))
		ch <- schema.ChatEvent{Type: schema.ChatEventDelta, Delta: p.content}
		select {
		case <-p.gate:
			p.issuedOpen.Store(true)
		case <-time.After(2 * time.Second):
			p.closedOpen.Store(true)
		case <-ctx.Done():
			return
		}
		ch <- schema.ChatEvent{Type: schema.ChatEventDone, FinishReason: "stop"}
	}()
	return ch, nil
}

// gateTitleManager records the sequence number of its call and closes gate, so
// the provider learns the title was issued while it was holding the stream.
type gateTitleManager struct {
	seq  *seqCounter
	gate chan struct{}
	once sync.Once

	mu     sync.Mutex
	orders []int
}

func (m *gateTitleManager) OnUserTurn(context.Context, string) TitleOutcome {
	order := m.seq.next()
	m.mu.Lock()
	m.orders = append(m.orders, order)
	m.mu.Unlock()
	m.once.Do(func() { close(m.gate) })
	return TitleKept
}

func (m *gateTitleManager) TitleTimeout() time.Duration { return time.Second }

func (m *gateTitleManager) snapshot() []int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]int(nil), m.orders...)
}

// TestOffPathTitleIsIssuedAfterFirstMainEvent proves both halves of the
// dispatch's position: the title is issued only after the main request's first
// event, and it is issued while that stream is still open. The sequence numbers
// come from seqCounter (runner_copyfrom_test.go); the held-open stream is what
// rules out a dispatch on a later event or after the loop, which the first-event
// comparison alone cannot see.
func TestOffPathTitleIsIssuedAfterFirstMainEvent(t *testing.T) {
	state := newTestState(t)
	seq := &seqCounter{}
	gate := make(chan struct{})
	p := &gatedStreamProvider{
		content: `{"rationale":"done","action":{"type":"final","content":"ok"}}`,
		seq:     seq,
		gate:    gate,
	}
	mgr := &gateTitleManager{seq: seq, gate: gate}
	r := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.TitleManager = mgr

	if _, err := r.RunTask(context.Background(), "what is a parser?"); err != nil {
		t.Fatalf("RunTask err = %v", err)
	}
	orders := mgr.snapshot()
	if len(orders) != 1 {
		t.Fatalf("title manager invoked %d times, want 1", len(orders))
	}
	firstEvent := int(p.firstSeq.Load())
	if firstEvent == 0 {
		t.Fatal("the main provider never delivered a first event")
	}
	if orders[0] < firstEvent {
		t.Fatalf("title issued before the main request was in flight (title seq %d, first event seq %d)", orders[0], firstEvent)
	}
	if p.closedOpen.Load() {
		t.Fatal("the stream was released on the deadline, so the dispatch timing was not measured")
	}
	if !p.issuedOpen.Load() {
		t.Fatal("title was not issued while the main stream was open: dispatch is not on the first event")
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

func (m *joinedTitleManager) OnUserTurn(ctx context.Context, _ string) TitleOutcome {
	close(m.entered)
	<-ctx.Done()
	m.exited.Store(true)
	return TitleCancelled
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

// TestOffPathTitleGraceExpiryRecordsTimeout pins the vocabulary's two
// cancellations apart: a title the grace stopped waiting for is a timeout, and
// only an interrupt is a cancellation. Both reach the manager as
// context.Canceled, so the group's expiry bit is what makes the difference
// visible in the sample.
func TestOffPathTitleGraceExpiryRecordsTimeout(t *testing.T) {
	state := newTestState(t)
	mgr := &joinedTitleManager{entered: make(chan struct{}), timeout: 20 * time.Millisecond}
	r := NewRunner(&agenttest.ScriptedProvider{
		Responses: []string{`{"rationale":"done","action":{"type":"final","content":"ok"}}`},
	}, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.TitleManager = mgr

	if _, err := r.RunTask(context.Background(), "quick turn"); err != nil {
		t.Fatalf("RunTask err = %v", err)
	}
	_, samples := state.OffPathDiagnostics()
	if len(samples) != 1 {
		t.Fatalf("off-path samples = %+v, want exactly one", samples)
	}
	if got := samples[0].Outcome; got != string(TitleTimeout) {
		t.Fatalf("off-path outcome = %q, want %q: the grace, not the user, stopped this call", got, TitleTimeout)
	}
}

// TestOffPathTitleInterruptRecordsCancelled is the other half of the pair: the
// turn's own context cancelled the call, so the sample says cancelled.
func TestOffPathTitleInterruptRecordsCancelled(t *testing.T) {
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
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("RunTask did not return after the interrupt")
	}
	_, samples := state.OffPathDiagnostics()
	if len(samples) != 1 {
		t.Fatalf("off-path samples = %+v, want exactly one", samples)
	}
	if got := samples[0].Outcome; got != string(TitleCancelled) {
		t.Fatalf("off-path outcome = %q, want %q: the user stopped this turn, not the grace", got, TitleCancelled)
	}
}

// TestOffPathTitleSampleUsesArmedStateAndClock replays a config reload landing
// between the arm and the sample: CopyFrom rewrites Runner.State and Runner.Now
// from another goroutine with no synchronisation, so the goroutine that records
// the sample must use the values captured at arm time. Reading the Runner there
// would write the sample into the reloaded session and measure it against the
// wrong clock.
func TestOffPathTitleSampleUsesArmedStateAndClock(t *testing.T) {
	armed := newTestState(t)
	reloaded := newTestState(t)
	p := &agenttest.ScriptedProvider{
		Responses: []string{`{"rationale":"done","action":{"type":"final","content":"ok"}}`},
	}
	title := &countingTitleManager{}
	r := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), armed, "test-model")
	r.TitleManager = title
	// Chat runs on the turn goroutine after the arm: the window a reload
	// occupies. The title call is still issued off the first event and recorded
	// on the goroutine, which is where the reloaded fields must not be read.
	p.OnChat = func(int, schema.ChatRequest) {
		r.State = reloaded
		r.Now = func() time.Time { return time.Now().Add(time.Hour) }
	}

	if _, err := r.RunTask(context.Background(), "reload during preflight"); err != nil {
		t.Fatalf("RunTask err = %v", err)
	}
	_, samples := armed.OffPathDiagnostics()
	if len(samples) != 1 {
		t.Fatalf("armed session off-path samples = %+v, want one sample recorded there", samples)
	}
	if d := samples[0].DurationMs; d >= int64(time.Hour/time.Millisecond) {
		t.Fatalf("off-path duration = %dms, measured against the reloaded clock instead of the armed one", d)
	}
	if aggs, samples := reloaded.OffPathDiagnostics(); len(aggs) != 0 || len(samples) != 0 {
		t.Fatalf("reloaded session received the sample: aggs=%+v samples=%+v", aggs, samples)
	}
}

// sleepingTitleManager models a title call that takes longer than the join
// grace but is only ever stopped by cancellation.
type sleepingTitleManager struct {
	delay   time.Duration
	timeout time.Duration
	applied atomic.Bool
}

func (m *sleepingTitleManager) OnUserTurn(ctx context.Context, _ string) TitleOutcome {
	select {
	case <-time.After(m.delay):
		m.applied.Store(true)
		return TitleApplied
	case <-ctx.Done():
		return TitleCancelled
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

// TestOffPathTitleSurvivesManagerClearedMidTurn replays a config reload that
// disables titling inside the arm-to-dispatch window: reloadAgentRuntime nils
// Runner.TitleManager from another goroutine, so the armed latch must carry the
// manager it captured at arm time rather than re-reading the field from the
// goroutine that issues the call.
func TestOffPathTitleSurvivesManagerClearedMidTurn(t *testing.T) {
	state := newTestState(t)
	p := &agenttest.ScriptedProvider{
		Responses: []string{`{"rationale":"done","action":{"type":"final","content":"ok"}}`},
	}
	title := &countingTitleManager{}
	r := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.TitleManager = title
	// Chat runs on the turn goroutine, after the arm and before the first
	// event: exactly the window a reload landing during preflight occupies.
	p.OnChat = func(int, schema.ChatRequest) { r.TitleManager = nil }

	if _, err := r.RunTask(context.Background(), "reload during preflight"); err != nil {
		t.Fatalf("RunTask err = %v", err)
	}
	if title.calls != 1 {
		t.Fatalf("title manager invoked %d times, want 1 from the manager captured at arm time", title.calls)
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
