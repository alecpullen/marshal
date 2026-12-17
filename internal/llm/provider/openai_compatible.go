package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync/atomic"

	"marshal/internal/llm/schema"
	"marshal/internal/llm/streaming"
)

type Options struct {
	ModelThinking  map[string]*schema.ThinkingOptions
	ThinkingLookup func(string) *schema.ThinkingOptions
	Name           string
	BaseURL        string
	APIKey         string // already resolved — see factory.go (Task 5)
	HTTPClient     *http.Client
	// Capabilities overrides the default capability set. Leave nil to use
	// defaultCapabilities().
	Capabilities *schema.ProviderCapabilities
	// KeepAlive is honored only by the native Ollama backend: how long the
	// model stays loaded after each request. Passed verbatim to the wire.
	KeepAlive string
	// ThinkingBudget is honored only by the native Anthropic backend: token
	// budget for extended thinking. 0 disables thinking.
	ThinkingBudget int
	// ThinkingBudgetMargin is honored only by the native Anthropic
	// backend: headroom tokens added to the thinking budget when
	// maxTokens <= budget. 0 = auto (max(2048, maxTokens/4)). Any negative
	// value (including -1) means disabled. Positive values are used directly.
	ThinkingBudgetMargin int
	// ReasoningSummary requests reasoning summaries on the wire
	// (reasoning.summary). Off by default.
	ReasoningSummary bool
	// ReasoningField chooses how prior reasoning is replayed (see
	// ReasoningField* constants). "" behaves as auto.
	ReasoningField string
	// SessionID is the stable per-conversation identifier sent as
	// x-opencode-session on OpenCode Zen endpoints, which require it for
	// efficient routing and prompt caching. Empty means no session
	// identity; only opencode-detected providers send the header.
	SessionID string
	// Budget, when set, caps how many inference requests may be in flight at
	// once for this provider profile, across every process that shares the
	// budget's slot directory (factory provider pools design, task 2). The
	// transport gate takes a slot before each network attempt and returns it
	// exactly once, when the response body closes or reaches EOF, or when the
	// attempt fails.
	Budget *RequestBudget
	// Headers are optional static request headers sent to this provider's
	// base URL origin only (e.g. X-Wait-For-Slot). A header the adapter
	// or net/http already set is not overridden, and a cross-origin
	// redirect does not carry them.
	Headers map[string]string
}

// staticHeadersTransport adds a provider's static request headers to every
// request whose origin is the provider's base URL. A redirect to another origin
// is not the intended endpoint, so the headers are not added there; a
// same-origin redirect still gets them. A header the adapter or net/http
// already set is left alone, so a configured header never overrides
// authentication or framing.
type staticHeadersTransport struct {
	base    http.RoundTripper
	origin  string
	headers map[string]string
}

// staticHeadersOrigin is the lower-cased scheme://host origin of a base URL,
// or "" when it has none.
func staticHeadersOrigin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host)
}

// withStaticHeaders wraps client so its headers reach only the provider's
// origin. A nil client, no headers or a base URL without an origin returns
// client unchanged.
func withStaticHeaders(client *http.Client, baseURL string, headers map[string]string) *http.Client {
	if client == nil || len(headers) == 0 {
		return client
	}
	origin := staticHeadersOrigin(baseURL)
	if origin == "" {
		return client
	}
	base := client.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	clone := *client
	clone.Transport = &staticHeadersTransport{base: base, origin: origin, headers: headers}
	return &clone
}

func (t *staticHeadersTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL != nil && staticHeadersOrigin(req.URL.String()) == t.origin {
		req = req.Clone(req.Context())
		for name, value := range t.headers {
			if req.Header.Get(name) == "" {
				req.Header.Set(name, value)
			}
		}
	}
	return t.base.RoundTrip(req)
}

type OpenAICompatible struct {
	thinkingLookup   func(string) *schema.ThinkingOptions
	name             string
	baseURL          string
	apiKey           string
	httpClient       *http.Client
	capabilities     schema.ProviderCapabilities
	reasoningSummary bool
	replayField      string
	replayRejected   atomic.Bool
	sessionID        string
	headers          map[string]string
}

