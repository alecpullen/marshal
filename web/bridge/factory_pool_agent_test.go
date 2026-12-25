package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// TestPoolRouteNamesAnAgent pins which pool routes name an external agent, the
// agent and options each reads as, and the routing object a pinned route is
// written as.
func TestPoolRouteNamesAnAgent(t *testing.T) {
	tests := []struct {
		name     string
		route    FactoryProviderPoolRoute
		ok       bool
		agent    string
		options  map[string]string
		routing  string
		hasAgent bool
	}{
		{
			name:     "model only",
			route:    FactoryProviderPoolRoute{Model: "agent:claude/haiku"},
			ok:       true,
			agent:    "claude",
			options:  map[string]string{"model": "haiku"},
			routing:  `{"agent":"claude","options":{"model":"haiku"}}`,
			hasAgent: true,
		},
		{
			name:     "with effort",
			route:    FactoryProviderPoolRoute{Model: "agent:claude/haiku", Thinking: "low"},
			ok:       true,
			agent:    "claude",
			options:  map[string]string{"model": "haiku", "effort": "low"},
			routing:  `{"agent":"claude","options":{"effort":"low","model":"haiku"}}`,
			hasAgent: true,
		},
		{
			name:     "account keeps its at sign",
			route:    FactoryProviderPoolRoute{Model: "agent:claude@sam/haiku"},
			ok:       true,
			agent:    "claude@sam",
			options:  map[string]string{"model": "haiku"},
			routing:  `{"agent":"claude@sam","options":{"model":"haiku"}}`,
			hasAgent: true,
		},
		{
			name:     "model with a second slash",
			route:    FactoryProviderPoolRoute{Model: "agent:claude/deepseek/x"},
			ok:       true,
			agent:    "claude",
			options:  map[string]string{"model": "deepseek/x"},
			routing:  `{"agent":"claude","options":{"model":"deepseek/x"}}`,
			hasAgent: true,
		},
		{
			name:  "a Marshal model",
			route: FactoryProviderPoolRoute{Model: "openscale.so/deepseek/x"},
		},
		{
			name:  "a Marshal model with thinking",
			route: FactoryProviderPoolRoute{Model: "alpha/model", Thinking: "high"},
		},
		{
			name:  "no model",
			route: FactoryProviderPoolRoute{Model: "agent:claude"},
		},
		{
			name:  "no agent",
			route: FactoryProviderPoolRoute{Model: "agent:/haiku"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			agent, ok := factoryPoolAgentRoute(tt.route)
			if ok != tt.ok {
				t.Fatalf("ok = %v, want %v (agent %+v)", ok, tt.ok, agent)
			}
			if ok {
				if agent.Agent != tt.agent || !reflect.DeepEqual(agent.Options, tt.options) {
					t.Fatalf("agent = %+v, want %q with options %v", agent, tt.agent, tt.options)
				}
			}
			routing := factoryPoolAgentRouting(tt.route)
			if !tt.hasAgent {
				if routing != nil {
					t.Fatalf("routing = %s, want nil for a Marshal model", routing)
				}
			} else {
				var got, want any
				if err := json.Unmarshal(routing, &got); err != nil {
					t.Fatalf("routing %s is not JSON: %v", routing, err)
				}
				if err := json.Unmarshal([]byte(tt.routing), &want); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("routing = %s, want %s", routing, tt.routing)
				}
				// The routing object must read back as the same agent route,
				// so a pinned route and a pool route agree.
				back, ok := factoryAgentRouteOf(routing)
				if !ok || back.Agent != tt.agent {
					t.Fatalf("routing reads back as %+v, ok %v", back, ok)
				}
				if err := factoryAgentRouteShape(routing); err != nil {
					t.Fatalf("routing %s is refused by the shape rule: %v", routing, err)
				}
			}
		})
	}
	if factoryPoolHasAgent([]FactoryProviderPoolRoute{{Model: "alpha/model"}}) {
		t.Fatal("a pool of Marshal models reports an agent")
	}
	if !factoryPoolHasAgent([]FactoryProviderPoolRoute{{Model: "alpha/model"}, {Model: "agent:claude/haiku"}}) {
		t.Fatal("a pool with an agent route reports none")
	}
}

