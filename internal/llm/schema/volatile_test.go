package schema

import (
	"strings"
	"testing"
)

func TestFoldVolatileTailIntoToolResult(t *testing.T) {
	msgs := []ChatMessage{
		{Role: RoleUser, Content: "fix it"},
		{Role: RoleAssistant, Content: "reading", ToolCalls: []ToolCall{{ID: "c1", Name: "read"}}},
		{Role: RoleTool, Content: "file contents", ToolCallID: "c1", CacheAnchor: true},
		{Role: RoleUser, Content: "Current workspace", Volatile: true},
		{Role: RoleUser, Content: "Current todos", Volatile: true},
	}
	got := FoldVolatileTail(msgs)
	if len(got) != 3 {
		t.Fatalf("len = %d, want 3: %#v", len(got), got)
	}
	want := "file contents\n\n<session-state>\nCurrent workspace\n\nCurrent todos\n</session-state>"
	if got[2].Content != want {
		t.Fatalf("tool content = %q, want %q", got[2].Content, want)
	}
	if got[2].Role != RoleTool || got[2].ToolCallID != "c1" || !got[2].CacheAnchor {
		t.Fatalf("tool message lost identity: %#v", got[2])
	}
	for i := 0; i < 2; i++ {
		if got[i].Content != msgs[i].Content || got[i].Role != msgs[i].Role {
			t.Fatalf("stable message %d changed: %#v", i, got[i])
		}
	}
}

func TestFoldLeavesUserEnding(t *testing.T) {
	msgs := []ChatMessage{
		{Role: RoleUser, Content: "question"},
		{Role: RoleUser, Content: "Current workspace", Volatile: true},
	}
	got := FoldVolatileTail(msgs)
	if len(got) != len(msgs) || got[0].Content != "question" || !got[1].Volatile {
		t.Fatalf("user ending should be unchanged, got %#v", got)
	}
}

func TestFoldLeavesNudgeEnding(t *testing.T) {
	msgs := []ChatMessage{
		{Role: RoleAssistant, Content: "answer"},
		{Role: RoleSystem, Content: "nudge"},
		{Role: RoleUser, Content: "Current workspace", Volatile: true},
	}
	got := FoldVolatileTail(msgs)
	if len(got) != len(msgs) || got[1].Content != "nudge" || !got[2].Volatile {
		t.Fatalf("nudge ending should be unchanged, got %#v", got)
	}
}

func TestFoldNoTail(t *testing.T) {
	msgs := []ChatMessage{
		{Role: RoleUser, Content: "question"},
		{Role: RoleAssistant, Content: "answer"},
	}
	got := FoldVolatileTail(msgs)
	if len(got) != len(msgs) {
		t.Fatalf("len = %d, want %d", len(got), len(msgs))
	}
	for i := range msgs {
		if got[i].Content != msgs[i].Content {
			t.Fatalf("message %d changed: %#v", i, got[i])
		}
	}
}

func TestFoldDoesNotMutateInput(t *testing.T) {
	msgs := []ChatMessage{
		{Role: RoleTool, Content: "result", ToolCallID: "c1"},
		{Role: RoleUser, Content: "Current state", Volatile: true},
	}
	original := msgs[0].Content
	got := FoldVolatileTail(msgs)
	if msgs[0].Content != original || len(msgs) != 2 || !msgs[1].Volatile {
		t.Fatalf("input was mutated: %#v", msgs)
	}
	if got[0].Content == original {
		t.Fatal("expected a folded copy, not the input message")
	}
}

func TestFoldKeepsParallelToolResults(t *testing.T) {
	msgs := []ChatMessage{
		{Role: RoleAssistant, Content: "", ToolCalls: []ToolCall{{ID: "c1", Name: "read"}, {ID: "c2", Name: "read"}}},
		{Role: RoleTool, Content: "first", ToolCallID: "c1"},
		{Role: RoleTool, Content: "second", ToolCallID: "c2"},
		{Role: RoleUser, Content: "Current state", Volatile: true},
	}
	got := FoldVolatileTail(msgs)
	if len(got) != 3 {
		t.Fatalf("len = %d, want 3", len(got))
	}
	if got[1].Content != "first" || got[1].ToolCallID != "c1" {
		t.Fatalf("first tool result changed: %#v", got[1])
	}
	if got[2].ToolCallID != "c2" || !strings.Contains(got[2].Content, "Current state") {
		t.Fatalf("last tool result not folded: %#v", got[2])
	}
}

func TestFoldLeavesImageTail(t *testing.T) {
	msgs := []ChatMessage{
		{Role: RoleTool, Content: "result", ToolCallID: "c1"},
		{Role: RoleUser, Content: "Current state", Volatile: true, Images: []ImageRef{{Hash: "img1"}}},
	}
	got := FoldVolatileTail(msgs)
	if len(got) != 2 || got[0].Content != "result" || !got[1].Volatile {
		t.Fatalf("image tail should be unchanged, got %#v", got)
	}
}
