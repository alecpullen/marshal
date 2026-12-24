package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/llm/routing"
	"marshal/internal/llm/schema"
	"marshal/internal/trust"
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

// startThreadRouteRuntime starts a runtime whose provider records the model
// every chat request names. Every request fails at once, because these tests
// inspect the request rather than the turn's outcome.
func startThreadRouteRuntime(t *testing.T, models map[string]string, opts ...Option) (*Runtime, func() []string) {
	t.Helper()
	var (
		mu   sync.Mutex
		seen []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model    string `json:"model"`
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		// Rollover summarizer calls are auxiliary and use the session route;
		// only the conversation's own requests name the turn's model.
		summarizing := len(body.Messages) > 0 && strings.HasPrefix(body.Messages[len(body.Messages)-1].Content, "Summarize this conversation")
		if !summarizing {
			mu.Lock()
			seen = append(seen, body.Model)
			mu.Unlock()
		}
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"type":"error","error":{"type":"test","message":"stop here"}}`))
	}))
	t.Cleanup(srv.Close)

	cfg := config.Default()
	cfg.Titling.Enabled = false
	cfg.Skills.Autoload = nil
	cfg.Providers = map[string]config.ProviderConfig{
		"mock": {Type: "openai_compatible", BaseURL: srv.URL, APIKey: "test", ToolCalling: true},
	}
	cfg.Models.Default = "mock/" + models["default"]
	if models["thread"] != "" {
		cfg.Models.Thread = "mock/" + models["thread"]
	}
	if models["marshal"] != "" {
		cfg.Models.Marshal = "mock/" + models["marshal"]
	}
	base := []Option{
		WithWorkingDir(t.TempDir()),
		WithHomeDir(t.TempDir()),
		WithTrustResolver(&fakeTrustResolver{decision: trust.DecisionTrustPermanent}),
		WithConfigLoader(func(config.LoadOptions) (config.Config, error) { return cfg, nil }),
	}
	rt, err := StartRuntime(context.Background(), append(base, opts...)...)
	if err != nil {
		t.Fatalf("StartRuntime: %v", err)
	}
	t.Cleanup(func() { _ = rt.Close(context.Background()) })
	return rt, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), seen...)
	}
}

func TestThreadTurnUsesTheThreadSlot(t *testing.T) {
	rt, seen := startThreadRouteRuntime(t, map[string]string{
		"default": "big",
		"thread":  "thread-model",
	}, WithThreadRole())
	if rt.Runner == nil {
		t.Fatal("runner is nil")
	}
	_ = rt.Runner.Run(context.Background(), "fix the parser bug")
	models := seen()
	if len(models) == 0 {
		t.Fatal("provider received no request")
	}
	if models[0] != "thread-model" {
		t.Fatalf("first request model = %q, want thread-model", models[0])
	}
}

func TestThreadTurnFallsBackToMarshalThenDefault(t *testing.T) {
	t.Run("marshal slot", func(t *testing.T) {
		rt, seen := startThreadRouteRuntime(t, map[string]string{
			"default": "big",
			"marshal": "marshal-model",
		}, WithThreadRole())
		if rt.Runner == nil {
			t.Fatal("runner is nil")
		}
		_ = rt.Runner.Run(context.Background(), "fix the parser bug")
		models := seen()
		if len(models) == 0 || models[0] != "marshal-model" {
			t.Fatalf("requests = %v, want the first on marshal-model", models)
		}
	})
	t.Run("default slot", func(t *testing.T) {
		rt, seen := startThreadRouteRuntime(t, map[string]string{
			"default": "big",
		}, WithThreadRole())
		if rt.Runner == nil {
			t.Fatal("runner is nil")
		}
		_ = rt.Runner.Run(context.Background(), "fix the parser bug")
		models := seen()
		if len(models) == 0 || models[0] != "big" {
			t.Fatalf("requests = %v, want the first on big", models)
		}
	})
}

func TestCoordinatorTurnUsesTheMarshalSlot(t *testing.T) {
	rt, seen := startThreadRouteRuntime(t, map[string]string{
		"default": "big",
		"thread":  "thread-model",
		"marshal": "marshal-model",
	}, WithCoordinatorRole())
	if rt.Runner == nil {
		t.Fatal("runner is nil")
	}
	_ = rt.Runner.Run(context.Background(), "fix the parser bug")
	models := seen()
	if len(models) == 0 || models[0] != "marshal-model" {
		t.Fatalf("requests = %v, want the first on marshal-model", models)
	}
}

func TestChosenModelOutranksTheThreadSlot(t *testing.T) {
	rt, seen := startThreadRouteRuntime(t, map[string]string{
		"default": "big",
		"thread":  "thread-model",
	}, WithThreadRole())
	if rt.Runner == nil {
		t.Fatal("runner is nil")
	}
	rt.State.SetRouteChoice(session.RouteChoice{Model: "mock/chosen"})
	_ = rt.Runner.Run(context.Background(), "fix the parser bug")
	models := seen()
	if len(models) == 0 || models[0] != "chosen" {
		t.Fatalf("requests = %v, want the first on the chosen model", models)
	}
}

func TestProjectSessionStillUsesTheDefaultSlot(t *testing.T) {
	rt, seen := startThreadRouteRuntime(t, map[string]string{
		"default": "big",
		"thread":  "thread-model",
		"marshal": "marshal-model",
	})
	if rt.Runner == nil {
		t.Fatal("runner is nil")
	}
	_ = rt.Runner.Run(context.Background(), "fix the parser bug")
	models := seen()
	if len(models) == 0 || models[0] != "big" {
		t.Fatalf("requests = %v, want the first on the default model", models)
	}
}

func TestThreadActiveRouteNamesTheThreadModel(t *testing.T) {
	rt, _ := startThreadRouteRuntime(t, map[string]string{
		"default": "big",
		"thread":  "thread-model",
	}, WithThreadRole())
	if got := rt.State.ActiveRoute().Model; got != "thread-model" {
		t.Fatalf("active route model = %q, want thread-model before the first turn", got)
	}
}