func NewOpenAICompatible(opts Options) (*OpenAICompatible, error) {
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
	caps := DefaultCapabilities()
	if opts.Capabilities != nil {
		caps = *opts.Capabilities
	}
	return &OpenAICompatible{
		name:             opts.Name,
		baseURL:          strings.TrimRight(opts.BaseURL, "/"),
		apiKey:           opts.APIKey,
		httpClient:       client,
		capabilities:     caps,
		reasoningSummary: opts.ReasoningSummary,
		replayField:      resolveReplayField(opts.ReasoningField),
		thinkingLookup:   opts.ThinkingLookup,
		sessionID:        opts.SessionID,
		headers:          cloneVendorHeaders(opts.Headers),
	}, nil
}

// cloneVendorHeaders copies a provider profile's vendor headers, so a caller
// cannot change them after the provider is built.
func cloneVendorHeaders(headers map[string]string) map[string]string {
	if len(headers) == 0 {
		return nil
	}
	out := make(map[string]string, len(headers))
	for name, value := range headers {
		out[name] = value
	}
	return out
}

// applyVendorHeaders sets a provider profile's operator-configured headers on a
// request: vendor behavior such as OpenScale's "X-Wait-For-Slot: false"
// (factory provider pools design). Applied after the adapter's own headers so
// an operator can override a vendor default. Sorted, so the wire order of a
// request is deterministic.
func applyVendorHeaders(req *http.Request, headers map[string]string) {
	if len(headers) == 0 {
		return
	}
	names := make([]string, 0, len(headers))
	for name := range headers {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		req.Header.Set(name, headers[name])
	}
}

// DefaultCapabilities returns the baseline capability set for an
// OpenAI-compatible provider. Callers may override individual fields before
// passing the struct to NewOpenAICompatible via Options.Capabilities.
func DefaultCapabilities() schema.ProviderCapabilities {
	return schema.ProviderCapabilities{
		ToolCalling:      false,
		JSONMode:         true,
		StructuredOutput: true,
		Reasoning:        true,
	}
}

func (p *OpenAICompatible) Name() string { return p.name }

func (p *OpenAICompatible) Capabilities(ctx context.Context) schema.ProviderCapabilities {
	return p.capabilities
}

// UserAgent is the User-Agent marshal's provider client identifies itself
// with on OpenCode Zen endpoints, which ask clients to use their own name
// and version rather than a generic HTTP-library default. cmd/marshal always
// stamps this build's version at startup; only a build carrying no VCS stamp
// keeps the marshal/dev default below.
var UserAgent = "marshal/dev"

// isOpencode reports whether this provider talks to OpenCode Zen, which
// requires the x-opencode-session routing header on chat requests.
// Detection is by provider name (the built-in template ID, even when its
// base URL points elsewhere) or by base-URL host (the connect flow lets
// users rename the provider) — either signal is sufficient.
func (p *OpenAICompatible) isOpencode() bool {
	if p.name == "opencode-go" {
		return true
	}
	u, err := url.Parse(p.baseURL)
	if err != nil {
		return false
	}
	host := u.Hostname()
	return host == "opencode.ai" || strings.HasSuffix(host, ".opencode.ai")
}

// SessionID returns the configured per-conversation session identifier
// (empty when unset). Exposed for wiring tests.
func (p *OpenAICompatible) SessionID() string { return p.sessionID }

func (p *OpenAICompatible) setHeaders(req *http.Request) {
	if p.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+p.apiKey)
	}
	if p.isOpencode() {
		if p.sessionID != "" {
			req.Header.Set("x-opencode-session", p.sessionID)
		}
		req.Header.Set("User-Agent", UserAgent)
	}
}

