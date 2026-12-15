package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/interaction"
	"marshal/internal/llm/pricing"
	"marshal/internal/tools/registry"
)

// pinPrices is the three price situations a factory worker met on strix: both
// models unpriced, both priced, and a priced child from an unpriced parent.
// Design D7 refuses the other model in all three, because the cost gate only
// ever asks about the middle one.
var pinPrices = map[string]struct {
	rates pricing.ModelPricing
	known bool
}{
	"ollama-cloud/glm-5.3-flash":        {rates: pricing.ModelPricing{InputPerMTokCents: 15, OutputPerMTokCents: 50}, known: true},
	"ollama-cloud/glm-5.3":              {},
	"ollama-cloud/deepseek-v4-pro:0813": {rates: pricing.ModelPricing{InputPerMTokCents: 66, OutputPerMTokCents: 198}, known: true},
	"ollama-cloud/deepseek-v4.1-flash":  {},
	"ollama-cloud/kimi-k3.1-pro":        {rates: pricing.ModelPricing{InputPerMTokCents: 900, OutputPerMTokCents: 2700}, known: true},
}

// pinResolver resolves a requested model the way app.go's resolver does, with
// the prices above.
func pinResolver(req SubagentRequest) (SubagentModelPreview, error) {
	model := req.Model
	provider := "ollama-cloud"
	if model == "" {
		model, provider = "ollama-cloud/glm-5.3-flash", ""
	}
	entry := pinPrices[model]
	return SubagentModelPreview{Model: model, Provider: provider, Pricing: entry.rates, PricingKnown: entry.known}, nil
}

// pinToolResult is what one agent.run call did.
type pinToolResult struct {
	started     bool
	childModel  string
	consent     bool
	consentRisk string
	err         error
}

// runAgentRun drives one agent.run on a session built from settings (nil for a
// person's own session, which binds no snapshot) and reports what it did. The
// consent the handler would raise is denied, so a run that asks stops there
// instead of waiting.
func runAgentRun(t *testing.T, settings *session.SubagentSettings, auto bool, args string) pinToolResult {
	t.Helper()
	var opts []session.Option
	if settings != nil {
		opts = append(opts, session.WithSubagentSettings(*settings))
	}
	state := session.New(config.Default(), t.TempDir(), time.Now(), session.Persistence{}, opts...)
	if auto {
		if _, err := state.ApplyInteraction(interaction.Patch{Auto: &auto}); err != nil {
			t.Fatalf("turn auto on: %v", err)
		}
	}
	var got pinToolResult
	consent := make(chan struct{}, 1)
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
				got.consentRisk = pending.Risk
				consent <- struct{}{}
				pending.Respond(session.UserApprovalDecision{Approved: false})
				return
			}
			time.Sleep(time.Millisecond)
		}
	}()
	factory := func(req SubagentRequest) (*Runner, *session.State, error) {
		got.started = true
		got.childModel = req.Model
		return &Runner{}, state, nil
	}
	tool := NewSubagentTool(factory, pinResolver, registry.New(), state,
		WithSubagentExec(func(context.Context, *Runner, string) (string, string, error) {
			return "done", "", nil
		}),
		WithSubagentParentModel("glm-5.3-flash", pinPrices["ollama-cloud/glm-5.3-flash"].rates),
		WithSubagentParentProvider("ollama-cloud"),
		WithSubagentParentPricingKnown(true),
	)
	got.err = nil
	if _, err := tool.Handler(context.Background(), registry.ToolCall{Args: json.RawMessage(args)}); err != nil {
		got.err = err
	}
	select {
	case <-consent:
		got.consent = true
	default:
	}
	if got.started {
		// The child runs in the background: wait for it so nothing is left
		// running and no slot stays held.
		views := state.Subagents()
		if len(views) > 0 {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if _, err := state.WaitSubagent(ctx, views[len(views)-1].ID); err != nil {
				t.Fatalf("wait for the child: %v", err)
			}
		}
	}
	return got
}

