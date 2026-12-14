package pricing

import (
	"log/slog"

	"marshal/internal/llm/schema"
)

// Lookup returns the pricing for one provider/model pair. Precedence: the
// explicit override (a [models.overrides] entry's pricing) -> built-in table
// by model name -> zero (unpriced).
//
// A zero rate from the last case is not a statement that the model is free:
// it means nobody priced it. Use Known to tell the two apart before reading a
// zero as cost.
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

// Known reports whether the pair has an actual rate: an explicit config
// override, or an entry in the built-in table. It answers "did anyone state a
// price for this model?", not "is the model expensive?".
//
// An unknown model is unpriced, NOT free. Lookup returns the zero rate for
// both a genuinely free local model and a model nobody priced, so a zero on
// its own says nothing about cost. That distinction matters for the
// subscription providers this project runs against (ollama-cloud and any
// flat-fee endpoint): they have no marginal per-token bill, so there is no
// rate to look up, and a consumer that reads the resulting zero as "free"
// invents a cost claim the operator never made. Callers that compare models
// by price must ask Known first, and must stay silent when it is false.
//
// An override that states zero (an operator writing an all-zero [.pricing]
// block) is known zero, not unknown: the operator stated it.
//
// provider is unused — rates are keyed by model name — but it is part of the
// signature so a Known call sits beside the Lookup call it explains, with the
// same arguments.
func Known(provider, model string, override *ModelPricing) bool {
	if override != nil {
		return true
	}
	_, ok := builtInTable[model]
	return ok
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
