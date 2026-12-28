package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"

	"marshal/internal/llm/schema"
	"marshal/internal/llm/streaming"
)

// --- wire types (OpenAI Responses API) ---

// responsesContentPart is one text part inside a role item's content
// array: input_text for user/system items, output_text for assistant
// items. Text is deliberately not omitempty: a strictly typed Responses
// endpoint rejects a text part with no text field, and an empty-text
// message has always been sent as {"type":"input_text","text":""}.
type responsesContentPart struct {
	Type string `json:"type"` // input_text | output_text
	Text string `json:"text"`
}

// responsesImagePart is one input_image part of a user item's content.
// It is a type of its own because an image part carries no text: putting
// omitempty on the shared part's text field would drop "text" from every
// empty-text message on the wire, not just from image parts.
type responsesImagePart struct {
	Type     string `json:"type"` // input_image
	ImageURL string `json:"image_url"`
}

// responsesInputItem is one item in the top-level input array. Role
// items are typed "message" and carry a content parts array;
// function_call / function_call_output items carry their own fields.
type responsesInputItem struct {
	Type    string `json:"type"` // message | function_call | function_call_output
	Role    string `json:"role,omitempty"`
	Content []any  `json:"content,omitempty"` // responsesContentPart | responsesImagePart
	// function_call fields
	CallID    string `json:"call_id,omitempty"`
	Name      string `json:"name,omitempty"`
	Arguments string `json:"arguments,omitempty"`
	// function_call_output fields
	Output string `json:"output,omitempty"`
	// RawItem, when non-empty, is emitted verbatim instead of the struct
	// fields. It carries replayed reasoning items, whose wire shape is
	// preserved opaquely from the originating response.
	RawItem json.RawMessage `json:"-"`
}

// MarshalJSON emits RawItem verbatim when it is set, and otherwise falls
// back to the ordinary struct encoding via a local alias type (naming the
// alias avoids recursing into this method).
func (it responsesInputItem) MarshalJSON() ([]byte, error) {
	if len(it.RawItem) > 0 {
		return it.RawItem, nil
	}
	type alias responsesInputItem
	return json.Marshal(alias(it))
}

