package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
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
	capacity := c.factoryPoolCapacityFor(routes, nil, agentScheduleSettings(), normalTier(), clock.now())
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
	capacity := c.factoryPoolCapacityFor(routes, nil, agentScheduleSettings(), normalTier(), clock.now())
	route, _, ok := factorySelectPoolRoute(plannedInOrder(routes), capacity, clock.now())
	if !ok || route.Model != "beta/model" {
		t.Fatalf("selected %+v/%v, want the model while the agent's model is paused", route, ok)
	}
	clock.advance(2*time.Minute + time.Second)
	capacity = c.factoryPoolCapacityFor(routes, nil, agentScheduleSettings(), normalTier(), clock.now())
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
	capacity := c.factoryPoolCapacityFor(routes, nil, agentScheduleSettings(), normalTier(), clock.now())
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
	provider, until, waiting := c.poolProviderWait(agentScheduleRoutes(), FactoryItem{}, clock.now())
	if !waiting || provider != "agent:claude" {
		t.Fatalf("wait = %q, %v, %v; want the paused agent", provider, until, waiting)
	}
	if !until.After(clock.now()) || until.After(clock.now().Add(3*time.Minute)) {
		t.Fatalf("the agent's wait lifts at %v, want about two minutes from now", until)
	}
}

// normalTier is the tier an ordinary turn runs at, for a host with no items.
func normalTier() func() string {
	return func() string { return contract.FactoryPriorityNormal }
}

// agentChoiceSettings is the pooled host with an agent route in front of a
// Marshal model, the order the agent takes first.
func agentChoiceSettings() FactoryHostSettings {
	return FactoryHostSettings{
		Lanes: 12,
		ProviderPools: []FactoryProviderPool{{
			Name:   "pilot",
			Routes: []FactoryProviderPoolRoute{agentPoolHaiku, {Model: "beta/model"}},
			Orders: map[string][]string{"normal": {"agent:claude/haiku", "beta/model"}},
		}},
		ProviderBudgets: map[string]FactoryProviderBudget{
			"agent:claude": {Turns: 2, Requests: 2},
			"beta":         {Turns: 4},
		},
	}
}

// agentChoiceItem journals one approved pooled item. Without spawned, its spawn
// is prepared and no worker exists. With it, the spawn is completed on
// spawnRoute (nil for a spawn that chose no route) and its worker is seated
// there, with one prepared implement turn.
func agentChoiceItem(t *testing.T, s *FactoryStore, name string, spawned bool, spawnRoute *FactoryProviderPoolRoute, now time.Time) FactoryItem {
	t.Helper()
	req := factoryReq()
	req.Config.ImplementerPool = "pilot"
	req.RequestID = "create-" + name
	req.Title = name
	req.Config.TargetBranch = "main"
	created, err := s.Create(req, now)
	if err != nil {
		t.Fatal(err)
	}
	spawnID := created.ID + "-1"
	w := FactoryWorker{AgentID: "worker-" + name, SessionID: "session-" + name, Role: "implementer", SpawnEffectID: spawnID}
	item, err := s.Update(created.ID, "shape-"+created.ID, created.Version, json.RawMessage(`{"shape":true}`), func(dst *FactoryItem) error {
		dst.State = "implementing"
		dst.Branch = "marshal/factory/" + created.ID
		dst.BaseSHA = "base"
		dst.ApprovedAt = now
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: now, ImplementerPoolRoutes: factoryClonePoolRoutes(agentChoiceSettings().ProviderPools[0].Routes)}}
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5}}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: created.ID + "-2", BaseSHA: "base", StartedAt: now}}
		spawn := FactoryEffect{ID: spawnID, Kind: "spawn", Status: "prepared", WorkerRole: "implementer", ApprovalRevision: 1, CreatedAt: now}
		if spawned {
			spawn.Status = "completed"
			spawn.Outcome = &FactoryOutcome{EffectID: spawnID, Confirmed: true, Worker: &w}
			spawn.PoolRoute = spawnRoute
			dst.Workers = []FactoryWorker{w}
			dst.Effects = []FactoryEffect{spawn, {ID: created.ID + "-2", Kind: "implement", Status: "prepared", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, ExpectedBase: "base", Worker: &w, CreatedAt: now}}
			return nil
		}
		dst.Effects = []FactoryEffect{spawn}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	return item
}

