package agent

import (
	"context"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"marshal/internal/acpwire"
	"marshal/internal/agent/agenttest"
	"marshal/internal/app/config"
	"marshal/internal/llm/pricing"
	"marshal/internal/llm/schema"
	"marshal/internal/strutil"
	"marshal/internal/tools/policy"
	"marshal/internal/tools/registry"
)

func TestTruncateGoal(t *testing.T) {
	cases := []struct {
		name string
		goal string
		want string
	}{
		{name: "short goal unchanged", goal: "fix the bug", want: "fix the bug"},
		{name: "exactly 200 runes unchanged", goal: strings.Repeat("a", 200), want: strings.Repeat("a", 200)},
		{name: "long goal truncated to 200 runes", goal: strings.Repeat("a", 250), want: strings.Repeat("a", 200)},
		{
			name: "multibyte runes not split",
			goal: strings.Repeat("é", 250),
			want: strings.Repeat("é", 200),
		},
		{name: "empty goal", goal: "", want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := strutil.Truncate(tc.goal, 200, false)
			if got != tc.want {
				t.Fatalf("goal length = %d runes, want %d", len([]rune(got)), len([]rune(tc.want)))
			}
		})
	}
}

// TestTruncateForSampleKeepsRunesWhole guards the byte cap: clipping a
// multi-byte sample at exactly parseFailSampleCap bytes can land mid-rune, and
// the result must stay well-formed UTF-8 without exceeding the cap.
func TestTruncateForSampleKeepsRunesWhole(t *testing.T) {
	// Three-byte runes. parseFailSampleCap is not a multiple of 3, so the byte
	// boundary falls inside a rune and must back off to the rune start.
	raw := strings.Repeat("\u2192", parseFailSampleCap)
	if len(raw) <= parseFailSampleCap {
		t.Fatalf("fixture too short: %d bytes, want > %d", len(raw), parseFailSampleCap)
	}

	got := truncateForSample(raw)
	if !utf8.ValidString(got) {
		t.Fatalf("truncateForSample produced invalid UTF-8 (%d bytes)", len(got))
	}
	if len(got) == 0 {
		t.Fatal("truncateForSample returned an empty string, want a non-empty prefix")
	}
	if len(got) > parseFailSampleCap {
		t.Fatalf("len(got) = %d, want <= %d", len(got), parseFailSampleCap)
	}
	// parseFailSampleCap is not a multiple of the 3-byte rune length, so the
	// clip must back off to the largest whole-rune prefix below the cap.
	runeLen := len("\u2192")
	wantLen := parseFailSampleCap - parseFailSampleCap%runeLen
	if len(got) != wantLen {
		t.Fatalf("len(got) = %d, want %d (backed off from %d)", len(got), wantLen, parseFailSampleCap)
	}
	if got != raw[:wantLen] {
		t.Fatalf("got = %q, want raw[:%d]", got, wantLen)
	}
}

// TestTruncateForSamplePlainPathClipsToCap pins the ASCII behaviour: when the
// byte at the cap already begins a rune, the clip is exactly parseFailSampleCap
// bytes, unchanged from the previous implementation.
func TestTruncateForSamplePlainPathClipsToCap(t *testing.T) {
	raw := strings.Repeat("a", parseFailSampleCap+10)
	got := truncateForSample(raw)
	if len(got) != parseFailSampleCap {
		t.Fatalf("len(got) = %d, want exactly %d", len(got), parseFailSampleCap)
	}
	if got != raw[:parseFailSampleCap] {
		t.Fatalf("got = %q, want the plain byte prefix", got)
	}
}

func TestOutcomeFor(t *testing.T) {
	cases := []struct {
		name string
		task *Task
		want string
	}{
		{
			name: "completed without salvage is answered",
			task: &Task{Status: TaskStatusCompleted},
			want: "answered",
		},
		{
			name: "completed with salvage reason is salvaged",
			task: &Task{Status: TaskStatusCompleted, SalvagedReason: "stalled"},
			want: "salvaged",
		},
		{
			name: "failed status is failed",
			task: &Task{Status: TaskStatusFailed},
			want: "failed",
		},
		{
			name: "executing (interrupted) is failed",
			task: &Task{Status: TaskStatusExecuting},
			want: "failed",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := outcomeFor(tc.task); got != tc.want {
				t.Fatalf("outcomeFor = %q, want %q", got, tc.want)
			}
		})
	}
}