// TestPoolRoutePauses pins the names a pause of any of which stops a route:
// an agent route is paused by its agent and by its agent's model, and a
// Marshal model by its provider alone.
func TestPoolRoutePauses(t *testing.T) {
	cases := []struct {
		route FactoryProviderPoolRoute
		want  []string
	}{
		{FactoryProviderPoolRoute{Model: "agent:claude/haiku", Thinking: "low"}, []string{"agent:claude", "agent:claude/haiku"}},
		{FactoryProviderPoolRoute{Model: "agent:claude@sam/opus"}, []string{"agent:claude@sam", "agent:claude@sam/opus"}},
		{FactoryProviderPoolRoute{Model: "alpha/model"}, []string{"alpha"}},
		{FactoryProviderPoolRoute{Model: "openscale.so/deepseek/x"}, []string{"openscale.so"}},
		{FactoryProviderPoolRoute{Model: "bad"}, nil},
	}
	for _, c := range cases {
		if got := factoryPoolRoutePauses(c.route); !reflect.DeepEqual(got, c.want) {
			t.Fatalf("pauses of %+v = %v, want %v", c.route, got, c.want)
		}
	}
}

// TestHostSettingsKeepAnAgentPoolRoute pins that a pool holding an agent route
// and an order naming it is stored and read back, and that the same agent
// twice in one pool is refused by the existing duplicate-route rule.
func TestHostSettingsKeepAnAgentPoolRoute(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	settings := FactoryHostSettings{
		Lanes: 12,
		ProviderPools: []FactoryProviderPool{{
			Name: "pilot",
			Routes: []FactoryProviderPoolRoute{
				{Model: "agent:claude/haiku", Thinking: "low"},
				{Model: "alpha/model"},
			},
			Orders: map[string][]string{"normal": {"agent:claude/haiku", "alpha/model"}},
		}},
		ProviderBudgets: map[string]FactoryProviderBudget{
			"agent:claude": {Turns: 2, Requests: 2},
			"alpha":        {Turns: 4},
		},
	}
	if _, _, err := f.store.PutHostSettings(settings, ""); err != nil {
		t.Fatalf("put a pool with an agent route: %v", err)
	}
	kept, _, err := f.store.HostSettings()
	if err != nil {
		t.Fatal(err)
	}
	if len(kept.ProviderPools) != 1 || len(kept.ProviderPools[0].Routes) != 2 ||
		kept.ProviderPools[0].Routes[0].Model != "agent:claude/haiku" ||
		kept.ProviderPools[0].Routes[0].Thinking != "low" {
		t.Fatalf("stored pool = %+v", kept.ProviderPools)
	}
	if got := kept.ProviderPools[0].Orders["normal"]; !reflect.DeepEqual(got, []string{"agent:claude/haiku", "alpha/model"}) {
		t.Fatalf("stored order = %v", got)
	}

	twice := settings
	twice.ProviderPools = []FactoryProviderPool{{
		Name: "pilot",
		Routes: []FactoryProviderPoolRoute{
			{Model: "agent:claude/haiku"},
			{Model: "agent:claude/opus"},
		},
	}}
	if _, _, err := f.store.PutHostSettings(twice, ""); err == nil {
		t.Fatal("a pool naming the same agent twice was stored")
	}
}

