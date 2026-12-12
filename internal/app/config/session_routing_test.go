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
	return r.Preset.Ref()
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

// roleRoutingConfig is a host whose implicit default profile binds every role
// to the active preset, with the presets a session may be routed to.
func roleRoutingConfig() Config {
	cfg := Default()
	cfg.Providers = map[string]ProviderConfig{"p": {BaseURL: "http://localhost:1"}}
	cfg.Models.Default = "p/a"
	return cfg
}

func resolveClass(t *testing.T, cfg Config, class string) string {
	t.Helper()
	r, err := routing.NewStaticRouter(cfg.RoutingConfig()).Resolve(class)
	if err != nil {
		t.Fatal(err)
	}
	return r.Preset.Ref()
}

// TestSessionRoleMustBeKnown: a role no profile can bind is refused.
func TestSessionRoleMustBeKnown(t *testing.T) {
	cfg := roleRoutingConfig()
	if err := cfg.ValidateSessionRouting(SessionRouting{Role: "not_a_role"}); err == nil {
		t.Fatal("unknown role accepted")
	}
	if (SessionRouting{Role: routing.RoleReviewer}).Empty() {
		t.Fatal("a role alone is routing")
	}
}
