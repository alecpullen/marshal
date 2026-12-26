package acp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"marshal/internal/acpclient/rpc"
	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/llm/pricing"
	"marshal/internal/llm/provider"
	"marshal/internal/llm/routing"
	"marshal/internal/llm/schema"
	"marshal/web/bridge/contract"
)

// synthTestComplete is a valid completed implementer report: what the engine
// asks the model for, so the handler test exercises the real synthesis path.
const synthTestComplete = `{
  "outcome": "complete",
  "summary": "Added the retry guard.",
  "question": "",
  "reason": "",
  "narration": {
    "issue": "The upload retried after the token expired.",
    "approach": "Refresh the token before each attempt.",
    "existingBehaviour": "",
    "alternatives": "",
    "tradeoffs": "",
    "choice": "",
    "verification": "go test ./internal/upload",
    "limitations": "",
    "excerpts": []
  }
}`

// synthStubProvider is a provider with no endpoint behind it: it answers every
// Chat with the scripted report, so the handler's resolution is what is under
// test rather than a model.
type synthStubProvider struct {
	caps   schema.ProviderCapabilities
	answer string
	// model records the model the handler asked for.
	model string
	// usage is reported on the done event when non-nil.
	usage *schema.TokenUsage
}

func (p *synthStubProvider) Name() string { return "stub" }

func (p *synthStubProvider) Models(context.Context) ([]schema.ModelInfo, error) { return nil, nil }

func (p *synthStubProvider) Capabilities(context.Context) schema.ProviderCapabilities { return p.caps }

func (p *synthStubProvider) Chat(_ context.Context, req schema.ChatRequest) (<-chan schema.ChatEvent, error) {
	p.model = req.Model
	ch := make(chan schema.ChatEvent, 2)
	ch <- schema.ChatEvent{Type: schema.ChatEventDelta, Delta: p.answer}
	ch <- schema.ChatEvent{Type: schema.ChatEventDone, Usage: p.usage}
	close(ch)
	return ch, nil
}

// synthBlockProvider blocks in Chat until its context ends, so a test can
// cancel an in-flight synthesis call.
type synthBlockProvider struct {
	started chan struct{}
	ended   chan struct{}
}

func (p *synthBlockProvider) Name() string { return "block" }

func (p *synthBlockProvider) Models(context.Context) ([]schema.ModelInfo, error) { return nil, nil }

func (p *synthBlockProvider) Capabilities(context.Context) schema.ProviderCapabilities {
	return schema.ProviderCapabilities{StructuredOutput: true}
}

func (p *synthBlockProvider) Chat(ctx context.Context, _ schema.ChatRequest) (<-chan schema.ChatEvent, error) {
	close(p.started)
	ch := make(chan schema.ChatEvent)
	go func() {
		defer close(ch)
		<-ctx.Done()
		close(p.ended)
		ch <- schema.ChatEvent{Type: schema.ChatEventError, Err: ctx.Err()}
	}()
	return ch, nil
}

// synthBuild records what the handler asked to build, and what it then ran.
type synthBuild struct {
	name     string
	pc       config.ProviderConfig
	data     string
	prov     *synthStubProvider
	sessions []string
}

// synthTestConfig is a user config with one local provider and a default slot,
// so routing resolves without touching the network.
func synthTestConfig(defaultSlot string) config.Config {
	cfg := config.Default()
	cfg.Providers = map[string]config.ProviderConfig{
		"ollama": {Type: "ollama", BaseURL: "http://localhost:11434", ToolCalling: true},
	}
	cfg.Models.Default = defaultSlot
	return cfg
}

// newSynthTestReporter builds a reporter over cfg that records the provider it
// was asked to build instead of constructing a real one.
func newSynthTestReporter(t *testing.T, cfg config.Config) (*SynthesizeReporter, *synthBuild) {
	t.Helper()
	rec := &synthBuild{}
	r := &SynthesizeReporter{
		home: t.TempDir(),
		load: func() (config.Config, error) { return cfg, nil },
		buildProvider: func(name string, pc config.ProviderConfig, dataDir string, margin int, sessionID string) (provider.Provider, error) {
			rec.name, rec.pc, rec.data = name, pc, dataDir
			rec.sessions = append(rec.sessions, sessionID)
			rec.prov = &synthStubProvider{
				caps:   schema.ProviderCapabilities{StructuredOutput: true, ToolCalling: true},
				answer: synthTestComplete,
			}
			return rec.prov, nil
		},
	}
	return r, rec
}