// registerFakeRead registers a file.read fake; when cacheable is true, the
// turn cache serves repeat calls.
func registerFakeRead(t *testing.T, reg *registry.Registry, cacheable bool) {
	t.Helper()
	if err := reg.Register(registry.Tool{
		Name:      "file.read",
		Risk:      registry.RiskReadOnly,
		Cacheable: cacheable,
		Handler: func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
			return registry.ToolResult{Summary: "ok", Content: "package main"}, nil
		},
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}
}

func captureMetrics(r *Runner) *TurnMetrics {
	var captured TurnMetrics
	got := &captured
	r.MetricsObserver = func(m TurnMetrics) { *got = m }
	return got
}

func TestRunTaskEmitsMetricsOnAnswer(t *testing.T) {
	reg := registry.New()
	registerFakeRead(t, reg, false)
	p := &agenttest.ScriptedProvider{Responses: []string{
		`{"rationale":"r","action":{"type":"tool_call","tool":"file.read","args":{"path":"a.go"}}}`,
		`{"rationale":"r","action":{"type":"tool_call","tool":"file.read","args":{"path":"b.go"}}}`,
		`{"rationale":"done","action":{"type":"final","content":"Answer."}}`,
	}}
	state := newTestState(t)
	r := NewRunner(p, reg, policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.SetForceClass(string(ClassQuestion))
	m := captureMetrics(r)

	if _, err := r.RunTask(context.Background(), "how does pkg work?"); err != nil {
		t.Fatalf("RunTask err = %v", err)
	}
	if m.Outcome != "answered" || m.SalvageReason != "" {
		t.Fatalf("outcome = %q/%q, want answered/\"\"", m.Outcome, m.SalvageReason)
	}
	if m.Iterations != 3 || m.ToolCalls != 2 || m.ToolErrors != 0 || m.ParseFailures != 0 {
		t.Fatalf("counters = %+v, want Iterations=3 ToolCalls=2 ToolErrors=0 ParseFailures=0", *m)
	}
	if m.Class != "question" || m.Role != "general" || m.Model != "test-model" || m.Provider != "scripted" {
		t.Fatalf("identity fields = %+v", *m)
	}
	if m.Goal != "how does pkg work?" || m.StartedAt.IsZero() {
		t.Fatalf("goal/startedAt = %q / %v", m.Goal, m.StartedAt)
	}
}

func TestRunTaskMetricsCountsParseFailures(t *testing.T) {
	state := newTestState(t)
	p := &agenttest.ScriptedProvider{Responses: []string{
		"this is not a json action",
		`{"rationale":"done","action":{"type":"final","content":"Recovered."}}`,
	}}
	r := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.SetForceClass(string(ClassQuestion))
	m := captureMetrics(r)

	if _, err := r.RunTask(context.Background(), "question"); err != nil {
		t.Fatalf("RunTask err = %v", err)
	}
	if m.Outcome != "answered" || m.ParseFailures != 1 || m.ToolCalls != 0 {
		t.Fatalf("metrics = %+v, want answered with ParseFailures=1 ToolCalls=0", *m)
	}
}

// TestRunTaskMetricsCapturesParseSample drives the runner through both
// ParseFailures sites and asserts each records the failure kind plus a
// bounded sample of the offending output. White-box by design: turnStats is
// unexported and the sample does not yet reach TurnMetrics. The runner's
// collector is set at turn start and not cleared at turn end, so it still
// holds this turn's sample once RunTask returns.
func TestRunTaskMetricsCapturesParseSample(t *testing.T) {
	t.Run("envelope", func(t *testing.T) {
		const malformed = "this is not a json action"
		state := newTestState(t)
		p := &agenttest.ScriptedProvider{Responses: []string{
			malformed,
			`{"rationale":"done","action":{"type":"final","content":"Recovered."}}`,
		}}
		r := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
		r.SetForceClass(string(ClassQuestion))
		m := captureMetrics(r)

		if _, err := r.RunTask(context.Background(), "question"); err != nil {
			t.Fatalf("RunTask err = %v", err)
		}
		if m.ParseFailures != 1 {
			t.Fatalf("ParseFailures = %d, want 1", m.ParseFailures)
		}
		var sample parseSample
		r.withStats(func(s *turnStats) { sample = s.parseFailSample })
		if sample.Kind != "envelope" {
			t.Fatalf("sample.Kind = %q, want %q", sample.Kind, "envelope")
		}
		if sample.Text == "" {
			t.Fatal("sample.Text is empty, want the offending output")
		}
		if len(sample.Text) > parseFailSampleCap {
			t.Fatalf("len(sample.Text) = %d, want <= %d", len(sample.Text), parseFailSampleCap)
		}
	})

	t.Run("truncated args", func(t *testing.T) {
		const truncatedCall = `{"rationale":"r","action":{"type":"tool_call","tool":"file.read","args":{"path":"a.go"}}}`
		state := newTestState(t)
		p := &agenttest.ScriptedProvider{
			Responses: []string{
				truncatedCall,
				`{"rationale":"done","action":{"type":"final","content":"Recovered."}}`,
			},
			FinishReasons: []string{"length", "stop"},
		}
		r := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
		r.SetForceClass(string(ClassQuestion))
		m := captureMetrics(r)

		if _, err := r.RunTask(context.Background(), "question"); err != nil {
			t.Fatalf("RunTask err = %v", err)
		}
		if m.ParseFailures != 1 {
			t.Fatalf("ParseFailures = %d, want 1", m.ParseFailures)
		}
		var sample parseSample
		r.withStats(func(s *turnStats) { sample = s.parseFailSample })
		if sample.Kind != "truncated_args" {
			t.Fatalf("sample.Kind = %q, want %q", sample.Kind, "truncated_args")
		}
		if sample.Text == "" {
			t.Fatal("sample.Text is empty, want the offending output")
		}
		if len(sample.Text) > parseFailSampleCap {
			t.Fatalf("len(sample.Text) = %d, want <= %d", len(sample.Text), parseFailSampleCap)
		}
	})
}

func TestRunTaskMetricsCountsToolErrorsAndCacheHits(t *testing.T) {
	reg := registry.New()
	registerFakeRead(t, reg, true) // cacheable: second identical read is a cache hit
	p := &agenttest.ScriptedProvider{Responses: []string{
		`{"rationale":"r","action":{"type":"tool_call","tool":"file.read","args":{"path":"a.go"}}}`,
		`{"rationale":"r","action":{"type":"tool_call","tool":"file.read","args":{"path":"a.go"}}}`,
		`{"rationale":"r","action":{"type":"tool_call","tool":"missing.tool","args":{}}}`,
		`{"rationale":"done","action":{"type":"final","content":"Done."}}`,
	}}
	state := newTestState(t)
	r := NewRunner(p, reg, policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.SetForceClass(string(ClassQuestion))
	m := captureMetrics(r)

	if _, err := r.RunTask(context.Background(), "question"); err != nil {
		t.Fatalf("RunTask err = %v", err)
	}
	if m.ToolCalls != 3 || m.CacheHits != 1 || m.ToolErrors != 1 {
		t.Fatalf("metrics = %+v, want ToolCalls=3 CacheHits=1 ToolErrors=1", *m)
	}
}

func TestRunTaskMetricsCountsStalls(t *testing.T) {
	reg := registry.New()
	registerFakeRead(t, reg, false)
	read := `{"rationale":"r","action":{"type":"tool_call","tool":"file.read","args":{"path":"a.go"}}}`
	responses := make([]string, 0, repeatHardStall+1)
	for i := 0; i < repeatHardStall; i++ {
		responses = append(responses, read)
	}
	responses = append(responses, `{"rationale":"done","action":{"type":"final","content":"Forced."}}`)
	p := &agenttest.ScriptedProvider{Responses: responses}
	state := newTestState(t)
	r := NewRunner(p, reg, policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.Role = RoleRepoScout
	r.SetForceClass(string(ClassQuestion))
	m := captureMetrics(r)

	if _, err := r.RunTask(context.Background(), "question"); err != nil {
		t.Fatalf("RunTask err = %v", err)
	}
	if m.Outcome != "salvaged" || m.SalvageReason != "stalled" || m.HardStalls != 1 {
		t.Fatalf("metrics = %+v, want salvaged/stalled with HardStalls=1", *m)
	}
}

func TestRunTaskMetricsFailedOnProviderError(t *testing.T) {
	state := newTestState(t)
	p := &agenttest.ScriptedProvider{Errs: []error{errors.New("boom")}}
	r := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.MaxRetries = 0
	r.SetForceClass(string(ClassQuestion))
	m := captureMetrics(r)

	if _, err := r.RunTask(context.Background(), "question"); err == nil {
		t.Fatal("RunTask err = nil, want provider failure")
	}
	if m.Outcome != "failed" {
		t.Fatalf("Outcome = %q, want failed (metrics must emit on error exits)", m.Outcome)
	}
}

func TestRunTaskMetricsAccumulatesTokens(t *testing.T) {
	state := newTestState(t)
	p := &agenttest.ScriptedProvider{
		Responses: []string{
			"garbage that fails to parse",
			`{"rationale":"done","action":{"type":"final","content":"Done."}}`,
		},
		Usages: []*schema.TokenUsage{
			{PromptTokens: 10, CompletionTokens: 5},
			{PromptTokens: 7, CompletionTokens: 3},
		},
	}
	r := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.SetForceClass(string(ClassQuestion))
	m := captureMetrics(r)

	if _, err := r.RunTask(context.Background(), "question"); err != nil {
		t.Fatalf("RunTask err = %v", err)
	}
	if m.PromptTokens != 17 || m.CompletionTokens != 8 {
		t.Fatalf("tokens = %d/%d, want 17/8 accumulated across calls", m.PromptTokens, m.CompletionTokens)
	}
}

func TestTurnMetricsRecordsAllUsageFields(t *testing.T) {
	p := &agenttest.ScriptedProvider{
		Responses: []string{"done"},
		Usages: []*schema.TokenUsage{
			{PromptTokens: 100_000, CompletionTokens: 50_000, TotalTokens: 150_000, ReasoningTokens: 20_000, CacheReadTokens: 30_000, CacheWriteTokens: 10_000},
		},
		FinishReasons: []string{"stop"},
		ProviderCaps:  schema.ProviderCapabilities{},
	}
	reg := registry.New()
	pol := policy.NewEngine(&config.Config{}, nil)
	state := newTestState(t)
	runner := NewRunner(p, reg, pol, state, "gpt-4o")
	runner.NativeTools = true
	runner.Pricing = pricing.ModelPricing{
		InputPerMTokCents:      250,
		OutputPerMTokCents:     1000,
		ReasoningPerMTokCents:  1000,
		CacheReadPerMTokCents:  125,
		CacheWritePerMTokCents: 300,
	}

	var got *TurnMetrics
	runner.MetricsObserver = func(m TurnMetrics) { got = &m }

	if err := runner.Run(context.Background(), "test"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got == nil {
		t.Fatal("no TurnMetrics emitted")
	}
	if got.ReasoningTokens != 20_000 {
		t.Errorf("ReasoningTokens = %d, want 20000", got.ReasoningTokens)
	}
	if got.CacheReadTokens != 30_000 {
		t.Errorf("CacheReadTokens = %d, want 30000", got.CacheReadTokens)
	}
	if got.CacheWriteTokens != 10_000 {
		t.Errorf("CacheWriteTokens = %d, want 10000", got.CacheWriteTokens)
	}
	if got.EstimatedCostCents <= 0 {
		t.Errorf("EstimatedCostCents = %d, want > 0 for a priced model", got.EstimatedCostCents)
	}
}

// TestFactoryUsageAttribution pins how a turn's usage is attributed and how
// coverage is reported at the metrics seam: trusted dispatch metadata reaches
// the emitted metrics, a manual turn stays unattributed, observed provider
// requests are counted (retries included), missing usage reports show as gaps,
// and synthesis measures its own requests and usage.
func TestFactoryUsageAttribution(t *testing.T) {
	driver := acpwire.UsageDriver{
		ItemID:           "item-1",
		ApprovalRevision: 2,
		EffectID:         "effect-1",
		Phase:            acpwire.UsagePhaseImplement,
	}
	t.Run("dispatched turn carries trusted metadata and measured requests", func(t *testing.T) {
		reg := registry.New()
		registerFakeRead(t, reg, false)
		usage := &schema.TokenUsage{PromptTokens: 100, CompletionTokens: 20}
		p := &agenttest.ScriptedProvider{
			Responses: []string{
				`{"rationale":"r","action":{"type":"tool_call","tool":"file.read","args":{"path":"a.go"}}}`,
				`{"rationale":"done","action":{"type":"final","content":"Answer."}}`,
			},
			Usages: []*schema.TokenUsage{usage, usage},
		}
		state := newTestState(t)
		r := NewRunner(p, reg, policy.NewEngine(&config.Config{}, nil), state, "gpt-4o")
		r.SetForceClass(string(ClassQuestion))
		r.Pricing = pricing.Lookup("openai", "gpt-4o", nil, nil)
		r.PricingKnown = true
		m := captureMetrics(r)
		ctx := acpwire.WithUsageDriver(context.Background(), driver)
		if _, err := r.RunTask(ctx, "do the work"); err != nil {
			t.Fatalf("RunTask: %v", err)
		}
		if m.Driver != driver {
			t.Fatalf("Driver = %+v, want %+v", m.Driver, driver)
		}
		if m.Requests != 2 || !m.RequestsKnown || m.UsageGaps != 0 {
			t.Fatalf("coverage = requests %d known %v gaps %d, want 2 true 0", m.Requests, m.RequestsKnown, m.UsageGaps)
		}
		if !m.Priced || m.EstimatedCostMicroUSD <= 0 {
			t.Fatalf("pricing = priced %v micro %d, want a priced non-zero estimate", m.Priced, m.EstimatedCostMicroUSD)
		}
	})

	t.Run("manual turn is unattributed with a known request count", func(t *testing.T) {
		p := &agenttest.ScriptedProvider{Responses: []string{
			`{"rationale":"done","action":{"type":"final","content":"Answer."}}`,
		}}
		state := newTestState(t)
		r := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
		r.SetForceClass(string(ClassQuestion))
		m := captureMetrics(r)
		if _, err := r.RunTask(context.Background(), "manual question"); err != nil {
			t.Fatalf("RunTask: %v", err)
		}
		if !m.Driver.IsZero() {
			t.Fatalf("manual turn Driver = %+v, want zero", m.Driver)
		}
		if m.Requests != 1 || !m.RequestsKnown || m.UsageGaps != 1 {
			t.Fatalf("coverage = requests %d known %v gaps %d, want 1 true 1 (no usage reported)", m.Requests, m.RequestsKnown, m.UsageGaps)
		}
		if m.Priced {
			t.Fatal("unpriced model reported as priced")
		}
	})

	t.Run("failed and cancelled attempts keep attribution and record gaps", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			err  error
		}{
			{"failed", errors.New("provider down")},
			{"cancelled", context.Canceled},
		} {
			t.Run(tc.name, func(t *testing.T) {
				p := &agenttest.ScriptedProvider{Errs: []error{tc.err}}
				state := newTestState(t)
				r := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
				r.SetForceClass(string(ClassQuestion))
				r.MaxRetries = 0
				m := captureMetrics(r)
				ctx := acpwire.WithUsageDriver(context.Background(), driver)
				if _, err := r.RunTask(ctx, "work"); err == nil {
					t.Fatal("RunTask succeeded, want error")
				}
				if m.Driver != driver {
					t.Fatalf("Driver = %+v, want %+v", m.Driver, driver)
				}
				if m.Requests != 1 || !m.RequestsKnown || m.UsageGaps != 1 {
					t.Fatalf("coverage = requests %d known %v gaps %d, want 1 true 1", m.Requests, m.RequestsKnown, m.UsageGaps)
				}
			})
		}
	})

	t.Run("synthesis measures requests, usage and gaps", func(t *testing.T) {
		const complete = `{"outcome":"complete","summary":"done","question":"","reason":"","choices":[],"personOnly":false,"remaining":[],"leftForPerson":[],"narration":{"issue":"i","approach":"a","existingBehaviour":"","alternatives":"","tradeoffs":"","choice":"","verification":"","limitations":"","excerpts":[]}}`
		p := &agenttest.ScriptedProvider{
			Responses: []string{complete},
			Usages:    []*schema.TokenUsage{{PromptTokens: 30, CompletionTokens: 10, ReasoningTokens: 2}},
		}
		res, err := SynthesizeFactoryReport(context.Background(), p, "test-model", acpwire.SynthesizeReportParams{
			Role:         acpwire.SynthesizeRoleImplementer,
			FinalMessage: "Done.",
		})
		if err != nil {
			t.Fatalf("SynthesizeFactoryReport: %v", err)
		}
		if res.Usage == nil {
			t.Fatal("synthesis result carries no usage")
		}
		if res.Usage.Requests != 1 || !res.Usage.RequestsKnown || res.Usage.UsageGaps != 0 {
			t.Fatalf("synthesis coverage = requests %d known %v gaps %d, want 1 true 0", res.Usage.Requests, res.Usage.RequestsKnown, res.Usage.UsageGaps)
		}
		if res.Usage.PromptTokens != 30 || res.Usage.CompletionTokens != 10 || res.Usage.ReasoningTokens != 2 {
			t.Fatalf("synthesis usage = %+v", res.Usage)
		}

		// An uninstrumented provider reports no usage: the request is still
		// observed and the missing usage is a gap, never a zero.
		p2 := &agenttest.ScriptedProvider{Responses: []string{complete}}
		res2, err := SynthesizeFactoryReport(context.Background(), p2, "test-model", acpwire.SynthesizeReportParams{
			Role:         acpwire.SynthesizeRoleImplementer,
			FinalMessage: "Done.",
		})
		if err != nil {
			t.Fatalf("SynthesizeFactoryReport (no usage): %v", err)
		}
		if res2.Usage == nil || res2.Usage.Requests != 1 || res2.Usage.UsageGaps != 1 {
			t.Fatalf("synthesis gap usage = %+v, want 1 request and 1 gap", res2.Usage)
		}
	})
}
