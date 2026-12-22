package agent

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/llm/schema"
	"marshal/internal/pubsub"
	"marshal/internal/tools/policy"
	"marshal/internal/tools/registry"
)

// toolArgProgressProvider emits a tool-argument progress event every interval
// for count events, then a done event. It models a model streaming a large
// file.write: bytes arrive steadily, but no content delta or tool-call event
// of its own is sent.
type toolArgProgressProvider struct {
	interval time.Duration
	count    int
}

func (p *toolArgProgressProvider) Name() string { return "tool-arg-progress" }

func (p *toolArgProgressProvider) Models(ctx context.Context) ([]schema.ModelInfo, error) {
	return nil, nil
}

func (p *toolArgProgressProvider) Capabilities(ctx context.Context) schema.ProviderCapabilities {
	return schema.ProviderCapabilities{}
}

func (p *toolArgProgressProvider) Chat(ctx context.Context, req schema.ChatRequest) (<-chan schema.ChatEvent, error) {
	events := make(chan schema.ChatEvent, 1)
	go func() {
		defer close(events)
		for i := 0; i < p.count; i++ {
			select {
			case <-ctx.Done():
				events <- schema.ChatEvent{Type: schema.ChatEventError, Err: ctx.Err()}
				return
			case <-time.After(p.interval):
			}
			events <- schema.ChatEvent{Type: schema.ChatEventProgress, ToolName: "file.write", ToolArgBytes: (i + 1) * 1024}
		}
		events <- schema.ChatEvent{Type: schema.ChatEventDone, FinishReason: "stop"}
	}()
	return events, nil
}

func TestIdleWatchdogResetByToolArgProgress(t *testing.T) {
	state := newTestState(t)
	p := &toolArgProgressProvider{interval: 20 * time.Millisecond, count: 15} // 300ms of streaming
	r := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.IdleTimeout = 100 * time.Millisecond

	if _, err := r.chatOnce(context.Background(), p, "test-model",
		[]schema.ChatMessage{{Role: schema.RoleUser, Content: "hi"}}, nil, false); err != nil {
		t.Fatalf("chatOnce err = %v, want success: tool-argument progress must reset the idle timer", err)
	}
}

func TestIdleWatchdogStillFiresOnSilence(t *testing.T) {
	state := newTestState(t)
	p := &toolArgProgressProvider{interval: 300 * time.Millisecond, count: 1}
	r := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.IdleTimeout = 50 * time.Millisecond

	start := time.Now()
	_, err := r.chatOnce(context.Background(), p, "test-model",
		[]schema.ChatMessage{{Role: schema.RoleUser, Content: "hi"}}, nil, false)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("chatOnce returned %v, want context.DeadlineExceeded", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("silent stream timed out too slowly: %v", elapsed)
	}
}

// eventsProvider returns a channel the test feeds directly, so the test controls
// exactly which events the runner sees and when it stops.
type eventsProvider struct {
	events <-chan schema.ChatEvent
}

func (p *eventsProvider) Name() string                                           { return "test-events" }
func (p *eventsProvider) Models(ctx context.Context) ([]schema.ModelInfo, error) { return nil, nil }
func (p *eventsProvider) Capabilities(ctx context.Context) schema.ProviderCapabilities {
	return schema.ProviderCapabilities{}
}
func (p *eventsProvider) Chat(ctx context.Context, req schema.ChatRequest) (<-chan schema.ChatEvent, error) {
	return p.events, nil
}

func TestToolProgressSetsActivityLabel(t *testing.T) {
	state := newTestState(t)
	broker := pubsub.NewBroker[session.Event]()
	state.SetEventBroker(broker)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sub := broker.Subscribe(ctx, pubsub.WithBufferSize[session.Event](64))

	events := make(chan schema.ChatEvent)
	p := &eventsProvider{events: events}
	r := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	// A frozen clock: every progress event lands inside the same interval, so
	// only the first may update the label.
	r.Now = func() time.Time { return time.Unix(100, 0) }

	done := make(chan error, 1)
	go func() {
		_, err := r.chatOnce(context.Background(), p, "test-model",
			[]schema.ChatMessage{{Role: schema.RoleUser, Content: "hi"}}, nil, false)
		done <- err
	}()
	go func() {
		events <- schema.ChatEvent{Type: schema.ChatEventProgress, ToolName: "file.write", ToolArgBytes: 4096}
		events <- schema.ChatEvent{Type: schema.ChatEventProgress, ToolName: "file.write", ToolArgBytes: 8192}
		events <- schema.ChatEvent{Type: schema.ChatEventProgress, ToolName: "file.write", ToolArgBytes: 12288}
		events <- schema.ChatEvent{Type: schema.ChatEventDone, FinishReason: "stop"}
		close(events)
	}()

	var labels []session.Activity
	collect := func(ev pubsub.Event[session.Event]) {
		if ev.Type == session.EventActivityChanged && ev.Payload.Activity != nil && ev.Payload.Activity.Kind == session.ActivityTool {
			labels = append(labels, *ev.Payload.Activity)
		}
	}
wait:
	for {
		select {
		case ev := <-sub:
			collect(ev)
		case err := <-done:
			if err != nil {
				t.Fatalf("chatOnce: %v", err)
			}
			break wait
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for chatOnce")
		}
	}
	// Drain any activity events published before chatOnce returned.
drain:
	for {
		select {
		case ev := <-sub:
			collect(ev)
		default:
			break drain
		}
	}
	if len(labels) != 1 {
		t.Fatalf("tool activity labels = %d, want 1 (throttled to one update per interval): %+v", len(labels), labels)
	}
	if !strings.Contains(labels[0].Label, "writing file.write") || !strings.Contains(labels[0].Label, "4 KB") {
		t.Fatalf("label = %q, want it to name the tool and the KB count", labels[0].Label)
	}
}