// synthCall runs host/synthesize_report through fn and returns the typed result.
func synthCall(t *testing.T, r *SynthesizeReporter, params acpwire.SynthesizeReportParams) acpwire.SynthesizeReportResult {
	t.Helper()
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatalf("marshal params: %v", err)
	}
	out, err := r.SynthesizeReport(context.Background(), raw)
	if err != nil {
		t.Fatalf("host/synthesize_report: %v", err)
	}
	res, ok := out.(acpwire.SynthesizeReportResult)
	if !ok {
		t.Fatalf("result is %T, want acpwire.SynthesizeReportResult", out)
	}
	return res
}

func TestHostSynthesizeReportUsesRoutingModel(t *testing.T) {
	cfg := synthTestConfig("ollama/default-model")
	r, rec := newSynthTestReporter(t, cfg)

	res := synthCall(t, r, acpwire.SynthesizeReportParams{
		Role:         acpwire.SynthesizeRoleImplementer,
		FinalMessage: "Added the guard and ran the package tests.",
		Routing:      &acpwire.SynthesizeRouting{Model: "ollama/big-model", Role: "implementer"},
	})

	if rec.name != "ollama" || rec.prov.model != "big-model" {
		t.Fatalf("built %q/%q, want ollama/big-model from the request's routing", rec.name, rec.prov.model)
	}
	if res.Model != "ollama/big-model" {
		t.Fatalf("Model = %q, want the resolved pair stamped", res.Model)
	}
	if res.Attempts != 1 {
		t.Fatalf("Attempts = %d, want 1", res.Attempts)
	}
	if res.Outcome != acpwire.SynthesizeOutcomeComplete || res.Narration == nil {
		t.Fatalf("result = %+v, want a synthesized complete report", res)
	}
	if rec.pc.BaseURL != "http://localhost:11434" {
		t.Fatalf("provider config = %+v, want the configured one", rec.pc)
	}
}

func TestHostSynthesizeReportFallsBackToConfiguredSlots(t *testing.T) {
	cases := []struct {
		name    string
		routing *acpwire.SynthesizeRouting
		want    string
	}{
		{
			name:    "no routing at all",
			routing: nil,
			want:    "default-model",
		},
		{
			name:    "empty routing",
			routing: &acpwire.SynthesizeRouting{},
			want:    "default-model",
		},
		{
			// The work item's implementer is an external ACP agent, so the
			// reference names no Marshal provider: the host's own slot answers.
			name:    "external agent routing",
			routing: &acpwire.SynthesizeRouting{Model: "claude/sonnet-4", Role: "implementer"},
			want:    "default-model",
		},
		{
			// A model reference that does not parse is no preference either.
			name:    "unparseable routing",
			routing: &acpwire.SynthesizeRouting{Model: "not-a-reference"},
			want:    "default-model",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := synthTestConfig("ollama/default-model")
			r, rec := newSynthTestReporter(t, cfg)
			res := synthCall(t, r, acpwire.SynthesizeReportParams{
				Role:         acpwire.SynthesizeRoleImplementer,
				FinalMessage: "Done: guard added.",
				Routing:      tc.routing,
			})
			if rec.name != "ollama" || rec.prov.model != tc.want {
				t.Fatalf("built %q/%q, want ollama/%s", rec.name, rec.prov.model, tc.want)
			}
			if res.Model != "ollama/"+tc.want {
				t.Fatalf("Model = %q", res.Model)
			}
		})
	}
}

