package acp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"marshal/internal/acpwire"
	"marshal/internal/app/session"
	"marshal/internal/pubsub"
)

// TestPromptTurnRefusesATurnRouteFromAViewer pins the boundary: a viewer's
// prompt cannot name the route its turn runs on, and the route is never
// applied to the session.
func TestPromptTurnRefusesATurnRouteFromAViewer(t *testing.T) {
	state := seamState(t, controlSession)
	broker := pubsub.NewBroker[session.Event]()
	tm := NewTurnManager(TurnManagerConfig{
		Viewer: true,
		Lookup: func(id string) (*TurnRuntime, bool) {
			return &TurnRuntime{
				SessionID: id,
				BeginWork: identityBeginWork,
				Run:       RunnerFunc(func(context.Context, string) error { return nil }),
				Events:    broker,
				State:     state,
				ApplyTurnRoute: func(acpwire.TurnRouting) (func(), error) {
					t.Error("a viewer's turn route was applied")
					return func() {}, nil
				},
			}, id == controlSession
		},
		Notify: func(string, any) error { return nil },
	})
	_, err := tm.PromptTurn(context.Background(), json.RawMessage(
		`{"sessionId":"s1","prompt":[{"type":"text","text":"hi"}],"turnRoute":{"model":"p/m"}}`))
	if err == nil || !strings.Contains(err.Error(), "turn routing") {
		t.Fatalf("err = %v, want the viewer's turn route refused", err)
	}
}

// TestPromptTurnAppliesAndReleasesTheTurnRoute pins the turn route's life:
// a supervising connection's route is applied for the turn and released when
// the turn settles, so the session keeps its own route.
func TestPromptTurnAppliesAndReleasesTheTurnRoute(t *testing.T) {
	state := seamState(t, controlSession)
	broker := pubsub.NewBroker[session.Event]()
	var applied []acpwire.TurnRouting
	released := 0
	tm := NewTurnManager(TurnManagerConfig{
		Lookup: func(id string) (*TurnRuntime, bool) {
			return &TurnRuntime{
				SessionID: id,
				BeginWork: identityBeginWork,
				Run:       RunnerFunc(func(context.Context, string) error { return nil }),
				Events:    broker,
				State:     state,
				ApplyTurnRoute: func(r acpwire.TurnRouting) (func(), error) {
					applied = append(applied, r)
					return func() { released++ }, nil
				},
			}, id == controlSession
		},
		Notify: func(string, any) error { return nil },
	})
	if _, err := tm.PromptTurn(context.Background(), json.RawMessage(
		`{"sessionId":"s1","prompt":[{"type":"text","text":"hi"}],"turnRoute":{"model":"p/m","thinking":"high"}}`)); err != nil {
		t.Fatalf("PromptTurn: %v", err)
	}
	if len(applied) != 1 || applied[0].Model != "p/m" || applied[0].Thinking != "high" {
		t.Fatalf("applied = %+v, want the turn's route", applied)
	}
	if released != 1 {
		t.Fatalf("released %d times, want once when the turn settled", released)
	}
}
