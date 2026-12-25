package bridge

import (
	"encoding/json"
	"reflect"
	"testing"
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
