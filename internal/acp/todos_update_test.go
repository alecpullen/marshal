package acp

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/db"
	"marshal/internal/pubsub"
)

// todoUpdates returns every "todos" session/update seen, in order.
func (c *capturingNotifier) todoUpdates() []map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []map[string]any
	for _, call := range c.calls {
		p, ok := call.params.(SessionUpdateParams)
		if ok && call.method == "session/update" && p.Update["kind"] == "todos" {
			out = append(out, p.Update)
		}
	}
	return out
}

func TestSummarizeTodos(t *testing.T) {
	got := summarizeTodos([]db.TodoItem{
		{Content: "read the item", Status: "completed"},
		{Content: "write\nthe fix", Status: "in_progress"},
		{Content: "second in progress", Status: "in_progress"},
		{Content: "open", Status: "pending"},
		{Content: "odd", Status: "blocked"},
	})
	if got.done != 1 || got.total != 5 || got.current != "write the fix" {
		t.Fatalf("summary = %+v", got)
	}
	if none := summarizeTodos(nil); none.total != 0 || none.done != 0 || none.current != "" {
		t.Fatalf("empty list summary = %+v", none)
	}
}

// A todo.write during a turn reaches the client as a "todos" update at once,
// an unchanged list does not repeat it, and the turn's telemetry carries the
// list's summary too.
func TestTurnSendsTodosWhenTheListChanges(t *testing.T) {
	state := session.New(config.Default(), "/tmp", time.Now(), session.Persistence{})
	broker := pubsub.NewBroker[session.Event]()
	state.SetEventBroker(broker)
	notifier := &capturingNotifier{}

	waitForUpdates := func(n int) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for len(notifier.todoUpdates()) < n {
			if time.Now().After(deadline) {
				t.Fatalf("saw %d todos updates, want %d", len(notifier.todoUpdates()), n)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	first := []db.TodoItem{
		{ID: "1", Content: "read the item", Status: "in_progress"},
		{ID: "2", Content: "write the fix", Status: "pending"},
		{ID: "3", Content: "run the tests", Status: "pending"},
	}
	second := []db.TodoItem{
		{ID: "1", Content: "read the item", Status: "completed"},
		{ID: "2", Content: "write the fix", Status: "in_progress"},
		{ID: "3", Content: "run the tests", Status: "pending"},
	}
	manager := NewTurnManager(TurnManagerConfig{
		Lookup: func(sessionID string) (*TurnRuntime, bool) {
			return &TurnRuntime{
				SessionID: sessionID,
				BeginWork: identityBeginWork,
				Run: RunnerFunc(func(ctx context.Context, prompt string) error {
					_ = state.SetTodos(first)
					waitForUpdates(1)
					// The same list again moves nothing.
					_ = state.SetTodos(first)
					time.Sleep(50 * time.Millisecond)
					_ = state.SetTodos(second)
					waitForUpdates(2)
					return nil
				}),
				Events: broker,
				State:  state,
			}, true
		},
		Notify: notifier.notify,
	})

	raw, _ := json.Marshal(PromptTurnParams{
		SessionID: "sess_1",
		Prompt:    []ContentBlock{{Type: "text", Text: "go"}},
	})
	if _, err := manager.PromptTurn(context.Background(), raw); err != nil {
		t.Fatalf("PromptTurn: %v", err)
	}

	updates := notifier.todoUpdates()
	if len(updates) != 2 {
		t.Fatalf("todos updates = %+v, want 2", updates)
	}
	if u := updates[0]; u["done"] != 0 || u["total"] != 3 || u["current"] != "read the item" {
		t.Fatalf("first update = %+v", u)
	}
	if u := updates[1]; u["done"] != 1 || u["total"] != 3 || u["current"] != "write the fix" {
		t.Fatalf("second update = %+v", u)
	}

	calls := notifier.telemetryCalls()
	if len(calls) != 1 {
		t.Fatalf("telemetry calls = %d", len(calls))
	}
	section, ok := calls[0]["todos"].(map[string]any)
	if !ok || section["done"] != 1 || section["total"] != 3 || section["current"] != "write the fix" {
		t.Fatalf("telemetry todos = %+v", calls[0]["todos"])
	}
}