// agentChoiceController is a controller over the store that runs effects on a
// fake fleet, with the item's clock held still.
func agentChoiceController(t *testing.T, s *FactoryStore) (*FactoryController, *safeClock) {
	t.Helper()
	if _, _, err := s.PutHostSettings(agentChoiceSettings(), ""); err != nil {
		t.Fatal(err)
	}
	clock := &safeClock{at: time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)}
	fx := &poolFailoverEffects{obs: FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}}
	c := NewFactoryController(s, fx, clock.now)
	c.admitAfterRecovery()
	t.Cleanup(func() { c.Quiesce() })
	return c, clock
}

// dispatchAgentChoice dispatches one effect of item and returns the journal's
// item after the dispatch's own append.
func dispatchAgentChoice(t *testing.T, c *FactoryController, s *FactoryStore, item FactoryItem, id string) FactoryItem {
	t.Helper()
	var e FactoryEffect
	for _, cand := range item.Effects {
		if cand.ID == id {
			e = cand
		}
	}
	if e.ID == "" {
		t.Fatalf("effect %s is not on the item", id)
	}
	if err := c.dispatch(context.Background(), item, e); err != nil {
		t.Fatalf("dispatch %s: %v", id, err)
	}
	return getItem(t, s, item.ID)
}

func agentChoiceEffect(t *testing.T, item FactoryItem, id string) FactoryEffect {
	t.Helper()
	for _, e := range item.Effects {
		if e.ID == id {
			return e
		}
	}
	t.Fatalf("effect %s is not on the item", id)
	return FactoryEffect{}
}

// TestASpawnChoosesTheAgentFirstInItsOrder pins that a spawn of a pool with an
// agent route chooses the agent when it is first in the order, and records it.
func TestASpawnChoosesTheAgentFirstInItsOrder(t *testing.T) {
	store, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	c, clock := agentChoiceController(t, store)
	item := agentChoiceItem(t, store, "spawn-agent", false, nil, clock.now())
	got := dispatchAgentChoice(t, c, store, item, item.Effects[0].ID)
	route := agentChoiceEffect(t, got, item.Effects[0].ID).PoolRoute
	if route == nil || route.Model != "agent:claude/haiku" || route.Thinking != "low" {
		t.Fatalf("the spawn chose %+v, want the agent first in its order", route)
	}
}

// TestASpawnPassesOverAFullAgent pins that a spawn whose agent has no room takes
// the pool's next route, here a model.
func TestASpawnPassesOverAFullAgent(t *testing.T) {
	store, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	c, clock := agentChoiceController(t, store)
	c.pauseProvider("", &FactoryProviderLimitedError{Provider: "agent:claude", RetryAfter: 2 * time.Minute, Cause: errors.New("HTTP 429")})
	item := agentChoiceItem(t, store, "spawn-full", false, nil, clock.now())
	got := dispatchAgentChoice(t, c, store, item, item.Effects[0].ID)
	route := agentChoiceEffect(t, got, item.Effects[0].ID).PoolRoute
	if route == nil || route.Model != "beta/model" {
		t.Fatalf("the spawn chose %+v, want the model past the full agent", route)
	}
}

// TestASpawnWaitsWhenEveryRouteIsFull pins that a spawn with no route free stays
// prepared, as a turn does, and chooses nothing.
func TestASpawnWaitsWhenEveryRouteIsFull(t *testing.T) {
	store, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	c, clock := agentChoiceController(t, store)
	c.pauseProvider("", &FactoryProviderLimitedError{Provider: "agent:claude", RetryAfter: 2 * time.Minute, Cause: errors.New("HTTP 429")})
	c.pauseProvider("", &FactoryProviderLimitedError{Provider: "beta", RetryAfter: 2 * time.Minute, Cause: errors.New("HTTP 429")})
	item := agentChoiceItem(t, store, "spawn-wait", false, nil, clock.now())
	got := dispatchAgentChoice(t, c, store, item, item.Effects[0].ID)
	e := agentChoiceEffect(t, got, item.Effects[0].ID)
	if e.Status != "prepared" || e.PoolRoute != nil {
		t.Fatalf("a spawn with every route full is %s on %+v, want prepared with no route", e.Status, e.PoolRoute)
	}
}

