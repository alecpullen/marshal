package provider

import (
	"encoding/json"
	"strings"
	"testing"

	"marshal/internal/llm/schema"
)

func stateTailRequest() schema.ChatRequest {
	return schema.ChatRequest{
		Model: "test-model",
		Messages: toolLoopMessages(schema.ChatMessage{
			Role: schema.RoleUser, Content: "Current working state", Volatile: true,
		}),
	}
}

const foldedState = "<session-state>\nCurrent working state\n</session-state>"

func TestChatBodyFoldsStateIntoToolResult(t *testing.T) {
	body, err := buildChatRequestBody(t.Context(), stateTailRequest(), false, "")
	if err != nil {
		t.Fatalf("buildChatRequestBody: %v", err)
	}
	var parsed chatCompletionRequestBody
	if err := json.Unmarshal(body, &parsed); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(parsed.Messages) == 0 {
		t.Fatal("no messages on the wire")
	}
	last := parsed.Messages[len(parsed.Messages)-1]
	if last.Role != "tool" {
		t.Fatalf("last wire message role = %q, want tool: %s", last.Role, body)
	}
	if got := last.contentText(); !strings.Contains(got, foldedState) {
		t.Fatalf("last tool result does not carry the state: %q", got)
	}
	if strings.HasSuffix(last.contentText(), "Current working state") {
		t.Fatalf("the state must not end as its own user message: %q", last.contentText())
	}
	for i, m := range parsed.Messages {
		if i != len(parsed.Messages)-1 && strings.Contains(m.contentText(), "Current working state") {
			t.Fatalf("message %d carries the state: %q", i, m.contentText())
		}
	}
}

func TestResponsesBodyFoldsState(t *testing.T) {
	body, err := buildResponsesRequestBody(t.Context(), stateTailRequest(), false)
	if err != nil {
		t.Fatalf("buildResponsesRequestBody: %v", err)
	}
	var parsed responsesRequestBody
	if err := json.Unmarshal(body, &parsed); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(parsed.Input) == 0 {
		t.Fatal("no input items on the wire")
	}
	last := parsed.Input[len(parsed.Input)-1]
	if last.Type != "function_call_output" {
		t.Fatalf("last input item type = %q, want function_call_output: %s", last.Type, body)
	}
	if !strings.Contains(last.Output, foldedState) {
		t.Fatalf("last tool result does not carry the state: %q", last.Output)
	}
	// No agent-made user message follows the tool result.
	for i, it := range parsed.Input {
		if i == len(parsed.Input)-1 {
			continue
		}
		if it.Role == "user" {
			for _, c := range it.Content {
				if b, err := json.Marshal(c); err == nil && strings.Contains(string(b), "Current working state") {
					t.Fatalf("user item %d carries the state: %s", i, b)
				}
			}
		}
	}
}

func TestOllamaBodyFoldsState(t *testing.T) {
	p, err := NewOllamaNative(Options{Name: "test-ollama", BaseURL: "http://localhost:11434"})
	if err != nil {
		t.Fatalf("NewOllamaNative: %v", err)
	}
	body, err := p.buildChatRequestBody(t.Context(), stateTailRequest())
	if err != nil {
		t.Fatalf("buildChatRequestBody: %v", err)
	}
	var parsed ollamaChatRequest
	if err := json.Unmarshal(body, &parsed); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(parsed.Messages) == 0 {
		t.Fatal("no messages on the wire")
	}
	last := parsed.Messages[len(parsed.Messages)-1]
	if last.Role != "tool" {
		t.Fatalf("last wire message role = %q, want tool: %s", last.Role, body)
	}
	if !strings.Contains(last.Content, foldedState) {
		t.Fatalf("last tool result does not carry the state: %q", last.Content)
	}
	for i, m := range parsed.Messages[:len(parsed.Messages)-1] {
		if strings.Contains(m.Content, "Current working state") {
			t.Fatalf("message %d carries the state: %q", i, m.Content)
		}
	}
}