// TestToolProgressLabelUpdatesAfterInterval checks that a progress event after
// toolProgressLabelInterval updates the label again, using an injected clock.
func TestToolProgressLabelUpdatesAfterInterval(t *testing.T) {
	state := newTestState(t)
	broker := pubsub.NewBroker[session.Event]()
	state.SetEventBroker(broker)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sub := broker.Subscribe(ctx, pubsub.WithBufferSize[session.Event](64))

	events := make(chan schema.ChatEvent)
	p := &eventsProvider{events: events}
	r := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	var clockNs atomic.Int64
	r.Now = func() time.Time {
		return time.Unix(100, clockNs.Load())
	}

	done := make(chan error, 1)
	go func() {
		_, err := r.chatOnce(context.Background(), p, "test-model",
			[]schema.ChatMessage{{Role: schema.RoleUser, Content: "hi"}}, nil, false)
		done <- err
	}()

	// send delivers one event, failing the test if the runner stops instead.
	send := func(ev schema.ChatEvent) {
		t.Helper()
		select {
		case events <- ev:
		case err := <-done:
			t.Fatalf("chatOnce returned before the test event %+v: %v", ev, err)
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out sending event %+v", ev)
		}
	}

	// Event 1 emits the first label; the clock is still at t0.
	send(schema.ChatEvent{Type: schema.ChatEventProgress, ToolName: "file.write", ToolArgBytes: 4096})
	// A heartbeat has no tool name, so it emits no label. Its receive proves
	// event 1 was fully processed, including recording the label's timestamp.
	send(schema.ChatEvent{Type: schema.ChatEventProgress})
	// Advance past toolProgressLabelInterval: the 8 KB update must label again.
	clockNs.Store(int64(2 * time.Second))
	send(schema.ChatEvent{Type: schema.ChatEventProgress, ToolName: "file.write", ToolArgBytes: 8192})
	send(schema.ChatEvent{Type: schema.ChatEventDone, FinishReason: "stop"})
	close(events)
	if err := <-done; err != nil {
		t.Fatalf("chatOnce: %v", err)
	}

	var labels []session.Activity
drain:
	for {
		select {
		case ev := <-sub:
			if ev.Type == session.EventActivityChanged && ev.Payload.Activity != nil && ev.Payload.Activity.Kind == session.ActivityTool {
				labels = append(labels, *ev.Payload.Activity)
			}
		default:
			break drain
		}
	}
	if len(labels) != 2 || !strings.Contains(labels[0].Label, "4 KB") || !strings.Contains(labels[1].Label, "8 KB") {
		t.Fatalf("labels = %+v, want an update at 4 KB and another at 8 KB after the interval", labels)
	}
}

// cutOffWriteProvider models a model whose first attempt streams tool
// arguments and then goes silent: the idle watchdog cuts it off. The resend
// fails with a network drop, so waitForConnectivity must resend again without
// duplicating the cut-off note; the next resend succeeds.
type cutOffWriteProvider struct {
	mu       sync.Mutex
	calls    int
	bytes    int
	requests []schema.ChatRequest
}

func (p *cutOffWriteProvider) Name() string { return "cut-off-write" }

func (p *cutOffWriteProvider) Models(ctx context.Context) ([]schema.ModelInfo, error) {
	return nil, nil
}

func (p *cutOffWriteProvider) Capabilities(ctx context.Context) schema.ProviderCapabilities {
	return schema.ProviderCapabilities{}
}

