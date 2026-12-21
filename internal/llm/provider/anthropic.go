package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"

	"marshal/internal/llm/schema"
	"marshal/internal/llm/streaming"
)

// anthropicAPIVersion is the Messages API version header value.
const anthropicAPIVersion = "2023-06-01"

// anthropicDefaultMaxTokens is used when the request sets no MaxTokens —
// the Messages API requires max_tokens on every call.
const anthropicDefaultMaxTokens = 8192

// Anthropic talks to the native Anthropic Messages API (/v1/messages),
// giving marshal prompt caching, native tool use, and extended thinking —
// none of which are reachable through the OpenAI-compatible shim.
type Anthropic struct {
	thinkingMu           sync.RWMutex
	modelThinking        map[string]*schema.ThinkingOptions
	thinkingLookup       func(string) *schema.ThinkingOptions
	name                 string
	baseURL              string
	apiKey               string
	httpClient           *http.Client
	capabilities         schema.ProviderCapabilities
	thinkingBudget       int
	thinkingBudgetMargin int
}

func NewAnthropic(opts Options) (*Anthropic, error) {
	if opts.Name == "" {
		return nil, errors.New("provider: name is required")
	}
	if opts.BaseURL == "" {
		return nil, fmt.Errorf("provider %q: base_url is required", opts.Name)
	}
	client := opts.HTTPClient
	if client == nil {
		client = defaultHTTPClient()
	}
	client, err := withRequestBudget(client, opts.Budget)
	if err != nil {
		return nil, fmt.Errorf("provider %q: %w", opts.Name, err)
	}
	client = withStaticHeaders(client, opts.BaseURL, opts.Headers)
	caps := schema.ProviderCapabilities{ToolCalling: true, JSONMode: false, StructuredOutput: false, Reasoning: true}
	if opts.Capabilities != nil {
		caps = *opts.Capabilities
	}
	modelThinking := make(map[string]*schema.ThinkingOptions)
	for model, options := range opts.ModelThinking {
		modelThinking[model] = schema.CloneThinkingOptions(options)
	}
	return &Anthropic{
		modelThinking:        modelThinking,
		thinkingLookup:       opts.ThinkingLookup,
		name:                 opts.Name,
		baseURL:              strings.TrimRight(opts.BaseURL, "/"),
		apiKey:               opts.APIKey,
		httpClient:           client,
		capabilities:         caps,
		thinkingBudget:       opts.ThinkingBudget,
		thinkingBudgetMargin: opts.ThinkingBudgetMargin,
	}, nil
}

func (p *Anthropic) Name() string { return p.name }

func (p *Anthropic) Capabilities(ctx context.Context) schema.ProviderCapabilities {
	return p.capabilities
}

func (p *Anthropic) setHeaders(req *http.Request) {
	if p.apiKey != "" {
		req.Header.Set("x-api-key", p.apiKey)
	}
	req.Header.Set("anthropic-version", anthropicAPIVersion)
}

// --- wire types ---

type anthropicCacheControl struct {
	Type string `json:"type"`
}

var anthropicEphemeralCache = &anthropicCacheControl{Type: "ephemeral"}

// anthropicContentBlock serves every block shape (text, tool_use,
// tool_result, thinking); omitempty keeps each wire block minimal.
type anthropicContentBlock struct {
	Type         string                 `json:"type"`
	Text         string                 `json:"text,omitempty"`
	ID           string                 `json:"id,omitempty"`
	Name         string                 `json:"name,omitempty"`
	Input        json.RawMessage        `json:"input,omitempty"`
	ToolUseID    string                 `json:"tool_use_id,omitempty"`
	Content      string                 `json:"content,omitempty"`
	Thinking     string                 `json:"thinking,omitempty"`
	Signature    string                 `json:"signature,omitempty"`
	Data         string                 `json:"data,omitempty"`
	CacheControl *anthropicCacheControl `json:"cache_control,omitempty"`
	Source       *anthropicImageSource  `json:"source,omitempty"`
}

// anthropicImageSource is the base64 arm of an image block's source.
type anthropicImageSource struct {
	Type      string `json:"type"` // "base64"
	MediaType string `json:"media_type"`
	Data      string `json:"data"`
}

// anthropicToolResultBlock is a tool_result whose content is a block array
// (text plus images). A text-only tool result keeps using
// anthropicContentBlock, whose Content is a plain string.
//
// It carries CacheControl because the Messages API accepts cache_control on
// a tool_result, and a tool message is exactly the kind of stable block the
// rolling breakpoint lands on. Without the field, an image-bearing tool
// result would silently lose the breakpoint the text-only form receives.
type anthropicToolResultBlock struct {
	Type         string                  `json:"type"` // "tool_result"
	ID           string                  `json:"tool_use_id"`
	Content      []anthropicContentBlock `json:"content"`
	CacheControl *anthropicCacheControl  `json:"cache_control,omitempty"`
}