// TestAPoolWithNoAgentChoosesNothingAtItsSpawn pins that a pool with no agent
// route leaves its spawn as it was: nothing is chosen there.
func TestAPoolWithNoAgentChoosesNothingAtItsSpawn(t *testing.T) {
	store, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, _, err := store.PutHostSettings(FactoryHostSettings{
		Lanes:           12,
		ProviderPools:   []FactoryProviderPool{{Name: "pilot", Routes: []FactoryProviderPoolRoute{{Model: "beta/model"}}}},
		ProviderBudgets: map[string]FactoryProviderBudget{"beta": {Turns: 4}},
	}, ""); err != nil {
		t.Fatal(err)
	}
	clock := &safeClock{at: time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)}
	fx := &poolFailoverEffects{obs: FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}}
	c := NewFactoryController(store, fx, clock.now)
	c.admitAfterRecovery()
	defer c.Quiesce()
	req := factoryReq()
	req.Config.ImplementerPool = "pilot"
	req.RequestID, req.Title, req.Config.TargetBranch = "create-model-pool", "model-pool", "main"
	created, err := store.Create(req, clock.now())
	if err != nil {
		t.Fatal(err)
	}
	item, err := store.Update(created.ID, "shape-"+created.ID, created.Version, json.RawMessage(`{"shape":true}`), func(dst *FactoryItem) error {
		dst.State = "implementing"
		dst.Branch = "marshal/factory/" + created.ID
		dst.BaseSHA = "base"
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: clock.now(), ImplementerPoolRoutes: []FactoryProviderPoolRoute{{Model: "beta/model"}}}}
		dst.Effects = []FactoryEffect{{ID: created.ID + "-1", Kind: "spawn", Status: "prepared", WorkerRole: "implementer", ApprovalRevision: 1, CreatedAt: clock.now()}}
		return nil
	}, clock.now())
	if err != nil {
		t.Fatal(err)
	}
	got := dispatchAgentChoice(t, c, store, item, item.Effects[0].ID)
	if e := agentChoiceEffect(t, got, item.Effects[0].ID); e.PoolRoute != nil {
		t.Fatalf("a pool with no agent chose %+v at its spawn", e.PoolRoute)
	}
}

// TestAnAgentWorkersTurnStaysOnItsAgent pins that a turn of a worker the pool
// started on an agent never moves to a model, even when the agent is full.
func TestAnAgentWorkersTurnStaysOnItsAgent(t *testing.T) {
	store, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	c, clock := agentChoiceController(t, store)
	seat := agentPoolHaiku
	item := agentChoiceItem(t, store, "agent-turn", true, &seat, clock.now())
	c.pauseProvider("", &FactoryProviderLimitedError{Provider: "agent:claude", RetryAfter: 2 * time.Minute, Cause: errors.New("HTTP 429")})
	got := dispatchAgentChoice(t, c, store, item, item.Effects[1].ID)
	if e := agentChoiceEffect(t, got, item.Effects[1].ID); e.PoolRoute != nil {
		t.Fatalf("an agent's turn ran on %+v while its agent was paused", e.PoolRoute)
	}
}

// TestAModelWorkersTurnNeverTakesTheAgent pins that a turn of a worker the pool
// started on a model never takes the agent, though the agent has room.
func TestAModelWorkersTurnNeverTakesTheAgent(t *testing.T) {
	store, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	c, clock := agentChoiceController(t, store)
	seat := FactoryProviderPoolRoute{Model: "beta/model"}
	item := agentChoiceItem(t, store, "model-turn", true, &seat, clock.now())
	got := dispatchAgentChoice(t, c, store, item, item.Effects[1].ID)
	route := agentChoiceEffect(t, got, item.Effects[1].ID).PoolRoute
	if route == nil || route.Model != "beta/model" {
		t.Fatalf("a model worker's turn chose %+v, want beta/model and never the agent", route)
	}
}

// TestAnAgentPoolTurnSendsNoModelRouting pins that a turn on an agent's route
// sends no model routing: the agent runs on the options it started with.
func TestAnAgentPoolTurnSendsNoModelRouting(t *testing.T) {
	agent := FactoryEffect{Kind: "implement", PoolRoute: &FactoryProviderPoolRoute{Model: "agent:claude/haiku", Thinking: "low"}}
	if raw := factoryWorkerTurnRoute(agent); raw != nil {
		t.Fatalf("an agent turn sent routing %s", raw)
	}
	model := FactoryEffect{Kind: "implement", PoolRoute: &FactoryProviderPoolRoute{Model: "beta/model"}}
	if raw := factoryWorkerTurnRoute(model); raw == nil {
		t.Fatal("a model turn sent no routing")
	}
}

