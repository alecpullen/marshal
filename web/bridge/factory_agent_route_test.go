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

// claudeEntryWithAskMode is claudeEntry with a mode for asking first, which an
// agent needs to review.
func claudeEntryWithAskMode() map[string]any {
	entry := claudeEntry()
	entry["askMode"] = "ask"
	return entry
}

func TestAReviewerRouteMayNameAnAgent(t *testing.T) {
	api, root := factoryAgentRouteAPI(t, factoryRoutingModelConfig(),
		externalAgentsAnswer(true, map[string]any{"claude": claudeEntryWithAskMode()}))
	err := api.factoryValidateRoutes(context.Background(), FactoryConfig{
		ProjectRoot:        root,
		ImplementerRouting: json.RawMessage(`{"model":"test/model"}`),
		ReviewerRouting:    json.RawMessage(`{"agent":"claude","options":{"model":"haiku"}}`),
	})
	if err != nil {
		t.Fatalf("a reviewer agent route was refused: %v", err)
	}
}

func TestAFollowUpRouteMayNameAnAgent(t *testing.T) {
	api, root := factoryAgentRouteAPI(t, factoryRoutingModelConfig(),
		externalAgentsAnswer(true, map[string]any{"claude": claudeEntryWithAskMode()}))
	err := api.factoryValidateRoutes(context.Background(), FactoryConfig{
		ProjectRoot:             root,
		ImplementerRouting:      json.RawMessage(`{"model":"test/model"}`),
		ReviewerRouting:         json.RawMessage(`{"model":"test/model"}`),
		FollowUpReviewerRouting: json.RawMessage(`{"agent":"claude"}`),
	})
	if err != nil {
		t.Fatalf("a follow-up reviewer agent route was refused: %v", err)
	}
}

