package agent

import (
	"context"
	"testing"
	"time"

	"marshal/internal/agent/agenttest"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/llm/provider"
	"marshal/internal/llm/routing"
)

// turnResolver records how a route was resolved, so a test can tell the
// session's own route from a turn's explicit model route.
type turnResolver struct {
	defaultRoute routing.Route
	defaultProv  provider.Provider
	turnRoute    routing.Route
	turnProv     provider.Provider
	resolved     []string
	turnCalls    [][2]string
}

func (r *turnResolver) Resolve(class string) (routing.Route, provider.Provider, error) {
	r.resolved = append(r.resolved, class)
	return r.defaultRoute, r.defaultProv, nil
}

func (r *turnResolver) ResolveTurnModel(model, thinking string, role routing.AgentRole) (routing.Route, provider.Provider, error) {
	r.turnCalls = append(r.turnCalls, [2]string{model, thinking})
	return r.turnRoute, r.turnProv, nil
}

func TestResolveTurnRouteUsesTheSessionChoice(t *testing.T) {
	state := newTestState(t)
	res := &turnResolver{
		defaultRoute: routing.Route{Preset: routing.ModelSpec{Provider: "p", Model: "m"}},
		turnRoute:    routing.Route{Preset: routing.ModelSpec{Provider: "q", Model: "ml", Thinking: "low"}},
	}
	r := &Runner{State: state, RouteResolver: res}
	state.SetRouteChoice(session.RouteChoice{Model: "q/ml", Thinking: "low"})

	task := NewTask("go", time.Now())
	route, _, err := r.resolveTurnRoute(task)
	if err != nil {
		t.Fatalf("resolveTurnRoute: %v", err)
	}
	if route.Preset.Provider != "q" || route.Preset.Model != "ml" || route.Preset.Thinking != "low" {
		t.Fatalf("route = %+v, want q/ml at low", route.Preset)
	}
	if len(res.turnCalls) != 1 || res.turnCalls[0] != [2]string{"q/ml", "low"} {
		t.Fatalf("ResolveTurnModel calls = %+v, want q/ml at low", res.turnCalls)
	}
	if len(res.resolved) != 0 {
		t.Fatalf("the session route was resolved despite the choice: %v", res.resolved)
	}
}

func TestResolveTurnRouteTurnOverrideBeatsTheSessionChoice(t *testing.T) {
	state := newTestState(t)
	res := &turnResolver{
		defaultRoute: routing.Route{Preset: routing.ModelSpec{Provider: "p", Model: "m"}},
		turnRoute:    routing.Route{Preset: routing.ModelSpec{Provider: "o", Model: "m", Thinking: "high"}},
	}
	r := &Runner{State: state, RouteResolver: res}
	state.SetRouteChoice(session.RouteChoice{Model: "q/ml", Thinking: "low"})
	state.SetTurnRouteOverride(session.TurnRouteOverride{Model: "o/m", Thinking: "high"})

	if _, _, err := r.resolveTurnRoute(NewTask("go", time.Now())); err != nil {
		t.Fatalf("resolveTurnRoute: %v", err)
	}
	if len(res.turnCalls) != 1 || res.turnCalls[0] != [2]string{"o/m", "high"} {
		t.Fatalf("ResolveTurnModel calls = %+v, want the turn override o/m at high", res.turnCalls)
	}
}

func TestResolveTurnRouteEffortWithoutAModelKeepsTheSessionsModel(t *testing.T) {
	state := newTestState(t)
	res := &turnResolver{
		defaultRoute: routing.Route{Preset: routing.ModelSpec{Provider: "p", Model: "m"}},
		turnRoute:    routing.Route{Preset: routing.ModelSpec{Provider: "p", Model: "m", Thinking: "high"}},
	}
	r := &Runner{State: state, RouteResolver: res}
	state.SetRouteChoice(session.RouteChoice{Thinking: "high"})

	if _, _, err := r.resolveTurnRoute(NewTask("go", time.Now())); err != nil {
		t.Fatalf("resolveTurnRoute: %v", err)
	}
	if len(res.turnCalls) != 1 || res.turnCalls[0] != [2]string{"p/m", "high"} {
		t.Fatalf("ResolveTurnModel calls = %+v, want p/m at high", res.turnCalls)
	}
}

