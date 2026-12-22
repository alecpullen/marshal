package skilldraft

import (
	"encoding/json"
	"strings"
	"testing"

	"marshal/internal/llm/schema"
)

func TestBuildRequestSendsInstructionThenEvidenceWithNoTools(t *testing.T) {
	ev := Evidence{
		Generation: "g1",
		FirstTurn:  "T1",
		LastTurn:   "T1",
		Turns:      []TurnCitation{{Ref: "T1", User: "how do I fix it", Answer: "edit internal/build.go"}},
		Files:      []FileCitation{{Path: "internal/build.go", StartLine: 1, EndLine: 2, Text: "package build", Hash: "h"}},
	}
	req := BuildRequest("test-model", Request{Evidence: ev, TypeHint: "troubleshooting"})
	if req.Model != "test-model" {
		t.Errorf("Model = %q, want test-model", req.Model)
	}
	if len(req.Messages) != 2 {
		t.Fatalf("len(Messages) = %d, want 2", len(req.Messages))
	}
	if req.Messages[0].Role != schema.RoleSystem || req.Messages[0].Content != Instruction {
		t.Errorf("first message = %+v, want the fixed Instruction as system", req.Messages[0])
	}
	if req.Messages[1].Role != schema.RoleUser {
		t.Errorf("second message role = %q, want user", req.Messages[1].Role)
	}
	if !strings.Contains(req.Messages[1].Content, "internal/build.go") {
		t.Errorf("second message = %q, want the serialized evidence", req.Messages[1].Content)
	}
	if !strings.Contains(req.Messages[1].Content, "troubleshooting") {
		t.Errorf("second message = %q, want the type hint", req.Messages[1].Content)
	}
	var payload struct {
		Evidence Evidence `json:"evidence"`
	}
	if err := json.Unmarshal([]byte(req.Messages[1].Content), &payload); err != nil {
		t.Fatalf("second message is not the serialized evidence: %v", err)
	}
	if len(payload.Evidence.Turns) != 1 || payload.Evidence.Turns[0].Ref != "T1" {
		t.Errorf("serialized evidence = %+v, want the cited turn", payload.Evidence)
	}
	if req.Tools != nil {
		t.Errorf("Tools = %v, want nil", req.Tools)
	}
	if req.ToolChoice != "" {
		t.Errorf("ToolChoice = %q, want empty", req.ToolChoice)
	}
	if req.Stream {
		t.Errorf("Stream = true, want false")
	}
	if req.MaxTokens == nil || *req.MaxTokens != MaxOutputTokens {
		t.Errorf("MaxTokens = %v, want %d", req.MaxTokens, MaxOutputTokens)
	}
}