func TestAnAgentThatCannotAskFirstMayNotReview(t *testing.T) {
	api, root := factoryAgentRouteAPI(t, factoryRoutingModelConfig(),
		externalAgentsAnswer(true, map[string]any{"claude": claudeEntry()}))
	valid := json.RawMessage(`{"model":"test/model"}`)
	agent := json.RawMessage(`{"agent":"claude"}`)
	want := "Claude Code has no mode for asking first, so it cannot review"
	for _, tc := range []struct {
		name string
		conf FactoryConfig
	}{
		{
			name: "reviewer",
			conf: FactoryConfig{ProjectRoot: root, ImplementerRouting: valid, ReviewerRouting: agent},
		},
		{
			name: "follow-up reviewer",
			conf: FactoryConfig{ProjectRoot: root, ImplementerRouting: valid, ReviewerRouting: valid, FollowUpReviewerRouting: agent},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := api.factoryValidateRoutes(context.Background(), tc.conf)
			if !errors.Is(err, errFactoryConfig) || err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("error = %v, want %q", err, want)
			}
		})
	}
	// The same agent is an implementer, which needs no mode for asking first.
	if err := api.factoryValidateRoutes(context.Background(), FactoryConfig{
		ProjectRoot:        root,
		ImplementerRouting: agent,
		ReviewerRouting:    valid,
	}); err != nil {
		t.Fatalf("an implementer agent route was refused: %v", err)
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

func TestReportRouteOrder(t *testing.T) {
	agent := json.RawMessage(`{"agent":"claude"}`)
	implementerModel := json.RawMessage(`{"model":"test/implementer"}`)
	reviewerModel := json.RawMessage(`{"model":"test/reviewer"}`)
	followUpModel := json.RawMessage(`{"model":"test/followup"}`)
	for _, tc := range []struct {
		name string
		conf FactoryConfig
		want string
	}{
		{
			name: "implementer alone",
			conf: FactoryConfig{ImplementerRouting: implementerModel},
			want: `{"model":"test/implementer","role":"implementer"}`,
		},
		{
			name: "reviewer alone",
			conf: FactoryConfig{ImplementerRouting: agent, ReviewerRouting: reviewerModel},
			want: `{"model":"test/reviewer","role":"reviewer"}`,
		},
		{
			name: "follow-up alone",
			conf: FactoryConfig{ImplementerRouting: agent, ReviewerRouting: agent, FollowUpReviewerRouting: followUpModel},
			want: `{"model":"test/followup","role":"reviewer"}`,
		},
		{
			name: "all three",
			conf: FactoryConfig{ImplementerRouting: implementerModel, ReviewerRouting: reviewerModel, FollowUpReviewerRouting: followUpModel},
			want: `{"model":"test/implementer","role":"implementer"}`,
		},
		{
			name: "none",
			conf: FactoryConfig{ImplementerRouting: agent, ReviewerRouting: agent, FollowUpReviewerRouting: agent},
			want: "",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := string(factoryReportRoute(tc.conf))
			if got != tc.want {
				t.Fatalf("factoryReportRoute = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAllAgentRoutesNeedADefaultModel(t *testing.T) {
	noDefault := map[string]any{
		"providers": map[string]any{"test": map[string]any{"type": "openai_compatible", "hasKey": true}},
		"models":    map[string]any{},
	}
	api, root := factoryAgentRouteAPI(t, noDefault,
		externalAgentsAnswer(true, map[string]any{"claude": claudeEntryWithAskMode()}))
	agent := json.RawMessage(`{"agent":"claude"}`)
	conf := FactoryConfig{
		ProjectRoot:             root,
		ImplementerRouting:      agent,
		ReviewerRouting:         agent,
		FollowUpReviewerRouting: agent,
	}
	err := api.factoryValidateRoutes(context.Background(), conf)
	if !errors.Is(err, errFactoryConfig) || err == nil ||
		!strings.Contains(err.Error(), "a Marshal model is needed to structure the reports; set a default model") {
		t.Fatalf("error = %v, want the default-model refusal", err)
	}
	var refusal *factoryRefusal
	if !errors.As(err, &refusal) || refusal.Field != "config.reviewerRouting" {
		t.Fatalf("error = %v, want the refusal under config.reviewerRouting", err)
	}

	withDefault := map[string]any{
		"providers": map[string]any{"test": map[string]any{"type": "openai_compatible", "hasKey": true}},
		"models":    map[string]any{"default": "test/model"},
	}
	api, root = factoryAgentRouteAPI(t, withDefault,
		externalAgentsAnswer(true, map[string]any{"claude": claudeEntryWithAskMode()}))
	conf.ProjectRoot = root
	if err := api.factoryValidateRoutes(context.Background(), conf); err != nil {
		t.Fatalf("all-agent routes with a default model were refused: %v", err)
	}
}

// TestAPoolRouteStructuresTheReports pins V7 when the implementer's route is a
// selected pool: the pool's routes stand for the implementer's, so the first of
// them that names a model structures the report, and an all-agent item with a
// pool selected is refused only when the host names no default model either.
func TestAPoolRouteStructuresTheReports(t *testing.T) {
	agent := json.RawMessage(`{"agent":"claude"}`)
	conf := FactoryConfig{
		ImplementerRouting: agent,
		ReviewerRouting:    agent,
	}
	got := string(factoryReportRouteWithPool(conf, []FactoryProviderPoolRoute{{Model: "test/alpha", Thinking: "high"}}))
	if want := `{"model":"test/alpha","thinking":"high","role":"implementer"}`; got != want {
		t.Fatalf("factoryReportRouteWithPool = %q, want %q", got, want)
	}

	f := newFactoryPoolFixture(t)
	api, ok := f.api.(*factoryAPI)
	if !ok {
		t.Fatalf("factory API is %T, not *factoryAPI", f.api)
	}
	f.agent.results["config/external_agents"] = externalAgentsAnswer(true, map[string]any{"claude": claudeEntryWithAskMode()})
	poolConf := FactoryConfig{
		ProjectRoot:             f.root,
		ImplementerPool:         "pilot",
		ReviewerRouting:         agent,
		FollowUpReviewerRouting: agent,
	}
	if err := api.factoryValidateRoutes(context.Background(), poolConf); err != nil {
		t.Fatalf("a pool whose routes name models structures the reports, but the config was refused: %v", err)
	}

	// The pool's routes are Marshal models, so the pool itself structures the
	// reports and an all-agent item on it needs no default model: the route
	// factorySynthRequest sends is the pool's first route, not the host's slots.
	noDefault := factoryPoolModelConfig()
	noDefault["models"] = map[string]any{}
	f.agent.results["config/get"] = noDefault
	if err := api.factoryValidateRoutes(context.Background(), poolConf); err != nil {
		t.Fatalf("an all-agent item on a pool of models was refused: %v", err)
	}
	got = string(factoryReportRouteWithPool(poolConf, []FactoryProviderPoolRoute{
		{Model: "alpha/model", Thinking: "high"},
		{Model: "beta/model"},
	}))
	if want := `{"model":"alpha/model","thinking":"high","role":"implementer"}`; got != want {
		t.Fatalf("report route = %q, want the pool's first route %q", got, want)
	}
}

func TestSetRouteMovesAReviewerToAnAgent(t *testing.T) {
	i := loopItem()
	i.Approvals[0].Config.ImplementerRouting = json.RawMessage(`{"model":"test/implementer"}`)
	i.Approvals[0].Config.ReviewerRouting = json.RawMessage(`{"model":"test/reviewer"}`)
	p := &factoryPrincipal{ClientID: "studio", Action: "set_route"}
	if err := factoryApplySetRoute(&i, FactoryCommand{
		Kind:            "set_route",
		ReviewerRouting: json.RawMessage(`{"agent":"claude","options":{"model":"haiku","effort":"low"}}`),
	}, p, time.Date(2026, 11, 12, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatalf("set_route: %v", err)
	}
	if len(i.Approvals) != 2 {
		t.Fatalf("approvals = %d, want 2", len(i.Approvals))
	}
	if string(i.Approvals[1].Config.ImplementerRouting) != `{"model":"test/implementer"}` {
		t.Fatalf("implementer route = %s, want it left alone", i.Approvals[1].Config.ImplementerRouting)
	}
	var found bool
	for _, event := range i.History {
		if event.Kind != "route_changed" {
			continue
		}
		found = true
		if !strings.Contains(event.Message, "test/reviewer") || !strings.Contains(event.Message, "claude (haiku, low)") {
			t.Fatalf("event message = %q, want both routes named", event.Message)
		}
	}
	if !found {
		t.Fatal("no route_changed event was journalled")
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

// agentRouteCommand puts the implementer on Claude Haiku.
func agentRouteCommand() FactoryCommand {
	return FactoryCommand{Kind: "set_route", ImplementerRouting: json.RawMessage(`{"agent":"claude","options":{"model":"haiku"}}`)}
}

func modelRouteCommand() FactoryCommand {
	return FactoryCommand{Kind: "set_route", ImplementerRouting: json.RawMessage(`{"model":"test/model"}`)}
}

func attendedItem() FactoryItem {
	i := loopItem()
	i.Approvals[0].Config.ImplementerRouting = json.RawMessage(`{"model":"test/model"}`)
	i.Approvals[0].Config.ImplementerAuto = false
	return i
}

func mustSetRoute(t *testing.T, i *FactoryItem, c FactoryCommand, p *factoryPrincipal) FactoryConfig {
	t.Helper()
	if err := factoryApplySetRoute(i, c, p, time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatalf("set_route: %v", err)
	}
	return i.Approvals[len(i.Approvals)-1].Config
}

// TestAPersonsSwitchToAnAgentRunsUnattended pins that a person who puts an
// approved item on an agent gets a builder that does not stop at its first
// command, and that the change is still only a route's.
func TestAPersonsSwitchToAnAgentRunsUnattended(t *testing.T) {
	i := attendedItem()
	if conf := mustSetRoute(t, &i, agentRouteCommand(), &factoryPrincipal{}); !conf.ImplementerAuto {
		t.Fatal("the switch left Auto off")
	}
	if !factoryRevisionsAlike(i, 1, 2) {
		t.Fatal("the switch reads as a change to the approved work")
	}
	if got := i.History[len(i.History)-1].Message; !strings.Contains(got, "the implementer runs unattended") {
		t.Fatalf("event message = %q, want it to say the implementer runs unattended", got)
	}
}

// TestStatingTheAgentAgainRunsUnattended covers an item put on an agent before
// a switch turned Auto on.
func TestStatingTheAgentAgainRunsUnattended(t *testing.T) {
	i := attendedItem()
	i.Approvals[0].Config.ImplementerRouting = agentRouteCommand().ImplementerRouting
	if conf := mustSetRoute(t, &i, agentRouteCommand(), &factoryPrincipal{}); !conf.ImplementerAuto || len(i.Approvals) != 2 {
		t.Fatalf("auto = %v with %d approvals, want Auto on in a second one", conf.ImplementerAuto, len(i.Approvals))
	}
	mustSetRoute(t, &i, agentRouteCommand(), &factoryPrincipal{})
	if len(i.Approvals) != 2 {
		t.Fatalf("approvals = %d, want nothing appended the third time", len(i.Approvals))
	}
}

func TestAClientsSwitchToAnAgentKeepsAuto(t *testing.T) {
	i := attendedItem()
	p := &factoryPrincipal{ClientID: "client", Action: "set_route"}
	if conf := mustSetRoute(t, &i, agentRouteCommand(), p); conf.ImplementerAuto {
		t.Fatal("a client's switch turned Auto on")
	}
}

func TestLeavingAnAgentRestoresTheItemsAuto(t *testing.T) {
	for _, was := range []bool{false, true} {
		i := attendedItem()
		i.Approvals[0].Config.ImplementerAuto = was
		mustSetRoute(t, &i, agentRouteCommand(), &factoryPrincipal{})
		if conf := mustSetRoute(t, &i, modelRouteCommand(), &factoryPrincipal{}); conf.ImplementerAuto != was {
			t.Fatalf("auto after leaving the agent = %v, want the approved %v", conf.ImplementerAuto, was)
		}
		if !factoryRevisionsAlike(i, 1, 3) {
			t.Fatal("moving to an agent and back reads as a change to the approved work")
		}
	}
}

// TestARetryThatRestatesTheAgentKeepsAuto pins that a retry form, which sends
// the route in force, does not decide Auto.
func TestARetryThatRestatesTheAgentKeepsAuto(t *testing.T) {
	i := attendedItem()
	i.Approvals[0].Config.ImplementerRouting = agentRouteCommand().ImplementerRouting
	appended, err := factoryAppendRouteOnlyApproval(&i, agentRouteCommand(), false, factoryRouteAutoMoved, time.Now())
	if err != nil || appended {
		t.Fatalf("appended = %v, err = %v, want nothing", appended, err)
	}
}

// TestTheFactorysOwnMovesKeepAuto pins that a fallback off an agent and the
// move back leave an unattended item unattended.
func TestTheFactorysOwnMovesKeepAuto(t *testing.T) {
	i := attendedItem()
	mustSetRoute(t, &i, agentRouteCommand(), &factoryPrincipal{})
	for _, c := range []FactoryCommand{modelRouteCommand(), agentRouteCommand()} {
		if _, err := factoryAppendRouteOnlyApproval(&i, c, true, factoryRouteAutoKept, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if !i.Approvals[len(i.Approvals)-1].Config.ImplementerAuto {
		t.Fatal("the item came back to its agent without Auto")
	}
}

// TestAutoAloneIsNotARouteChange pins that Auto on a Marshal model is part of
// what was approved.
func TestAutoAloneIsNotARouteChange(t *testing.T) {
	i := attendedItem()
	next := i.Approvals[0]
	next.Revision, next.RouteOnly = 2, true
	next.Config = factoryCloneConfig(next.Config)
	next.Config.ImplementerAuto = true
	if factoryApprovalRouteOnlyStep(i.Approvals[0], next) {
		t.Fatal("turning Auto on for a Marshal model passed as a route change")
	}
}