// TestAPoolSpawnStartsTheAgentWithItsOptions pins that a spawn of a pool that
// chose an agent starts the session on that agent with its options, in Act
// without Auto.
func TestAPoolSpawnStartsTheAgentWithItsOptions(t *testing.T) {
	fx := newAgentWorkerFixture(t, externalAgentsAnswer(true, map[string]any{"claude": claudeEntry()}))
	approval := fx.factorySubagentWorkerFixture.approval(FactorySubagentSettings{}, FactorySubagentSettings{})
	approval.Config.ImplementerRouting = nil
	approval.Config.ImplementerAuto = false
	item := fx.item("pool-spawn", approval)
	item.Effects = []FactoryEffect{{ID: "spawn-1", Kind: "spawn", WorkerRole: "implementer", PoolRoute: &FactoryProviderPoolRoute{Model: "agent:claude/haiku", Thinking: "low"}}}
	worker, err := fx.f.SpawnFactoryWorker(context.Background(), item, "implementer", "spawn-1")
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	params := sentSessionNewParams(t, fx.factorySubagentWorkerFixture, worker.AgentID)
	if params["externalAgent"] != "claude" {
		t.Fatalf("session/new externalAgent = %v, want claude", params["externalAgent"])
	}
	options, _ := params["externalAgentOptions"].(map[string]any)
	if options["model"] != "haiku" || options["effort"] != "low" {
		t.Fatalf("session/new externalAgentOptions = %v, want model haiku and effort low", params["externalAgentOptions"])
	}
	policy, _ := params["policy"].(map[string]any)
	if policy["mode"] != "act" || policy["auto"] != false {
		t.Fatalf("session/new policy = %v, want act with Auto off", params["policy"])
	}
	if worker.Agent != "claude (haiku, low)" {
		t.Fatalf("worker agent = %q, want the agent's label", worker.Agent)
	}
}

// TestAnImplementerNeverStartsWithAuto pins that an item's ImplementerAuto
// decides nothing: a pinned agent and a Marshal model both start in Act with
// Auto off.
func TestAnImplementerNeverStartsWithAuto(t *testing.T) {
	fx := newAgentWorkerFixture(t, externalAgentsAnswer(true, map[string]any{"claude": claudeEntry()}))
	approval := fx.factorySubagentWorkerFixture.approval(FactorySubagentSettings{}, FactorySubagentSettings{})
	approval.Config.ImplementerRouting = json.RawMessage(`{"agent":"claude","options":{"model":"haiku"}}`)
	approval.Config.ImplementerAuto = true
	item := fx.item("pinned", approval)
	worker, err := fx.f.SpawnFactoryWorker(context.Background(), item, "implementer", "spawn-1")
	if err != nil {
		t.Fatalf("spawn pinned agent: %v", err)
	}
	params := sentSessionNewParams(t, fx.factorySubagentWorkerFixture, worker.AgentID)
	if params["externalAgent"] != "claude" {
		t.Fatalf("pinned agent externalAgent = %v, want claude", params["externalAgent"])
	}
	if policy, _ := params["policy"].(map[string]any); policy["mode"] != "act" || policy["auto"] != false {
		t.Fatalf("a pinned agent's policy = %v, want act with Auto off", params["policy"])
	}

	modelApproval := fx.factorySubagentWorkerFixture.approval(FactorySubagentSettings{}, FactorySubagentSettings{})
	modelApproval.Config.ImplementerRouting = nil
	modelApproval.Config.ImplementerAuto = true
	modelItem := fx.item("modelled", modelApproval)
	modelWorker, err := fx.f.SpawnFactoryWorker(context.Background(), modelItem, "implementer", "spawn-1")
	if err != nil {
		t.Fatalf("spawn model worker: %v", err)
	}
	modelParams := sentSessionNewParams(t, fx.factorySubagentWorkerFixture, modelWorker.AgentID)
	if _, isAgent := modelParams["externalAgent"]; isAgent {
		t.Fatalf("a model worker ran on an external agent: %v", modelParams["externalAgent"])
	}
	if policy, _ := modelParams["policy"].(map[string]any); policy["mode"] != "act" || policy["auto"] != false {
		t.Fatalf("a model worker's policy = %v, want act with Auto off", modelParams["policy"])
	}
}

