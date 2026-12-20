package agent

import (
	"context"
	"errors"
	"testing"

	"marshal/internal/llm/schema"
)

func TestChatOnceSendsNoTools(t *testing.T) {
	p := &synthProvider{steps: []synthStep{{text: "bounded answer"}}}
	r := &Runner{Provider: p, Model: "configured-model"}

	maxTokens := 321
	req := schema.ChatRequest{
		Messages:       []schema.ChatMessage{{Role: schema.RoleUser, Content: "evidence"}},
		MaxTokens:      &maxTokens,
		ResponseFormat: &schema.ResponseFormat{Type: "json_object"},
		Tools:          []schema.ToolDefinition{{Name: "file.read"}},
		ToolChoice:     "auto",
	}
	resp, err := r.ChatOnce(context.Background(), req)
	if err != nil {
		t.Fatalf("ChatOnce: %v", err)
	}
	if resp.Content != "bounded answer" {
		t.Fatalf("content = %q, want the provider's deltas", resp.Content)
	}
	if len(p.reqs) != 1 {
		t.Fatalf("provider calls = %d, want 1", len(p.reqs))
	}
	got := p.reqs[0]
	if len(got.Tools) != 0 {
		t.Fatalf("tools = %+v, want none", got.Tools)
	}
	if got.ToolChoice != "" {
		t.Fatalf("tool_choice = %q, want empty", got.ToolChoice)
	}
	if got.Stream {
		t.Fatal("Stream = true, want false")
	}
	if got.Model != "configured-model" {
		t.Fatalf("model = %q, want configured-model", got.Model)
	}
	if got.MaxTokens == nil || *got.MaxTokens != maxTokens {
		t.Fatalf("MaxTokens = %v, want %d", got.MaxTokens, maxTokens)
	}
	if got.ResponseFormat == nil || got.ResponseFormat.Type != "json_object" {
		t.Fatalf("ResponseFormat = %+v, want json_object", got.ResponseFormat)
	}
	if len(got.Messages) != 1 || got.Messages[0].Content != "evidence" {
		t.Fatalf("messages = %+v, want the supplied evidence", got.Messages)
	}
}

func TestChatOnceFailsOnStreamError(t *testing.T) {
	p := &synthProvider{steps: []synthStep{{err: errors.New("stream failed")}}}
	r := &Runner{Provider: p, Model: "configured-model"}
	resp, err := r.ChatOnce(context.Background(), schema.ChatRequest{
		Messages: []schema.ChatMessage{{Role: schema.RoleUser, Content: "evidence"}},
	})
	if err == nil {
		t.Fatal("ChatOnce succeeded on a stream error, want error")
	}
	if resp.Content != "" {
		t.Fatalf("content = %q, want empty on failure", resp.Content)
	}
}
