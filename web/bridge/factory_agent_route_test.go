package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

// claudeWithOptions is the configured agent entry as config/external_agents
// reports it once the agent has listed the options it offers.
func claudeWithOptions() map[string]any {
	return map[string]any{
		"command": "claude",
		"title":   "Claude Code",
		"options": []map[string]any{
			{
				"id": "model", "category": "model", "name": "Model",
				"values": []map[string]any{
					{"value": "haiku", "name": "Haiku 5.5"},
					{"value": "sonnet", "name": "Sonnet"},
				},
			},
			{
				"id": "effort", "category": "thought_level", "name": "Effort",
				"values": []map[string]any{
					{"value": "low", "name": "Low"},
					{"value": "high", "name": "High"},
				},
			},
		},
	}
}

// factoryAgentRouteAPI builds the transport-free API over a control agent that
// answers config/external_agents with answer for a registered project, so the
// agent route rules can be exercised without the rest of the preflight's
// repository, project and forge fixtures.
func factoryAgentRouteAPI(t *testing.T, cfg, answer map[string]any) (*factoryAPI, string) {
	t.Helper()
	agent := newFakeAgent()
	if cfg != nil {
		agent.results["config/get"] = cfg
	}
	if answer != nil {
		agent.results["config/external_agents"] = answer
	}
	fleet := ctlFleet(t, agent)
	root := t.TempDir()
	if err := fleet.ws.AddProject(root); err != nil {
		t.Fatal(err)
	}
	return &factoryAPI{fleet: fleet}, root
}