// agentPoolFixture is the approver-account fixture with the host's pool "pilot"
// set to routes, budgets for the agent's provider and for alpha, and an answer
// for config/external_agents that says whether the project may run an agent.
func agentPoolFixture(t *testing.T, ps ProjectSettings, allowed bool, routes []FactoryProviderPoolRoute, budgets map[string]FactoryProviderBudget) (*factoryDefaultsFixture, *factoryAPI) {
	t.Helper()
	f := newApproverAccountFixture(t, ps)
	f.agent.results["config/external_agents"] = externalAgentsAnswer(allowed, map[string]any{
		"claude":     approverAccountEntry("Claude Agent", "other@example.com"),
		"claude@sam": approverAccountEntry("Claude Agent (Sam)", "sam@example.com"),
		"claude@bob": approverAccountEntry("Claude Agent (bob)", "bob@example.com"),
	})
	if budgets == nil {
		budgets = map[string]FactoryProviderBudget{
			"agent:claude": {Turns: 2, Requests: 2},
			"alpha":        {Turns: 4},
		}
	}
	if _, _, err := f.store.PutHostSettings(FactoryHostSettings{
		Lanes:           12,
		ProviderPools:   []FactoryProviderPool{{Name: "pilot", Routes: routes}},
		ProviderBudgets: budgets,
	}, ""); err != nil {
		t.Fatalf("seed host pool: %v", err)
	}
	api, ok := f.api.(*factoryAPI)
	if !ok {
		t.Fatalf("factory API is %T", f.api)
	}
	return f, api
}

var (
	agentPoolHaiku = FactoryProviderPoolRoute{Model: "agent:claude/haiku", Thinking: "low"}
	agentPoolAlpha = FactoryProviderPoolRoute{Model: "alpha/model"}
)

// TestAnAgentPoolRouteIsFrozenAtApproval pins that an approval keeps an agent
// route of the implementer's pool, in its pool order and as the host wrote it,
// when the project may run the agent.
func TestAnAgentPoolRouteIsFrozenAtApproval(t *testing.T) {
	f, api := agentPoolFixture(t, ProjectSettings{}, true, []FactoryProviderPoolRoute{agentPoolHaiku, agentPoolAlpha}, nil)
	conf := FactoryConfig{ProjectRoot: f.root, ImplementerPool: "pilot"}
	implementer, reviewer, err := api.factoryFreezeProviderPools(context.Background(), conf, nil)
	if err != nil {
		t.Fatalf("freeze: %v", err)
	}
	if reviewer != nil {
		t.Fatalf("reviewer pool = %+v, want none", reviewer)
	}
	if !reflect.DeepEqual(implementer, []FactoryProviderPoolRoute{agentPoolHaiku, agentPoolAlpha}) {
		t.Fatalf("frozen implementer routes = %+v", implementer)
	}
}

// TestAnAgentPoolRouteIsLeftOutWhereItMayNotRun pins that an agent route the
// project may not run is left out of the approval, and the pool's model stays.
func TestAnAgentPoolRouteIsLeftOutWhereItMayNotRun(t *testing.T) {
	f, api := agentPoolFixture(t, ProjectSettings{}, false, []FactoryProviderPoolRoute{agentPoolHaiku, agentPoolAlpha}, nil)
	conf := FactoryConfig{ProjectRoot: f.root, ImplementerPool: "pilot"}
	implementer, _, err := api.factoryFreezeProviderPools(context.Background(), conf, nil)
	if err != nil {
		t.Fatalf("freeze: %v", err)
	}
	if !reflect.DeepEqual(implementer, []FactoryProviderPoolRoute{agentPoolAlpha}) {
		t.Fatalf("frozen implementer routes = %+v, want only the model", implementer)
	}
}

// TestAPoolOfOnlyARefusedAgentIsRefused pins that a pool whose only route is a
// refused agent is refused at approval, with the agent's own reason in it.
func TestAPoolOfOnlyARefusedAgentIsRefused(t *testing.T) {
	f, api := agentPoolFixture(t, ProjectSettings{}, false, []FactoryProviderPoolRoute{agentPoolHaiku}, nil)
	conf := FactoryConfig{ProjectRoot: f.root, ImplementerPool: "pilot"}
	_, _, err := api.factoryFreezeProviderPools(context.Background(), conf, nil)
	if !errors.Is(err, errFactoryConfig) {
		t.Fatalf("error = %v, want a configuration refusal", err)
	}
	_, refusedErr := api.fleet.checkExternalAgent(context.Background(), f.root, "claude", "")
	var refused ErrSpawnAgent
	if !errors.As(refusedErr, &refused) {
		t.Fatalf("the agent check did not refuse: %v", refusedErr)
	}
	if !strings.Contains(err.Error(), refused.Message) {
		t.Fatalf("refusal %q does not carry the agent's own reason %q", err, refused.Message)
	}
}