// Models lists available models via GET {base_url}/models.
func (p *OpenAICompatible) Models(ctx context.Context) ([]schema.ModelInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.baseURL+"/models", nil)
	if err != nil {
		return nil, fmt.Errorf("provider %q: build models request: %w", p.name, err)
	}
	p.setHeaders(req)

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("provider %q: models request failed: %w", p.name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, HTTPError(p.name, resp)
	}

	var parsed modelsResponseBody
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("provider %q: decode models response: %w", p.name, err)
	}
	models := make([]schema.ModelInfo, 0, len(parsed.Data))
	for _, m := range parsed.Data {
		models = append(models, schema.ModelInfo{ID: m.ID, OwnedBy: m.OwnedBy, Thinking: m.Thinking})
	}
	if p.capabilities.ToolCalling {
		// /models reports no per-model tool support. The provider-level
		// capability is the only source available, and passing it through
		// keeps a new preset from saving tool_calling = "" (which the
		// runner reads as "fall back to provider caps" and then decodes
		// with the JSON envelope instead of native tools).
		yes := true
		for i := range models {
			models[i].ToolCalling = &yes
		}
	}
	if isOllamaEndpoint(p.baseURL) {
		enrichThinkingOptions(ctx, models, p.ollamaThinkingOptions)
	}
	return models, nil
}