// TestAFreshResumeKeepsThePoolsAgent pins that a fresh session for a worker the
// pool started on an agent resumes on that agent, in Act without Auto.
func TestAFreshResumeKeepsThePoolsAgent(t *testing.T) {
	fx := newAgentWorkerFixture(t, externalAgentsAnswer(true, map[string]any{"claude": claudeEntry()}))
	approval := fx.factorySubagentWorkerFixture.approval(FactorySubagentSettings{}, FactorySubagentSettings{})
	approval.Config.ImplementerRouting = nil
	approval.Config.ImplementerAuto = false
	item := fx.item("pool-resume", approval)
	seat := FactoryProviderPoolRoute{Model: "agent:claude/haiku", Thinking: "low"}
	item.Effects = []FactoryEffect{{ID: "spawn-1", Kind: "spawn", Status: "completed", WorkerRole: "implementer", PoolRoute: &seat}}
	previous := fx.recoverableWorker(t, item, "implementer", FactoryWorker{})
	worker, err := fx.f.ResumeFactoryWorkerFresh(context.Background(), item, previous)
	if err != nil {
		t.Fatalf("fresh resume: %v", err)
	}
	params := sentSessionNewParams(t, fx.factorySubagentWorkerFixture, worker.AgentID)
	if params["externalAgent"] != "claude" {
		t.Fatalf("the recreated session runs %v, want claude", params["externalAgent"])
	}
	if policy, _ := params["policy"].(map[string]any); policy["mode"] != "act" || policy["auto"] != false {
		t.Fatalf("the recreated session's policy = %v, want act with Auto off", params["policy"])
	}
}

// TestAnAgentPoolWorkersPromptHasNoDelegation pins that a worker the pool
// started on an agent is given no delegation section, and a model worker is.
func TestAnAgentPoolWorkersPromptHasNoDelegation(t *testing.T) {
	subagents := FactorySubagentSettings{Enabled: true, Concurrency: 2}
	build := func(seat *FactoryProviderPoolRoute) string {
		req := factoryReq()
		req.Config.ImplementerAuto = false
		spawnID := "spawn-prompt"
		w := FactoryWorker{AgentID: "w", SessionID: "s", Role: "implementer", SpawnEffectID: spawnID}
		item := FactoryItem{
			ID: "prompt-item", Title: "prompt", BaseSHA: "base", Branch: "marshal/factory/prompt-item",
			Approvals: []FactoryApproval{{Revision: 1, Plan: "plan", Spec: "spec", Config: req.Config, ImplementerSubagents: subagents}},
			Rounds:    []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base"}},
			Effects: []FactoryEffect{
				{ID: spawnID, Kind: "spawn", Status: "completed", WorkerRole: "implementer", PoolRoute: seat},
				{ID: "implement-1", Kind: "implement", Status: "prepared", WorkerRole: "implementer", Round: 1, Worker: &w},
			},
		}
		prompt, err := buildFactoryPrompt(item, item.Effects[1], nil, nil, false, "")
		if err != nil {
			t.Fatalf("prompt: %v", err)
		}
		return prompt
	}
	if !strings.Contains(build(nil), "Delegation:") {
		t.Fatal("a model worker's prompt has no delegation section")
	}
	agentSeat := FactoryProviderPoolRoute{Model: "agent:claude/haiku", Thinking: "low"}
	if strings.Contains(build(&agentSeat), "Delegation:") {
		t.Fatal("an agent worker's prompt has a delegation section")
	}
}

// agentLimitEffects is the failover fake with one addition: the first implement
// turn that runs on an agent route is refused by that agent's limit, which
// names the agent as the provider. Every other effect is the fake's own.
type agentLimitEffects struct {
	*poolFailoverEffects
	mu      sync.Mutex
	limited bool
}

func (f *agentLimitEffects) Execute(ctx context.Context, item FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
	f.mu.Lock()
	hit := f.limited && e.Kind == "implement" && e.PoolRoute != nil && strings.HasPrefix(e.PoolRoute.Model, "agent:")
	if hit {
		f.limited = false
	}
	f.mu.Unlock()
	switch e.Kind {
	case "seed":
		// A replacement worker's checkout is seeded at the round's head, as a
		// worker's first step is, so its first implement turn can run.
		return FactoryOutcome{EffectID: e.ID, Confirmed: true, HeadSHA: "head", TreeSHA: "tree"}, nil
	case "publish":
		return FactoryOutcome{EffectID: e.ID, Confirmed: true, HeadSHA: "head", TreeSHA: "tree"}, nil
	}
	if hit {
		f.poolFailoverEffects.mu.Lock()
		f.poolFailoverEffects.turns = append(f.poolFailoverEffects.turns, e.PoolRoute.Model)
		f.poolFailoverEffects.mu.Unlock()
		return FactoryOutcome{EffectID: e.ID}, &childError{Code: -32000, Message: limitMessageFor("agent:claude", `{"error":"you have reached your session usage limit"}`)}
	}
	return f.poolFailoverEffects.Execute(ctx, item, e)
}

