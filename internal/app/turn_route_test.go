package app

import (
	"strings"
	"testing"
	"time"

	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/llm/routing"
	"marshal/internal/llm/schema"
)

// turnRouteRuntime builds a Runtime over configured providers whose model
// advertises the given thinking levels, so a turn route validates against
// the same catalog a session's own routing does.
func turnRouteRuntime(t *testing.T, levels []string) (*Runtime, *session.State) {
	t.Helper()
	cfg := config.Default()
	cfg.Providers = map[string]config.ProviderConfig{
		"p": {Type: "openai_compatible", BaseURL: "http://localhost:11434/v1", APIKey: "test"},
		"q": {Type: "openai_compatible", BaseURL: "http://localhost:11434/v1", APIKey: "test"},
	}
	cfg.Models.Default = "p/m"
	cfg.Models.Overrides = map[string]routing.ModelOverride{
		"p/m": {Thinking: "high", ThinkingOptions: &schema.ThinkingOptions{Levels: levels}},
	}
	state := session.New(cfg, t.TempDir(), time.Unix(100, 0), session.Persistence{})
	rt := &Runtime{Config: cfg, State: state, DataDir: t.TempDir()}
	return rt, state
}

func TestSetSessionTurnRouteRejectsAnUnknownProvider(t *testing.T) {
	rt, state := turnRouteRuntime(t, []string{"low", "medium", "high"})
	if _, err := rt.SetSessionTurnRoute("nope/model", ""); err == nil || !strings.Contains(err.Error(), "unknown provider") {
		t.Fatalf("err = %v, want the unknown provider refused", err)
	}
	if got := state.TurnRouteOverride().Model; got != "" {
		t.Fatalf("override = %q, want none recorded after a refusal", got)
	}
}

func TestSetSessionTurnRouteRejectsAnUnsupportedEffort(t *testing.T) {
	rt, state := turnRouteRuntime(t, []string{"low", "medium", "high"})
	if _, err := rt.SetSessionTurnRoute("p/m", "max"); err == nil || !strings.Contains(err.Error(), "low, medium, high") {
		t.Fatalf("err = %v, want it to list the valid levels", err)
	}
	if got := state.TurnRouteOverride(); got.Model != "" || got.Thinking != "" {
		t.Fatalf("override = %+v, want none recorded after a refusal", got)
	}
}

func TestSetSessionTurnRouteSetsAndReleasesTheRoute(t *testing.T) {
	rt, state := turnRouteRuntime(t, []string{"low", "medium", "high"})
	release, err := rt.SetSessionTurnRoute("q/ml", "high")
	if err != nil {
		t.Fatalf("SetSessionTurnRoute: %v", err)
	}
	if got := state.TurnRouteOverride(); got.Model != "q/ml" || got.Thinking != "high" {
		t.Fatalf("override = %+v, want q/ml at high for the turn", got)
	}
	release()
	if got := state.TurnRouteOverride(); got.Model != "" || got.Thinking != "" {
		t.Fatalf("after release the override is %+v, want the session's own route back", got)
	}
}

func TestResolveTurnModelRoutesTheTurnOnItsOwnRoute(t *testing.T) {
	cfg := config.Default()
	cfg.Providers = map[string]config.ProviderConfig{
		"p": {Type: "openai_compatible", BaseURL: "http://localhost:11434/v1", APIKey: "test"},
		"q": {Type: "openai_compatible", BaseURL: "http://localhost:11434/v1", APIKey: "test"},
	}
	cfg.Models.Default = "p/m"
	resolver := newRoutedProviderResolver(cfg, t.TempDir())
	route, _, err := resolver.ResolveTurnModel("q/ml", "high", routing.RoleImplementer)
	if err != nil {
		t.Fatalf("ResolveTurnModel: %v", err)
	}
	if route.Preset.Provider != "q" || route.Preset.Model != "ml" || route.Preset.Thinking != "high" {
		t.Fatalf("turn route = %+v, want q/ml at high", route.Preset)
	}
	// The session's own route is what the resolver still answers for a
	// class, so the turn route never replaces it.
	own, _, err := resolver.Resolve("")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if own.Preset.Provider != "p" || own.Preset.Model != "m" {
		t.Fatalf("session route = %+v, want p/m", own.Preset)
	}
}
