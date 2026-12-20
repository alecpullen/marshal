package reflection

import (
	"strings"
	"testing"

	"marshal/internal/llm/schema"
)

func TestBuildRequestIsToolFreeAndBounded(t *testing.T) {
	ev := Evidence{
		Generation: "gen-1",
		FirstTurn:  "12",
		LastTurn:   "16",
		Turns: []TurnRef{
			{Ref: "12", User: "verify in isolation", Answer: "will do"},
			{Ref: "16", User: "run the package test", Answer: "passed"},
		},
	}
	req := BuildRequest("test-model", ev, false)
	if req.Model != "test-model" {
		t.Fatalf("model = %q, want test-model", req.Model)
	}
	if len(req.Messages) != 2 {
		t.Fatalf("messages = %d, want 2 (instruction + evidence)", len(req.Messages))
	}
	if req.Messages[0].Role != schema.RoleSystem || req.Messages[0].Content != Instruction {
		t.Fatalf("system message = %+v, want the fixed instruction", req.Messages[0])
	}
	if req.Messages[1].Role != schema.RoleUser {
		t.Fatalf("evidence role = %q, want user", req.Messages[1].Role)
	}
	for _, want := range []string{`"Ref":"12"`, `"Ref":"16"`, "verify in isolation", "passed"} {
		if !strings.Contains(req.Messages[1].Content, want) {
			t.Fatalf("evidence message missing %q: %s", want, req.Messages[1].Content)
		}
	}
	if len(req.Tools) != 0 || req.ToolChoice != "" {
		t.Fatalf("tools = %+v tool_choice = %q, want none", req.Tools, req.ToolChoice)
	}
	if req.Stream {
		t.Fatal("Stream = true, want false")
	}
	if req.MaxTokens == nil || *req.MaxTokens != MaxOutputTokens {
		t.Fatalf("MaxTokens = %v, want %d", req.MaxTokens, MaxOutputTokens)
	}
}

func TestBuildRequestAddsPreferenceGuidanceWhenEnabled(t *testing.T) {
	ev := Evidence{Generation: "gen-1", FirstTurn: "1", LastTurn: "1", Turns: []TurnRef{{Ref: "1", User: "u", Answer: "a"}}}
	off := BuildRequest("m", ev, false)
	on := BuildRequest("m", ev, true)
	if strings.Contains(off.Messages[0].Content, "possible_preferences") {
		t.Fatalf("disabled request mentions possible_preferences: %q", off.Messages[0].Content)
	}
	if !strings.Contains(on.Messages[0].Content, "possible_preferences") {
		t.Fatalf("enabled request omits possible_preferences guidance: %q", on.Messages[0].Content)
	}
	if len(on.Tools) != 0 || on.ToolChoice != "" {
		t.Fatalf("enabled request must remain tool-free: tools=%+v tool_choice=%q", on.Tools, on.ToolChoice)
	}
	if on.MaxTokens == nil || *on.MaxTokens != MaxOutputTokens {
		t.Fatalf("MaxTokens = %v, want %d", on.MaxTokens, MaxOutputTokens)
	}
}