// TestAnAgentIsLeftOutOfTheReviewerPool pins that a reviewer's pool never takes
// an agent route, and a reviewer pool of agents alone is refused.
func TestAnAgentIsLeftOutOfTheReviewerPool(t *testing.T) {
	f, api := agentPoolFixture(t, ProjectSettings{}, true, []FactoryProviderPoolRoute{agentPoolHaiku, agentPoolAlpha}, nil)
	ctx := context.Background()
	modelConfig, err := api.factoryModelConfigFor(ctx)
	if err != nil {
		t.Fatal(err)
	}
	conf := FactoryConfig{ProjectRoot: f.root, ReviewerPool: "pilot"}
	routes, err := api.factoryResolvePoolRoutes(ctx, modelConfig, conf, "pilot", "config.reviewerPool", "reviewer")
	if err != nil {
		t.Fatalf("resolve reviewer pool: %v", err)
	}
	if !reflect.DeepEqual(routes, []FactoryProviderPoolRoute{agentPoolAlpha}) {
		t.Fatalf("reviewer routes = %+v, want only the model", routes)
	}
	if _, _, err := f.store.PutHostSettings(FactoryHostSettings{
		Lanes:           12,
		ProviderPools:   []FactoryProviderPool{{Name: "agents", Routes: []FactoryProviderPoolRoute{agentPoolHaiku}}},
		ProviderBudgets: map[string]FactoryProviderBudget{"agent:claude": {Turns: 2, Requests: 2}},
	}, ""); err != nil {
		t.Fatal(err)
	}
	_, err = api.factoryResolvePoolRoutes(ctx, modelConfig, conf, "agents", "config.reviewerPool", "reviewer")
	if !errors.Is(err, errFactoryConfig) || !strings.Contains(err.Error(), "may review") {
		t.Fatalf("an agents-only reviewer pool = %v, want a refusal that no route may review", err)
	}
}

// TestAnAgentPoolRouteUsesTheApproversAccount pins that in a project whose work
// uses the approver's account, the agent route is written with that account's
// name, and is left out for an approver who has none.
func TestAnAgentPoolRouteUsesTheApproversAccount(t *testing.T) {
	f, api := agentPoolFixture(t, ProjectSettings{AgentAccount: contract.AgentAccountApprover}, true,
		[]FactoryProviderPoolRoute{agentPoolHaiku, agentPoolAlpha}, nil)
	conf := FactoryConfig{ProjectRoot: f.root, ImplementerPool: "pilot"}
	sam := &Actor{Kind: ActorPerson, Name: "sam@example.com"}
	implementer, _, err := api.factoryFreezeProviderPools(context.Background(), conf, sam)
	if err != nil {
		t.Fatalf("freeze as sam: %v", err)
	}
	want := []FactoryProviderPoolRoute{{Model: "agent:claude@sam/haiku", Thinking: "low"}, agentPoolAlpha}
	if !reflect.DeepEqual(implementer, want) {
		t.Fatalf("routes as sam = %+v, want %+v", implementer, want)
	}

	nobody := &Actor{Kind: ActorPerson, Name: "nobody@example.com"}
	implementer, _, err = api.factoryFreezeProviderPools(context.Background(), conf, nobody)
	if err != nil {
		t.Fatalf("freeze as nobody: %v", err)
	}
	if !reflect.DeepEqual(implementer, []FactoryProviderPoolRoute{agentPoolAlpha}) {
		t.Fatalf("routes as nobody = %+v, want the agent left out", implementer)
	}
}