func (p *cutOffWriteProvider) Chat(ctx context.Context, req schema.ChatRequest) (<-chan schema.ChatEvent, error) {
	p.mu.Lock()
	p.calls++
	call := p.calls
	p.requests = append(p.requests, req)
	p.mu.Unlock()

	events := make(chan schema.ChatEvent, 1)
	switch call {
	case 1:
		go func() {
			defer close(events)
			events <- schema.ChatEvent{Type: schema.ChatEventProgress, ToolName: "file.write", ToolArgBytes: p.bytes}
			// Go silent: the idle watchdog cuts the attempt off.
			<-ctx.Done()
			events <- schema.ChatEvent{Type: schema.ChatEventError, Err: ctx.Err()}
		}()
	case 2:
		events <- schema.ChatEvent{Type: schema.ChatEventError, Err: &url.Error{Op: "Post", URL: "http://provider", Err: syscall.ECONNRESET}}
		close(events)
	default:
		events <- schema.ChatEvent{Type: schema.ChatEventDone, FinishReason: "stop"}
		close(events)
	}
	return events, nil
}

// noteCount counts the cut-off notes among messages.
func noteCount(messages []schema.ChatMessage) int {
	n := 0
	for _, m := range messages {
		if strings.Contains(m.Content, "cut off while streaming the arguments of") {
			n++
		}
	}
	return n
}

// lastNonVolatile returns the last message the request carries from history
// (excluding the runner's per-request volatile working-state tail appended
// after it), or the zero message when there is none.
func lastNonVolatile(messages []schema.ChatMessage) schema.ChatMessage {
	for i := len(messages) - 1; i >= 0; i-- {
		if !messages[i].Volatile {
			return messages[i]
		}
	}
	return schema.ChatMessage{}
}

func TestReconnectAfterCutOffWriteAddsPartsNote(t *testing.T) {
	state := newTestState(t)
	p := &cutOffWriteProvider{bytes: 9 << 10}
	r := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.MaxRetries = 0
	r.IdleTimeout = 50 * time.Millisecond
	r.Sleep = func(ctx context.Context, d time.Duration) error { return ctx.Err() }

	if _, err := r.chatWithRetry(context.Background(), p, "test-model",
		[]schema.ChatMessage{{Role: schema.RoleUser, Content: "hi"}}, nil); err != nil {
		t.Fatalf("chatWithRetry: %v", err)
	}
	p.mu.Lock()
	requests := append([]schema.ChatRequest(nil), p.requests...)
	p.mu.Unlock()
	if len(requests) != 3 {
		t.Fatalf("requests = %d, want 3 (cut-off attempt + 2 resends)", len(requests))
	}
	for i, req := range requests[1:] {
		if got := noteCount(req.Messages); got != 1 {
			t.Fatalf("resend %d: notes = %d, want exactly 1: %+v", i+1, got, req.Messages)
		}
		last := lastNonVolatile(req.Messages)
		if last.Role != schema.RoleUser || !strings.Contains(last.Content, "file.write") || !strings.Contains(last.Content, "(9 KB)") {
			t.Fatalf("resend %d: last history message = %+v, want the cut-off note after history", i+1, last)
		}
		if !strings.Contains(last.Content, "Write the file in parts") {
			t.Fatalf("resend %d: note = %q, want the parts guidance", i+1, last.Content)
		}
	}
}

func TestReconnectWithoutLargePartialAddsNoNote(t *testing.T) {
	state := newTestState(t)
	p := &cutOffWriteProvider{bytes: 1 << 10}
	r := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.MaxRetries = 0
	r.IdleTimeout = 50 * time.Millisecond
	r.Sleep = func(ctx context.Context, d time.Duration) error { return ctx.Err() }

	if _, err := r.chatWithRetry(context.Background(), p, "test-model",
		[]schema.ChatMessage{{Role: schema.RoleUser, Content: "hi"}}, nil); err != nil {
		t.Fatalf("chatWithRetry: %v", err)
	}
	p.mu.Lock()
	requests := append([]schema.ChatRequest(nil), p.requests...)
	p.mu.Unlock()
	if len(requests) != 3 {
		t.Fatalf("requests = %d, want 3 (cut-off attempt + 2 resends)", len(requests))
	}
	for i, req := range requests[1:] {
		if got := noteCount(req.Messages); got != 0 {
			t.Fatalf("resend %d: notes = %d, want none for a 1 KiB partial: %+v", i+1, got, req.Messages)
		}
		last := lastNonVolatile(req.Messages)
		if last.Role != schema.RoleUser || last.Content != "hi" {
			t.Fatalf("resend %d: last history message = %+v, want the original user message", i+1, last)
		}
	}
}
