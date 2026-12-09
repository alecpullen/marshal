package config

import (
	"testing"

	"marshal/internal/llm/routing"
)

// resolveImplementer returns the preset the implementer resolves to through
// cfg's routing config.
func resolveImplementer(t *testing.T, cfg Config) string {
	t.Helper()
	r, err := routing.NewStaticRouter(cfg.RoutingConfig()).ResolveRole(routing.RoleImplementer)
	if err != nil {
		t.Fatal(err)
	}
	return r.Preset.Name
}

// TestSessionRoutingDirectModelAndThinking: a session naming its own model
// routes the implementer there with the session's thinking effort, while the
// fast slot keeps serving background work — and neither needs a preset or an
// override entry to exist.
func TestSessionRoutingDirectModelAndThinking(t *testing.T) {
	cfg := Default()
	cfg.Providers = map[string]ProviderConfig{
		"ollama": {Type: "openai_compatible", BaseURL: "http://localhost:11434/v1"},
	}
	cfg.Models.Default = "ollama/big"
	cfg.Models.Fast = "ollama/small"
	cfg.SessionRouting = SessionRouting{Model: "ollama/session", Thinking: "high"}

	rc := cfg.RoutingConfig()
	if rc.DefaultModel != "ollama/session" {
		t.Fatalf("DefaultModel = %q, want the session's ollama/session", rc.DefaultModel)
	}
	if rc.FastModel != "ollama/small" {
		t.Fatalf("FastModel = %q, want ollama/small (the session model must not replace it)", rc.FastModel)
	}
	if rc.SessionThinking != "high" {
		t.Fatalf("SessionThinking = %q, want high", rc.SessionThinking)
	}

	router := routing.NewStaticRouter(rc)
	impl, err := router.ResolveRole(routing.RoleImplementer)
	if err != nil {
		t.Fatalf("ResolveRole(implementer): %v", err)
	}
	if impl.Preset.Model != "session" {
		t.Fatalf("implementer model = %q, want the session's session", impl.Preset.Model)
	}
	if impl.Preset.Thinking != "high" {
		t.Fatalf("implementer thinking = %q, want the session's high", impl.Preset.Thinking)
	}

	title, err := router.ResolveRole(routing.RoleTitle)
	if err != nil {
		t.Fatalf("ResolveRole(title): %v", err)
	}
	if title.Preset.Model != "small" {
		t.Fatalf("title model = %q, want the fast slot's small", title.Preset.Model)
	}
}

// TestSessionRoutingAcceptsTheImplicitDefault: a session may name the profile
// the agent synthesizes for Profile.Default although it is not stored, and it
// means the active preset.
func TestSessionRoutingAcceptsTheImplicitDefault(t *testing.T) {
	cfg := Default()
	cfg.Models.Presets = map[string]routing.ModelPreset{
		"p/a": {Name: "p/a", Provider: "p", Model: "a", LocalOnly: true},
		"p/b": {Name: "p/b", Provider: "p", Model: "b", LocalOnly: true},
	}
	cfg.Providers = map[string]ProviderConfig{"p": {BaseURL: "http://localhost:1"}}
	cfg.Profile.ActivePreset = "p/a"
	cfg.SessionRouting = SessionRouting{Profile: cfg.Profile.Default}

	if _, stored := cfg.AgentProfiles[cfg.Profile.Default]; stored {
		t.Fatalf("%q is stored; the implicit default is not exercised", cfg.Profile.Default)
	}
	if err := cfg.ValidateSessionRouting(cfg.SessionRouting); err != nil {
		t.Fatalf("implicit default refused: %v", err)
	}
	if got := resolveImplementer(t, cfg); got != "p/a" {
		t.Fatalf("implementer preset = %q, want the active preset p/a", got)
	}
}

