package schema

// ChatEventType discriminates the three shapes a ChatEvent can take. Both
// streaming (SSE) and non-streaming (single JSON body) provider responses
// are normalized into the same event stream: non-streaming responses are
// synthesized as exactly one Delta (the full content) followed by one Done.
type ChatEventType string

const (
	ChatEventDelta ChatEventType = "delta"
	ChatEventDone  ChatEventType = "done"
	ChatEventError ChatEventType = "error"

	// ChatEventInterrupted marks a stream that ended before the provider's
	// protocol announced completion: the adapter saw EOF without its
	// terminal marker ([DONE] / finish_reason, message_stop / stop_reason,
	// response.completed, response.incomplete, done:true). The partial text
	// that arrived before the cut is real output and is kept, but the
	// stream is not a completed answer: the event carries Err and never
	// carries ToolCalls, so a truncated tool call cannot be repaired into
	// apparent completeness. A read error mid-body is still ChatEventError,
	// not this.
	ChatEventInterrupted ChatEventType = "interrupted"

	// ChatEventProgress reports that the provider is still producing output that
	// is not yet an event of its own: a tool-call argument piece, a usage-only chunk,
	// or a protocol heartbeat. It exists so the agent's idle watchdog sees activity.
	// It carries no content: consumers other than the watchdog and the activity
	// label ignore it.
	ChatEventProgress ChatEventType = "progress"
)

// DeltaKind distinguishes the model's free-form reasoning/thinking narration
// (DeltaThinking) from its normal output (DeltaAnswer), when a provider
// exposes the two as separate channels — e.g. the `reasoning_content` field
// emitted by DeepSeek-R1-style reasoning models over an OpenAI-compatible
// streaming API. DeltaAnswer is the zero value, so providers/models that
// never populate a reasoning channel are unaffected: every ChatEvent they
// emit defaults to DeltaAnswer exactly as before this field existed.
type DeltaKind int

const (
	DeltaAnswer DeltaKind = iota
	DeltaThinking
)

type ChatEvent struct {
	Type ChatEventType

	// Kind discriminates Delta as answer text vs. reasoning/thinking text.
	// Populated only when Type == ChatEventDelta.
	Kind DeltaKind

	// Delta holds incremental (or, for non-streaming, complete) assistant
	// text content. Populated only when Type == ChatEventDelta.
	Delta string

	// FinishReason mirrors the upstream `finish_reason` field ("stop",
	// "length", etc.) when known. Populated only when Type == ChatEventDone.
	FinishReason string

	// Err is populated only when Type == ChatEventError. The channel is
	// always closed immediately after an error event.
	Err error

	// Usage is populated only when Type == ChatEventDone and token counts are known.
	Usage *TokenUsage

	// ToolCalls is populated only when Type == ChatEventDone and the provider
	// returned complete native tool calls.
	ToolCalls []ToolCall

	// Quota is populated only when Type == ChatEventDone and the provider
	// reported subscription quota state (OAuth-backed providers). nil for
	// every provider that does not report it.
	Quota *QuotaInfo

	// ReasoningItems is populated only when Type == ChatEventDone, by
	// adapters with opaque reasoning (Responses). Provider and Model are left
	// empty; the agent stamps them.
	ReasoningItems []ReasoningItem

	// ToolName is the tool whose arguments are streaming. Set only on
	// ChatEventProgress for an argument piece; empty for a heartbeat.
	ToolName string

	// ToolArgBytes is the cumulative argument bytes received for that call.
	ToolArgBytes int
}

// QuotaInfo carries subscription quota state from OAuth-backed providers.
// It is populated from the x-codex-* response headers on every 2xx chat
// response (see docs/codex-spike-findings-2026-09-14.md §5). Percent values
// are 0-100; reset times are seconds remaining as of the moment the header
// was read.
type QuotaInfo struct {
	// PlanType is the subscription tier, e.g. "plus".
	PlanType string
	// PrimaryUsedPercent is the percent of the primary window consumed.
	PrimaryUsedPercent int
	// PrimaryResetAfterSecs is the seconds until the primary window resets.
	PrimaryResetAfterSecs int
	// PrimaryWindowMinutes is the length of the primary window (300 = 5h).
	PrimaryWindowMinutes int
	// SecondaryUsedPercent is the percent of the secondary window consumed.
	SecondaryUsedPercent int
	// SecondaryResetAfterSecs is the seconds until the secondary window resets.
	SecondaryResetAfterSecs int
	// SecondaryWindowMinutes is the length of the secondary window
	// (10080 = 7d).
	SecondaryWindowMinutes int
}

type TokenUsage struct {
	PromptTokens     int
	CompletionTokens int
	TotalTokens      int
	// ReasoningTokens is the reasoning/thinking token count reported by
	// reasoning models (DeepSeek-R1, o1, etc.). Part of completion tokens
	// on some providers; reported separately on others. 0 when absent.
	ReasoningTokens int
	// CacheReadTokens is prompt-billing tokens served from a prompt cache
	// (OpenAI cached_tokens, Anthropic cache_read_input_tokens, DeepSeek
	// prompt_cache_hit_tokens). 0 when the provider doesn't report it.
	CacheReadTokens int
	// CacheWriteTokens is prompt tokens written to a prompt cache for
	// future reuse (Anthropic cache_creation_input_tokens, DeepSeek
	// prompt_cache_miss_tokens). 0 when absent.
	CacheWriteTokens int
}