func TestHostSynthesizeReportRefusesProvidersThePrivacySettingBlocks(t *testing.T) {
	// A remote provider configured as the default slot. [privacy]
	// remote_providers_allowed defaults to false, and the same gate refuses an
	// agent run on that model: synthesis carries the turn's final message,
	// earlier messages and diff stat, so it must be refused the same way.
	blocked := func() config.Config {
		cfg := config.Default()
		cfg.Providers = map[string]config.ProviderConfig{
			"remote": {Type: "openai_compatible", BaseURL: "https://api.example.com"},
		}
		cfg.Models.Default = "remote/model"
		return cfg
	}

	t.Run("routing model", func(t *testing.T) {
		r, rec := newSynthTestReporter(t, blocked())
		raw, err := json.Marshal(acpwire.SynthesizeReportParams{
			Role:         acpwire.SynthesizeRoleImplementer,
			FinalMessage: "Guard added.",
			Routing:      &acpwire.SynthesizeRouting{Model: "remote/model"},
		})
		if err != nil {
			t.Fatalf("marshal params: %v", err)
		}
		_, err = r.SynthesizeReport(context.Background(), raw)
		if err == nil {
			t.Fatal("synthesis reached a provider the privacy setting blocks")
		}
		if !strings.Contains(err.Error(), "remote_providers_allowed") {
			t.Fatalf("error = %v, want it to name the privacy setting that refused it", err)
		}
		if rec.name != "" {
			t.Fatalf("built %q: no provider may be constructed for a blocked model", rec.name)
		}
	})

	t.Run("implementer slot", func(t *testing.T) {
		r, rec := newSynthTestReporter(t, blocked())
		raw, err := json.Marshal(acpwire.SynthesizeReportParams{
			Role:         acpwire.SynthesizeRoleReviewer,
			FinalMessage: "Reviewed.",
		})
		if err != nil {
			t.Fatalf("marshal params: %v", err)
		}
		_, err = r.SynthesizeReport(context.Background(), raw)
		if err == nil {
			t.Fatal("the [models] default fallback bypassed the privacy gate")
		}
		if !strings.Contains(err.Error(), "remote_providers_allowed") {
			t.Fatalf("error = %v, want it to name the privacy setting that refused it", err)
		}
		if rec.name != "" {
			t.Fatalf("built %q: no provider may be constructed for a blocked model", rec.name)
		}
	})

	t.Run("allowed when the setting is on", func(t *testing.T) {
		cfg := blocked()
		cfg.Privacy.RemoteProvidersAllowed = true
		r, rec := newSynthTestReporter(t, cfg)
		res := synthCall(t, r, acpwire.SynthesizeReportParams{
			Role:         acpwire.SynthesizeRoleImplementer,
			FinalMessage: "Guard added.",
			Routing:      &acpwire.SynthesizeRouting{Model: "remote/model"},
		})
		if rec.name != "remote" || rec.prov.model != "model" {
			t.Fatalf("built %q/%q, want remote/model", rec.name, rec.prov.model)
		}
		if res.Model != "remote/model" {
			t.Fatalf("Model = %q", res.Model)
		}
	})
}

func TestHostSynthesizeReportWithoutAConfiguredProvider(t *testing.T) {
	cfg := config.Default()
	cfg.Providers = nil
	cfg.Models.Default = ""
	r, _ := newSynthTestReporter(t, cfg)

	raw, err := json.Marshal(acpwire.SynthesizeReportParams{
		Role:         acpwire.SynthesizeRoleReviewer,
		FinalMessage: "Reviewed.",
		Routing:      &acpwire.SynthesizeRouting{Model: "claude/sonnet-4"},
	})
	if err != nil {
		t.Fatalf("marshal params: %v", err)
	}
	if _, err := r.SynthesizeReport(context.Background(), raw); err == nil {
		t.Fatal("want an explicit error when no Marshal provider is configured")
	} else if !strings.Contains(err.Error(), "no configured Marshal provider") {
		t.Fatalf("error = %v, want it to name the missing provider", err)
	}
}

