package acp

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/pubsub"
)

func (c *capturingNotifier) routeUpdates() []map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []map[string]any
	for _, call := range c.calls {
		p, ok := call.params.(SessionUpdateParams)
		if ok && call.method == "session/update" && p.Update["kind"] == "route" {
			out = append(out, p.Update)
		}
	}
	return out
}

// The route a turn runs on reaches the client when it first resolves and when
// it changes, never twice in a row, and a session with no route sends none.
func TestTurnSendsTheRouteWhenItChanges(t *testing.T) {
	state := session.New(config.Default(), "/tmp", time.Now(), session.Persistence{})
	broker := pubsub.NewBroker[session.Event]()
	state.SetEventBroker(broker)
	notifier := &capturingNotifier{}

	waitFor := func(n int) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for len(notifier.routeUpdates()) < n {
			if time.Now().After(deadline) {
				t.Fatalf("saw %d route updates, want %d", len(notifier.routeUpdates()), n)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	say := func(text string) { state.AddMessageFinal(session.RoleAssistant, text, session.ContentTypePlain) }
	manager := NewTurnManager(TurnManagerConfig{
		Lookup: func(sessionID string) (*TurnRuntime, bool) {
			return &TurnRuntime{
				SessionID: sessionID,
				BeginWork: identityBeginWork,
				Run: RunnerFunc(func(ctx context.Context, prompt string) error {
					// No route resolved yet: nothing is sent, and nothing is guessed.
					say("before")
					time.Sleep(50 * time.Millisecond)
					if n := len(notifier.routeUpdates()); n != 0 {
						t.Errorf("a session with no route sent %d route updates", n)
					}
					state.SetTurnRoute(session.RouteInfo{Preset: "ollama-cloud/deepseek-v4.1-flash:1017", Provider: "ollama-cloud", Model: "deepseek-v4.1-flash:1017"})
					say("one")
					waitFor(1)
					say("two")
					time.Sleep(50 * time.Millisecond)
					state.SetTurnRoute(session.RouteInfo{Provider: "openai", Model: "gpt-x"})
					say("three")
					waitFor(2)
					return nil
				}),
				Events: broker,
				State:  state,
			}, true
		},
		Notify: notifier.notify,
	})

	raw, _ := json.Marshal(PromptTurnParams{SessionID: "sess_1", Prompt: []ContentBlock{{Type: "text", Text: "go"}}})
	if _, err := manager.PromptTurn(context.Background(), raw); err != nil {
		t.Fatalf("PromptTurn: %v", err)
	}

	updates := notifier.routeUpdates()
	if len(updates) != 2 {
		t.Fatalf("route updates = %+v, want 2", updates)
	}
	if u := updates[0]; u["preset"] != "ollama-cloud/deepseek-v4.1-flash:1017" || u["provider"] != "ollama-cloud" || u["model"] != "deepseek-v4.1-flash:1017" {
		t.Fatalf("first route = %+v", u)
	}
	if u := updates[1]; u["model"] != "gpt-x" || u["provider"] != "openai" {
		t.Fatalf("second route = %+v", u)
	} else if _, has := u["preset"]; has {
		t.Fatalf("a route with no preset names one: %+v", u)
	}
	calls := notifier.telemetryCalls()
	if len(calls) != 1 {
		t.Fatalf("telemetry calls = %d", len(calls))
	}
	if section, ok := calls[0]["route"].(map[string]any); !ok || section["model"] != "gpt-x" {
		t.Fatalf("telemetry route = %+v", calls[0]["route"])
	}
}

func TestRouteOfIsEmptyWithoutAModel(t *testing.T) {
	state := session.New(config.Default(), "/tmp", time.Now(), session.Persistence{})
	if got := routeOf(state); got != (routeSummary{}) {
		t.Fatalf("a session that resolved nothing reports %+v", got)
	}
	state.SetActiveRoute(session.RouteInfo{Preset: "p", Provider: "ollama", Model: "m"})
	if got := routeOf(state); got.model != "m" || got.preset != "p" {
		t.Fatalf("active route = %+v", got)
	}
}
