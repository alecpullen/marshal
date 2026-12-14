package pricing

import (
	"bytes"
	"log/slog"
	"testing"

	"marshal/internal/llm/schema"
)

func TestLookupBuiltInTable(t *testing.T) {
	p := Lookup("openai", "gpt-4o", nil, nil)
	if p.InputPerMTokCents == 0 {
		t.Error("gpt-4o should have a non-zero input price in the built-in table")
	}
}

func TestLookupLocalModelIsZero(t *testing.T) {
	p := Lookup("ollama", "qwen2.5-coder:14b", nil, nil)
	if p.InputPerMTokCents != 0 || p.OutputPerMTokCents != 0 {
		t.Errorf("local model should be zero-priced: %+v", p)
	}
}

func TestLookupUnknownModelWithNilLoggerNoWarn(t *testing.T) {
	var buf bytes.Buffer
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn})))

	p := Lookup("test", "unknown-model-xyz", nil, nil)
	if p.InputPerMTokCents != 0 {
		t.Errorf("unknown model should have zero pricing, got %+v", p)
	}
	// With nil logger, no warning should reach the default handler.
	if buf.Len() > 0 {
		t.Errorf("expected no log output with nil logger, got: %s", buf.String())
	}
}

func TestLookupUnknownModelWithLoggerWarns(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn}))

	p := Lookup("test", "unknown-model-xyz", nil, logger)
	if p.InputPerMTokCents != 0 {
		t.Errorf("unknown model should have zero pricing, got %+v", p)
	}
	if !bytes.Contains(buf.Bytes(), []byte("unknown-model-xyz")) {
		t.Errorf("expected warning log mentioning model name, got: %s", buf.String())
	}
}

func TestLookupConfigOverrideWins(t *testing.T) {
	override := &ModelPricing{
		InputPerMTokCents:  999,
		OutputPerMTokCents: 999,
	}
	p := Lookup("openai", "gpt-4o", override, nil)
	if p.InputPerMTokCents != 999 {
		t.Errorf("config override should win: got InputPerMTokCents=%d, want 999", p.InputPerMTokCents)
	}
}

func TestLookupNilOverrideFallsBackToTheTable(t *testing.T) {
	// A nil override (no [models.overrides] pricing for this model) must not
	// be confused with a zero-priced one: the built-in table still applies.
	p := Lookup("openai", "gpt-4o", nil, nil)
	if p.InputPerMTokCents == 0 {
		t.Fatal("a nil override must fall back to the built-in table, not to zero")
	}
}

// TestKnownBuiltInModel pins that a table entry is a known price.
func TestKnownBuiltInModel(t *testing.T) {
	if !Known("openai", "gpt-4o", nil) {
		t.Fatal("gpt-4o is in the built-in table, so its price is known")
	}
}

// TestKnownOverride covers the three override cases: a priced override, and an
// all-zero override — an operator stating zero is a known zero, not an unknown
// model — and an override for a model the table has never heard of.
func TestKnownOverride(t *testing.T) {
	override := &ModelPricing{InputPerMTokCents: 999, OutputPerMTokCents: 999}
	if !Known("ollama-cloud", "ollama-cloud/whatever", override) {
		t.Fatal("a stated override is a known price")
	}
	zero := &ModelPricing{}
	if !Known("ollama-cloud", "ollama-cloud/whatever", zero) {
		t.Fatal("an all-zero override is a known zero, not an unknown price")
	}
	if !Known("openai", "gpt-4o", zero) {
		t.Fatal("an explicit override wins over the table and is still known")
	}
}

// TestKnownUnknownModelIsNotFree pins the bug this helper exists for: a model
// absent from the table with no override is unpriced, so a caller must not read
// Lookup's zero as "free" — a subscription provider (ollama-cloud, any flat-fee
// endpoint) has no marginal per-token bill and therefore no rate to state.
func TestKnownUnknownModelIsNotFree(t *testing.T) {
	if Known("ollama-cloud", "deepseek-v4.1-flash", nil) {
		t.Fatal("an unpriced model has no known rate; zero must not read as free")
	}
	if p := Lookup("ollama-cloud", "deepseek-v4.1-flash", nil, nil); p != (ModelPricing{}) {
		t.Fatalf("Lookup = %+v, want the zero rate that Known reports as unknown", p)
	}
}

func TestEstimateCostCents(t *testing.T) {
	p := ModelPricing{
		InputPerMTokCents:      250,  // $2.50/M
		OutputPerMTokCents:     1000, // $10.00/M
		ReasoningPerMTokCents:  1000,
		CacheReadPerMTokCents:  125, // $1.25/M
		CacheWritePerMTokCents: 300, // $3.00/M
	}
	u := schema.TokenUsage{
		PromptTokens:     1_000_000,
		CompletionTokens: 500_000,
		ReasoningTokens:  100_000,
		CacheReadTokens:  200_000,
		CacheWriteTokens: 100_000,
	}
	got := EstimateCostCents(u, p)
	// non-cached prompt = 700_000 * 250 / 1_000_000 = 175
	// non-reasoning completion = 400_000 * 1000 / 1_000_000 = 400
	// reasoning = 100_000 * 1000 / 1_000_000 = 100
	// cache read = 200_000 * 125 / 1_000_000 = 25
	// cache write = 100_000 * 300 / 1_000_000 = 30
	// total = 730
	want := int64(730)
	if got != want {
		t.Errorf("EstimateCostCents = %d, want %d", got, want)
	}
}

func TestEstimateCostCentsZeroPricing(t *testing.T) {
	p := ModelPricing{} // all zero
	u := schema.TokenUsage{PromptTokens: 1_000_000, CompletionTokens: 1_000_000}
	if got := EstimateCostCents(u, p); got != 0 {
		t.Errorf("zero pricing should give zero cost: got %d", got)
	}
}

func TestEstimateCostCentsSubCentTruncates(t *testing.T) {
	p := ModelPricing{InputPerMTokCents: 250} // $2.50/M
	u := schema.TokenUsage{PromptTokens: 100} // 100 tokens -> 0.025 cents -> truncates to 0
	if got := EstimateCostCents(u, p); got != 0 {
		t.Errorf("sub-cent should truncate to 0: got %d", got)
	}
}

// TestEstimateCostCentsUnit pins the unit: rates are US cents per million
// tokens and the result is whole US cents, so 1M prompt tokens at
// InputPerMTokCents=250 ($2.50/M) cost 250 cents, which is $2.50.
func TestEstimateCostCentsUnit(t *testing.T) {
	p := ModelPricing{InputPerMTokCents: 250}
	got := EstimateCostCents(schema.TokenUsage{PromptTokens: 1_000_000}, p)
	if got != 250 {
		t.Fatalf("EstimateCostCents = %d, want 250 cents", got)
	}
}
