package agent

import (
	"context"
	"testing"

	"marshal/internal/agent/agenttest"
	"marshal/internal/app/session"
	"marshal/internal/llm/schema"
)

// brokenSpecMarkup is the damaged DeepSeek markup the spec records.
func brokenSpecMarkup() string {
	return "<｜DSML｜ invoke name=\"read\" string=\"true\">/home/user/ff95c75b6acbdd41" +
		closeTag("｜DSML｜ parameter") + "\n" +
		closeTag("｜DSML｜ invoke") + "\n" +
		closeTag("｜DSML｜ calls")
}

func brokenMarkupNudgeCount(state *session.State) int {
	n := 0
	for _, m := range state.Messages() {
		if m.Role == session.RoleSystem && m.Content == brokenToolMarkupMessage {
			n++
		}
	}
	return n
}

func TestBrokenToolMarkupAsksForTheCallAgain(t *testing.T) {
	p := &agenttest.ScriptedProvider{
		Responses:     []string{brokenSpecMarkup(), "", "all done"},
		ToolCalls:     [][]schema.ToolCall{nil, nativeToolCall("tc1"), nil},
		FinishReasons: []string{"stop", "tool_calls", "stop"},
	}
	runs := 0
	r, state := newStepRunner(t, p, noopRegistry(func() { runs++ }))

	if err := r.Run(context.Background(), "do the thing"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if runs != 1 {
		t.Fatalf("tool executed %d times, want 1", runs)
	}
	if p.Calls != 3 {
		t.Fatalf("provider calls = %d, want 3", p.Calls)
	}
	if got := brokenMarkupNudgeCount(state); got != 1 {
		t.Fatalf("broken-markup nudges = %d, want 1", got)
	}
	var final string
	for _, m := range state.Messages() {
		if m.Final {
			final = m.Content
		}
	}
	if final != "all done" {
		t.Errorf("final answer = %q, want %q", final, "all done")
	}
}

func TestBrokenToolMarkupIsAskedTwiceAtMost(t *testing.T) {
	p := &agenttest.ScriptedProvider{
		Responses:     []string{brokenSpecMarkup(), brokenSpecMarkup(), brokenSpecMarkup()},
		ToolCalls:     [][]schema.ToolCall{nil, nil, nil},
		FinishReasons: []string{"stop", "stop", "stop"},
	}
	runs := 0
	r, state := newStepRunner(t, p, noopRegistry(func() { runs++ }))

	if err := r.Run(context.Background(), "do the thing"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if runs != 0 {
		t.Fatalf("tool executed %d times, want 0", runs)
	}
	if p.Calls != 3 {
		t.Fatalf("provider calls = %d, want 3 (initial plus two requests)", p.Calls)
	}
	if got := brokenMarkupNudgeCount(state); got != maxBrokenToolMarkupNudges {
		t.Fatalf("broken-markup nudges = %d, want %d", got, maxBrokenToolMarkupNudges)
	}
}

func TestBrokenToolMarkupAfterTheLengthLimit(t *testing.T) {
	p := &agenttest.ScriptedProvider{
		Responses:     []string{brokenSpecMarkup()},
		ToolCalls:     [][]schema.ToolCall{nil},
		FinishReasons: []string{"length"},
	}
	r, state := newStepRunner(t, p, noopRegistry(nil))

	if err := r.Run(context.Background(), "do the thing"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if p.Calls != 1 {
		t.Fatalf("provider calls = %d, want 1 (no retry after a length finish)", p.Calls)
	}
	if got := brokenMarkupNudgeCount(state); got != 0 {
		t.Fatalf("broken-markup nudges = %d, want 0", got)
	}
}