func TestStateTailSwitchRestoresMessages(t *testing.T) {
	t.Setenv(stateTailEnv, "messages")
	req := stateTailRequest()

	body, err := buildChatRequestBody(t.Context(), req, false, "")
	if err != nil {
		t.Fatalf("buildChatRequestBody: %v", err)
	}
	var chat chatCompletionRequestBody
	if err := json.Unmarshal(body, &chat); err != nil {
		t.Fatalf("unmarshal chat: %v", err)
	}
	if got := chat.Messages[len(chat.Messages)-1]; got.Role != "user" || got.contentText() != "Current working state" {
		t.Fatalf("chat layout with switch = %+v, want the uncollapsed tail", got)
	}

	respRaw, err := buildResponsesRequestBody(t.Context(), req, false)
	if err != nil {
		t.Fatalf("buildResponsesRequestBody: %v", err)
	}
	var resp responsesRequestBody
	if err := json.Unmarshal(respRaw, &resp); err != nil {
		t.Fatalf("unmarshal responses: %v", err)
	}
	if got := resp.Input[len(resp.Input)-1]; got.Type != "message" || got.Role != "user" {
		t.Fatalf("responses layout with switch = %+v, want the uncollapsed message", got)
	}

	p, err := NewOllamaNative(Options{Name: "test-ollama", BaseURL: "http://localhost:11434"})
	if err != nil {
		t.Fatalf("NewOllamaNative: %v", err)
	}
	ollamaRaw, err := p.buildChatRequestBody(t.Context(), req)
	if err != nil {
		t.Fatalf("buildChatRequestBody: %v", err)
	}
	var ollama ollamaChatRequest
	if err := json.Unmarshal(ollamaRaw, &ollama); err != nil {
		t.Fatalf("unmarshal ollama: %v", err)
	}
	if got := ollama.Messages[len(ollama.Messages)-1]; got.Role != "user" || got.Content != "Current working state" {
		t.Fatalf("ollama layout with switch = %+v, want the uncollapsed tail", got)
	}
}

// The Anthropic encoder already merges the tail into the tool result's user
// message, and it never calls wireMessages: the fold leaves it unchanged.
func TestAnthropicBodyUnchangedByFold(t *testing.T) {
	body := decodeAnthropicBody(t, schema.ChatRequest{
		Model: "claude-test",
		Messages: toolLoopMessages(schema.ChatMessage{
			Role: schema.RoleUser, Content: "Current working state", Volatile: true,
		}),
	})
	last := body.Messages[len(body.Messages)-1]
	if last.Role != "user" || len(last.Content) != 2 {
		t.Fatalf("last message = %+v, want [tool_result, state] in one user message", last)
	}
	if last.Content[0].Type != "tool_result" {
		t.Fatalf("first block = %+v, want the tool result", last.Content[0])
	}
	if !strings.Contains(last.Content[1].Text, "Current working state") {
		t.Fatalf("state block = %+v, want the working-state text", last.Content[1])
	}
}

// codexInput builds the ChatGPT endpoint's input items for req.
func codexInput(t *testing.T, req schema.ChatRequest) []responsesInputItem {
	t.Helper()
	body, err := buildResponsesRequestBodyWithSystemRole(t.Context(), req, false, nil, codexSystemRole)
	if err != nil {
		t.Fatalf("build body: %v", err)
	}
	var parsed responsesRequestBody
	if err := json.Unmarshal(body, &parsed); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return parsed.Input
}

func TestCodexBodySendsStateAsTheLastDeveloperMessage(t *testing.T) {
	items := codexInput(t, stateTailRequest())
	last := items[len(items)-1]
	raw, err := json.Marshal(last.Content)
	if err != nil {
		t.Fatal(err)
	}
	if last.Role != "developer" || !strings.Contains(string(raw), "Current working state") {
		t.Fatalf("last item is not the state as a developer message: role %q, %s", last.Role, raw)
	}
	before := items[len(items)-2]
	if before.Type != "function_call_output" || strings.Contains(before.Output, "Current working state") {
		t.Fatalf("the tool result before the state = %q %q, want it without the state", before.Type, before.Output)
	}
}

// ChatGPT saves its cache at the last tool result, so the next request must
// repeat everything up to it.
func TestCodexInputRepeatsUpToTheLastToolResult(t *testing.T) {
	first := stateTailRequest()
	next := first
	stable := first.Messages
	for len(stable) > 0 && stable[len(stable)-1].Volatile {
		stable = stable[:len(stable)-1]
	}
	next.Messages = append(append([]schema.ChatMessage{}, stable...),
		schema.ChatMessage{Role: schema.RoleAssistant, ToolCalls: []schema.ToolCall{{ID: "call_next", Name: "file.read", Args: json.RawMessage(`{}`)}}},
		schema.ChatMessage{Role: schema.RoleTool, ToolCallID: "call_next", Content: "more"},
		schema.ChatMessage{Role: schema.RoleUser, Volatile: true, Content: "Current working state: changed"},
	)
	a, b := codexInput(t, first), codexInput(t, next)
	kept, _ := json.Marshal(a[:len(a)-1])
	again, _ := json.Marshal(b[:len(a)-1])
	if string(kept) != string(again) {
		t.Fatalf("the saved prefix changed:\n%s\n%s", kept, again)
	}
}

func TestCodexBodyWithoutStateIsUnchanged(t *testing.T) {
	req := stateTailRequest()
	for len(req.Messages) > 0 && req.Messages[len(req.Messages)-1].Volatile {
		req.Messages = req.Messages[:len(req.Messages)-1]
	}
	items := codexInput(t, req)
	if last := items[len(items)-1]; last.Type != "function_call_output" {
		t.Fatalf("last item = %q, want the tool result", last.Type)
	}
}