type anthropicMessage struct {
	Role    string `json:"role"`
	Content []any  `json:"content"`
}

type anthropicTool struct {
	Name         string                 `json:"name"`
	Description  string                 `json:"description,omitempty"`
	InputSchema  json.RawMessage        `json:"input_schema"`
	CacheControl *anthropicCacheControl `json:"cache_control,omitempty"`
}

type anthropicToolChoice struct {
	Type string `json:"type"`
}

type anthropicThinking struct {
	Type         string `json:"type"`
	BudgetTokens int    `json:"budget_tokens,omitempty"`
}

type anthropicRequest struct {
	OutputConfig  *anthropicOutputConfig  `json:"output_config,omitempty"`
	Model         string                  `json:"model"`
	MaxTokens     int                     `json:"max_tokens"`
	System        []anthropicContentBlock `json:"system,omitempty"`
	Messages      []anthropicMessage      `json:"messages"`
	Stream        bool                    `json:"stream"`
	Temperature   *float64                `json:"temperature,omitempty"`
	TopP          *float64                `json:"top_p,omitempty"`
	StopSequences []string                `json:"stop_sequences,omitempty"`
	Tools         []anthropicTool         `json:"tools,omitempty"`
	ToolChoice    *anthropicToolChoice    `json:"tool_choice,omitempty"`
	Thinking      *anthropicThinking      `json:"thinking,omitempty"`
}