// agentMoveController is a controller over the store whose effects are the
// agent-limit fake, with the clock held still until a test moves it.
func agentMoveController(t *testing.T, s *FactoryStore, limited bool) (*FactoryController, *safeClock) {
	t.Helper()
	if _, _, err := s.PutHostSettings(agentChoiceSettings(), ""); err != nil {
		t.Fatal(err)
	}
	clock := &safeClock{at: time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)}
	fx := &agentLimitEffects{
		poolFailoverEffects: &poolFailoverEffects{obs: FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}},
		limited:             limited,
	}
	c := NewFactoryController(s, fx, clock.now)
	c.admitAfterRecovery()
	t.Cleanup(func() { c.Quiesce() })
	return c, clock
}

// TestAnAgentThatRunsOutMidTurnIsReplaced pins that an agent's limit ends its
// turn, the worker parks, and a new implementer starts on the model route in
// the same round.
func TestAnAgentThatRunsOutMidTurnIsReplaced(t *testing.T) {
	store, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	c, clock := agentMoveController(t, store, true)
	seat := agentPoolHaiku
	item := agentChoiceItem(t, store, "mid-turn", true, &seat, clock.now())
	waitFor(t, 5*time.Second, "the new implementer to start on the model route", func() bool {
		if err := c.tick(context.Background()); err != nil {
			t.Fatalf("tick: %v", err)
		}
		cur := getItem(t, store, item.ID)
		if !scheduleHasHistory(cur, factoryEventProviderLimited) {
			return false
		}
		for n := range cur.Effects {
			e := cur.Effects[n]
			if e.Kind == "spawn" && e.Status == "completed" && e.PoolRoute != nil && e.PoolRoute.Model == "beta/model" {
				return true
			}
		}
		return false
	})
	cur := getItem(t, store, item.ID)
	// The round the limited turn opened is the one the replacement takes over:
	// the replacement opens no round of its own.
	if len(cur.Rounds) > 1 {
		t.Fatalf("the replacement opened %d rounds, want no round beyond the limited turn's", len(cur.Rounds))
	}
	limited := agentChoiceEffect(t, cur, item.Effects[1].ID)
	if limited.Round != 1 {
		t.Fatalf("the limited turn is round %d, want round 1", limited.Round)
	}
	if provider, _, waiting := c.providerWait(cur); waiting {
		t.Fatalf("the item waits on %q while the model route is free", provider)
	}
	// The item continues on the model's side: its next step is not a move back
	// to the agent, which is paused.
	_, next, err := advanceFactoryGated(c.factoryNeedView(), cur, FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}, clock.now(), nil, c.implementerMustMove)
	if err != nil {
		t.Fatalf("derive: %v", err)
	}
	if next != nil && next.Kind == "spawn" && next.PoolRoute != nil && next.PoolRoute.Model == "agent:claude/haiku" {
		t.Fatal("the item moved back to the paused agent")
	}
}

// TestAnAgentAtItsThresholdIsReplacedBeforeItsTurn pins that an agent at its
// plan threshold hands its round to a model before its turn starts.
func TestAnAgentAtItsThresholdIsReplacedBeforeItsTurn(t *testing.T) {
	store, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	clock := &safeClock{at: time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)}
	usage := newPlanUsageStub(reading("agent:claude", "week", 0.98, 40*time.Minute, clock.at))
	if _, _, err := store.PutHostSettings(agentChoiceSettings(), ""); err != nil {
		t.Fatal(err)
	}
	fx := &poolFailoverEffects{obs: FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}}
	c := NewFactoryController(store, fx, clock.now)
	c.SetPlanUsage(usage.seam())
	c.admitAfterRecovery()
	defer c.Quiesce()
	seat := agentPoolHaiku
	item := agentChoiceItem(t, store, "threshold", true, &seat, clock.now())
	got := dispatchAgentChoice(t, c, store, item, item.Effects[1].ID)
	if !scheduleHasHistory(got, factoryEventProviderLimited) {
		t.Fatalf("an agent at its threshold did not hand its round over: %+v", got.History)
	}
	if e := agentChoiceEffect(t, got, item.Effects[1].ID); e.PoolRoute != nil {
		t.Fatalf("the agent's turn ran on %+v at its threshold", e.PoolRoute)
	}
}