// TestAnAgentPoolRouteFollowsPeople pins that a provider's people list applies
// to an agent route: the agent is open to the people it names, and no one else.
func TestAnAgentPoolRouteFollowsPeople(t *testing.T) {
	budgets := map[string]FactoryProviderBudget{
		"agent:claude": {Turns: 2, Requests: 2, People: []string{"sam@example.com"}},
		"alpha":        {Turns: 4},
	}
	f, api := agentPoolFixture(t, ProjectSettings{}, true, []FactoryProviderPoolRoute{agentPoolHaiku, agentPoolAlpha}, budgets)
	conf := FactoryConfig{ProjectRoot: f.root, ImplementerPool: "pilot"}
	bob := &Actor{Kind: ActorPerson, Name: "bob@example.com"}
	implementer, _, err := api.factoryFreezeProviderPools(context.Background(), conf, bob)
	if err != nil {
		t.Fatalf("freeze as bob: %v", err)
	}
	if !reflect.DeepEqual(implementer, []FactoryProviderPoolRoute{agentPoolAlpha}) {
		t.Fatalf("routes as bob = %+v, want the agent left out", implementer)
	}
	sam := &Actor{Kind: ActorPerson, Name: "sam@example.com"}
	implementer, _, err = api.factoryFreezeProviderPools(context.Background(), conf, sam)
	if err != nil {
		t.Fatalf("freeze as sam: %v", err)
	}
	if !reflect.DeepEqual(implementer, []FactoryProviderPoolRoute{agentPoolHaiku, agentPoolAlpha}) {
		t.Fatalf("routes as sam = %+v, want both", implementer)
	}
}

// TestReportsSkipAnAgentPoolRoute pins that a pool's agent route does not
// structure a report: the first Marshal model of the pool does.
func TestReportsSkipAnAgentPoolRoute(t *testing.T) {
	conf := FactoryConfig{}
	withAgent := string(factoryReportRouteWithPool(conf, []FactoryProviderPoolRoute{agentPoolHaiku, {Model: "test/alpha", Thinking: "high"}}))
	alone := string(factoryReportRouteWithPool(conf, []FactoryProviderPoolRoute{{Model: "test/alpha", Thinking: "high"}}))
	if withAgent == "" || withAgent != alone {
		t.Fatalf("report with an agent route = %q, want the model's %q", withAgent, alone)
	}
	if got := factoryReportRouteWithPool(conf, []FactoryProviderPoolRoute{agentPoolHaiku}); got != nil {
		t.Fatalf("an agents-only pool structured a report: %s", got)
	}
}

// agentScheduleRoutes is a pool whose first route is an agent and whose second
// is a Marshal model, the order a pool with an agent in front takes.
func agentScheduleRoutes() []FactoryProviderPoolRoute {
	return []FactoryProviderPoolRoute{agentPoolHaiku, {Model: "beta/model"}}
}

func agentScheduleSettings() FactoryHostSettings {
	return FactoryHostSettings{
		Lanes: 12,
		ProviderPools: []FactoryProviderPool{
			{Name: "pilot", Routes: agentScheduleRoutes()},
		},
		ProviderBudgets: map[string]FactoryProviderBudget{
			"agent:claude": {Turns: 2, Requests: 2},
			"beta":         {Turns: 4},
		},
	}
}

// TestPoolRouteSkipsAPausedAgent pins that a pause of the agent holds its agent
// route, and the pool falls to its model.
func TestPoolRouteSkipsAPausedAgent(t *testing.T) {
	clock := &safeClock{at: time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)}
	c := NewFactoryController(nil, nil, clock.now)
	c.pauseProvider("", &FactoryProviderLimitedError{Provider: "agent:claude", RetryAfter: 2 * time.Minute, Cause: errors.New("HTTP 429")})
	routes := agentScheduleRoutes()
	capacity := c.factoryPoolCapacityFor(routes, nil, agentScheduleSettings(), clock.now())
	if capacity["agent:claude"].Until.IsZero() {
		t.Fatalf("the agent's capacity after its pause is %+v, want its pause until", capacity["agent:claude"])
	}
	route, _, ok := factorySelectPoolRoute(plannedInOrder(routes), capacity, clock.now())
	if !ok || route.Model != "beta/model" {
		t.Fatalf("selected %+v/%v, want the model while the agent is paused", route, ok)
	}
}

