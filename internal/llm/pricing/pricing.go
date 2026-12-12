package pricing

import (
	"log/slog"

	"marshal/internal/llm/schema"
)

// Lookup returns the pricing for one provider/model pair. Precedence: the
// explicit override (a [models.overrides] entry's pricing) -> built-in table
// by model name -> zero (local/unpriced).
//
// It takes the pair plus the override rather than the routing model type so
// this package does not import routing: routing imports pricing for the typed
// Pricing field, and the reverse edge would be a cycle.
//
// logger is optional. When non-nil the "model not in pricing table" warning
// is routed through it (so it lands in the log file rather than stderr);
// when nil no warning is emitted.
func Lookup(provider, model string, override *ModelPricing, logger *slog.Logger) ModelPricing {
	if override != nil {
		return *override
	}
	if p, ok := builtInTable[model]; ok {
		return p
	}
	if logger != nil {
		logger.Warn("pricing: model not in pricing table, using zero (configure manually)",
			"model", model,
			"provider", provider)
	}
	return ModelPricing{}
}

// EstimateCostMicroUSD computes the same estimate as EstimateCostCents in
// millionths of a US dollar. Cents rates are per million tokens, so
// tokens * rate / 100 is micro-dollars; truncation happens at 1e-6 dollars
// instead of a whole cent, so cheap turns do not round to zero and per-turn
// values can be summed.
func EstimateCostMicroUSD(u schema.TokenUsage, p ModelPricing) int64 {
	nonCachedPrompt := int64(u.PromptTokens - u.CacheReadTokens - u.CacheWriteTokens)
	if nonCachedPrompt < 0 {
		nonCachedPrompt = 0
	}
	nonReasoningCompletion := int64(u.CompletionTokens - u.ReasoningTokens)
	if nonReasoningCompletion < 0 {
		nonReasoningCompletion = 0
	}
	micro := int64(0)
	micro += (nonCachedPrompt * p.InputPerMTokCents) / 100
	micro += (nonReasoningCompletion * p.OutputPerMTokCents) / 100
	micro += (int64(u.ReasoningTokens) * p.ReasoningPerMTokCents) / 100
	micro += (int64(u.CacheReadTokens) * p.CacheReadPerMTokCents) / 100
	micro += (int64(u.CacheWriteTokens) * p.CacheWritePerMTokCents) / 100
	return micro
}

// EstimateCostCents computes the estimated cost of a turn's token usage
// in whole US cents (100 = $1). Each category is (tokens * rate) / 1_000_000,
// summed, where the rates are cents per million tokens. Sub-cent amounts
// truncate via integer division, which is correct for an estimate. Convert
// to dollars by dividing by 100.
func EstimateCostCents(u schema.TokenUsage, p ModelPricing) int64 {
	// Cache tokens are already included in PromptTokens by all providers;
	// subtract them before applying the input rate to avoid double-charging.
	nonCachedPrompt := int64(u.PromptTokens - u.CacheReadTokens - u.CacheWriteTokens)
	if nonCachedPrompt < 0 {
		nonCachedPrompt = 0
	}
	// Reasoning tokens are already included in CompletionTokens by OpenAI
	// and DeepSeek; subtract before applying the output rate.
	nonReasoningCompletion := int64(u.CompletionTokens - u.ReasoningTokens)
	if nonReasoningCompletion < 0 {
		nonReasoningCompletion = 0
	}
	cost := int64(0)
	cost += (nonCachedPrompt * p.InputPerMTokCents) / 1_000_000
	cost += (nonReasoningCompletion * p.OutputPerMTokCents) / 1_000_000
	cost += (int64(u.ReasoningTokens) * p.ReasoningPerMTokCents) / 1_000_000
	cost += (int64(u.CacheReadTokens) * p.CacheReadPerMTokCents) / 1_000_000
	cost += (int64(u.CacheWriteTokens) * p.CacheWritePerMTokCents) / 1_000_000
	return cost
}