// Chat sends a chat completion request. req.Stream controls the wire format:
// callers explicitly opt into SSE streaming; Chat mechanically supports both
// and normalizes the result into the same <-chan schema.ChatEvent shape
// either way.
//
// HTTP-level failures (connection errors, non-2xx status) are returned
// synchronously as the second return value. Once the channel is handed
// back, all further failures (malformed SSE payload, an embedded
// {"error":...} object, a dropped connection, or context cancellation) are
// delivered as a single ChatEventError event, after which the channel is
// closed.
//
// One transparent retry exists: when the server rejects the request because
// its chat template demands the system message first (stock qwen3 templates
// on llama.cpp / LM Studio), the request is retried once with trailing
// system messages demoted to user messages. marshal's wire legitimately
// carries mid-turn system messages (skill hints, correction nudges), and
// demotion is the only way strict templates can serve them at all. The
// rejection can arrive two ways: a synchronous HTTP 500, or — LM Studio's
// habit — an embedded error event inside an HTTP-200 stream, which is why
// the first stream event is peeked at before the channel is handed back.
func (p *OpenAICompatible) Chat(ctx context.Context, req schema.ChatRequest) (<-chan schema.ChatEvent, error) {
	if p.sendsPromptCacheKey() {
		req.PromptCacheKey = promptCacheKey(p.sessionID)
	}
	if req.ThinkingOptions == nil && p.thinkingLookup != nil {
		req.ThinkingOptions = p.thinkingLookup(req.Model)
	}
	// OpenCode Go routes model families across three wire protocols; the
	// chat-completions path below remains the default for every other
	// provider and model. The strict-template demote/retry never applies
	// to the gateway paths (that is llama.cpp/LM Studio behavior), so they
	// return directly without the first-event peek.
	if p.isOpencodeGo() {
		switch opencodeEndpointFor(req.Model) {
		case endpointResponses:
			return p.responsesChat(ctx, req)
		case endpointMessages:
			return p.messagesChat(ctx, req)
		}
	}

	events, err := p.chat(ctx, req)
	if err != nil {
		if isStrictSystemPositionError(err) && hasTrailingSystemMessage(req.Messages) {
			req.Messages = demoteTrailingSystemMessages(req.Messages)
			return p.chat(ctx, req)
		}
		return nil, err
	}

	// Peek at the first event so an embedded strict-template rejection can
	// still trigger the demote-and-retry path.
	var first schema.ChatEvent
	var ok bool
	select {
	case first, ok = <-events:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if !ok {
		closed := make(chan schema.ChatEvent)
		close(closed)
		return closed, nil
	}
	if first.Type == schema.ChatEventError && first.Err != nil &&
		isStrictSystemPositionError(first.Err) && hasTrailingSystemMessage(req.Messages) {
		req.Messages = demoteTrailingSystemMessages(req.Messages)
		return p.chat(ctx, req)
	}

	out := make(chan schema.ChatEvent, 1)
	out <- first
	go func() {
		defer close(out)
		for ev := range events {
			out <- ev
		}
	}()
	return out, nil
}

// strictSystemPositionSubstr matches the Jinja template error llama.cpp and
// LM Studio return when a chat template requires the system message first.
const strictSystemPositionSubstr = "System message must be at the beginning"

// isStrictSystemPositionError reports whether err carries the
// strict-template rejection — either as a synchronous HTTP error
// (*ProviderError) or as an embedded stream error (plain error text).
func isStrictSystemPositionError(err error) bool {
	var perr *ProviderError
	if errors.As(err, &perr) {
		return strings.Contains(perr.Body, strictSystemPositionSubstr)
	}
	return strings.Contains(err.Error(), strictSystemPositionSubstr)
}

// hasTrailingSystemMessage reports whether any message after the first is a
// system message — the only situation where demotion changes the wire.
func hasTrailingSystemMessage(msgs []schema.ChatMessage) bool {
	for i, m := range msgs {
		if i > 0 && m.Role == schema.RoleSystem {
			return true
		}
	}
	return false
}

// demoteTrailingSystemMessages rewrites every system message after the
// first to a user message, preserving order and content.
func demoteTrailingSystemMessages(msgs []schema.ChatMessage) []schema.ChatMessage {
	out := make([]schema.ChatMessage, len(msgs))
	copy(out, msgs)
	for i := 1; i < len(out); i++ {
		if out[i].Role == schema.RoleSystem {
			out[i].Role = schema.RoleUser
		}
	}
	return out
}

func (p *OpenAICompatible) chat(ctx context.Context, req schema.ChatRequest) (<-chan schema.ChatEvent, error) {
	field := p.replayField
	if p.replayRejected.Load() {
		field = ""
	}
	body, err := buildChatRequestBody(ctx, req, p.reasoningSummary, field)
	if err != nil {
		return nil, fmt.Errorf("provider %q: %w", p.name, err)
	}
	writeRequestCapture(p.name, body)

	sentReplay := false
	if field != "" {
		for _, m := range req.Messages {
			if m.Role == schema.RoleAssistant && m.Reasoning != nil && m.Reasoning.Text != "" {
				sentReplay = true
				break
			}
		}
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("provider %q: build chat request: %w", p.name, err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	p.setHeaders(httpReq)

	resp, err := p.httpClient.Do(httpReq)
	if err != nil {
		return nil, &RequestError{Provider: p.name, Op: "chat request failed", Err: err}
	}
	if resp.StatusCode == http.StatusBadRequest && sentReplay {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		if replayFieldRejected(errBody, field) {
			if p.replayRejected.CompareAndSwap(false, true) {
				slog.Default().Warn("provider rejected reasoning replay; disabling it for this session",
					"provider", p.name, "field", field)
			}
			return p.chat(ctx, req)
		}
		resp.Body = io.NopCloser(bytes.NewReader(errBody))
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		return nil, HTTPError(p.name, resp)
	}

	events := make(chan schema.ChatEvent)
	capture := newWireCapture(p.name)
	if req.Stream {
		go streamChatEvents(ctx, capture.wrap(resp.Body), capture, events)
	} else {
		go readChatResponse(ctx, capture.wrap(resp.Body), events)
	}
	return events, nil
}

func buildChatRequestBody(ctx context.Context, req schema.ChatRequest, reasoningSummary bool, replayField string) ([]byte, error) {
	if req.Model == "" {
		return nil, errors.New("chat request: model is required")
	}
	if len(req.Messages) == 0 {
		return nil, errors.New("chat request: at least one message is required")
	}
	messages := make([]chatMessageBody, 0, len(req.Messages))
	for _, m := range req.Messages {
		messages = append(messages, chatMessageToBody(m, replayField))
		if len(m.Images) == 0 {
			continue
		}
		switch m.Role {
		case schema.RoleUser:
			// A user message with images becomes one parts array: its text
			// first, the images after.
			parts, err := openAIImageParts(ctx, req.ImageSource, m.Images)
			if err != nil {
				return nil, err
			}
			parts = append([]openAIContentPart{{Type: "text", Text: m.Content}}, parts...)
			messages[len(messages)-1].Content = partsContent(parts)
		case schema.RoleTool:
			// A tool message's images always ride a synthetic user message
			// immediately after it, because role:"tool" content is text-only.
			imageMessage, err := openAIToolImagesMessage(ctx, req.ImageSource, m.Images)
			if err != nil {
				return nil, err
			}
			messages = append(messages, imageMessage)
		}
	}
	tools := make([]toolDefinitionBody, 0, len(req.Tools))
	for _, tool := range req.Tools {
		tools = append(tools, toolDefinitionBody{
			Type: "function",
			Function: toolFunctionBody{
				Name:        tool.Name,
				Description: tool.Description,
				Parameters:  tool.Parameters,
			},
		})
	}
	var streamOpts *streamOptions
	if req.Stream {
		streamOpts = &streamOptions{IncludeUsage: true}
	}
	// Explicit off encodes none; default omits the override. Models that
	// cannot disable reasoning do not offer off in discovered options.
	reasoningEffort := openAIThinkingEffort(req)
	// reasoning.summary: opt-in per provider config. The OpenAI Responses
	// API documents summary:"auto"; chat-completions-compatible gateways
	// that do not know the field ignore it, and the wire capture
	// (MARSHAL_WIRE_CAPTURE) is how we confirm what a given endpoint
	// actually accepts.
	var reasoning *reasoningBody
	if reasoningSummary {
		reasoning = &reasoningBody{Summary: "auto"}
	}
	return json.Marshal(chatCompletionRequestBody{
		Model:           req.Model,
		Messages:        messages,
		Stream:          req.Stream,
		Temperature:     req.Temperature,
		TopP:            req.TopP,
		MaxTokens:       req.MaxTokens,
		Stop:            req.Stop,
		ResponseFormat:  req.ResponseFormat,
		Tools:           tools,
		ToolChoice:      req.ToolChoice,
		StreamOptions:   streamOpts,
		ReasoningEffort: reasoningEffort,
		Reasoning:       reasoning,
		PromptCacheKey:  req.PromptCacheKey,
	})
}

// openAIImageParts appends the images of one message as content parts,
// resolved through the request's ImageSource. Text parts come first; the
// image parts follow in ref order.
func openAIImageParts(ctx context.Context, src schema.ImageSource, refs []schema.ImageRef) ([]openAIContentPart, error) {
	parts := make([]openAIContentPart, 0, len(refs))
	for _, ref := range refs {
		url, err := imageDataURL(ctx, src, ref)
		if err != nil {
			return nil, err
		}
		parts = append(parts, openAIContentPart{Type: "image_url", ImageURL: &openAIImageURL{URL: url}})
	}
	return parts, nil
}

// openAIToolImagesMessage builds the synthetic user message that carries a
// tool message's images: OpenAI's role:"tool" content is text-only, so the
// images ride a parts message immediately after it. One text part names them
// so the model knows what the blocks are, and the image parts follow.
func openAIToolImagesMessage(ctx context.Context, src schema.ImageSource, refs []schema.ImageRef) (chatMessageBody, error) {
	labels := make([]string, 0, len(refs))
	for _, ref := range refs {
		label := ref.Label
		if label == "" {
			label = ref.MIME
		}
		labels = append(labels, label)
	}
	images, err := openAIImageParts(ctx, src, refs)
	if err != nil {
		return chatMessageBody{}, err
	}
	parts := append([]openAIContentPart{{Type: "text", Text: strings.Join(labels, "\n")}}, images...)
	return chatMessageBody{Role: string(schema.RoleUser), Content: partsContent(parts)}, nil
}

func chatMessageToBody(m schema.ChatMessage, replayField string) chatMessageBody {
	body := chatMessageBody{
		Role:       string(m.Role),
		Content:    textContent(m.Content),
		ToolCallID: m.ToolCallID,
	}
	if replayField != "" && m.Role == schema.RoleAssistant && m.Reasoning != nil && m.Reasoning.Text != "" {
		switch replayField {
		case ReasoningFieldReasoning:
			body.Reasoning = m.Reasoning.Text
		default:
			body.ReasoningContent = m.Reasoning.Text
		}
	}
	if len(m.ToolCalls) > 0 {
		body.ToolCalls = make([]toolCallBody, 0, len(m.ToolCalls))
		for _, call := range m.ToolCalls {
			body.ToolCalls = append(body.ToolCalls, toolCallBody{
				ID:   call.ID,
				Type: "function",
				Function: toolFunctionBody{
					Name:      call.Name,
					Arguments: string(call.Args),
				},
			})
		}
	}
	return body
}

type streamingToolCallBuffer struct {
	id       string
	name     string
	argument strings.Builder
}

func (b *streamingToolCallBuffer) append(call toolCallBody) {
	if call.ID != "" {
		b.id = call.ID
	}
	if call.Function.Name != "" {
		b.name = call.Function.Name
	}
	if call.Function.Arguments != "" {
		b.argument.WriteString(call.Function.Arguments)
	}
}

func toolCallsFromWire(calls []toolCallBody) []schema.ToolCall {
	if len(calls) == 0 {
		return nil
	}
	out := make([]schema.ToolCall, 0, len(calls))
	for _, call := range calls {
		out = append(out, schema.ToolCall{
			ID:   call.ID,
			Name: call.Function.Name,
			Args: json.RawMessage(call.Function.Arguments),
		})
	}
	out, _ = repairToolCalls(out)
	return out
}

func toolCallsFromStreamBuffers(buffers map[int]*streamingToolCallBuffer) []schema.ToolCall {
	if len(buffers) == 0 {
		return nil
	}
	indexes := make([]int, 0, len(buffers))
	for index := range buffers {
		indexes = append(indexes, index)
	}
	sort.Ints(indexes)
	out := make([]schema.ToolCall, 0, len(indexes))
	for _, index := range indexes {
		buf := buffers[index]
		out = append(out, schema.ToolCall{
			ID:   buf.id,
			Name: buf.name,
			Args: json.RawMessage(buf.argument.String()),
		})
	}
	out, _ = repairToolCalls(out)
	return out
}

// tokenUsageFrom maps the wire usage body to the schema type.
func tokenUsageFrom(u *usageBody) *schema.TokenUsage {
	if u == nil {
		return nil
	}
	out := &schema.TokenUsage{
		PromptTokens:     u.PromptTokens,
		CompletionTokens: u.CompletionTokens,
		TotalTokens:      u.TotalTokens,
	}
	// OpenAI detail objects.
	if u.PromptTokensDetails != nil {
		out.CacheReadTokens = u.PromptTokensDetails.CachedTokens
	}
	if u.CompletionTokensDetails != nil {
		out.ReasoningTokens = u.CompletionTokensDetails.ReasoningTokens
	}
	// DeepSeek top-level cache fields override only when the OpenAI
	// detail objects didn't populate them (DeepSeek doesn't use _details).
	if out.CacheReadTokens == 0 && u.PromptCacheHitTokens != nil {
		out.CacheReadTokens = *u.PromptCacheHitTokens
	}
	// Moonshot (Kimi) flat field, used only when neither of the above reported.
	if out.CacheReadTokens == 0 && u.CachedTokens != nil {
		out.CacheReadTokens = *u.CachedTokens
	}
	if u.PromptCacheMissTokens != nil {
		out.CacheWriteTokens = *u.PromptCacheMissTokens
	}
	return out
}

// sendEvent hands ev to the consumer, abandoning the send when ctx is done.
// Every producer goroutine that owns an events channel sends through it: the
// consumer of a first-event peek can cancel while the producer is blocked on
// a send, and without the select the producer — and with it resp.Body —
// leaked for the life of the process.
func sendEvent(ctx context.Context, events chan<- schema.ChatEvent, ev schema.ChatEvent) bool {
	select {
	case events <- ev:
		return true
	case <-ctx.Done():
		return false
	}
}

// nextToolCallIndex returns a tool-call buffer slot no wire index has used.
func nextToolCallIndex(buffers map[int]*streamingToolCallBuffer) int {
	next := 0
	for index := range buffers {
		if index >= next {
			next = index + 1
		}
	}
	return next
}

func streamChatEvents(ctx context.Context, body io.ReadCloser, capture *wireCapture, events chan<- schema.ChatEvent) {
	defer close(events)
	defer body.Close()

	dec := streaming.NewDecoder(body)
	var finishReason string
	var usage *schema.TokenUsage
	var completion streamCompletion
	toolBuffers := make(map[int]*streamingToolCallBuffer)
	// wireIndex maps the index a chunk names to the buffer slot currently
	// collecting that call. They differ once a provider reuses one wire
	// index for a second parallel call.
	wireIndex := make(map[int]int)
	var thinkParser inlineThinkParser

	for dec.Next() {
		data := strings.TrimSpace(dec.Event().Data)
		if data == "" {
			continue
		}
		if data == "[DONE]" {
			// The OpenAI-compatible protocol's terminal sentinel.
			completion.mark()
			break
		}

		var chunk chatCompletionChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			sendEvent(ctx, events, schema.ChatEvent{Type: schema.ChatEventError, Err: fmt.Errorf("decode stream chunk: %w", err)})
			return
		}
		if chunk.Error != nil {
			sendEvent(ctx, events, schema.ChatEvent{Type: schema.ChatEventError, Err: errors.New(chunk.Error.Message)})
			return
		}
		recognized := false
		if chunk.Usage != nil {
			usage = tokenUsageFrom(chunk.Usage)
			recognized = true
		}
		if len(chunk.Choices) == 0 {
			if !recognized {
				capture.annotate("[unrecognized-chunk]", data)
			}
			continue
		}
		choice := chunk.Choices[0]
		// Reasoning arrives in one of several shapes: reasoning_content
		// (DeepSeek/vLLM), a plain reasoning string, or structured
		// reasoning_details entries (OpenRouter). Endpoints emit one shape
		// at a time in practice; concatenation is harmless and keeps the
		// code branchless. reasoning_details entries with empty Text (e.g.
		// encrypted summaries) contribute nothing.
		reasoning := choice.Delta.ReasoningContent + choice.Delta.Reasoning
		for _, d := range choice.Delta.ReasoningDetails {
			reasoning += d.Text
		}
		if reasoning != "" {
			recognized = true
			if !sendEvent(ctx, events, schema.ChatEvent{Type: schema.ChatEventDelta, Kind: schema.DeltaThinking, Delta: reasoning}) {
				return
			}
		}
		if choice.Delta.Content != "" {
			recognized = true
			content, thinking := thinkParser.feed(choice.Delta.Content)
			if thinking != "" {
				if !sendEvent(ctx, events, schema.ChatEvent{Type: schema.ChatEventDelta, Kind: schema.DeltaThinking, Delta: thinking}) {
					return
				}
			}
			if content != "" {
				if !sendEvent(ctx, events, schema.ChatEvent{Type: schema.ChatEventDelta, Delta: content}) {
					return
				}
			}
		}
		if len(choice.Delta.ToolCalls) > 0 {
			recognized = true
		}
		for _, call := range choice.Delta.ToolCalls {
			slot, ok := wireIndex[call.Index]
			if !ok {
				slot = call.Index
			}
			buf := toolBuffers[slot]
			if buf == nil {
				buf = &streamingToolCallBuffer{}
				toolBuffers[slot] = buf
			} else if call.ID != "" && buf.id != "" && call.ID != buf.id {
				// Some servers (and some proxies in front of them) reuse a
				// single index for calls that are parallel and distinct.
				// Appending to the buffer already holding another call's id
				// would splice two argument streams into one corrupt call,
				// so the second call gets a slot of its own and later
				// fragments for this wire index land there too.
				slot = nextToolCallIndex(toolBuffers)
				buf = &streamingToolCallBuffer{}
				toolBuffers[slot] = buf
			}
			wireIndex[call.Index] = slot
			buf.append(call)
		}
		if choice.FinishReason != "" {
			recognized = true
			finishReason = choice.FinishReason
			// A non-empty finish_reason is this protocol's other terminal
			// marker: some servers close the stream right after it.
			completion.mark()
		}
		if !recognized {
			capture.annotate("[unrecognized-chunk]", data)
		}
	}
	if err := dec.Err(); err != nil {
		sendEvent(ctx, events, schema.ChatEvent{Type: schema.ChatEventError, Err: fmt.Errorf("read stream: %w", err)})
		return
	}

	// Flush any trailing bytes from the inline think parser.
	if content, thinking := thinkParser.flush(); content != "" || thinking != "" {
		if thinking != "" {
			if !sendEvent(ctx, events, schema.ChatEvent{Type: schema.ChatEventDelta, Kind: schema.DeltaThinking, Delta: thinking}) {
				return
			}
		}
		if content != "" {
			if !sendEvent(ctx, events, schema.ChatEvent{Type: schema.ChatEventDelta, Delta: content}) {
				return
			}
		}
	}

	// A stream that ended without [DONE] or a finish_reason was cut short.
	// Report it as interrupted, with no tool calls: the buffers above may hold
	// a partially accumulated call, and repairing it here would present a
	// truncated stream as a complete one.
	if !completion.seen {
		sendEvent(ctx, events, completion.interrupted("[DONE] or finish_reason", usage))
		return
	}

	sendEvent(ctx, events, schema.ChatEvent{
		Type:         schema.ChatEventDone,
		FinishReason: finishReason,
		Usage:        usage,
		ToolCalls:    toolCallsFromStreamBuffers(toolBuffers),
	})
}

func readChatResponse(ctx context.Context, body io.ReadCloser, events chan<- schema.ChatEvent) {
	defer close(events)
	defer body.Close()

	var parsed chatCompletionResponse
	if err := json.NewDecoder(body).Decode(&parsed); err != nil {
		sendEvent(ctx, events, schema.ChatEvent{Type: schema.ChatEventError, Err: fmt.Errorf("decode chat response: %w", err)})
		return
	}
	if parsed.Error != nil {
		sendEvent(ctx, events, schema.ChatEvent{Type: schema.ChatEventError, Err: errors.New(parsed.Error.Message)})
		return
	}
	if len(parsed.Choices) == 0 {
		sendEvent(ctx, events, schema.ChatEvent{Type: schema.ChatEventError, Err: errors.New("chat response contained no choices")})
		return
	}
	choice := parsed.Choices[0]
	// Reasoning arrives in one of several shapes: reasoning_content
	// (DeepSeek/vLLM), a plain reasoning string, or structured
	// reasoning_details entries (OpenRouter). Endpoints emit one shape
	// at a time in practice; concatenation is harmless and keeps the
	// code branchless. reasoning_details entries with empty Text (e.g.
	// encrypted summaries) contribute nothing.
	reasoning := choice.Message.ReasoningContent + choice.Message.Reasoning
	for _, d := range choice.Message.ReasoningDetails {
		reasoning += d.Text
	}
	if reasoning != "" {
		if !sendEvent(ctx, events, schema.ChatEvent{Type: schema.ChatEventDelta, Kind: schema.DeltaThinking, Delta: reasoning}) {
			return
		}
	}
	// A non-streaming answer carries its inline  thinking blocks in the same
	// text a streaming one spreads over deltas, so it goes through the same
	// parser: the answer and its reasoning must be split identically on both
	// paths.
	if text := choice.Message.contentText(); text != "" {
		var thinkParser inlineThinkParser
		content, thinking := thinkParser.feed(text)
		if tailContent, tailThinking := thinkParser.flush(); tailContent != "" || tailThinking != "" {
			content += tailContent
			thinking += tailThinking
		}
		if thinking != "" {
			if !sendEvent(ctx, events, schema.ChatEvent{Type: schema.ChatEventDelta, Kind: schema.DeltaThinking, Delta: thinking}) {
				return
			}
		}
		if content != "" {
			if !sendEvent(ctx, events, schema.ChatEvent{Type: schema.ChatEventDelta, Delta: content}) {
				return
			}
		}
	}
	var usage *schema.TokenUsage
	if parsed.Usage != nil {
		usage = tokenUsageFrom(parsed.Usage)
	}
	sendEvent(ctx, events, schema.ChatEvent{
		Type:         schema.ChatEventDone,
		FinishReason: choice.FinishReason,
		Usage:        usage,
		ToolCalls:    toolCallsFromWire(choice.Message.ToolCalls),
	})
}