func TestResolveTurnRouteFallsBackToTheSessionRouteWithNoChoice(t *testing.T) {
	state := newTestState(t)
	res := &turnResolver{
		defaultRoute: routing.Route{Preset: routing.ModelSpec{Provider: "p", Model: "m"}},
	}
	r := &Runner{State: state, RouteResolver: res}
	if _, _, err := r.resolveTurnRoute(NewTask("go", time.Now())); err != nil {
		t.Fatalf("resolveTurnRoute: %v", err)
	}
	if len(res.resolved) != 1 || len(res.turnCalls) != 0 {
		t.Fatalf("Resolve calls = %v, ResolveTurnModel calls = %v; want only the session route", res.resolved, res.turnCalls)
	}
}

// TestResolveRouteUsesTheChosenModelsWindow: a model chosen between turns runs
// the next turn with its own smaller context window.
func TestResolveRouteUsesTheChosenModelsWindow(t *testing.T) {
	cfg := config.Default()
	cfg.Providers = map[string]config.ProviderConfig{
		"p": {Type: "openai_compatible", BaseURL: "http://localhost:11434/v1", APIKey: "test"},
		"q": {Type: "openai_compatible", BaseURL: "http://localhost:11434/v1", APIKey: "test"},
	}
	cfg.Models.Default = "p/big"
	cfg.Models.Overrides = map[string]routing.ModelOverride{
		"p/big":   {ContextWindow: 128000, MaxOutputTokens: 4096},
		"q/small": {ContextWindow: 4096, MaxOutputTokens: 1024},
	}
	state := session.New(cfg, t.TempDir(), time.Unix(100, 0), session.Persistence{})
	router := routing.NewStaticRouter(cfg.RoutingConfig())
	res := &realTurnResolver{router: router, cfg: cfg}
	p := &agenttest.ScriptedProvider{}
	r := &Runner{
		State:         state,
		Now:           func() time.Time { return time.Unix(100, 0) },
		RouteResolver: res,
		Provider:      p,
	}

	r.resolveRoute(context.Background(), NewTask("first", time.Now()))
	firstWindow, _, _ := state.TurnBudget()
	if firstWindow != 128000 {
		t.Fatalf("first turn window = %d, want the default model's 128000", firstWindow)
	}

	state.SetRouteChoice(session.RouteChoice{Model: "q/small"})
	r.resolveRoute(context.Background(), NewTask("second", time.Now()))
	secondWindow, _, _ := state.TurnBudget()
	if secondWindow != 4096 {
		t.Fatalf("second turn window = %d, want the chosen model's 4096", secondWindow)
	}
}

// realTurnResolver resolves through the real static router, standing in for the
// runtime's resolver in route-resolution tests.
type realTurnResolver struct {
	router *routing.StaticRouter
	cfg    config.Config
}

func (r *realTurnResolver) Resolve(class string) (routing.Route, provider.Provider, error) {
	route, err := r.router.Resolve(class)
	if err != nil {
		return routing.Route{}, nil, err
	}
	return route, &agenttest.ScriptedProvider{}, nil
}

func (r *realTurnResolver) ResolveTurnModel(model, thinking string, role routing.AgentRole) (routing.Route, provider.Provider, error) {
	rc := r.cfg.RoutingConfig()
	rc.DefaultModel = model
	rc.SessionThinking = thinking
	router := routing.NewStaticRouter(rc)
	route, err := router.ResolveExplicitModel(model, role)
	if err != nil {
		return routing.Route{}, nil, err
	}
	return route, &agenttest.ScriptedProvider{}, nil
}
