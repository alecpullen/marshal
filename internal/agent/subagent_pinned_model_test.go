package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"marshal/internal/app/session"
	"marshal/internal/llm/pricing"
	"marshal/internal/tools/registry"
)

// TestSubagentConsentIsQuietOnThePinnedModel pins the two halves of design D7 as
// the agent enforces them: a child on the model the session's own settings name
// needs no cost consent, because whoever bound those settings already chose that
// model, while a child on any other model is asked about exactly as a person's
// own session asks today.
//
// The consent gate runs before the child is admitted, so a session that is asked
// denies the run and its handler fails; a session that is not asked starts the
// child, whose completion this waits for.
func TestSubagentConsentIsQuietOnThePinnedModel(t *testing.T) {
	small := pricing.ModelPricing{InputPerMTokCents: 10, OutputPerMTokCents: 30}
	prices := map[string]pricing.ModelPricing{
		"mock/small": small,
		"mock/big":   {InputPerMTokCents: 1000, OutputPerMTokCents: 3000},
		"mock/huge":  {InputPerMTokCents: 5000, OutputPerMTokCents: 9000},
	}
	resolver := func(req SubagentRequest) (SubagentModelPreview, error) {
		model := req.Model
		if model == "" {
			model = "mock/small"
		}
		return SubagentModelPreview{Model: model, Provider: "p", Pricing: prices[model], PricingKnown: true}, nil
	}
	cases := []struct {
		name     string
		settings session.SubagentSettings
		args     string
		want     bool
	}{
		{
			// The approval pinned mock/big; a child on it is the model the session
			// was created to run its children on, so nothing is asked.
			name:     "a child on the model the session pins",
			settings: session.SubagentSettings{Enabled: true, Model: "mock/big", Concurrency: 2},
			args:     `{"prompt":"x","description":"y"}`,
			want:     false,
		},
		{
			// The child asks for a model the approval does not pin: still a cost
			// decision, and the person is still asked.
			name:     "a child on another model",
			settings: session.SubagentSettings{Enabled: true, Model: "mock/big", Concurrency: 2},
			args:     `{"prompt":"x","description":"y","model":"mock/huge"}`,
			want:     true,
		},
		{
			// A session that pins no model has made no such choice, so the
			// consent is the one it always was.
			name:     "session that pins no model",
			settings: session.SubagentSettings{Enabled: true, Concurrency: 2},
			args:     `{"prompt":"x","description":"y","model":"mock/big"}`,
			want:     true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			state := settingsState(t, tc.settings)
			asked := make(chan struct{}, 1)
			stop := make(chan struct{})
			defer close(stop)
			go func() {
				for {
					select {
					case <-stop:
						return
					default:
					}
					if pending := state.PendingApproval(); pending != nil {
						asked <- struct{}{}
						pending.Respond(session.UserApprovalDecision{Approved: false})
						return
					}
					time.Sleep(time.Millisecond)
				}
			}()
			tool := NewSubagentTool(
				func(SubagentRequest) (*Runner, *session.State, error) { return &Runner{}, state, nil },
				resolver, registry.New(), state,
				WithSubagentExec(func(context.Context, *Runner, string) (string, string, error) {
					return "done", "", nil
				}),
				WithSubagentParentModel("mock/small", small),
				WithSubagentParentProvider("p"),
				WithSubagentParentPricingKnown(true),
			)
			_, err := tool.Handler(context.Background(), registry.ToolCall{Args: json.RawMessage(tc.args)})
			if tc.want {
				if err == nil || !strings.Contains(err.Error(), "denied") {
					t.Fatalf("a child on another model ran without a consent: %v", err)
				}
			} else {
				if err != nil {
					t.Fatalf("a child on the model the session pins was refused: %v", err)
				}
				// The child runs in the background: wait for it so nothing is
				// left running and no slot stays held.
				views := state.Subagents()
				if len(views) == 0 {
					t.Fatal("no child was started")
				}
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				if _, err := state.WaitSubagent(ctx, views[len(views)-1].ID); err != nil {
					t.Fatalf("wait for the child: %v", err)
				}
			}
			select {
			case <-asked:
				if !tc.want {
					t.Fatal("a consent was asked for a child on the model the session pins")
				}
			default:
				if tc.want {
					t.Fatal("no consent was asked for a child on another model")
				}
			}
		})
	}
}
