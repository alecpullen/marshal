package agent

// The loop stops continuing a dead stream on narration that adds nothing.
//
// On 18 December a Factory implementer turn on deepseek/deepseek-v4.1-flash
// salvaged a partial response (67 bytes, one narration sentence, no tool call),
// nudged the model for the missing tool call and sent a fresh request, which
// stalled for another five minutes and failed the same way. The idle timeout
// and the reconnect budget are per request, so a second stall bought a second
// full wait before the turn ended.
//
// A salvage is now allowed once per turn, and a salvaged partial with no tool
// call that repeats the last assistant message in the transcript is not
// progress: the turn fails with the transport error instead of looping.

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"marshal/internal/app/config"
	"marshal/internal/llm/schema"
	"marshal/internal/tools/policy"
	"marshal/internal/tools/registry"
)

// stalledNarrationProvider emits the same narration sentence and then stalls
// the stream until the idle bound cancels it, on every request.
type stalledNarrationProvider struct {
	mu    sync.Mutex
	text  string
	calls int
}

func (p *stalledNarrationProvider) Name() string { return "stalled-narration" }

func (p *stalledNarrationProvider) Models(context.Context) ([]schema.ModelInfo, error) {
	return nil, nil
}

func (p *stalledNarrationProvider) Capabilities(context.Context) schema.ProviderCapabilities {
	return schema.ProviderCapabilities{}
}

func (p *stalledNarrationProvider) Chat(ctx context.Context, req schema.ChatRequest) (<-chan schema.ChatEvent, error) {
	p.mu.Lock()
	p.calls++
	p.mu.Unlock()
	ch := make(chan schema.ChatEvent, 2)
	go func() {
		defer close(ch)
		ch <- schema.ChatEvent{Type: schema.ChatEventDelta, Delta: p.text}
		<-ctx.Done()
		ch <- schema.ChatEvent{Type: schema.ChatEventError, Err: ctx.Err()}
	}()
	return ch, nil
}

func (p *stalledNarrationProvider) requestCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

// TestRepeatedNarrationSalvageFailsTurn: a stream that stalls after one
// narration sentence is salvaged once, and the same narration on the next
// request is not continued — the turn fails with the transport error and the
// loop sends no further request.
func TestRepeatedNarrationSalvageFailsTurn(t *testing.T) {
	narration := "I'll inspect the supervisor's freshness scope first."
	p := &stalledNarrationProvider{text: narration}
	r := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), newTestState(t), "test-model")
	r.SetForceClass(string(ClassEdit))
	r.MaxRetries = 0
	r.IdleTimeout = 30 * time.Millisecond
	// The reconnect budget is shorter than the idle bound, so one stall uses
	// the whole budget: the wait sleeps out what remains and gives up without
	// spending another request.
	r.ReconnectMaxWait = 5 * time.Millisecond

	err := r.Run(context.Background(), "scope and freshness for the supervisor")
	if err == nil {
		t.Fatal("the turn continued a dead stream on repeated narration; want a transport failure")
	}
	if !strings.Contains(err.Error(), "no stream activity from") && !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("the turn failed with %v, want the transport error", err)
	}
	if n := p.requestCount(); n != 2 {
		t.Fatalf("the loop sent %d requests, want 2 (one salvage, then the repeated narration fails the turn)", n)
	}
	// The second stalled partial is real output the user paid for: it is
	// preserved as a salvaged fragment rather than dropped when the turn fails.
	state := r.State
	found := false
	for _, m := range state.Messages() {
		if !strings.Contains(m.Content, narration) {
			continue
		}
		found = true
		if !m.Salvaged {
			t.Error("the stalled partial was not marked salvaged; it must not read as a finished answer")
		}
		if m.SalvageReason != string(reasonInterrupted) {
			t.Errorf("SalvageReason = %q, want %q", m.SalvageReason, reasonInterrupted)
		}
	}
	if !found {
		t.Fatal("the second stalled partial was dropped instead of preserved")
	}
}

// salvagedEnvelopeProvider emits an envelope tool call and then fails the
// stream mid-way on its first request, so the runner salvages the call; later
// requests answer with the final action.
type salvagedEnvelopeProvider struct {
	mu    sync.Mutex
	calls int
}

func (p *salvagedEnvelopeProvider) Name() string { return "salvaged-envelope" }

func (p *salvagedEnvelopeProvider) Models(context.Context) ([]schema.ModelInfo, error) {
	return nil, nil
}

func (p *salvagedEnvelopeProvider) Capabilities(context.Context) schema.ProviderCapabilities {
	return schema.ProviderCapabilities{}
}

func (p *salvagedEnvelopeProvider) Chat(ctx context.Context, req schema.ChatRequest) (<-chan schema.ChatEvent, error) {
	p.mu.Lock()
	p.calls++
	call := p.calls
	p.mu.Unlock()
	ch := make(chan schema.ChatEvent, 2)
	if call == 1 {
		ch <- schema.ChatEvent{Type: schema.ChatEventDelta, Delta: `{"rationale":"r","action":{"type":"tool_call","tool":"noop.tool","args":{}}}`}
		ch <- schema.ChatEvent{Type: schema.ChatEventError, Err: errors.New("decode stream chunk: unexpected end of JSON input")}
	} else {
		ch <- schema.ChatEvent{Type: schema.ChatEventDelta, Delta: `{"rationale":"r","action":{"type":"answer","content":"all done"}}`}
		ch <- schema.ChatEvent{Type: schema.ChatEventDone, FinishReason: "stop"}
	}
	close(ch)
	return ch, nil
}

// TestSalvagedToolCallContinuesTurn: a salvage that carries a real tool call
// is still progress, so the turn continues and the tool runs. The new checks
// must not fail every salvage.
func TestSalvagedToolCallContinuesTurn(t *testing.T) {
	var executed []string
	reg := registry.New()
	reg.Register(registry.Tool{
		Name: "noop.tool", Description: "does nothing", Risk: registry.RiskReadOnly,
		Handler: func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
			executed = append(executed, "noop.tool")
			return registry.ToolResult{Summary: "ok"}, nil
		},
	})
	p := &salvagedEnvelopeProvider{}
	r := NewRunner(p, reg, policy.NewEngine(&config.Config{}, nil), newTestState(t), "test-model")
	r.SetForceClass(string(ClassEdit))
	r.MaxRetries = 0
	r.IdleTimeout = 30 * time.Millisecond
	r.ReconnectMaxWait = 50 * time.Millisecond
	r.Sleep = func(context.Context, time.Duration) error { return nil }

	if err := r.Run(context.Background(), "do the thing"); err != nil {
		t.Fatalf("a salvage with a real tool call failed the turn: %v", err)
	}
	if len(executed) != 1 {
		t.Fatalf("the salvaged tool call executed %d times, want 1", len(executed))
	}
}