// TestFactoryWorkerChildrenArePinnedToTheApprovedModel is design D7's enforcement
// on the agent side: a factory worker's session refuses agent.run for any model
// but the one its approval allows, before the child starts, whatever the two
// models cost. The refusal names the model the child may use.
func TestFactoryWorkerChildrenArePinnedToTheApprovedModel(t *testing.T) {
	cases := []struct {
		name        string
		parentModel string
		allowed     string // "" means the approval named none: the worker's own route
		childModel  string
		wantInError string
	}{
		{
			name:    "both models unpriced",
			allowed: "ollama-cloud/glm-5.3-flash",
			// The strix case: a child on glm-5.3 from glm-5.3-flash raised no
			// consent because neither model carries a price.
			childModel:  "ollama-cloud/glm-5.3",
			wantInError: "ollama-cloud/glm-5.3-flash",
		},
		{
			name:        "both models priced",
			allowed:     "ollama-cloud/glm-5.3-flash",
			childModel:  "ollama-cloud/deepseek-v4-pro:0813",
			wantInError: "ollama-cloud/glm-5.3-flash",
		},
		{
			name:        "a priced child from an unpriced parent",
			allowed:     "ollama-cloud/deepseek-v4.1-flash",
			childModel:  "ollama-cloud/kimi-k3.1-pro",
			wantInError: "ollama-cloud/deepseek-v4.1-flash",
		},
		{
			name:        "no approved model: the worker's own route is the allowed one",
			childModel:  "ollama-cloud/deepseek-v4-pro:0813",
			wantInError: "ollama-cloud/glm-5.3-flash",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			settings := session.SubagentSettings{Enabled: true, Model: tc.allowed, Pinned: true, Concurrency: 2}
			got := runAgentRun(t, &settings, false, `{"prompt":"x","description":"y","model":"`+tc.childModel+`"}`)
			if got.err == nil {
				t.Fatalf("a child on %s was not refused", tc.childModel)
			}
			if got.started {
				t.Fatal("the child started before the model was refused")
			}
			if !strings.Contains(got.err.Error(), tc.wantInError) {
				t.Fatalf("the refusal does not name the model it may use (%s): %v", tc.wantInError, got.err)
			}
			if got.consent {
				t.Fatal("a consent was raised for a model the pin refuses")
			}
		})
	}
}

// TestPinnedWorkerStartsTheAllowedChildWithoutConsent: naming no model, or the
// allowed one, starts the child on the allowed model and asks nothing. The
// prices are the ones that would otherwise need consent, so a quiet run is the
// pin at work and not an accident of pricing.
func TestPinnedWorkerStartsTheAllowedChildWithoutConsent(t *testing.T) {
	cases := []struct {
		name string
		args string
	}{
		{name: "no model named", args: `{"prompt":"x","description":"y"}`},
		{name: "the allowed model named", args: `{"prompt":"x","description":"y","model":"ollama-cloud/deepseek-v4-pro:0813"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			settings := session.SubagentSettings{Enabled: true, Model: "ollama-cloud/deepseek-v4-pro:0813", Pinned: true, Concurrency: 2}
			got := runAgentRun(t, &settings, false, tc.args)
			if got.err != nil {
				t.Fatalf("the allowed child was refused: %v", got.err)
			}
			if !got.started {
				t.Fatal("no child started")
			}
			if got.childModel != "ollama-cloud/deepseek-v4-pro:0813" {
				t.Fatalf("the child runs on %q, want the approved model", got.childModel)
			}
			if got.consent {
				t.Fatal("a consent was raised for the approved model")
			}
		})
	}
	// With no approved model, the child the worker names nothing for keeps
	// normal child routing, which is the worker's own route.
	settings := session.SubagentSettings{Enabled: true, Pinned: true, Concurrency: 2}
	got := runAgentRun(t, &settings, false, `{"prompt":"x","description":"y"}`)
	if got.err != nil || !got.started || got.childModel != "" {
		t.Fatalf("the child of a pin with no model = started %v model %q err %v, want the inherited route", got.started, got.childModel, got.err)
	}
	if got.consent {
		t.Fatal("a consent was raised for the worker's own route")
	}
}

// TestUnpinnedSessionStillAsksForAnotherModel: a person's own session binds no
// snapshot, may name any model, and gets the cost consent exactly as today.
func TestUnpinnedSessionStillAsksForAnotherModel(t *testing.T) {
	got := runAgentRun(t, nil, false, `{"prompt":"x","description":"y","model":"ollama-cloud/deepseek-v4-pro:0813"}`)
	if !got.consent {
		t.Fatal("a person's session was not asked about a child on a more expensive model")
	}
	if got.started {
		t.Fatal("the child started without the consent being answered")
	}
	if got.err == nil || !strings.Contains(got.err.Error(), "denied") {
		t.Fatalf("the denied consent did not refuse the run: %v", got.err)
	}
	// A session that binds settings but pins no model is the same: the pin is
	// what refuses another model, not the snapshot's existence.
	settings := session.SubagentSettings{Enabled: true, Model: "ollama-cloud/deepseek-v4.1-flash", Concurrency: 2}
	got = runAgentRun(t, &settings, false, `{"prompt":"x","description":"y","model":"ollama-cloud/deepseek-v4-pro:0813"}`)
	if !got.consent {
		t.Fatal("an unpinned snapshot was not asked about a more expensive child")
	}
}
