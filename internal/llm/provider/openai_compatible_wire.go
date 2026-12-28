package provider

import (
	"encoding/json"
	"strings"

	"marshal/internal/llm/schema"
)

type apiError struct {
	Message string `json:"message"`
	Type    string `json:"type"`
	// Code is the provider's error code: a string or a number on the wire.
	Code json.RawMessage `json:"code,omitempty"`
}

// codeString is Code as text, without a string's quotes.
func (e *apiError) codeString() string {
	raw := strings.TrimSpace(string(e.Code))
	if raw == "" || raw == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(e.Code, &s) == nil {
		return s
	}
	return raw
}

type chatMessageBody struct {
	Role string `json:"role"`
	// Content is a plain string for text-only messages and a content-part
	// array for a multimodal one; use contentText to read either shape back.
	Content    json.RawMessage `json:"content"`
	ToolCalls  []toolCallBody  `json:"tool_calls,omitempty"`
	ToolCallID string          `json:"tool_call_id,omitempty"`
	// Reasoning fields for non-streaming responses, mirroring the streaming
	// delta conventions: reasoning_content (DeepSeek/vLLM), a plain reasoning
	// string, or structured reasoning_details entries (OpenRouter), which is
	// decoded only when reading a response. The reasoning fields are also
	// written on outgoing assistant messages when reasoning replay is on;
	// omitempty keeps them out of everything else.
	ReasoningContent string `json:"reasoning_content,omitempty"`
	Reasoning        string `json:"reasoning,omitempty"`
	ReasoningDetails []struct {
		Text string `json:"text"`
	} `json:"reasoning_details,omitempty"`
}

type streamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

// openAIContentPart is one entry of a multimodal content array.
type openAIContentPart struct {
	Type     string          `json:"type"`
	Text     string          `json:"text,omitempty"`
	ImageURL *openAIImageURL `json:"image_url,omitempty"`
}

type openAIImageURL struct {
	URL string `json:"url"`
}

func textContent(s string) json.RawMessage {
	b, _ := json.Marshal(s)
	return b
}

func partsContent(parts []openAIContentPart) json.RawMessage {
	b, _ := json.Marshal(parts)
	return b
}

// contentText reads either wire shape, so response parsing keeps working.
func (m chatMessageBody) contentText() string {
	if len(m.Content) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(m.Content, &s); err == nil {
		return s
	}
	var parts []openAIContentPart
	if err := json.Unmarshal(m.Content, &parts); err == nil {
		var out string
		for _, p := range parts {
			if p.Type == "text" {
				out += p.Text
			}
		}
		return out
	}
	return ""
}

type usageBody struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
	// OpenAI usage detail breakdowns.
	PromptTokensDetails     *tokenDetails `json:"prompt_tokens_details,omitempty"`
	CompletionTokensDetails *tokenDetails `json:"completion_tokens_details,omitempty"`
	// DeepSeek extends the top-level usage object directly (not under
	// _details). Pointers so absent = nil: a 0 cache hit is meaningful
	// and distinct from "not reported".
	PromptCacheHitTokens  *int `json:"prompt_cache_hit_tokens,omitempty"`
	PromptCacheMissTokens *int `json:"prompt_cache_miss_tokens,omitempty"`
	// Moonshot (Kimi) reports prompt cache hits as a flat usage field
	// rather than under prompt_tokens_details. Pointer for the same
	// absent-versus-zero reason as the DeepSeek fields.
	CachedTokens *int `json:"cached_tokens,omitempty"`
}

// tokenDetails holds the OpenAI usage detail breakdowns.
type tokenDetails struct {
	CachedTokens    int `json:"cached_tokens"`    // prompt cache hits
	ReasoningTokens int `json:"reasoning_tokens"` // reasoning model output
}

// reasoningBody carries the reasoning control object. Only Summary is
// populated today, when the provider's reasoning_summary config flag is on.
type reasoningBody struct {
	Summary string `json:"summary,omitempty"`
}

type chatCompletionRequestBody struct {
	Model           string                 `json:"model"`
	Messages        []chatMessageBody      `json:"messages"`
	Stream          bool                   `json:"stream"`
	Temperature     *float64               `json:"temperature,omitempty"`
	TopP            *float64               `json:"top_p,omitempty"`
	MaxTokens       *int                   `json:"max_tokens,omitempty"`
	Stop            []string               `json:"stop,omitempty"`
	ResponseFormat  *schema.ResponseFormat `json:"response_format,omitempty"`
	Tools           []toolDefinitionBody   `json:"tools,omitempty"`
	ToolChoice      string                 `json:"tool_choice,omitempty"`
	StreamOptions   *streamOptions         `json:"stream_options,omitempty"`
	ReasoningEffort string                 `json:"reasoning_effort,omitempty"`
	Reasoning       *reasoningBody         `json:"reasoning,omitempty"`
	PromptCacheKey  string                 `json:"prompt_cache_key,omitempty"`
}

type toolDefinitionBody struct {
	Type     string           `json:"type"`
	Function toolFunctionBody `json:"function"`
}

type toolFunctionBody struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
	Arguments   string          `json:"arguments,omitempty"`
}

type toolCallBody struct {
	ID       string           `json:"id,omitempty"`
	Index    int              `json:"index,omitempty"`
	Type     string           `json:"type,omitempty"`
	Function toolFunctionBody `json:"function"`
}

// chatCompletionChunk is a single SSE `data:` payload for streaming
// responses: choices[0].delta.content, plus the reasoning_content
// convention used by DeepSeek-R1-style reasoning models served over an
// OpenAI-compatible endpoint (vLLM, Ollama, etc.).
type chatCompletionChunk struct {
	Choices []struct {
		Delta struct {
			Content          string `json:"content"`
			ReasoningContent string `json:"reasoning_content"`
			// OpenRouter conventions: a plain reasoning string, or
			// structured reasoning_details entries carrying text.
			Reasoning        string `json:"reasoning"`
			ReasoningDetails []struct {
				Text string `json:"text"`
			} `json:"reasoning_details"`
			ToolCalls []toolCallBody `json:"tool_calls"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Error *apiError  `json:"error"`
	Usage *usageBody `json:"usage,omitempty"`
}

// chatCompletionResponse is the full non-streaming response body:
// choices[0].message.content.
type chatCompletionResponse struct {
	Choices []struct {
		Message      chatMessageBody `json:"message"`
		FinishReason string          `json:"finish_reason"`
	} `json:"choices"`
	Error *apiError  `json:"error"`
	Usage *usageBody `json:"usage,omitempty"`
}

type modelsResponseBody struct {
	Data []struct {
		ID      string `json:"id"`
		OwnedBy string `json:"owned_by"`
		// Name and CanonicalID are raw so a value that is not a string is
		// ignored rather than failing the whole list.
		Name        json.RawMessage         `json:"name"`
		CanonicalID json.RawMessage         `json:"canonical_id"`
		Thinking    *schema.ThinkingOptions `json:"thinking_options"`
	} `json:"data"`
}

// optionalString reads a JSON string from raw, returning "" for anything else.
func optionalString(raw json.RawMessage) string {
	var s string
	if len(raw) == 0 || json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return s
}