// TestAnItemWaitsWhenNoOtherRouteIsFree pins that an item whose agent and every
// other route are paused waits on its own agent, and is not moved.
func TestAnItemWaitsWhenNoOtherRouteIsFree(t *testing.T) {
	store, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	c, clock := agentChoiceController(t, store)
	seat := agentPoolHaiku
	item := agentChoiceItem(t, store, "waits", true, &seat, clock.now())
	c.pauseProvider("", &FactoryProviderLimitedError{Provider: "agent:claude", RetryAfter: 2 * time.Minute, Cause: errors.New("HTTP 429")})
	c.pauseProvider("", &FactoryProviderLimitedError{Provider: "beta", RetryAfter: 2 * time.Minute, Cause: errors.New("HTTP 429")})
	if c.implementerMustMove(item) {
		t.Fatal("an item with no free route to move to is due a move")
	}
	provider, _, waiting := c.providerWait(item)
	if !waiting || provider != "agent:claude" {
		t.Fatalf("wait = %q, %v; want the item to wait on its agent", provider, waiting)
	}
}

// TestAnAgentWithRoomIsResumed pins that a parked implementer whose agent has
// room again is resumed, not replaced.
func TestAnAgentWithRoomIsResumed(t *testing.T) {
	store, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	c, clock := agentChoiceController(t, store)
	seat := agentPoolHaiku
	item := agentChoiceItem(t, store, "resumed", true, &seat, clock.now())
	parkAgentWorker(t, store, c, item, clock)
	clock.advance(3 * time.Minute)
	resumed := false
	waitFor(t, 5*time.Second, "the parked worker to resume on its agent", func() bool {
		if err := c.tick(context.Background()); err != nil {
			t.Fatalf("tick: %v", err)
		}
		cur := getItem(t, store, item.ID)
		for _, e := range cur.Effects {
			if e.Kind == "spawn" && e.PoolRoute != nil && e.PoolRoute.Model == "beta/model" {
				t.Fatalf("a parked implementer whose agent has room was replaced by %+v", e)
			}
			if e.Kind == "resume" && e.Status == "completed" {
				resumed = true
			}
		}
		return resumed
	})
}

// TestAModelWorkerIsNeverReplacedByTheMove pins that a worker on a Marshal
// model is never handed to another route by the agent move.
func TestAModelWorkerIsNeverReplacedByTheMove(t *testing.T) {
	store, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	c, clock := agentChoiceController(t, store)
	seat := FactoryProviderPoolRoute{Model: "beta/model"}
	item := agentChoiceItem(t, store, "model-move", true, &seat, clock.now())
	c.pauseProvider("", &FactoryProviderLimitedError{Provider: "beta", RetryAfter: 2 * time.Minute, Cause: errors.New("HTTP 429")})
	if c.implementerMustMove(item) {
		t.Fatal("a model worker is due a move to an agent")
	}
}

// parkAgentWorker drives an agent's implement turn into a park: the agent is
// paused, the turn is dispatched and found no room, and the worker parks.
func parkAgentWorker(t *testing.T, store *FactoryStore, c *FactoryController, item FactoryItem, clock *safeClock) FactoryItem {
	t.Helper()
	c.pauseProvider("", &FactoryProviderLimitedError{Provider: "agent:claude", RetryAfter: 2 * time.Minute, Cause: errors.New("HTTP 429")})
	got := dispatchAgentChoice(t, c, store, item, item.Effects[1].ID)
	if !scheduleHasHistory(got, factoryEventProviderLimited) {
		t.Fatalf("the implement turn did not park its worker: %+v", got.Effects)
	}
	return got
}

// TestARestackWaitsForItsAgent pins that a restack which becomes due while an
// agent's implementer is parked is not moved to a new worker: the restack is
// the step the item owes, and it waits for the agent to have room (L7). The
// move turns only a resume of the implement turn into a spawn, never a restack.
func TestARestackWaitsForItsAgent(t *testing.T) {
	i, published := stackedOnMergedNeed()
	now := published.Add(time.Hour)
	i.Stack.State = factoryStackRestacking
	seat := agentPoolHaiku
	if i.Workers[0].SpawnEffectID == "" {
		i.Workers[0].SpawnEffectID = "spawn-agent"
	}
	i.Workers[0].Parked = true
	i.Effects = append([]FactoryEffect{{ID: i.Workers[0].SpawnEffectID, Kind: "spawn", Status: "completed", WorkerRole: "implementer", PoolRoute: &seat}}, i.Effects...)
	moved := func(FactoryItem) bool { return true }

	next, e, err := advanceFactoryGated(emptyJournalView, i, movedBaseObservation(i), now, nil, moved)
	if err != nil {
		t.Fatal(err)
	}
	if e != nil && e.Kind == "spawn" {
		t.Fatalf("a restack due on a parked agent's worker was moved to a new worker: %+v (decision %+v)", e, next.Decision)
	}
	if e == nil || e.Kind != "resume" {
		t.Fatalf("derived %+v, want the parked worker resumed for the restack", e)
	}
}