type anthropicUsage struct {
	InputTokens              int `json:"input_tokens"`
	OutputTokens             int `json:"output_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
}

type anthropicResponse struct {
	Content    []anthropicContentBlock `json:"content"`
	StopReason string                  `json:"stop_reason"`
	Usage      anthropicUsage          `json:"usage"`
}

// anthropicThinkingReplay says whether — and for which route — an assistant
// turn's opaque thinking blocks are replayed onto the wire. provider is the
// provider name the request is going to; "" matches any, which is what the
// package-level body builders fall back to.
type anthropicThinkingReplay struct {
	provider string
	model    string
	enabled  bool
}

// anthropicReasoningItem captures one thinking or redacted_thinking block as
// an opaque, replayable reasoning item. A thinking block without its
// signature is not replayable — the API rejects it — so it is dropped.
func anthropicReasoningItem(block anthropicContentBlock) (schema.ReasoningItem, bool) {
	switch block.Type {
	case "thinking":
		if block.Signature == "" {
			return schema.ReasoningItem{}, false
		}
	case "redacted_thinking":
		if block.Data == "" {
			return schema.ReasoningItem{}, false
		}
	default:
		return schema.ReasoningItem{}, false
	}
	data, err := json.Marshal(block)
	if err != nil {
		return schema.ReasoningItem{}, false
	}
	return schema.ReasoningItem{Kind: schema.ReasoningKindAnthropic, Data: data}, true
}

// anthropicReplayBlocks decodes r's stored thinking blocks for replay, in
// order. Items from another provider or model are skipped: their signatures
// only verify against the route that issued them.
func anthropicReplayBlocks(r *schema.Reasoning, replay anthropicThinkingReplay) []anthropicContentBlock {
	if r == nil {
		return nil
	}
	var blocks []anthropicContentBlock
	for _, it := range r.Items {
		if it.Kind != schema.ReasoningKindAnthropic {
			continue
		}
		if replay.provider != "" && it.Provider != "" && it.Provider != replay.provider {
			continue
		}
		if replay.model != "" && it.Model != "" && it.Model != replay.model {
			continue
		}
		var block anthropicContentBlock
		if err := json.Unmarshal(it.Data, &block); err != nil {
			continue
		}
		if _, ok := anthropicReasoningItem(block); !ok {
			continue
		}
		blocks = append(blocks, block)
	}
	return blocks
}

// --- message conversion ---

// anthropicBlockRef locates one content block in a converted message list.
type anthropicBlockRef struct {
	msg, block int
	ok         bool
}

// toAnthropicMessages converts the transcript to Messages API shape.
//
// Only the leading run of system messages becomes the top-level system
// field. A system message later in the transcript (a skill hint, a
// mid-turn nudge, a finalize directive) stays where it is, as a user text
// block wrapped in <system-reminder> tags. Hoisting it into system would
// rewrite the cached system prefix mid-turn and strip it of its position
// next to the exchange it is about. Consecutive tool-result and user
// blocks merge into one user message, as the API requires.
//
// lastStable is the final block contributed by a non-Volatile message:
// where the rolling cache breakpoint goes. anchor is the final block of the
// CacheAnchor message, the end of the cross-turn stable region, unless that
// message is a leading system message (the system block already carries a
// breakpoint) or Volatile.
//
// Images ride blocks after the text they belong to: a user message's images
// follow its text block, and a tool message's images live inside its
// tool_result, whose content becomes a block array. Resolution goes through
// src, so a request that carries images with no ImageSource fails instead of
// sending text alone.
func toAnthropicMessages(ctx context.Context, src schema.ImageSource, msgs []schema.ChatMessage, replay anthropicThinkingReplay) (system []anthropicContentBlock, out []anthropicMessage, lastStable, anchor anthropicBlockRef, err error) {
	leading := true
	for _, m := range msgs {
		if m.Role != schema.RoleSystem {
			leading = false
		}
		switch m.Role {
		case schema.RoleSystem:
			if m.Content == "" {
				continue
			}
			if leading {
				system = append(system, anthropicContentBlock{Type: "text", Text: m.Content})
				continue
			}
			out = appendAnthropicUserBlock(out, anthropicContentBlock{
				Type: "text",
				Text: "<system-reminder>\n" + m.Content + "\n</system-reminder>",
			})
		case schema.RoleUser:
			// The Messages API rejects an empty text block, and the 400 it
			// returns talks about "text" rather than images, so the retry
			// never recognises it. An image-only message therefore sends
			// its image blocks alone; a text-only message is unchanged.
			if m.Content != "" || len(m.Images) == 0 {
				out = appendAnthropicUserBlock(out, anthropicContentBlock{Type: "text", Text: m.Content})
			}
			for _, img := range m.Images {
				b64, imageErr := imageB64(ctx, src, img)
				if imageErr != nil {
					return nil, nil, anthropicBlockRef{}, anthropicBlockRef{}, imageErr
				}
				out = appendAnthropicUserBlock(out, anthropicContentBlock{
					Type:   "image",
					Source: &anthropicImageSource{Type: "base64", MediaType: img.MIME, Data: b64},
				})
			}
		case schema.RoleTool:
			if len(m.Images) == 0 {
				out = appendAnthropicUserBlock(out, anthropicContentBlock{
					Type:      "tool_result",
					ToolUseID: m.ToolCallID,
					Content:   m.Content,
				})
				break
			}
			content := make([]anthropicContentBlock, 0, len(m.Images)+1)
			// An empty text block is a 400 from the Messages API, and that
			// 400 talks about "text", so the retry would not recognise it as
			// a refusal. An images-only tool_result is valid content.
			if m.Content != "" {
				content = append(content, anthropicContentBlock{Type: "text", Text: m.Content})
			}
			for _, img := range m.Images {
				b64, imageErr := imageB64(ctx, src, img)
				if imageErr != nil {
					return nil, nil, anthropicBlockRef{}, anthropicBlockRef{}, imageErr
				}
				content = append(content, anthropicContentBlock{
					Type:   "image",
					Source: &anthropicImageSource{Type: "base64", MediaType: img.MIME, Data: b64},
				})
			}
			out = appendAnthropicUserBlock(out, anthropicToolResultBlock{
				Type:    "tool_result",
				ID:      m.ToolCallID,
				Content: content,
			})
		case schema.RoleAssistant:
			blocks := make([]any, 0, len(m.ToolCalls)+1)
			if m.Content != "" {
				blocks = append(blocks, anthropicContentBlock{Type: "text", Text: m.Content})
			}
			for _, call := range m.ToolCalls {
				input := call.Args
				if len(input) == 0 || !json.Valid(input) {
					input = json.RawMessage(`{}`)
				}
				blocks = append(blocks, anthropicContentBlock{
					Type: "tool_use", ID: call.ID, Name: call.Name, Input: input,
				})
			}
			if len(blocks) == 0 {
				continue
			}
			// Extended thinking is signed: an assistant turn that replays
			// tool_use must repeat the thinking block that produced it,
			// ahead of the text and tool_use blocks, or the API answers a
			// 400 ("Expected thinking or redacted_thinking, but found
			// tool_use"). The blocks are replayed verbatim from the opaque
			// items the provider emitted, and only for the route that
			// produced them.
			if replay.enabled {
				if thinking := anthropicReplayBlocks(m.Reasoning, replay); len(thinking) > 0 {
					head := make([]any, 0, len(thinking)+len(blocks))
					for _, block := range thinking {
						head = append(head, block)
					}
					blocks = append(head, blocks...)
				}
			}
			out = append(out, anthropicMessage{Role: "assistant", Content: blocks})
		default:
			continue
		}
		if !m.Volatile && len(out) > 0 {
			last := len(out) - 1
			ref := anthropicBlockRef{msg: last, block: len(out[last].Content) - 1, ok: true}
			lastStable = ref
			if m.CacheAnchor {
				anchor = ref
			}
		}
	}
	return system, out, lastStable, anchor, nil
}

func appendAnthropicUserBlock(out []anthropicMessage, block any) []anthropicMessage {
	if n := len(out); n > 0 && out[n-1].Role == "user" {
		out[n-1].Content = append(out[n-1].Content, block)
		return out
	}
	return append(out, anthropicMessage{Role: "user", Content: []any{block}})
}

// setAnthropicCacheControl marks the block at ref as a cache breakpoint.
// A converted message holds heterogeneous blocks, so the breakpoint is
// placed by rewriting the stored value. Both block shapes that can hold a
// rolling breakpoint carry the field: a text/tool_result anthropicContentBlock
// and a tool_result that carries images, whose content is a block array.
func setAnthropicCacheControl(messages []anthropicMessage, ref anthropicBlockRef) {
	if !ref.ok {
		return
	}
	switch block := messages[ref.msg].Content[ref.block].(type) {
	case anthropicContentBlock:
		block.CacheControl = anthropicEphemeralCache
		messages[ref.msg].Content[ref.block] = block
	case anthropicToolResultBlock:
		block.CacheControl = anthropicEphemeralCache
		messages[ref.msg].Content[ref.block] = block
	}
}

// anthropicFinishReason maps Messages API stop reasons to the OpenAI-style
// finish reasons marshal's agent loop already understands.
func anthropicFinishReason(stop string) string {
	switch stop {
	case "end_turn", "stop_sequence":
		return "stop"
	case "max_tokens":
		return "length"
	case "tool_use":
		return "tool_calls"
	default:
		return stop
	}
}

// anthropicUsageFrom maps Messages API usage to schema semantics: Anthropic
// excludes cached tokens from input_tokens, while schema.TokenUsage expects
// PromptTokens to cover the full prompt (cached tokens included).
func anthropicUsageFrom(u anthropicUsage) *schema.TokenUsage {
	prompt := u.InputTokens + u.CacheReadInputTokens + u.CacheCreationInputTokens
	return &schema.TokenUsage{
		PromptTokens:     prompt,
		CompletionTokens: u.OutputTokens,
		TotalTokens:      prompt + u.OutputTokens,
		CacheReadTokens:  u.CacheReadInputTokens,
		CacheWriteTokens: u.CacheCreationInputTokens,
	}
}

func anthropicToolCallsFromBlocks(blocks []anthropicContentBlock) []schema.ToolCall {
	var out []schema.ToolCall
	for _, b := range blocks {
		if b.Type != "tool_use" {
			continue
		}
		out = append(out, schema.ToolCall{ID: b.ID, Name: b.Name, Args: b.Input})
	}
	out, _ = repairToolCalls(out)
	return out
}

// --- request building ---

func (p *Anthropic) buildChatRequestBody(ctx context.Context, req schema.ChatRequest) ([]byte, error) {
	if req.ThinkingOptions == nil && p.thinkingLookup != nil {
		req.ThinkingOptions = p.thinkingLookup(req.Model)
	}
	if req.ThinkingOptions == nil {
		p.thinkingMu.RLock()
		req.ThinkingOptions = p.modelThinking[req.Model]
		p.thinkingMu.RUnlock()
	}
	return buildAnthropicRequestBody(ctx, p.name, req, p.thinkingBudget, p.thinkingBudgetMargin)
}

// buildAnthropicRequestBody is the package-level Messages body
// builder, shared by the native Anthropic provider and the OpenCode Go
// /messages path (openai_compatible_messages.go). thinkingBudget and
// thinkingBudgetMargin are the provider-level knobs; 0/0 gives the Go
// path no provider-level thinking (the request's Thinking field still
// maps through to budget_tokens).
func buildAnthropicRequestBody(ctx context.Context, providerName string, req schema.ChatRequest, thinkingBudget, thinkingBudgetMargin int) ([]byte, error) {
	if req.Model == "" {
		return nil, errors.New("chat request: model is required")
	}
	if len(req.Messages) == 0 {
		return nil, errors.New("chat request: at least one message is required")
	}
	maxTokens := anthropicDefaultMaxTokens
	if req.MaxTokens != nil {
		maxTokens = *req.MaxTokens
	}
	// The preset thinking effort overrides the provider-level thinking_budget.
	// Mapping: off -> 0 (no thinking block), low -> 1024 (Anthropic's minimum
	// budget), medium -> 4096, high -> 16384. "" leaves the provider budget
	// unchanged.
	var thinking *anthropicThinking
	budget := thinkingBudget
	adaptive := req.ThinkingOptions != nil && req.ThinkingOptions.Mode == "adaptive"
	if req.Thinking != "" {
		switch req.Thinking {
		case "off":
			budget = 0
		case "low":
			budget = 1024
		case "medium":
			budget = 4096
		case "high":
			budget = 16384
		}
	}
	if budget > 0 && !adaptive {
		margin := thinkingBudgetMargin
		if margin == 0 {
			// Auto: max(2048, maxTokens/4).
			margin = 2048
			if scaled := maxTokens / 4; scaled > margin {
				margin = scaled
			}
		}
		if margin > 0 { // -1 means disabled
			if maxTokens <= budget {
				maxTokens = budget + margin
			}
		}
		thinking = &anthropicThinking{Type: "enabled", BudgetTokens: budget}
	}

	if req.Thinking == "off" && !adaptive {
		thinking = &anthropicThinking{Type: "disabled"}
	}
	var outputConfig *anthropicOutputConfig
	if adaptive {
		// Adaptive models do not accept fixed thinking budgets.
		thinking = nil
		if req.Thinking != "" && req.Thinking != "default" {
			if req.Thinking == "off" {
				thinking = &anthropicThinking{Type: "disabled"}
			} else {
				thinking = &anthropicThinking{Type: "adaptive"}
				outputConfig = &anthropicOutputConfig{Effort: req.Thinking}
			}
		}
	}
	// Extended thinking is signed, so a tool loop's later request has to
	// replay the thinking blocks that produced the earlier tool_use. The
	// replay is on exactly when this request asks for thinking.
	replay := anthropicThinkingReplay{
		provider: providerName,
		model:    req.Model,
		enabled:  (thinking != nil && thinking.Type != "disabled") || (adaptive && req.Thinking != "off"),
	}
	system, messages, lastStable, anchor, err := toAnthropicMessages(ctx, req.ImageSource, req.Messages, replay)
	if err != nil {
		return nil, err
	}

	// Prompt caching breakpoints. The API allows four, and this uses all four:
	//   - the tool definitions and the system prompt, the large and stable
	//     head of the prefix;
	//   - the cache anchor, the end of the cross-turn stable region (stable
	//     pack, skill bodies, replayed history). The next turn's anchor
	//     sits a few blocks later, within the API's ~20-block lookback, so
	//     each turn's first request reads the previous turn's history;
	//   - a rolling breakpoint on the last block of the stable transcript.
	//     Each request reads the entry the previous request wrote (the API
	//     looks back about 20 blocks from a breakpoint) and writes a longer
	//     one, so a tool loop pays full price only for what is new. The
	//     Volatile working-state tail sits after it: it changes every
	//     request and would make the entry unreadable.
	if len(system) > 0 {
		system[len(system)-1].CacheControl = anthropicEphemeralCache
	}
	setAnthropicCacheControl(messages, anchor)
	setAnthropicCacheControl(messages, lastStable)
	var tools []anthropicTool
	for _, tool := range req.Tools {
		tools = append(tools, anthropicTool{
			Name:        tool.Name,
			Description: tool.Description,
			InputSchema: tool.Parameters,
		})
	}
	if len(tools) > 0 {
		tools[len(tools)-1].CacheControl = anthropicEphemeralCache
	}

	var toolChoice *anthropicToolChoice
	switch req.ToolChoice {
	case "auto":
		toolChoice = &anthropicToolChoice{Type: "auto"}
	case "none":
		toolChoice = &anthropicToolChoice{Type: "none"}
	case "required":
		toolChoice = &anthropicToolChoice{Type: "any"}
	}

	body := anthropicRequest{
		Model:         req.Model,
		MaxTokens:     maxTokens,
		System:        system,
		Messages:      messages,
		Stream:        req.Stream,
		StopSequences: req.Stop,
		Tools:         tools,
		ToolChoice:    toolChoice,
		Thinking:      thinking,
		OutputConfig:  outputConfig,
	}
	// Extended thinking rejects temperature/top_p overrides.
	if thinking == nil && !adaptive {
		body.Temperature = req.Temperature
		body.TopP = req.TopP
	}
	// ResponseFormat (JSON mode) is intentionally dropped: Anthropic has no
	// JSON mode; structured output goes through tool use.
	return json.Marshal(body)
}

// --- Chat ---

// Chat posts to /v1/messages. Same error contract as OpenAICompatible.Chat:
// HTTP-level failures return synchronously; stream failures arrive as one
// ChatEventError followed by channel close.
func (p *Anthropic) Chat(ctx context.Context, req schema.ChatRequest) (<-chan schema.ChatEvent, error) {
	body, err := p.buildChatRequestBody(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("provider %q: %w", p.name, err)
	}
	writeRequestCapture(p.name, body)

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+"/v1/messages", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("provider %q: build chat request: %w", p.name, err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	p.setHeaders(httpReq)

	resp, err := p.httpClient.Do(httpReq)
	if err != nil {
		return nil, &RequestError{Provider: p.name, Op: "chat request failed", Err: err}
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		return nil, HTTPError(p.name, resp)
	}

	events := make(chan schema.ChatEvent)
	capture := newWireCapture(p.name)
	if req.Stream {
		go streamAnthropicChatEvents(p.name, capture.wrap(resp.Body), capture, events)
	} else {
		go readAnthropicChatResponse(capture.wrap(resp.Body), events)
	}
	return events, nil
}

// readAnthropicChatResponse decodes one non-streaming Messages API body
// into ChatEvents. Package-level so the OpenCode Go /messages path
// reuses it (openai_compatible_messages.go).
func readAnthropicChatResponse(body io.ReadCloser, events chan<- schema.ChatEvent) {
	defer close(events)
	defer body.Close()

	var parsed anthropicResponse
	if err := json.NewDecoder(body).Decode(&parsed); err != nil {
		events <- schema.ChatEvent{Type: schema.ChatEventError, Err: fmt.Errorf("decode chat response: %w", err)}
		return
	}
	var hasContent bool
	var reasoningItems []schema.ReasoningItem
	for _, block := range parsed.Content {
		switch block.Type {
		case "thinking", "redacted_thinking":
			if item, ok := anthropicReasoningItem(block); ok {
				reasoningItems = append(reasoningItems, item)
			}
			if block.Type == "thinking" {
				events <- schema.ChatEvent{Type: schema.ChatEventDelta, Kind: schema.DeltaThinking, Delta: block.Thinking}
				hasContent = true
			}
		case "text":
			events <- schema.ChatEvent{Type: schema.ChatEventDelta, Delta: block.Text}
			if block.Text != "" {
				hasContent = true
			}
		}
	}
	toolCalls := anthropicToolCallsFromBlocks(parsed.Content)
	if !hasContent && len(toolCalls) > 0 {
		// A response that only carries tool_use blocks is still valid.
		hasContent = true
	}
	if !hasContent {
		events <- schema.ChatEvent{Type: schema.ChatEventError, Err: fmt.Errorf("messages endpoint returned empty content (usage: in=%d out=%d)", parsed.Usage.InputTokens, parsed.Usage.OutputTokens)}
		return
	}
	events <- schema.ChatEvent{
		Type:           schema.ChatEventDone,
		FinishReason:   anthropicFinishReason(parsed.StopReason),
		Usage:          anthropicUsageFrom(parsed.Usage),
		ToolCalls:      toolCalls,
		ReasoningItems: reasoningItems,
	}
}

// --- streaming ---

// anthropicStreamEvent is the union of every SSE data payload the Messages
// API emits; the Type field discriminates.
type anthropicStreamEvent struct {
	Type         string                 `json:"type"`
	Index        int                    `json:"index"`
	ContentBlock *anthropicContentBlock `json:"content_block"`
	Delta        *anthropicStreamDelta  `json:"delta"`
	Message      *anthropicResponse     `json:"message"`
	Usage        *anthropicUsage        `json:"usage"`
}

type anthropicStreamDelta struct {
	Type        string `json:"type"` // text_delta, thinking_delta, signature_delta, input_json_delta
	Text        string `json:"text"`
	Thinking    string `json:"thinking"`
	Signature   string `json:"signature"`
	PartialJSON string `json:"partial_json"`
	StopReason  string `json:"stop_reason"`
}

// anthropicBlockBuffer accumulates one content block's streamed state.
// The zero kind is a block this adapter does not assemble (a text block,
// whose deltas are forwarded as they arrive).
type anthropicBlockBuffer struct {
	kind      string // "tool_use", "thinking", "redacted_thinking"
	id        string
	name      string
	thinking  strings.Builder
	signature strings.Builder
	data      string
	args      strings.Builder
}

// reasoningItem captures the finished block for replay. A thinking block
// whose signature never arrived, or a redacted block with no data, cannot be
// replayed: the API rejects both, so it is dropped rather than sent.
func (b *anthropicBlockBuffer) reasoningItem() (schema.ReasoningItem, bool) {
	block := anthropicContentBlock{Type: b.kind}
	switch b.kind {
	case "thinking":
		block.Thinking = b.thinking.String()
		block.Signature = b.signature.String()
	case "redacted_thinking":
		block.Data = b.data
	default:
		return schema.ReasoningItem{}, false
	}
	return anthropicReasoningItem(block)
}

// streamAnthropicChatEvents consumes the Messages API SSE stream: typed
// events walk content blocks by index, with tool_use input arriving as
// JSON fragments. Package-level so the OpenCode Go /messages path reuses
// it (openai_compatible_messages.go).
func streamAnthropicChatEvents(providerName string, body io.ReadCloser, capture *wireCapture, events chan<- schema.ChatEvent) {
	defer close(events)
	defer body.Close()

	dec := streaming.NewDecoder(body)
	blocks := make(map[int]*anthropicBlockBuffer)
	var usage anthropicUsage
	var haveUsage bool
	var finishReason string
	var hasContent bool
	var reasoningItems []schema.ReasoningItem
	var completion streamCompletion

	for dec.Next() {
		data := strings.TrimSpace(dec.Event().Data)
		if data == "" {
			continue
		}
		var ev anthropicStreamEvent
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			events <- schema.ChatEvent{Type: schema.ChatEventError, Err: fmt.Errorf("decode stream event: %w", err)}
			return
		}
		switch ev.Type {
		case "message_start":
			if ev.Message != nil {
				usage = ev.Message.Usage
				haveUsage = true
			}
		case "content_block_start":
			if ev.ContentBlock == nil {
				continue
			}
			switch ev.ContentBlock.Type {
			case "tool_use":
				blocks[ev.Index] = &anthropicBlockBuffer{
					kind: "tool_use",
					id:   ev.ContentBlock.ID,
					name: ev.ContentBlock.Name,
				}
				hasContent = true
			case "thinking", "redacted_thinking":
				buf := &anthropicBlockBuffer{
					kind: ev.ContentBlock.Type,
					data: ev.ContentBlock.Data,
				}
				buf.thinking.WriteString(ev.ContentBlock.Thinking)
				buf.signature.WriteString(ev.ContentBlock.Signature)
				blocks[ev.Index] = buf
				hasContent = true
			}
		case "content_block_delta":
			if ev.Delta == nil {
				continue
			}
			switch ev.Delta.Type {
			case "text_delta":
				events <- schema.ChatEvent{Type: schema.ChatEventDelta, Delta: ev.Delta.Text}
				if ev.Delta.Text != "" {
					hasContent = true
				}
			case "thinking_delta":
				if buf := blocks[ev.Index]; buf != nil && buf.kind == "thinking" {
					buf.thinking.WriteString(ev.Delta.Thinking)
				}
				events <- schema.ChatEvent{Type: schema.ChatEventDelta, Kind: schema.DeltaThinking, Delta: ev.Delta.Thinking}
				hasContent = true
			case "signature_delta":
				// The signature over the thinking text, arriving after it.
				// It is opaque to marshal and only meaningful to the API
				// when the block is replayed.
				if buf := blocks[ev.Index]; buf != nil && buf.kind == "thinking" {
					buf.signature.WriteString(ev.Delta.Signature)
				}
			case "input_json_delta":
				if buf := blocks[ev.Index]; buf != nil {
					buf.args.WriteString(ev.Delta.PartialJSON)
					events <- schema.ChatEvent{
						Type:         schema.ChatEventProgress,
						ToolName:     buf.name,
						ToolArgBytes: buf.args.Len(),
					}
				}
			default:
				capture.annotate("[unrecognized-chunk]", data)
			}
		case "message_delta":
			if ev.Delta != nil && ev.Delta.StopReason != "" {
				finishReason = anthropicFinishReason(ev.Delta.StopReason)
				// A non-empty stop_reason is this protocol's terminal
				// announcement: gateways that omit message_stop still close
				// the stream cleanly here.
				completion.mark()
			}
			if ev.Usage != nil {
				usage.OutputTokens = ev.Usage.OutputTokens
			}
		case "error":
			events <- schema.ChatEvent{Type: schema.ChatEventError, Err: anthropicStreamError(providerName, data)}
			return
		case "message_stop":
			// The Messages API's terminal event. It marks EOF clean even
			// when no stop_reason was reported (older gateways omit it).
			completion.mark()
		case "content_block_stop":
			// A thinking or redacted_thinking block is complete here: its
			// text and signature (or its opaque data) are exactly what the
			// API needs replayed on the next request of the tool loop.
			if buf := blocks[ev.Index]; buf != nil {
				if item, ok := buf.reasoningItem(); ok {
					reasoningItems = append(reasoningItems, item)
				}
			}
		case "ping":
			// Known no-op event: nothing to do, nothing to flag. Still a
			// heartbeat, so the watchdog sees activity.
			events <- schema.ChatEvent{Type: schema.ChatEventProgress}
		default:
			capture.annotate("[unrecognized-chunk]", data)
		}
	}
	if err := dec.Err(); err != nil {
		events <- schema.ChatEvent{Type: schema.ChatEventError, Err: fmt.Errorf("read stream: %w", err)}
		return
	}

	if !hasContent {
		events <- schema.ChatEvent{Type: schema.ChatEventError, Err: fmt.Errorf("messages endpoint returned empty content (stream)")}
		return
	}

	var usageOut *schema.TokenUsage
	if haveUsage {
		usageOut = anthropicUsageFrom(usage)
	}
	// A stream that ended without message_stop or a stop_reason was cut
	// short. Report it as interrupted, with no tool calls: the blocks above
	// may hold a partial tool_use input, and repairing it here would present
	// a truncated stream as a complete one.
	if !completion.seen {
		events <- completion.interrupted("message_stop or stop_reason", usageOut)
		return
	}

	indexes := make([]int, 0, len(blocks))
	for index := range blocks {
		indexes = append(indexes, index)
	}
	sort.Ints(indexes)
	toolCalls := make([]schema.ToolCall, 0, len(indexes))
	for _, index := range indexes {
		buf := blocks[index]
		if buf.kind != "tool_use" {
			continue
		}
		toolCalls = append(toolCalls, schema.ToolCall{
			ID:   buf.id,
			Name: buf.name,
			Args: json.RawMessage(buf.args.String()),
		})
	}
	toolCalls, _ = repairToolCalls(toolCalls)

	events <- schema.ChatEvent{
		Type:           schema.ChatEventDone,
		FinishReason:   finishReason,
		Usage:          usageOut,
		ToolCalls:      toolCalls,
		ReasoningItems: reasoningItems,
	}
}

// --- model listing ---

type anthropicOutputConfig struct {
	Effort string `json:"effort"`
}

type anthropicCapabilitySupport struct {
	Supported bool `json:"supported"`
}
type anthropicModelEntry struct {
	ID             string `json:"id"`
	MaxInputTokens int    `json:"max_input_tokens"`
	MaxTokens      int    `json:"max_tokens"`
	Capabilities   *struct {
		Effort   map[string]json.RawMessage `json:"effort"`
		Thinking *struct {
			Supported bool `json:"supported"`
			Types     struct {
				Adaptive anthropicCapabilitySupport `json:"adaptive"`
				Enabled  anthropicCapabilitySupport `json:"enabled"`
			} `json:"types"`
		} `json:"thinking"`
	} `json:"capabilities"`
}

func (m anthropicModelEntry) thinkingOptions() *schema.ThinkingOptions {
	if m.Capabilities == nil || m.Capabilities.Thinking == nil {
		return nil
	}
	thinking := m.Capabilities.Thinking
	options := &schema.ThinkingOptions{Mode: "budget"}
	if !thinking.Supported {
		return options
	}
	if thinking.Types.Adaptive.Supported {
		options.Mode = "adaptive"
		for _, level := range []string{"low", "medium", "high", "xhigh", "max"} {
			var support anthropicCapabilitySupport
			if json.Unmarshal(m.Capabilities.Effort[level], &support) == nil && support.Supported {
				options.Levels = append(options.Levels, level)
			}
		}
		// The API does not advertise whether disabled is permitted; do not guess.
	} else if thinking.Types.Enabled.Supported {
		options.Levels = []string{"off", "low", "medium", "high"}
	}
	return options
}

type anthropicModelsResponse struct {
	Data    []anthropicModelEntry `json:"data"`
	HasMore bool                  `json:"has_more"`
	LastID  string                `json:"last_id"`
}

// Models lists available models and their advertised limits and capabilities.

func (p *Anthropic) Models(ctx context.Context) ([]schema.ModelInfo, error) {
	var models []schema.ModelInfo
	after := ""
	seen := map[string]bool{}
	for {
		endpoint := p.baseURL + "/v1/models"
		if after != "" {
			endpoint += "?after_id=" + url.QueryEscape(after)
		}
		page, err := p.fetchModelsPage(ctx, endpoint)
		if err != nil {
			return nil, err
		}
		for _, model := range page.Data {
			info := schema.ModelInfo{
				ID:               model.ID,
				OwnedBy:          "anthropic",
				ContextWindow:    model.MaxInputTokens,
				MaxOutputTokens:  model.MaxTokens,
				ProviderReported: model.MaxInputTokens > 0 || model.MaxTokens > 0,
				Thinking:         model.thinkingOptions(),
			}
			models = append(models, info)
			if info.Thinking != nil {
				p.thinkingMu.Lock()
				p.modelThinking[model.ID] = info.Thinking
				p.thinkingMu.Unlock()
			}
		}
		if !page.HasMore {
			return models, nil
		}
		if page.LastID == "" || seen[page.LastID] {
			return nil, fmt.Errorf("provider %q: invalid models pagination cursor", p.name)
		}
		after = page.LastID
		seen[after] = true
	}
}

func (p *Anthropic) fetchModelsPage(ctx context.Context, endpoint string) (anthropicModelsResponse, error) {
	var parsed anthropicModelsResponse
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return parsed, fmt.Errorf("provider %q: build models request: %w", p.name, err)
	}
	p.setHeaders(req)
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return parsed, fmt.Errorf("provider %q: models request failed: %w", p.name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return parsed, HTTPError(p.name, resp)
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return parsed, fmt.Errorf("provider %q: decode models response: %w", p.name, err)
	}
	return parsed, nil
}

// anthropicStreamError renders a Messages stream "error" event as a
// StreamError, so its provider, error type and message survive. An event that
// does not decode keeps the raw data in the message.
func anthropicStreamError(providerName, data string) error {
	var ev struct {
		Error *apiError `json:"error"`
	}
	if err := json.Unmarshal([]byte(data), &ev); err != nil || ev.Error == nil || ev.Error.Message == "" {
		return &StreamError{Provider: providerName, Message: "stream error event: " + data}
	}
	return newStreamError(providerName, ev.Error)
}