// TestSessionRoutingUsesASolePreset: with no active preset, a single
// configured preset is what the implicit default profile binds to.
func TestSessionRoutingUsesASolePreset(t *testing.T) {
	cfg := Default()
	cfg.Models.Presets = map[string]routing.ModelPreset{
		"p/a": {Name: "p/a", Provider: "p", Model: "a", LocalOnly: true},
	}
	cfg.Providers = map[string]ProviderConfig{"p": {BaseURL: "http://localhost:1"}}
	cfg.Profile.ActivePreset = ""
	cfg.SessionRouting = SessionRouting{Profile: cfg.Profile.Default}

	if err := cfg.ValidateSessionRouting(cfg.SessionRouting); err != nil {
		t.Fatalf("implicit default refused: %v", err)
	}
	if got := resolveImplementer(t, cfg); got != "p/a" {
		t.Fatalf("implementer preset = %q, want the sole preset p/a", got)
	}
}

// TestSessionRoutingRefusesADefaultWithNoPreset: when no single preset can be
// determined, there is no implicit default profile to name.
func TestSessionRoutingRefusesADefaultWithNoPreset(t *testing.T) {
	cfg := Default()
	cfg.Models.Presets = map[string]routing.ModelPreset{
		"p/a": {Name: "p/a", Provider: "p", Model: "a", LocalOnly: true},
		"p/b": {Name: "p/b", Provider: "p", Model: "b", LocalOnly: true},
	}
	cfg.Providers = map[string]ProviderConfig{"p": {BaseURL: "http://localhost:1"}}
	cfg.Profile.ActivePreset = ""

	if err := cfg.ValidateSessionRouting(SessionRouting{Profile: cfg.Profile.Default}); err == nil {
		t.Fatalf("implicit default %q accepted with two presets and no active one", cfg.Profile.Default)
	}
}

// TestSessionRoutingProfileOutranksModel: a session that asks for a legacy
// profile resolves through the profile chain even when it also named a model.
// Applying the model would flip the router into direct-model mode and drop the
// profile bindings and role overrides the session asked for.
func TestSessionRoutingProfileOutranksModel(t *testing.T) {
	cfg := Default()
	cfg.Providers = map[string]ProviderConfig{"p": {BaseURL: "http://localhost:1"}}
	cfg.AgentProfiles = map[string]routing.AgentProfile{
		"base": {Name: "base", Roles: map[routing.AgentRole]routing.RoleBinding{routing.RoleImplementer: {Preset: "p/stored"}}},
	}
	cfg.Profile.Default = "base"
	cfg.Models.Default = "p/slot"
	cfg.SessionRouting = SessionRouting{Profile: "base", Model: "p/session"}

	rc := cfg.RoutingConfig()
	if rc.DefaultModel != "" {
		t.Fatalf("DefaultModel = %q, want empty while a legacy session profile is in force", rc.DefaultModel)
	}
	if got := resolveImplementer(t, cfg); got != "p/stored" {
		t.Fatalf("implementer preset = %q, want the profile's binding p/stored", got)
	}
}

// TestSessionRoutingKeepsAStoredDefault: a stored default named by the session
// keeps its stored bindings; the active preset does not replace them.
func TestSessionRoutingKeepsAStoredDefault(t *testing.T) {
	cfg := Default()
	cfg.Models.Presets = map[string]routing.ModelPreset{
		"p/a": {Name: "p/a", Provider: "p", Model: "a", LocalOnly: true},
		"p/b": {Name: "p/b", Provider: "p", Model: "b", LocalOnly: true},
	}
	cfg.Providers = map[string]ProviderConfig{"p": {BaseURL: "http://localhost:1"}}
	cfg.AgentProfiles = map[string]routing.AgentProfile{
		"base": {Name: "base", Roles: map[routing.AgentRole]routing.RoleBinding{routing.RoleImplementer: {Preset: "p/b"}}},
	}
	cfg.Profile.Default = "base"
	cfg.Profile.ActivePreset = "p/a"
	cfg.SessionRouting = SessionRouting{Profile: "base"}

	if err := cfg.ValidateSessionRouting(cfg.SessionRouting); err != nil {
		t.Fatalf("stored default refused: %v", err)
	}
	if got := resolveImplementer(t, cfg); got != "p/b" {
		t.Fatalf("implementer preset = %q, want the stored binding p/b", got)
	}
}
