package extagent

import (
	"bytes"
	"encoding/json"
	"time"

	"marshal/internal/acpwire"
)

// TurnReport is one turn's use of the agent, for the session's metrics.
type TurnReport struct {
	StartedAt time.Time
	Duration  time.Duration
	// Model is the model that used the most tokens, as the agent names it, or
	// the session's model option when the agent named none.
	Model string
	// PromptTokens counts the whole prompt, cached tokens included, as
	// Marshal's own turns count it.
	PromptTokens, CompletionTokens, CacheReadTokens, CacheWriteTokens int
	// Known is false when the agent reported no counts for the turn.
	Known bool
	// Outcome is "answered", "cancelled" or "failed".
	Outcome string
	// Driver is the factory step the turn ran for, zero for a person's turn.
	Driver acpwire.UsageDriver
}

// agentUsage is the usage object a prompt answer carries, as the agent wrote
// it. inputTokens leaves the cached tokens out.
type agentUsage struct {
	InputTokens       int `json:"inputTokens"`
	OutputTokens      int `json:"outputTokens"`
	CachedReadTokens  int `json:"cachedReadTokens"`
	CachedWriteTokens int `json:"cachedWriteTokens"`
}

// modelUsageRow is one row of _meta.quota.model_usage: one model's use of the
// turn, its subagents included.
type modelUsageRow struct {
	Model      string `json:"model"`
	TokenCount struct {
		InputTokens       int `json:"inputTokens"`
		OutputTokens      int `json:"outputTokens"`
		CachedInputTokens int `json:"cachedInputTokens"`
		CachedWriteTokens int `json:"cachedWriteTokens"`
	} `json:"token_count"`
}

// promptUsage is the token counts one prompt answer reported. hasUsage and
// hasModelUsage tell a missing or unreadable part from a reported zero.
type promptUsage struct {
	usage         agentUsage
	hasUsage      bool
	modelUsage    []modelUsageRow
	hasModelUsage bool
}

// decodePromptUsage reads the usage object and the model_usage rows a prompt
// answer carried. A part that is missing or does not decode is treated as not
// reported: nothing here fails a turn.
func decodePromptUsage(rawUsage, rawModelUsage json.RawMessage) promptUsage {
	var out promptUsage
	if usageReported(rawUsage) {
		if err := json.Unmarshal(rawUsage, &out.usage); err == nil {
			out.hasUsage = true
		}
	}
	if len(rawModelUsage) > 0 {
		if err := json.Unmarshal(rawModelUsage, &out.modelUsage); err == nil && len(out.modelUsage) > 0 {
			out.hasModelUsage = true
		}
	}
	return out
}

// usageReported reports whether the answer's usage part is an object carrying
// at least one token count. JSON null — which an adapter writes when it has
// nothing to report — and an empty object are both "not reported": unmarshalling
// null into a struct would otherwise leave a zeroed value and read as a known zero.
func usageReported(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return false
	}
	for _, key := range []string{"inputTokens", "outputTokens", "cachedReadTokens", "cachedWriteTokens"} {
		if v, ok := fields[key]; ok && !bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
			return true
		}
	}
	return false
}

// modelUsageOf reads the model_usage rows out of an answer's _meta: nil when
// the part is missing or does not have that shape.
func modelUsageOf(rawMeta json.RawMessage) json.RawMessage {
	if len(rawMeta) == 0 {
		return nil
	}
	var meta struct {
		Quota struct {
			ModelUsage json.RawMessage `json:"model_usage"`
		} `json:"quota"`
	}
	if err := json.Unmarshal(rawMeta, &meta); err != nil {
		return nil
	}
	return meta.Quota.ModelUsage
}

// turnCounts is usage as Marshal's own turns count it, with the model that
// used the most tokens.
type turnCounts struct {
	model                                     string
	prompt, completion, cacheRead, cacheWrite int
	known                                     bool
	bestTotal                                 int
}

// counts turns the reported usage into the counts a metrics row holds. The
// model_usage rows are the fuller total when there are any (they include
// subagents), and the answer's usage object is used otherwise.
func (u promptUsage) counts() turnCounts {
	var c turnCounts
	if u.hasModelUsage {
		for _, row := range u.modelUsage {
			input, output := row.TokenCount.InputTokens, row.TokenCount.OutputTokens
			cachedRead, cachedWrite := row.TokenCount.CachedInputTokens, row.TokenCount.CachedWriteTokens
			total := input + output + cachedRead + cachedWrite
			if !c.known || total > c.bestTotal {
				c.model, c.bestTotal = row.Model, total
			}
			c.prompt += input + cachedRead + cachedWrite
			c.completion += output
			c.cacheRead += cachedRead
			c.cacheWrite += cachedWrite
			c.known = true
		}
		return c
	}
	if u.hasUsage {
		c.prompt = u.usage.InputTokens + u.usage.CachedReadTokens + u.usage.CachedWriteTokens
		c.completion = u.usage.OutputTokens
		c.cacheRead = u.usage.CachedReadTokens
		c.cacheWrite = u.usage.CachedWriteTokens
		c.known = true
	}
	return c
}

// outcomeWord is the turn outcome as the metrics row names it.
func outcomeWord(o turnOutcome) string {
	switch o {
	case turnEnded:
		return "answered"
	case turnCancelled:
		return "cancelled"
	}
	return "failed"
}