// TestPoolRouteSkipsAPausedAgentModel pins that a pause of the agent's model
// holds only the route on that model.
func TestPoolRouteSkipsAPausedAgentModel(t *testing.T) {
	clock := &safeClock{at: time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)}
	c := NewFactoryController(nil, nil, clock.now)
	c.pauseProvider("", &FactoryProviderLimitedError{Provider: "agent:claude/haiku", RetryAfter: 2 * time.Minute, Cause: errors.New("HTTP 429")})
	routes := agentScheduleRoutes()
	capacity := c.factoryPoolCapacityFor(routes, nil, agentScheduleSettings(), clock.now())
	route, _, ok := factorySelectPoolRoute(plannedInOrder(routes), capacity, clock.now())
	if !ok || route.Model != "beta/model" {
		t.Fatalf("selected %+v/%v, want the model while the agent's model is paused", route, ok)
	}
	clock.advance(2*time.Minute + time.Second)
	capacity = c.factoryPoolCapacityFor(routes, nil, agentScheduleSettings(), clock.now())
	route, _, ok = factorySelectPoolRoute(plannedInOrder(routes), capacity, clock.now())
	if !ok || route.Model != "agent:claude/haiku" {
		t.Fatalf("after the model's pause lifted selected %+v/%v, want the agent route", route, ok)
	}
}

// TestPoolRouteSkipsAnAgentAtItsPlanThreshold pins that an agent's plan usage at
// the host's threshold holds its route, read under the agent's own name.
func TestPoolRouteSkipsAnAgentAtItsPlanThreshold(t *testing.T) {
	clock := &safeClock{at: time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)}
	usage := newPlanUsageStub(reading("agent:claude", "week", 0.98, 40*time.Minute, clock.at))
	c := NewFactoryController(nil, nil, clock.now)
	c.SetPlanUsage(usage.seam())
	routes := agentScheduleRoutes()
	capacity := c.factoryPoolCapacityFor(routes, nil, agentScheduleSettings(), clock.now())
	if !capacity["agent:claude"].Held {
		t.Fatalf("the agent's capacity at 98%% is %+v, want it held", capacity["agent:claude"])
	}
	route, _, ok := factorySelectPoolRoute(plannedInOrder(routes), capacity, clock.now())
	if !ok || route.Model != "beta/model" {
		t.Fatalf("selected %+v/%v, want the model while the agent is at its threshold", route, ok)
	}
}

// TestPoolWaitNamesThePausedAgent pins that when every route of a pool is
// paused, the wait names the agent whose pause lifts first.
func TestPoolWaitNamesThePausedAgent(t *testing.T) {
	clock := &safeClock{at: time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)}
	c := NewFactoryController(nil, nil, clock.now)
	c.pauseProvider("", &FactoryProviderLimitedError{Provider: "agent:claude", RetryAfter: 2 * time.Minute, Cause: errors.New("HTTP 429")})
	c.pauseProvider("", &FactoryProviderLimitedError{Provider: "beta", RetryAfter: 10 * time.Minute, Cause: errors.New("HTTP 429")})
	provider, until, waiting := c.poolProviderWait(agentScheduleRoutes(), clock.now())
	if !waiting || provider != "agent:claude" {
		t.Fatalf("wait = %q, %v, %v; want the paused agent", provider, until, waiting)
	}
	if !until.After(clock.now()) || until.After(clock.now().Add(3*time.Minute)) {
		t.Fatalf("the agent's wait lifts at %v, want about two minutes from now", until)
	}
}