// responsesTool is FLAT — {type, name, description, parameters} — not
// the chat-completions nested {function: {…}} shape. Key wire difference
// of the Responses API.
type responsesTool struct {
	Type        string          `json:"type"` // always "function"
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

// responsesReasoning unifies the chat path's reasoning_effort and
// reasoning.summary fields into the Responses reasoning object.
type responsesReasoning struct {
	Effort  string `json:"effort,omitempty"`
	Summary string `json:"summary,omitempty"`
}

// responsesTextFormat is the Responses API's flat text.format shape: for a
// strict json_schema, name, strict and schema sit directly on format rather
// than nested under a json_schema object. The nested shape is the Chat
// Completions one, and the Responses API rejects it with HTTP 400.
type responsesTextFormat struct {
	Type   string          `json:"type"`
	Name   string          `json:"name,omitempty"`
	Strict bool            `json:"strict,omitempty"`
	Schema json.RawMessage `json:"schema,omitempty"`
}

// responsesTextFormatOf converts a chat request's ResponseFormat into the
// flat shape text.format carries. A json_object or text format sends its type
// alone.
func responsesTextFormatOf(rf *schema.ResponseFormat) *responsesTextFormat {
	if rf == nil {
		return nil
	}
	out := &responsesTextFormat{Type: rf.Type}
	if rf.Type == "json_schema" && rf.JSONSchema != nil {
		out.Name = rf.JSONSchema.Name
		out.Strict = rf.JSONSchema.Strict
		out.Schema = rf.JSONSchema.Schema
	}
	return out
}

// responsesText carries the flattened response format through as text.format;
// nil when unset.
type responsesText struct {
	Format *responsesTextFormat `json:"format,omitempty"`
}

type responsesRequestBody struct {
	Model           string               `json:"model"`
	Input           []responsesInputItem `json:"input"`
	Instructions    string               `json:"instructions,omitempty"`
	Tools           []responsesTool      `json:"tools,omitempty"`
	ToolChoice      string               `json:"tool_choice,omitempty"`
	Stream          bool                 `json:"stream"`
	Temperature     *float64             `json:"temperature,omitempty"`
	TopP            *float64             `json:"top_p,omitempty"`
	MaxOutputTokens *int                 `json:"max_output_tokens,omitempty"`
	Reasoning       *responsesReasoning  `json:"reasoning,omitempty"`
	Store           bool                 `json:"store"` // always false: stateless client
	Text            *responsesText       `json:"text,omitempty"`
	// Include lists extra response fields to return. The codex backend
	// requires ["reasoning.encrypted_content"] on every request (it 400s
	// without it); the openai_compatible path leaves it empty.
	Include        []string `json:"include,omitempty"`
	PromptCacheKey string   `json:"prompt_cache_key,omitempty"`
}

// --- usage ---

type responsesUsageDetails struct {
	CachedTokens    int `json:"cached_tokens"`
	ReasoningTokens int `json:"reasoning_tokens"`
}

type responsesUsage struct {
	InputTokens         int                    `json:"input_tokens"`
	OutputTokens        int                    `json:"output_tokens"`
	TotalTokens         int                    `json:"total_tokens"`
	InputTokensDetails  *responsesUsageDetails `json:"input_tokens_details,omitempty"`
	OutputTokensDetails *responsesUsageDetails `json:"output_tokens_details,omitempty"`
}

// responsesUsageFrom maps Responses usage to schema semantics. The Go
// table bills cached reads for every /responses family, so the cached
// and reasoning details matter for cost display.
func responsesUsageFrom(u *responsesUsage) *schema.TokenUsage {
	if u == nil {
		return nil
	}
	out := &schema.TokenUsage{
		PromptTokens:     u.InputTokens,
		CompletionTokens: u.OutputTokens,
		TotalTokens:      u.TotalTokens,
	}
	if u.InputTokensDetails != nil {
		out.CacheReadTokens = u.InputTokensDetails.CachedTokens
	}
	if u.OutputTokensDetails != nil {
		out.ReasoningTokens = u.OutputTokensDetails.ReasoningTokens
	}
	return out
}

// --- response decoding ---

// responsesOutputItem is one item in the non-streaming output array
// (and the item field of output_item stream events).
type responsesOutputItem struct {
	Type    string `json:"type"` // message | function_call | reasoning
	ID      string `json:"id,omitempty"`
	Role    string `json:"role,omitempty"`
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content,omitempty"`
	CallID    string `json:"call_id,omitempty"`
	Name      string `json:"name,omitempty"`
	Arguments string `json:"arguments,omitempty"`
	// reasoning items carry summary parts
	Summary []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"summary,omitempty"`
	// EncryptedContent carries the opaque, replayable reasoning payload.
	EncryptedContent string `json:"encrypted_content,omitempty"`
}

type responsesResponse struct {
	Output []responsesOutputItem `json:"output"`
	Status string                `json:"status,omitempty"` // completed | incomplete | failed
	// IncompleteDetails explains a status == "incomplete" response. Its
	// reason (max_output_tokens, content_filter, …) is surfaced in the
	// empty-content error so a truncated turn is diagnosable instead of
	// reading as a generic empty response.
	IncompleteDetails *struct {
		Reason string `json:"reason"`
	} `json:"incomplete_details,omitempty"`
	Usage *responsesUsage `json:"usage,omitempty"`
	Error *apiError       `json:"error,omitempty"`
}

// responsesFinishReason maps the Responses status to the OpenAI-style
// finish reasons marshal's agent loop understands: incomplete → length
// (the response was cut short, max_output_tokens being the documented
// reason), any function_call items → tool_calls, else stop.
func responsesFinishReason(resp *responsesResponse) string {
	if resp.Status == "incomplete" {
		return "length"
	}
	for _, item := range resp.Output {
		if item.Type == "function_call" {
			return "tool_calls"
		}
	}
	return "stop"
}

// reasoningItemFrom captures a completed reasoning output item for replay.
// Items without encrypted content cannot be replayed statelessly and are
// skipped.
func reasoningItemFrom(item *responsesOutputItem) (schema.ReasoningItem, bool) {
	if item == nil || item.Type != "reasoning" || item.ID == "" || item.EncryptedContent == "" {
		return schema.ReasoningItem{}, false
	}
	summary := make([]map[string]string, 0, len(item.Summary))
	for _, s := range item.Summary {
		summary = append(summary, map[string]string{"type": "summary_text", "text": s.Text})
	}
	data, err := json.Marshal(map[string]any{
		"type": "reasoning", "id": item.ID,
		"encrypted_content": item.EncryptedContent, "summary": summary,
	})
	if err != nil {
		return schema.ReasoningItem{}, false
	}
	return schema.ReasoningItem{Kind: schema.ReasoningKindOpenAI, Data: data}, true
}

// --- request building ---

// buildResponsesInput converts marshal messages into Responses input
// items. The leading run of system messages concatenates into the
// top-level instructions field (matching @ai-sdk/openai, which OpenCode
// itself uses); any mid-conversation system message (skill hints,
// steering) becomes a role item at its position — order preserved.
func buildResponsesInput(ctx context.Context, msgs []schema.ChatMessage) (instructions string, items []responsesInputItem, err error) {
	return buildResponsesInputWithSystemRole(ctx, nil, msgs, "system")
}

// buildResponsesInputWithSystemRole keeps the leading harness prompt in
// instructions and adapts subsequent system messages to the provider's role.
//
// A user message's images become input_image parts after its text part;
// every other role keeps text, because only a user item can carry an image.
// An image-only user message has no text part at all — see the user case
// below for why that part is conditional.
func buildResponsesInputWithSystemRole(ctx context.Context, src schema.ImageSource, msgs []schema.ChatMessage, systemRole string) (instructions string, items []responsesInputItem, err error) {
	var sysParts []string
	leading := true
	wire := wireMessages(msgs)
	if systemRole == codexSystemRole {
		wire = developerStateMessages(msgs)
	}
	for _, m := range wire {
		if leading && m.Role == schema.RoleSystem {
			if m.Content != "" {
				sysParts = append(sysParts, m.Content)
			}
			continue
		}
		leading = false
		switch m.Role {
		case schema.RoleSystem:
			items = append(items, responsesInputItem{
				Type:    "message",
				Role:    systemRole,
				Content: []any{responsesContentPart{Type: "input_text", Text: m.Content}},
			})
		case schema.RoleUser:
			parts := make([]any, 0, len(m.Images)+1)
			// An image-only message drops its text part: the endpoint
			// requires text on input_text, and there is none to send. A
			// message with no images keeps the part even when the text is
			// empty, so a text-only turn's wire shape does not change.
			if m.Content != "" || len(m.Images) == 0 {
				parts = append(parts, responsesContentPart{Type: "input_text", Text: m.Content})
			}
			for _, img := range m.Images {
				url, imageErr := imageDataURL(ctx, src, img)
				if imageErr != nil {
					return "", nil, imageErr
				}
				parts = append(parts, responsesImagePart{Type: "input_image", ImageURL: url})
			}
			items = append(items, responsesInputItem{
				Type:    "message",
				Role:    "user",
				Content: parts,
			})
		case schema.RoleAssistant:
			// Replayed reasoning items precede the turn's message and
			// calls, mirroring the order the provider originally emitted.
			if m.Reasoning != nil {
				for _, it := range m.Reasoning.Items {
					if it.Kind == schema.ReasoningKindOpenAI {
						items = append(items, responsesInputItem{RawItem: it.Data})
					}
				}
			}
			// The message item is emitted only when there is text: an
			// assistant turn that is purely tool calls is represented by
			// its function_call items alone.
			if m.Content != "" {
				items = append(items, responsesInputItem{
					Type:    "message",
					Role:    "assistant",
					Content: []any{responsesContentPart{Type: "output_text", Text: m.Content}},
				})
			}
			for _, call := range m.ToolCalls {
				// The Responses API requires an arguments string on
				// function_call items, so an empty or malformed recorded
				// call would otherwise drop the field (omitempty) and 400
				// on replay. Same defense as toAnthropicMessages.
				args := string(call.Args)
				if len(call.Args) == 0 || !json.Valid(call.Args) {
					args = "{}"
				}
				items = append(items, responsesInputItem{
					Type:      "function_call",
					CallID:    call.ID,
					Name:      call.Name,
					Arguments: args,
				})
			}
		case schema.RoleTool:
			items = append(items, responsesInputItem{
				Type:   "function_call_output",
				CallID: m.ToolCallID,
				Output: m.Content,
			})
		}
	}
	return strings.Join(sysParts, "\n\n"), items, nil
}

func buildResponsesRequestBody(ctx context.Context, req schema.ChatRequest, reasoningSummary bool) ([]byte, error) {
	return buildResponsesRequestBodyWithInclude(ctx, req, reasoningSummary, nil)
}

// buildResponsesRequestBodyWithInclude is buildResponsesRequestBody with an
// explicit include list. The codex backend needs
// ["reasoning.encrypted_content"] on every request; every other caller
// passes nil and gets the previous wire shape byte for byte.
func buildResponsesRequestBodyWithInclude(ctx context.Context, req schema.ChatRequest, reasoningSummary bool, include []string) ([]byte, error) {
	return buildResponsesRequestBodyWithSystemRole(ctx, req, reasoningSummary, include, "system")
}

func buildResponsesRequestBodyWithSystemRole(ctx context.Context, req schema.ChatRequest, reasoningSummary bool, include []string, systemRole string) ([]byte, error) {
	if req.Model == "" {
		return nil, errors.New("chat request: model is required")
	}
	if len(req.Messages) == 0 {
		return nil, errors.New("chat request: at least one message is required")
	}
	instructions, input, err := buildResponsesInputWithSystemRole(ctx, req.ImageSource, req.Messages, systemRole)
	if err != nil {
		return nil, err
	}

	if systemRole == codexSystemRole {
		instructions, input = codexCachedInstructions(instructions, input)
	}

	var tools []responsesTool
	for _, tool := range req.Tools {
		tools = append(tools, responsesTool{
			Type:        "function",
			Name:        tool.Name,
			Description: tool.Description,
			Parameters:  tool.Parameters,
		})
	}

	// Explicit off encodes none; default omits the override. Models that
	// cannot disable reasoning do not offer off in discovered options.
	effort := openAIThinkingEffort(req)
	var reasoning *responsesReasoning
	if effort != "" || reasoningSummary {
		reasoning = &responsesReasoning{Effort: effort}
		if reasoningSummary {
			reasoning.Summary = "auto"
		}
	}

	var text *responsesText
	if format := responsesTextFormatOf(req.ResponseFormat); format != nil {
		text = &responsesText{Format: format}
	}

	// req.Stop is intentionally dropped: the Responses API has no stop
	// parameter. previous_response_id is never sent (stateless client).
	return json.Marshal(responsesRequestBody{
		Model:           req.Model,
		Input:           input,
		Instructions:    instructions,
		Tools:           tools,
		ToolChoice:      req.ToolChoice,
		Stream:          req.Stream,
		Temperature:     req.Temperature,
		TopP:            req.TopP,
		MaxOutputTokens: req.MaxTokens,
		Reasoning:       reasoning,
		Store:           false,
		Text:            text,
		Include:         include,
		PromptCacheKey:  req.PromptCacheKey,
	})
}

// --- Chat ---

// responsesChat posts to the OpenAI Responses API (/responses) — the
// wire protocol OpenCode Go serves the grok/gpt/muse-spark families
// on. Same error contract as chat(): HTTP-level failures return
// synchronously; in-stream failures arrive as one ChatEventError
// followed by channel close. The strict-template demote/retry never
// applies here (that is llama.cpp/LM Studio behavior).
func (p *OpenAICompatible) responsesChat(ctx context.Context, req schema.ChatRequest) (<-chan schema.ChatEvent, error) {
	// Reasoning items are replayed only to the provider and model that
	// produced them, and not at all when replay is configured off or the
	// endpoint has rejected it.
	req.Messages = schema.ReasoningItemsFor(req.Messages, p.name, req.Model)
	if p.replayField == "" || p.replayRejected.Load() {
		req.Messages = schema.WithoutReasoningItems(req.Messages)
	}
	body, err := buildResponsesRequestBody(ctx, req, p.reasoningSummary)
	if err != nil {
		return nil, fmt.Errorf("provider %q: %w", p.name, err)
	}
	writeRequestCapture(p.name, body)

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+endpointResponses, bytes.NewReader(body))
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
		go streamResponsesEvents(p.name, capture.wrap(resp.Body), capture, events)
	} else {
		go readResponsesResponse(p.name, capture.wrap(resp.Body), events)
	}
	return events, nil
}

func readResponsesResponse(providerName string, body io.ReadCloser, events chan<- schema.ChatEvent) {
	defer close(events)
	defer body.Close()

	var parsed responsesResponse
	if err := json.NewDecoder(body).Decode(&parsed); err != nil {
		events <- schema.ChatEvent{Type: schema.ChatEventError, Err: fmt.Errorf("decode chat response: %w", err)}
		return
	}
	if parsed.Error != nil {
		events <- schema.ChatEvent{Type: schema.ChatEventError, Err: newStreamError(providerName, parsed.Error)}
		return
	}

	var thinking, answer strings.Builder
	var toolCalls []schema.ToolCall
	var reasoningItems []schema.ReasoningItem
	for _, item := range parsed.Output {
		switch item.Type {
		case "reasoning":
			if it, ok := reasoningItemFrom(&item); ok {
				reasoningItems = append(reasoningItems, it)
			}
			for _, s := range item.Summary {
				thinking.WriteString(s.Text)
			}
		case "message":
			for _, part := range item.Content {
				answer.WriteString(part.Text)
			}
		case "function_call":
			toolCalls = append(toolCalls, schema.ToolCall{
				ID:   item.CallID,
				Name: item.Name,
				Args: json.RawMessage(item.Arguments),
			})
		}
	}
	toolCalls, _ = repairToolCalls(toolCalls)

	if thinking.Len() > 0 {
		events <- schema.ChatEvent{Type: schema.ChatEventDelta, Kind: schema.DeltaThinking, Delta: thinking.String()}
	}
	if answer.Len() > 0 {
		events <- schema.ChatEvent{Type: schema.ChatEventDelta, Delta: answer.String()}
	}
	if thinking.Len() == 0 && answer.Len() == 0 && len(toolCalls) == 0 {
		msg := "responses endpoint returned empty content"
		if parsed.IncompleteDetails != nil && parsed.IncompleteDetails.Reason != "" {
			msg += ": " + parsed.IncompleteDetails.Reason
		}
		events <- schema.ChatEvent{Type: schema.ChatEventError, Err: errors.New(msg)}
		return
	}
	events <- schema.ChatEvent{
		Type:           schema.ChatEventDone,
		FinishReason:   responsesFinishReason(&parsed),
		Usage:          responsesUsageFrom(parsed.Usage),
		ToolCalls:      toolCalls,
		ReasoningItems: reasoningItems,
	}
}

// --- streaming ---

// responsesStreamEvent is the union of every SSE data payload the
// Responses API emits; Type discriminates. There is no [DONE] sentinel
// — the stream ends at response.completed + EOF, which the shared
// decoder already handles.
type responsesStreamEvent struct {
	Type        string               `json:"type"`
	OutputIndex int                  `json:"output_index"`
	Item        *responsesOutputItem `json:"item"`
	Delta       string               `json:"delta"`
	Message     string               `json:"message"` // top-level error event text
	Response    *responsesResponse   `json:"response"`
	Error       *apiError            `json:"error"`
}

// responsesToolBuffer accumulates one function_call item's streamed
// state, keyed by output_index.
type responsesToolBuffer struct {
	callID    string
	name      string
	arguments strings.Builder
}

// streamResponsesEvents consumes the Responses API SSE stream.
func streamResponsesEvents(providerName string, body io.ReadCloser, capture *wireCapture, events chan<- schema.ChatEvent) {
	defer close(events)
	defer body.Close()

	dec := streaming.NewDecoder(body)
	buffers := make(map[int]*responsesToolBuffer)
	var usage *schema.TokenUsage
	var finishReason string
	var incompleteReason string
	var hasContent bool
	var reasoningItems []schema.ReasoningItem
	var completion streamCompletion

	for dec.Next() {
		data := strings.TrimSpace(dec.Event().Data)
		if data == "" {
			continue
		}
		// The Responses API has no [DONE] sentinel, but a proxy in front
		// of it may append one; skip it rather than failing the decode
		// (which would end the turn with a spurious stream error).
		if data == "[DONE]" {
			continue
		}
		var ev responsesStreamEvent
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			events <- schema.ChatEvent{Type: schema.ChatEventError, Err: fmt.Errorf("decode stream event: %w", err)}
			return
		}
		switch ev.Type {
		case "response.output_text.delta":
			if ev.Delta != "" {
				hasContent = true
				events <- schema.ChatEvent{Type: schema.ChatEventDelta, Delta: ev.Delta}
			}
		case "response.refusal.delta":
			// A refusal is user-visible text: the non-streaming reader
			// concatenates every content part, so it already surfaces
			// refusals. Map the stream delta to answer text as well
			// rather than dropping it and ending on "empty content".
			if ev.Delta != "" {
				hasContent = true
				events <- schema.ChatEvent{Type: schema.ChatEventDelta, Delta: ev.Delta}
			}
		case "response.reasoning_summary_text.delta", "response.reasoning_text.delta":
			if ev.Delta != "" {
				hasContent = true
				events <- schema.ChatEvent{Type: schema.ChatEventDelta, Kind: schema.DeltaThinking, Delta: ev.Delta}
			}
		case "response.output_item.added":
			if ev.Item != nil && ev.Item.Type == "function_call" {
				buffers[ev.OutputIndex] = &responsesToolBuffer{callID: ev.Item.CallID, name: ev.Item.Name}
				hasContent = true
			}
		case "response.function_call_arguments.delta":
			if buf := buffers[ev.OutputIndex]; buf != nil {
				buf.arguments.WriteString(ev.Delta)
				events <- schema.ChatEvent{
					Type:         schema.ChatEventProgress,
					ToolName:     buf.name,
					ToolArgBytes: buf.arguments.Len(),
				}
			}
		case "response.output_item.done":
			if ev.Item != nil && ev.Item.Type == "reasoning" {
				if it, ok := reasoningItemFrom(ev.Item); ok {
					reasoningItems = append(reasoningItems, it)
				}
			}
			if ev.Item != nil && ev.Item.Type == "function_call" {
				buf := buffers[ev.OutputIndex]
				if buf == nil {
					buf = &responsesToolBuffer{}
					buffers[ev.OutputIndex] = buf
				}
				// The done item is authoritative: overwrite partial state.
				if ev.Item.CallID != "" {
					buf.callID = ev.Item.CallID
				}
				if ev.Item.Name != "" {
					buf.name = ev.Item.Name
				}
				if ev.Item.Arguments != "" {
					buf.arguments.Reset()
					buf.arguments.WriteString(ev.Item.Arguments)
				}
			}
		case "response.completed", "response.incomplete":
			// Both are explicit protocol terminal events. An incomplete
			// response is a *successful* completion carrying finish reason
			// "length" — not an interruption.
			completion.mark()
			if ev.Response != nil {
				usage = responsesUsageFrom(ev.Response.Usage)
				finishReason = responsesFinishReason(ev.Response)
				incompleteReason = ""
				if ev.Type == "response.incomplete" && ev.Response.IncompleteDetails != nil {
					incompleteReason = ev.Response.IncompleteDetails.Reason
				}
			}
			if ev.Type == "response.incomplete" {
				// The status is the authority on why it stopped: a gateway
				// that leaves Status empty or reports "completed" in the
				// body of an incomplete event must not turn a truncated
				// answer into an apparently finished one.
				finishReason = "length"
			}
		case "response.failed", "error":
			msg := ev.Message
			wire := ev.Error
			if wire == nil && ev.Response != nil {
				wire = ev.Response.Error
			}
			if msg == "" && wire != nil {
				msg = wire.Message
			}
			if msg == "" {
				msg = "stream error event: " + ev.Type
			}
			serr := &StreamError{Provider: providerName, Message: msg}
			if wire != nil {
				serr.Code, serr.Type = wire.codeString(), wire.Type
			}
			events <- schema.ChatEvent{Type: schema.ChatEventError, Err: serr}
			return
		case "response.created", "response.queued", "response.in_progress",
			"response.content_part.added", "response.content_part.done",
			"response.output_text.done",
			"response.output_text.annotation.added", "response.output_text.annotation.done",
			"response.reasoning_summary_part.added", "response.reasoning_summary_part.done",
			"response.reasoning_summary_text.done", "response.reasoning_text.done",
			"response.function_call_arguments.done":
			// Known no-op events: nothing to do, nothing to flag. Keeping
			// them out of the capture's [unrecognized-chunk] markers
			// preserves the signal for genuinely unknown events.
		default:
			// Anything a gateway adds later: never fatal, flagged in the
			// wire capture.
			capture.annotate("[unrecognized-chunk]", data)
		}
	}
	if err := dec.Err(); err != nil {
		events <- schema.ChatEvent{Type: schema.ChatEventError, Err: fmt.Errorf("read stream: %w", err)}
		return
	}

	indexes := make([]int, 0, len(buffers))
	for index := range buffers {
		indexes = append(indexes, index)
	}
	sort.Ints(indexes)
	toolCalls := make([]schema.ToolCall, 0, len(indexes))
	for _, index := range indexes {
		buf := buffers[index]
		toolCalls = append(toolCalls, schema.ToolCall{
			ID:   buf.callID,
			Name: buf.name,
			Args: json.RawMessage(buf.arguments.String()),
		})
	}
	toolCalls, _ = repairToolCalls(toolCalls)

	if !hasContent && len(toolCalls) == 0 {
		msg := "responses endpoint returned empty content (stream)"
		if incompleteReason != "" {
			msg += ": " + incompleteReason
		}
		events <- schema.ChatEvent{Type: schema.ChatEventError, Err: errors.New(msg)}
		return
	}
	// A stream that ended without response.completed / response.incomplete
	// was cut short. Report it as interrupted, with no tool calls: the
	// buffers above may hold partial function-call arguments, and repairing
	// them here would present a truncated stream as a complete one.
	if !completion.seen {
		events <- completion.interrupted("response.completed or response.incomplete", usage)
		return
	}
	// A gateway whose completed event omits the output array would leave
	// finishReason empty despite tool calls; derive it rather than emit
	// an empty finish. "stop" with calls pending is the other shape of that
	// gap: the response stopped to hand work to the caller, so the caller
	// must see tool_calls or it will discard the calls and end the turn.
	if (finishReason == "" || finishReason == "stop") && len(toolCalls) > 0 {
		finishReason = "tool_calls"
	}
	events <- schema.ChatEvent{
		Type:           schema.ChatEventDone,
		FinishReason:   finishReason,
		Usage:          usage,
		ToolCalls:      toolCalls,
		ReasoningItems: reasoningItems,
	}
}
