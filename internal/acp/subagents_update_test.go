package acp

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/pubsub"
)

// subagentUpdates returns every "subagents" update payload seen, in order.
func (c *capturingNotifier) subagentUpdates() []map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []map[string]any
	for _, call := range c.calls {
		p, ok := call.params.(SessionUpdateParams)
		if ok && call.method == "session/update" && p.Update["kind"] == "subagents" {
			out = append(out, p.Update)
		}
	}
	return out
}

// lists is the child list of each "subagents" update seen, in order.
func (c *capturingNotifier) subagentLists() [][]acpwire.Subagent {
	var out [][]acpwire.Subagent
	for _, u := range c.subagentUpdates() {
		list, _ := u["subagents"].([]acpwire.Subagent)
		out = append(out, list)
	}
	return out
}

// TestATurnsChildListFollowsTheChildren pins how a child's change reaches a
// client that does not read the session's status: one "subagents"
// session/update per change — the start, the headline, and the finish — each
// carrying the whole list.
//
// The list only travelled inside the marshal-gated session_status push before
// this, which a plain ACP client such as the bridge never receives.
func TestATurnsChildListFollowsTheChildren(t *testing.T) {
	state := session.New(config.Default(), "/tmp", time.Now(), session.Persistence{})
	broker := pubsub.NewBroker[session.Event]()
	state.SetEventBroker(broker)
	notifier := &capturingNotifier{}

	waitFor := func(n int) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for len(notifier.subagentLists()) < n {
			if time.Now().After(deadline) {
				t.Fatalf("saw %d subagents updates, want %d: %+v",
					len(notifier.subagentLists()), n, notifier.subagentLists())
			}
			time.Sleep(5 * time.Millisecond)
		}
	}

	var view session.SubagentView
	manager := NewTurnManager(TurnManagerConfig{
		Lookup: func(sessionID string) (*TurnRuntime, bool) {
			return &TurnRuntime{
				SessionID: sessionID,
				BeginWork: identityBeginWork,
				Run: RunnerFunc(func(ctx context.Context, prompt string) error {
					child := session.New(config.Default(), "/tmp", time.Now(), session.Persistence{})
					view = state.RegisterSubagentWithMeta("scout", child, session.SubagentMeta{})
					waitFor(1)
					// The headline is the child's latest narration, so a new
					// narration line is what changes it.
					child.AddMessage(session.RoleAssistant, "Reading the config. Then the tests.", session.ContentTypeNarration)
					waitFor(2)
					state.FinishSubagent(view.ID, "done", nil)
					waitFor(3)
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

	lists := notifier.subagentLists()
	if len(lists) != 3 {
		t.Fatalf("subagents updates = %d, want one per change: %+v", len(lists), lists)
	}
	if got := lists[0]; len(got) != 1 || got[0].Status != acpwire.SubagentRunning || got[0].Headline != "" {
		t.Fatalf("after the dispatch = %+v, want one running child with no headline", got)
	}
	if got := lists[1]; len(got) != 1 || got[0].Status != acpwire.SubagentRunning || got[0].Headline != "Reading the config." {
		t.Fatalf("after the headline change = %+v, want the running child's headline", got)
	}
	if got := lists[2]; len(got) != 1 || got[0].Status != acpwire.SubagentDone {
		t.Fatalf("after the completion = %+v, want the finished child", got)
	}
	if got := lists[2][0]; got.ID != view.ID || got.Label != "scout" {
		t.Fatalf("the finished child = %+v, want %d/scout", got, view.ID)
	}
}

// TestASessionWithNoChildrenSendsNoChildList pins that a session that never
// dispatched a child reports nothing at all: a client keeps "not reported"
// distinct from "reported none", which is what an empty list says.
func TestASessionWithNoChildrenSendsNoChildList(t *testing.T) {
	state := session.New(config.Default(), "/tmp", time.Now(), session.Persistence{})
	broker := pubsub.NewBroker[session.Event]()
	state.SetEventBroker(broker)
	notifier := &capturingNotifier{}

	manager := NewTurnManager(TurnManagerConfig{
		Lookup: func(sessionID string) (*TurnRuntime, bool) {
			return &TurnRuntime{
				SessionID: sessionID,
				BeginWork: identityBeginWork,
				Run: RunnerFunc(func(ctx context.Context, prompt string) error {
					state.AddMessageFinal(session.RoleAssistant, "nothing to delegate", session.ContentTypePlain)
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
	if got := notifier.subagentLists(); len(got) != 0 {
		t.Fatalf("a session with no children sent %d child lists: %+v", len(got), got)
	}
}