func TestHostSynthesizeReportRejectsInvalidParams(t *testing.T) {
	r, _ := newSynthTestReporter(t, synthTestConfig("ollama/default-model"))

	cases := []struct {
		name   string
		params acpwire.SynthesizeReportParams
		want   string
	}{
		{
			name:   "unknown role",
			params: acpwire.SynthesizeReportParams{Role: "planner", FinalMessage: "done"},
			want:   `"role" must be`,
		},
		{
			name:   "no turn output",
			params: acpwire.SynthesizeReportParams{Role: "implementer"},
			want:   `"finalMessage" is required`,
		},
		{
			name:   "blank turn output",
			params: acpwire.SynthesizeReportParams{Role: "implementer", FinalMessage: "  \n ", RecentAssistantMessages: []string{" "}},
			want:   `"finalMessage" is required`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(tc.params)
			if err != nil {
				t.Fatalf("marshal params: %v", err)
			}
			_, err = r.SynthesizeReport(context.Background(), raw)
			if err == nil {
				t.Fatal("want an error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want it to mention %q", err, tc.want)
			}
			var rpcErr *jsonRPCError
			if !errors.As(err, &rpcErr) || rpcErr.Code != invalidParams {
				t.Fatalf("error = %v, want an invalidParams JSON-RPC error", err)
			}
		})
	}

	t.Run("malformed json", func(t *testing.T) {
		if _, err := r.SynthesizeReport(context.Background(), json.RawMessage(`{"role":`)); err == nil {
			t.Fatal("want an error on malformed params")
		}
	})
}

func TestHostSynthesizeReportRepairsOnce(t *testing.T) {
	// A provider that first answers without a narration must be repaired once,
	// and the handler reports the attempt count it took.
	cfg := synthTestConfig("ollama/default-model")
	r := &SynthesizeReporter{
		home: t.TempDir(),
		load: func() (config.Config, error) { return cfg, nil },
		buildProvider: func(name string, pc config.ProviderConfig, dataDir string, margin int, sessionID string) (provider.Provider, error) {
			return &synthSeqProvider{answers: []string{
				`{"outcome":"complete","summary":"Done."}`,
				synthTestComplete,
			}}, nil
		},
	}
	raw, err := json.Marshal(acpwire.SynthesizeReportParams{
		Role:         acpwire.SynthesizeRoleImplementer,
		FinalMessage: "Guard added.",
	})
	if err != nil {
		t.Fatalf("marshal params: %v", err)
	}
	out, err := r.SynthesizeReport(context.Background(), raw)
	if err != nil {
		t.Fatalf("host/synthesize_report: %v", err)
	}
	res := out.(acpwire.SynthesizeReportResult)
	if res.Attempts != 2 {
		t.Fatalf("Attempts = %d, want 2", res.Attempts)
	}
}

// synthSeqProvider answers the nth Chat with the nth scripted answer.
type synthSeqProvider struct {
	answers []string
	calls   int
}

func (p *synthSeqProvider) Name() string { return "stub" }

func (p *synthSeqProvider) Models(context.Context) ([]schema.ModelInfo, error) { return nil, nil }

func (p *synthSeqProvider) Capabilities(context.Context) schema.ProviderCapabilities {
	return schema.ProviderCapabilities{StructuredOutput: true, ToolCalling: true}
}

func (p *synthSeqProvider) Chat(_ context.Context, req schema.ChatRequest) (<-chan schema.ChatEvent, error) {
	answer := p.answers[len(p.answers)-1]
	if p.calls < len(p.answers) {
		answer = p.answers[p.calls]
	}
	p.calls++
	ch := make(chan schema.ChatEvent, 2)
	ch <- schema.ChatEvent{Type: schema.ChatEventDelta, Delta: answer}
	ch <- schema.ChatEvent{Type: schema.ChatEventDone}
	close(ch)
	return ch, nil
}

// TestHostSynthesizeReportIsRegisteredOnTheDrivingConnection pins both halves of
// decision 4: the method exists for the supervising bridge, and a viewer
// connection refuses it with the lifecycle refusal it gives every call that
// would act on the machine.
func TestHostSynthesizeReportIsRegisteredOnTheDrivingConnection(t *testing.T) {
	driver := registeredHandlers(t, false)
	h, ok := driver[acpwire.MethodHostSynthesizeReport]
	if !ok {
		t.Fatalf("a non-viewer connection registers no handler for %s", acpwire.MethodHostSynthesizeReport)
	}
	if h == nil {
		t.Fatal("the registered handler is nil")
	}

	viewer := registeredHandlers(t, true)
	vh, ok := viewer[acpwire.MethodHostSynthesizeReport]
	if !ok {
		t.Fatalf("a viewer connection registers no handler for %s: it must refuse it explicitly", acpwire.MethodHostSynthesizeReport)
	}
	_, err := vh(context.Background(), json.RawMessage(`{}`))
	if err == nil {
		t.Fatal("a viewer connection served host/synthesize_report")
	}
	want := viewerLifecycleRefusal().Error()
	if err.Error() != want {
		t.Fatalf("viewer refusal = %q, want %q", err.Error(), want)
	}
}

