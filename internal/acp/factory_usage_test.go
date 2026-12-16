package acp

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"marshal/internal/acp/service"
	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/db"
	"marshal/internal/llm/provider"
	"marshal/internal/llm/schema"
	"marshal/internal/pubsub"
)

// driverRunner records the dispatch metadata its turn context carried.
type driverRunner struct {
	mu     sync.Mutex
	driver acpwire.UsageDriver
	known  bool
	runs   int
}

func (r *driverRunner) Run(ctx context.Context, goal string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.runs++
	r.driver, r.known = acpwire.UsageDriverFromContext(ctx)
	return nil
}

func (r *driverRunner) seen() (acpwire.UsageDriver, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.driver, r.known
}

// TestFactoryUsageAttribution pins the ACP seam: the trusted driver metadata a
// supervising connection carries on session/prompt reaches the runner's turn
// context, a viewer's input carrying it is refused, a manual prompt carries
// none, telemetry usage rows carry the stored attribution and coverage, and a
// synthesis call reports its measured usage with an estimate and a durable id.
func TestFactoryUsageAttribution(t *testing.T) {
	driver := acpwire.UsageDriver{
		ItemID:           "item-1",
		ApprovalRevision: 2,
		EffectID:         "effect-1",
		Phase:            acpwire.UsagePhaseImplement,
	}

	t.Run("prompt metadata reaches the runner while manual turns stay unattributed", func(t *testing.T) {
		st := session.New(config.Default(), t.TempDir(), time.Unix(100, 0), session.Persistence{})
		runner := &driverRunner{}
		_, sess := service.New(service.Deps{
			State:  st,
			Runner: func() service.Runner { return runner },
		})
		if _, err := sess.Prompt(context.Background(), acpwire.PromptParams{Text: "dispatched", Driver: &driver}); err != nil {
			t.Fatalf("dispatched Prompt: %v", err)
		}
		if got, ok := runner.seen(); !ok || got != driver {
			t.Fatalf("runner saw driver %+v (known %v), want %+v", got, ok, driver)
		}
		if _, err := sess.Prompt(context.Background(), acpwire.PromptParams{Text: "manual"}); err != nil {
			t.Fatalf("manual Prompt: %v", err)
		}
		if got, ok := runner.seen(); ok || !got.IsZero() {
			t.Fatalf("manual turn carried driver %+v (known %v), want none", got, ok)
		}
	})

	t.Run("supervising legacy prompt carries metadata while a viewer's is refused", func(t *testing.T) {
		runner := &driverRunner{}
		newManager := func(viewer bool) *TurnManager {
			return NewTurnManager(TurnManagerConfig{
				Viewer: viewer,
				Lookup: func(sessionID string) (*TurnRuntime, bool) {
					return &TurnRuntime{
						SessionID: sessionID,
						BeginWork: identityBeginWork,
						Run:       runner.Run,
						Events:    pubsub.NewBroker[session.Event](),
					}, sessionID == "s1"
				},
				Notify: func(string, any) error { return nil },
			})
		}
		params, err := json.Marshal(PromptTurnParams{
			SessionID: "s1",
			Prompt:    []ContentBlock{{Type: "text", Text: "dispatched"}},
			Driver:    &driver,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := newManager(false).PromptTurn(context.Background(), params); err != nil {
			t.Fatalf("supervising PromptTurn: %v", err)
		}
		if got, ok := runner.seen(); !ok || got != driver {
			t.Fatalf("runner saw driver %+v (known %v), want %+v", got, ok, driver)
		}
		if _, err := newManager(true).PromptTurn(context.Background(), params); err == nil || !strings.Contains(err.Error(), "driver metadata") {
			t.Fatalf("viewer PromptTurn with driver metadata = %v, want refusal", err)
		}
		manual, err := json.Marshal(PromptTurnParams{
			SessionID: "s1",
			Prompt:    []ContentBlock{{Type: "text", Text: "manual"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := newManager(false).PromptTurn(context.Background(), manual); err != nil {
			t.Fatalf("manual PromptTurn: %v", err)
		}
		if got, ok := runner.seen(); ok || !got.IsZero() {
			t.Fatalf("manual turn carried driver %+v (known %v), want none", got, ok)
		}
	})

	t.Run("viewer prompt metadata is refused while the driver's is accepted", func(t *testing.T) {
		st := session.New(config.Default(), t.TempDir(), time.Unix(100, 0), session.Persistence{})
		runner := &driverRunner{}
		_, sess := service.New(service.Deps{
			State:  st,
			Runner: func() service.Runner { return runner },
		})
		lookup := func(string) (*service.Session, bool) { return sess, true }
		notify := func(string, any) error { return nil }
		params, err := json.Marshal(acpwire.PromptCallParams{
			SessionID: "s1",
			Prompt:    []acpwire.TextBlock{{Type: "text", Text: "hi"}},
			Driver:    &driver,
		})
		if err != nil {
			t.Fatal(err)
		}
		viewer := NewControlManager(ControlManagerConfig{Lookup: lookup, Notify: notify, Viewer: true})
		if _, err := viewer.Prompt(context.Background(), params); err == nil || !strings.Contains(err.Error(), "driver metadata") {
			t.Fatalf("viewer prompt with driver metadata = %v, want refusal", err)
		}
		// The viewer's refusal never ran a turn.
		if _, _ = runner.seen(); runner.runs != 0 {
			t.Fatalf("viewer refusal ran %d turns, want 0", runner.runs)
		}
		driverConn := NewControlManager(ControlManagerConfig{Lookup: lookup, Notify: notify})
		if _, err := driverConn.Prompt(context.Background(), params); err != nil {
			t.Fatalf("driver prompt: %v", err)
		}
		if got, ok := runner.seen(); !ok || got != driver {
			t.Fatalf("driver prompt runner saw %+v (known %v), want %+v", got, ok, driver)
		}
	})

	t.Run("telemetry usage rows carry attribution and coverage", func(t *testing.T) {
		d, pid := openUsageTestDB(t)
		st := session.New(config.Default(), t.TempDir(), time.Now(), session.Persistence{})
		m := NewTurnManager(TurnManagerConfig{
			Lookup: func(string) (*TurnRuntime, bool) { return nil, false },
			Notify: func(string, any) error { return nil },
		})
		if _, err := d.InsertTurnMetrics(db.TurnMetricsRow{
			ProjectID: pid, SessionID: "s1", StartedAt: time.Now(), DurationMs: 50,
			Role: "implementer", Provider: "p", Model: "m", Outcome: "answered",
			PromptTokens: 10, CompletionTokens: 5, EstimatedCostMicroUSD: 1500,
			DriverItemID: "item-1", DriverApprovalRevision: 2,
			DriverEffectID: "effect-1", DriverPhase: acpwire.UsagePhaseImplement,
			Requests: 2, RequestsKnown: true, UsageGaps: 1, Priced: true,
		}); err != nil {
			t.Fatal(err)
		}
		rows := telemetryUsage(t, m, st, d, pid)
		if len(rows) != 1 {
			t.Fatalf("usage rows = %+v, want 1", rows)
		}
		r := rows[0]
		if r.ItemID != "item-1" || r.ApprovalRevision != 2 || r.EffectID != "effect-1" || r.Phase != acpwire.UsagePhaseImplement {
			t.Fatalf("telemetry attribution = %+v", r)
		}
		if r.Outcome != "answered" || r.Requests != 2 || !r.RequestsKnown || r.UsageGaps != 1 || !r.Priced {
			t.Fatalf("telemetry coverage = %+v", r)
		}
	})

	t.Run("synthesis reports measured usage, price and a durable id", func(t *testing.T) {
		cfg := synthTestConfig("ollama/gpt-4o")
		prov := &synthUsageProvider{
			answer: synthTestComplete,
			usage:  &schema.TokenUsage{PromptTokens: 1000, CompletionTokens: 200, CacheReadTokens: 100},
		}
		r := &SynthesizeReporter{
			home: t.TempDir(),
			load: func() (config.Config, error) { return cfg, nil },
			buildProvider: func(string, config.ProviderConfig, string, int, string) (provider.Provider, error) {
				return prov, nil
			},
		}
		res := synthCall(t, r, acpwire.SynthesizeReportParams{
			Role:         acpwire.SynthesizeRoleImplementer,
			FinalMessage: "Added the guard.",
			Driver:       &acpwire.UsageDriver{ItemID: "item-1", ApprovalRevision: 2, EffectID: "effect-1", Phase: acpwire.UsagePhaseSynthesis},
		})
		if res.Usage == nil {
			t.Fatal("synthesis result carries no usage")
		}
		if res.Usage.Requests != 1 || !res.Usage.RequestsKnown || res.Usage.UsageGaps != 0 {
			t.Fatalf("synthesis coverage = %+v", res.Usage)
		}
		if res.Usage.PromptTokens != 1000 || res.Usage.CompletionTokens != 200 || res.Usage.CacheReadTokens != 100 {
			t.Fatalf("synthesis tokens = %+v", res.Usage)
		}
		if !res.Usage.Priced || res.Usage.CostMicroUSD <= 0 {
			t.Fatalf("synthesis pricing = priced %v micro %d, want priced non-zero", res.Usage.Priced, res.Usage.CostMicroUSD)
		}
		if res.Usage.UsageID == "" {
			t.Fatal("synthesis usage has no durable id")
		}
		if res.Usage.UsageID == synthCall(t, r, acpwire.SynthesizeReportParams{
			Role:         acpwire.SynthesizeRoleImplementer,
			FinalMessage: "Added the guard.",
		}).Usage.UsageID {
			t.Fatal("two synthesis calls share one usage id")
		}
	})
}

// synthUsageProvider answers a synthesis call with a valid report and a
// provider usage report on its completion event.
type synthUsageProvider struct {
	answer string
	usage  *schema.TokenUsage
}

func (p *synthUsageProvider) Name() string { return "stub" }

func (p *synthUsageProvider) Models(context.Context) ([]schema.ModelInfo, error) { return nil, nil }

func (p *synthUsageProvider) Capabilities(context.Context) schema.ProviderCapabilities {
	return schema.ProviderCapabilities{StructuredOutput: true, ToolCalling: true}
}

func (p *synthUsageProvider) Chat(_ context.Context, _ schema.ChatRequest) (<-chan schema.ChatEvent, error) {
	ch := make(chan schema.ChatEvent, 2)
	ch <- schema.ChatEvent{Type: schema.ChatEventDelta, Delta: p.answer}
	ch <- schema.ChatEvent{Type: schema.ChatEventDone, Usage: p.usage}
	close(ch)
	return ch, nil
}