// TestAnAgentWorkersSeatStaysItsRouteAfterALaterApprovalDropsIt pins that an
// agent worker keeps its seat as its only route after a later approval's pool
// no longer lists it: its turn is still checked for capacity and pauses, and is
// not dispatched unreserved (L6, L7).
func TestAnAgentWorkersSeatStaysItsRouteAfterALaterApprovalDropsIt(t *testing.T) {
	store, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	c, clock := agentChoiceController(t, store)
	seat := agentPoolHaiku
	item := agentChoiceItem(t, store, "dropped-seat", true, &seat, clock.now())
	beta := FactoryProviderPoolRoute{Model: "beta/model"}
	if _, err := store.Update(item.ID, "approve-2-"+item.ID, item.Version, json.RawMessage(`{"approval":2}`), func(dst *FactoryItem) error {
		next := dst.Approvals[len(dst.Approvals)-1]
		next.Revision = 2
		next.ImplementerPoolRoutes = []FactoryProviderPoolRoute{beta}
		dst.Approvals = append(dst.Approvals, next)
		return nil
	}, clock.now()); err != nil {
		t.Fatal(err)
	}
	c.pauseProvider("", &FactoryProviderLimitedError{Provider: "agent:claude", RetryAfter: 2 * time.Minute, Cause: errors.New("HTTP 429")})
	c.pauseProvider("", &FactoryProviderLimitedError{Provider: "beta", RetryAfter: 2 * time.Minute, Cause: errors.New("HTTP 429")})
	item = getItem(t, store, item.ID)

	w := factoryWorker(item, "implementer")
	if got := factorySeatRoutes(item, factoryApprovedPoolRoutes(item, "implement"), w); len(got) != 1 || got[0] != seat {
		t.Fatalf("the worker's routes after the approval dropped its seat = %+v, want the seat alone", got)
	}
	if got := c.factoryWaitRoutes(item, "implement"); len(got) != 1 || got[0] != seat {
		t.Fatalf("the wait names %+v, want the paused seat", got)
	}
	got := dispatchAgentChoice(t, c, store, item, item.Effects[1].ID)
	if e := agentChoiceEffect(t, got, item.Effects[1].ID); e.Status != "prepared" || e.PoolRoute != nil {
		t.Fatalf("a turn on a paused seat was dispatched: status %q, route %+v", e.Status, e.PoolRoute)
	}
}

// TestAMarshalWorkerWithOnlyAnAgentInItsPoolWaitsUnreserved pins that a Marshal
// worker whose latest approved pool holds only agent routes is not dispatched
// without a route: it has no model it may run on (L6), so its turn waits as
// having no room, and the item shows its pool as the wait.
func TestAMarshalWorkerWithOnlyAnAgentInItsPoolWaitsUnreserved(t *testing.T) {
	store, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	c, clock := agentChoiceController(t, store)
	model := FactoryProviderPoolRoute{Model: "beta/model"}
	item := agentChoiceItem(t, store, "model-only-worker", true, &model, clock.now())
	agentOnly := agentPoolHaiku
	if _, err := store.Update(item.ID, "approve-2-"+item.ID, item.Version, json.RawMessage(`{"approval":2}`), func(dst *FactoryItem) error {
		next := dst.Approvals[len(dst.Approvals)-1]
		next.Revision = 2
		next.ImplementerPoolRoutes = []FactoryProviderPoolRoute{agentOnly}
		dst.Approvals = append(dst.Approvals, next)
		return nil
	}, clock.now()); err != nil {
		t.Fatal(err)
	}
	c.pauseProvider("", &FactoryProviderLimitedError{Provider: "agent:claude", RetryAfter: 2 * time.Minute, Cause: errors.New("HTTP 429")})
	item = getItem(t, store, item.ID)

	if got := factoryDispatchPoolRoutes(item, item.Effects[1]); len(got) != 0 {
		t.Fatalf("a Marshal worker's routes with only an agent pooled = %+v, want none", got)
	}
	if got := c.factoryWaitRoutes(item, "implement"); len(got) != 1 || got[0] != agentOnly {
		t.Fatalf("the wait names %+v, want the item's pool", got)
	}
	got := dispatchAgentChoice(t, c, store, item, item.Effects[1].ID)
	if e := agentChoiceEffect(t, got, item.Effects[1].ID); e.Status != "prepared" || e.PoolRoute != nil {
		t.Fatalf("a Marshal turn with no model in its pool was dispatched: status %q, route %+v", e.Status, e.PoolRoute)
	}
}