// TestHostSynthesizeReportStaysOffTheContainerList pins the other half of
// decision 4: a containerized agent's viewer socket cannot carry the method, so
// no container can spend its owner's provider quota through it.
func TestHostSynthesizeReportStaysOffTheContainerList(t *testing.T) {
	for _, method := range contract.ContainerViewerMethods {
		if method == acpwire.MethodHostSynthesizeReport {
			t.Fatalf("contract.ContainerViewerMethods holds %s: a container's viewer must not reach report synthesis", method)
		}
	}
}

// TestOCRAttribution pins the supplied OCR evidence context a reviewer
// synthesis may carry (factory OCR D5): a reviewer names a run and its
// evidence ids, an implementer carries none, and an empty or oversized id is
// refused as invalid params.
func TestOCRAttribution(t *testing.T) {
	base := acpwire.SynthesizeReportParams{Role: acpwire.SynthesizeRoleReviewer, FinalMessage: "reviewed"}
	with := func(ctx *acpwire.SynthesizeOCRContext) acpwire.SynthesizeReportParams {
		p := base
		p.OCRContext = ctx
		return p
	}
	cases := []struct {
		name   string
		params acpwire.SynthesizeReportParams
		want   string
	}{
		{
			name:   "reviewer with supplied ids",
			params: with(&acpwire.SynthesizeOCRContext{RunID: "run-1", EvidenceIDs: []string{"f1", "f2"}}),
		},
		{
			name: "implementer carries none",
			params: func() acpwire.SynthesizeReportParams {
				p := acpwire.SynthesizeReportParams{Role: acpwire.SynthesizeRoleImplementer, FinalMessage: "done"}
				p.OCRContext = &acpwire.SynthesizeOCRContext{RunID: "run-1", EvidenceIDs: []string{"f1"}}
				return p
			}(),
			want: `"ocrContext" is only for a reviewer`,
		},
		{
			name:   "empty run id",
			params: with(&acpwire.SynthesizeOCRContext{EvidenceIDs: []string{"f1"}}),
			want:   `"runId"`,
		},
		{
			name:   "empty evidence id",
			params: with(&acpwire.SynthesizeOCRContext{RunID: "run-1", EvidenceIDs: []string{" "}}),
			want:   `empty id`,
		},
		{
			name:   "oversized evidence id",
			params: with(&acpwire.SynthesizeOCRContext{RunID: "run-1", EvidenceIDs: []string{strings.Repeat("x", 65)}}),
			want:   `past its bound`,
		},
		{
			name: "too many supplied ids",
			params: with(&acpwire.SynthesizeOCRContext{RunID: "run-1", EvidenceIDs: func() []string {
				ids := make([]string, 41)
				for n := range ids {
					ids[n] = "f" + strings.Repeat("x", n%3)
				}
				return ids
			}()}),
			want: `too many supplied ids`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateSynthesizeParams(tc.params)
			if tc.want == "" {
				if err != nil {
					t.Fatalf("valid params refused: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("params accepted, want error naming %q", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want it to mention %q", err, tc.want)
			}
		})
	}
}