func TestAgentRouteLabel(t *testing.T) {
	for _, tc := range []struct {
		name  string
		route string
		want  string
	}{
		{"no options", `{"agent":"claude"}`, "claude"},
		{"model only", `{"agent":"claude","options":{"model":"haiku"}}`, "claude (haiku)"},
		{"model and effort", `{"agent":"claude","options":{"model":"haiku","effort":"low"}}`, "claude (haiku, low)"},
		{"an unknown option after them", `{"agent":"claude","options":{"model":"haiku","effort":"low","sandbox":"read-only"}}`, "claude (haiku, low, read-only)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := factoryRouteLabel(json.RawMessage(tc.route)); got != tc.want {
				t.Fatalf("label = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAgentRouteMayNotAlsoNameAModel(t *testing.T) {
	api, root := factoryAgentRouteAPI(t, factoryRoutingModelConfig(),
		externalAgentsAnswer(true, map[string]any{"claude": claudeEntry()}))
	err := api.factoryValidateRoutes(context.Background(), FactoryConfig{
		ProjectRoot:        root,
		ImplementerRouting: json.RawMessage(`{"agent":"claude","model":"test/model"}`),
		ReviewerRouting:    json.RawMessage(`{"model":"test/model"}`),
	})
	if !errors.Is(err, errFactoryConfig) || err == nil {
		t.Fatalf("error = %v, want a configuration refusal", err)
	}
	if !strings.Contains(err.Error(), "a route names an agent or a model, not both") {
		t.Fatalf("error = %q, want the shape refusal", err)
	}
}

func TestAnImplementerRouteMayNameAnAgent(t *testing.T) {
	// No model, and no provider configured for the implementer: an external
	// agent's session needs neither.
	api, root := factoryAgentRouteAPI(t,
		map[string]any{
			"providers": map[string]any{"test": map[string]any{"type": "openai_compatible", "hasKey": true}},
			"models":    map[string]any{},
		},
		externalAgentsAnswer(true, map[string]any{"claude": claudeEntry()}))
	err := api.factoryValidateRoutes(context.Background(), FactoryConfig{
		ProjectRoot:        root,
		ImplementerRouting: json.RawMessage(`{"agent":"claude","options":{"model":"haiku"}}`),
		ReviewerRouting:    json.RawMessage(`{"model":"test/model"}`),
	})
	if err != nil {
		t.Fatalf("an implementer agent route was refused: %v", err)
	}
}

func TestAReviewerRouteMayNotNameAnAgent(t *testing.T) {
	api, root := factoryAgentRouteAPI(t, factoryRoutingModelConfig(),
		externalAgentsAnswer(true, map[string]any{"claude": claudeEntry()}))
	valid := json.RawMessage(`{"model":"test/model"}`)
	agent := json.RawMessage(`{"agent":"claude"}`)
	for _, tc := range []struct {
		name string
		conf FactoryConfig
		want string
	}{
		{
			name: "reviewer",
			conf: FactoryConfig{ProjectRoot: root, ImplementerRouting: valid, ReviewerRouting: agent},
			want: "a reviewer cannot run on an external agent",
		},
		{
			name: "follow-up reviewer",
			conf: FactoryConfig{ProjectRoot: root, ImplementerRouting: valid, ReviewerRouting: valid, FollowUpReviewerRouting: agent},
			want: "a follow-up reviewer cannot run on an external agent",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := api.factoryValidateRoutes(context.Background(), tc.conf)
			if !errors.Is(err, errFactoryConfig) || err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestAnAgentRouteIsRefusedWithTheStartsWords(t *testing.T) {
	route := json.RawMessage(`{"agent":"claude"}`)
	valid := json.RawMessage(`{"model":"test/model"}`)
	for _, tc := range []struct {
		name   string
		answer map[string]any
		conf   FactoryConfig
		want   string
	}{
		{
			name:   "not configured",
			answer: externalAgentsAnswer(true, map[string]any{}),
			conf:   FactoryConfig{ImplementerRouting: route, ReviewerRouting: valid},
			want:   "claude is not configured.",
		},
		{
			name:   "not allowed",
			answer: externalAgentsAnswer(false, map[string]any{"claude": claudeEntry()}),
			conf:   FactoryConfig{ImplementerRouting: route, ReviewerRouting: valid},
			want:   "Claude Code may not run in ",
		},
		{
			name:   "in a workspace",
			answer: externalAgentsAnswer(true, map[string]any{"claude": claudeEntry()}),
			conf:   FactoryConfig{ImplementerRouting: route, ReviewerRouting: valid, Workspace: "one"},
			want:   "Claude Code runs on this machine only. This project's agents run in a workspace.",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api, root := factoryAgentRouteAPI(t, factoryRoutingModelConfig(), tc.answer)
			conf := tc.conf
			conf.ProjectRoot = root
			err := api.factoryValidateRoutes(context.Background(), conf)
			if !errors.Is(err, errFactoryConfig) || err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestANativeItemMayUseAnAgentInAProjectWithAWorkspaceDefault(t *testing.T) {
	api, root := factoryAgentRouteAPI(t, factoryRoutingModelConfig(),
		externalAgentsAnswer(true, map[string]any{"claude": claudeEntry()}))
	if err := api.fleet.PutProjectSettings(root, ProjectSettings{Workspace: "one"}); err != nil {
		t.Fatal(err)
	}
	err := api.factoryValidateRoutes(context.Background(), FactoryConfig{
		ProjectRoot:        root,
		Native:             true,
		ImplementerRouting: json.RawMessage(`{"agent":"claude"}`),
		ReviewerRouting:    json.RawMessage(`{"model":"test/model"}`),
	})
	if err != nil {
		t.Fatalf("a native item was refused for a project workspace default: %v", err)
	}
}

func TestAnOptionTheAgentDoesNotOfferIsRefused(t *testing.T) {
	api, root := factoryAgentRouteAPI(t, factoryRoutingModelConfig(),
		externalAgentsAnswer(true, map[string]any{"claude": claudeWithOptions()}))
	err := api.factoryValidateRoutes(context.Background(), FactoryConfig{
		ProjectRoot:        root,
		ImplementerRouting: json.RawMessage(`{"agent":"claude","options":{"model":"opus"}}`),
		ReviewerRouting:    json.RawMessage(`{"model":"test/model"}`),
	})
	if !errors.Is(err, errFactoryConfig) || err == nil ||
		!strings.Contains(err.Error(), `Claude Code does not offer model "opus"`) {
		t.Fatalf("error = %v, want the unoffered option refused by name", err)
	}
	// An offered option is accepted.
	if err := api.factoryValidateRoutes(context.Background(), FactoryConfig{
		ProjectRoot:        root,
		ImplementerRouting: json.RawMessage(`{"agent":"claude","options":{"model":"haiku","effort":"low"}}`),
		ReviewerRouting:    json.RawMessage(`{"model":"test/model"}`),
	}); err != nil {
		t.Fatalf("an offered option was refused: %v", err)
	}
}

func TestAnAgentThatListedNoOptionsAcceptsThem(t *testing.T) {
	api, root := factoryAgentRouteAPI(t, factoryRoutingModelConfig(),
		externalAgentsAnswer(true, map[string]any{"claude": claudeEntry()}))
	err := api.factoryValidateRoutes(context.Background(), FactoryConfig{
		ProjectRoot:        root,
		ImplementerRouting: json.RawMessage(`{"agent":"claude","options":{"model":"haiku"}}`),
		ReviewerRouting:    json.RawMessage(`{"model":"test/model"}`),
	})
	if err != nil {
		t.Fatalf("an agent that listed no options refused one: %v", err)
	}
}

func TestProjectDefaultsRefuseAnAgentRoute(t *testing.T) {
	err := factoryValidateDefaults(&FactoryDefaults{
		ImplementerRouting: json.RawMessage(`{"agent":"claude"}`),
	})
	if err == nil || !strings.Contains(err.Error(), "must name a model; an external agent is chosen on the work item") {
		t.Fatalf("error = %v, want the defaults refusal", err)
	}
}

func TestAnEscalationFallbackRefusesAnAgentRoute(t *testing.T) {
	d := &FactoryDefaults{
		Escalation: &FactoryEscalation{ImplementerFallback: json.RawMessage(`{"agent":"claude"}`)},
	}
	if err := factoryValidateDefaults(d); err == nil ||
		!strings.Contains(err.Error(), "must name a model; an external agent is chosen on the work item") {
		t.Fatalf("defaults error = %v, want the escalation refusal", err)
	}

	api, root := factoryAgentRouteAPI(t, factoryRoutingModelConfig(),
		externalAgentsAnswer(true, map[string]any{"claude": claudeEntry()}))
	err := api.factoryValidateRoutes(context.Background(), FactoryConfig{
		ProjectRoot:        root,
		ImplementerRouting: json.RawMessage(`{"model":"test/model"}`),
		ReviewerRouting:    json.RawMessage(`{"model":"test/model"}`),
		Escalation:         &FactoryEscalation{ImplementerFallback: json.RawMessage(`{"agent":"claude"}`)},
	})
	if !errors.Is(err, errFactoryConfig) || err == nil {
		t.Fatalf("error = %v, want a configuration refusal", err)
	}
	var refusal *factoryRefusal
	if !errors.As(err, &refusal) || refusal.Field != "config.escalation" {
		t.Fatalf("error = %v, want the refusal under config.escalation", err)
	}
	if !strings.Contains(err.Error(), "must name a model; an external agent is chosen on the work item") {
		t.Fatalf("error = %v, want the defaults wording", err)
	}
}

func TestTheBulkRouteChangeRefusesAnAgent(t *testing.T) {
	api, _ := factoryAgentRouteAPI(t, factoryRoutingModelConfig(), nil)
	err := api.factoryValidateRouteSelection(context.Background(), factoryRouteSelection{
		implementer:    json.RawMessage(`{"agent":"claude"}`),
		hasImplementer: true,
	})
	if !errors.Is(err, errFactoryConfig) || err == nil ||
		!strings.Contains(err.Error(), "an external agent is set on named items with set_route, not on every item in flight") {
		t.Fatalf("error = %v, want the bulk route refusal", err)
	}
}

func TestAnAgentRouteSendsNoModelRouting(t *testing.T) {
	if got := factoryWorkerRoute(json.RawMessage(`{"agent":"claude","options":{"model":"haiku"}}`), "implementer"); got != nil {
		t.Fatalf("factoryWorkerRoute = %s, want nil", got)
	}
}

func TestReportsAreStructuredOnTheReviewersRoute(t *testing.T) {
	i := loopItem()
	i.Approvals[0].Config.ImplementerRouting = json.RawMessage(`{"agent":"claude","options":{"model":"haiku"}}`)
	i.Approvals[0].Config.ReviewerRouting = json.RawMessage(`{"model":"test/reviewer"}`)
	w := &factoryWorkers{}
	for _, tc := range []struct {
		name string
		kind string
		role string
	}{
		{"implementer turn", "implement", "implementer"},
		{"reviewer turn", "review", "reviewer"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := w.factorySynthRequest(context.Background(), i, FactoryEffect{
				ID: "op-1", Kind: tc.kind, ApprovalRevision: 1, ExpectedBase: "base", ExpectedHead: "head",
			}, FactoryWorker{Role: tc.role}, factoryTurnOutput{})
			want := `{"model":"test/reviewer","role":"reviewer"}`
			if string(req.Routing) != want {
				t.Fatalf("routing = %s, want %s", req.Routing, want)
			}
		})
	}
}

func TestEffectiveRouteNamesTheAgent(t *testing.T) {
	route := json.RawMessage(`{"agent":"claude","options":{"model":"haiku","effort":"low"}}`)
	got := factoryEffectiveRoute(route, "implementer", factoryModelConfig{})
	if got == nil {
		t.Fatal("effective route = nil")
	}
	if got.Agent != "claude" || got.Model != "" {
		t.Fatalf("effective route = %+v, want the agent and no model", got)
	}
	if len(got.Options) != 2 || got.Options["model"] != "haiku" || got.Options["effort"] != "low" {
		t.Fatalf("effective route options = %v", got.Options)
	}
}

func TestSetRouteFromAModelToAnAgentAppendsAnApproval(t *testing.T) {
	i := loopItem()
	i.Approvals[0].Config.ImplementerRouting = json.RawMessage(`{"model":"test/model"}`)
	p := &factoryPrincipal{ClientID: "studio", Action: "set_route"}
	if err := factoryApplySetRoute(&i, FactoryCommand{
		Kind:               "set_route",
		ImplementerRouting: json.RawMessage(`{"agent":"claude","options":{"model":"haiku","effort":"low"}}`),
	}, p, time.Date(2026, 11, 12, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatalf("set_route: %v", err)
	}
	if len(i.Approvals) != 2 {
		t.Fatalf("approvals = %d, want 2", len(i.Approvals))
	}
	var found bool
	for _, event := range i.History {
		if event.Kind != "route_changed" {
			continue
		}
		found = true
		if !strings.Contains(event.Message, "test/model") || !strings.Contains(event.Message, "claude (haiku, low)") {
			t.Fatalf("event message = %q, want both routes named", event.Message)
		}
	}
	if !found {
		t.Fatal("no route_changed event was journalled")
	}
}