// TestHostSynthesizeReportAppliesPricingOverride pins that the host prices a
// synthesis call with the [models.overrides.<ref>.pricing] entry the user
// configured, rather than the built-in table or an unpriced zero.
func TestHostSynthesizeReportAppliesPricingOverride(t *testing.T) {
	cfg := synthTestConfig("ollama/default-model")
	cfg.Models.Overrides["ollama/big-model"] = routing.ModelOverride{
		Pricing: &pricing.ModelPricing{InputPerMTokCents: 1000, OutputPerMTokCents: 2000},
	}
	r := &SynthesizeReporter{
		home: t.TempDir(),
		load: func() (config.Config, error) { return cfg, nil },
		buildProvider: func(name string, pc config.ProviderConfig, dataDir string, margin int, sessionID string) (provider.Provider, error) {
			return &synthStubProvider{
				caps:   schema.ProviderCapabilities{StructuredOutput: true, ToolCalling: true},
				answer: synthTestComplete,
				usage:  &schema.TokenUsage{PromptTokens: 1_000_000, CompletionTokens: 1_000_000},
			}, nil
		},
	}
	res := synthCall(t, r, acpwire.SynthesizeReportParams{
		Role:         acpwire.SynthesizeRoleImplementer,
		FinalMessage: "Added the guard.",
		Routing:      &acpwire.SynthesizeRouting{Model: "ollama/big-model", Role: "implementer"},
	})
	if res.Usage == nil || !res.Usage.Priced {
		t.Fatalf("usage = %+v, want the pricing override applied", res.Usage)
	}
	if res.Usage.CostMicroUSD != 30_000_000 {
		t.Fatalf("CostMicroUSD = %d, want 30000000 from the override", res.Usage.CostMicroUSD)
	}
}

// TestSynthesizeReportRefusesALostList pins through the ACP handler that a
// report whose list is still short of the reviewer's own count after the
// repair attempt is an error, never a result with an empty findings list.
func TestSynthesizeReportRefusesALostList(t *testing.T) {
	cfg := synthTestConfig("ollama/default-model")
	lost := `{"outcome":"complete","summary":"Five should-fix findings remain.","question":"","reason":"","inputsAccessible":true,"findingCounts":{"blocking":0,"shouldFix":5,"nit":0},"findings":[],"noFindingsReason":""}`
	r := &SynthesizeReporter{
		home: t.TempDir(),
		load: func() (config.Config, error) { return cfg, nil },
		buildProvider: func(name string, pc config.ProviderConfig, dataDir string, margin int, sessionID string) (provider.Provider, error) {
			return &synthSeqProvider{answers: []string{lost, lost}}, nil
		},
	}
	raw, err := json.Marshal(acpwire.SynthesizeReportParams{
		Role:         acpwire.SynthesizeRoleReviewer,
		FinalMessage: "Five should-fix findings remain.",
	})
	if err != nil {
		t.Fatalf("marshal params: %v", err)
	}
	out, err := r.SynthesizeReport(context.Background(), raw)
	if err == nil {
		t.Fatalf("SynthesizeReport returned %+v, want an error refusing the lost list", out)
	}
	if !strings.Contains(err.Error(), "findingCounts says 5 should-fix, but findings lists 0") {
		t.Fatalf("error = %v, want the missing findings named", err)
	}
}

// TestHostSynthesizeReportCancelsOnCancelRequest pins that a $/cancel_request
// ends an in-flight host/synthesize_report call: a superseded turn's
// transcription does not keep a model answering.
func TestHostSynthesizeReportCancelsOnCancelRequest(t *testing.T) {
	prov := &synthBlockProvider{started: make(chan struct{}), ended: make(chan struct{})}
	r := &SynthesizeReporter{
		home: t.TempDir(),
		load: func() (config.Config, error) { return synthTestConfig("ollama/default-model"), nil },
		buildProvider: func(name string, pc config.ProviderConfig, dataDir string, margin int, sessionID string) (provider.Provider, error) {
			return prov, nil
		},
	}
	client := startTestAgent(t, func(srv *Server) {
		srv.Handle(acpwire.MethodHostSynthesizeReport, r.SynthesizeReport)
	})
	conn := rpc.NewConn(client, rpc.Handlers{})
	defer conn.Close()

	raw, err := json.Marshal(acpwire.SynthesizeReportParams{
		Role:         acpwire.SynthesizeRoleImplementer,
		FinalMessage: "Added the guard.",
	})
	if err != nil {
		t.Fatalf("marshal params: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	callDone := make(chan error, 1)
	go func() {
		callDone <- conn.Call(ctx, acpwire.MethodHostSynthesizeReport, json.RawMessage(raw), nil)
	}()

	select {
	case <-prov.started:
	case <-time.After(2 * time.Second):
		t.Fatal("synthesis never reached the provider")
	}
	cancel()

	select {
	case <-prov.ended:
	case <-time.After(2 * time.Second):
		t.Fatal("the cancelled synthesis call was not ended")
	}
	select {
	case err := <-callDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Call = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the cancelled call did not return")
	}
}
