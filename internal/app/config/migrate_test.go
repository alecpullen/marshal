package config

import (
	"testing"

	"marshal/internal/llm/routing"
)

// legacyFor builds the load-time legacy view these tests migrate.
func legacyFor(presets map[string]routing.ModelSpec, activePreset string, profiles map[string]legacyProfile) *legacyRouting {
	return &legacyRouting{
		activePreset: activePreset,
		presets:      presets,
		profiles:     profiles,
	}
}

func profileWith(roles map[routing.AgentRole]string) legacyProfile {
	bindings := map[routing.AgentRole]legacyBinding{}
	for role, preset := range roles {
		bindings[role] = legacyBinding{preset: preset}
	}
	return legacyProfile{roles: bindings}
}

func TestMigrateLegacyAgentModel(t *testing.T) {
	cfg := Default()
	cfg.Providers = map[string]ProviderConfig{
		"openai": {Type: "openai_compatible", BaseURL: "https://api.openai.com/v1"},
	}

	if !MigrateLegacyAgentModel(&cfg, &legacyRouting{}, "openai", "gpt-4o") {
		t.Fatal("migration reported no change")
	}
	if got := cfg.Models.Default; got != "openai/gpt-4o" {
		t.Fatalf("models.default = %q, want openai/gpt-4o", got)
	}
}

func TestMigrateLegacyAgentModelKeepsAnExistingSlot(t *testing.T) {
	cfg := Default()
	cfg.Models.Default = "ollama/explicit"
	if MigrateLegacyAgentModel(&cfg, &legacyRouting{}, "openai", "gpt-4o") {
		t.Fatal("migration must not clobber an explicit models.default")
	}
	if got := cfg.Models.Default; got != "ollama/explicit" {
		t.Fatalf("models.default = %q, want the already-set ollama/explicit", got)
	}
}

func TestMigrateLegacyAgentModelYieldsToAnActivePreset(t *testing.T) {
	cfg := Default()
	if MigrateLegacyAgentModel(&cfg, legacyFor(nil, "ollama/preset", nil), "openai", "gpt-4o") {
		t.Fatal("an active preset must win over the legacy [agent] pair")
	}
}

func TestMigrateLegacyAgentModelYieldsToAStoredProfile(t *testing.T) {
	cfg := Default()
	legacy := legacyFor(nil, "", map[string]legacyProfile{"mine": profileWith(nil)})
	legacy.profileDefault = "mine"
	if MigrateLegacyAgentModel(&cfg, legacy, "openai", "gpt-4o") {
		t.Fatal("a stored default profile must win over the legacy [agent] pair")
	}
}

func TestMigrateLegacyAgentModelNeedsBothHalves(t *testing.T) {
	for _, tc := range []struct{ provider, model string }{{"", ""}, {"openai", ""}, {"", "gpt-4o"}} {
		cfg := Default()
		if MigrateLegacyAgentModel(&cfg, &legacyRouting{}, tc.provider, tc.model) {
			t.Fatalf("provider=%q model=%q should not migrate", tc.provider, tc.model)
		}
	}
}

func TestMigrateLegacyRoutingFillsTheSlots(t *testing.T) {
	cfg := Default()
	cfg.Providers = map[string]ProviderConfig{"ollama": {BaseURL: "http://localhost:11434/v1"}}
	legacy := legacyFor(
		map[string]routing.ModelSpec{
			"ollama/big":   {Provider: "ollama", Model: "big"},
			"ollama/small": {Provider: "ollama", Model: "small"},
			"ollama/eye":   {Provider: "ollama", Model: "eye"},
		},
		"ollama/big",
		map[string]legacyProfile{
			"local_balanced": profileWith(map[routing.AgentRole]string{
				routing.RoleImplementer: "ollama/big",
				routing.RoleFast:        "ollama/small",
				routing.RoleReviewer:    "ollama/eye",
			}),
		},
	)
	legacy.profileDefault = "local_balanced"
	legacy.embeddingPreset = "ollama/eye"

	if !MigrateLegacyRouting(&cfg, legacy) {
		t.Fatal("migration reported no change")
	}
	if cfg.Models.Default != "ollama/big" {
		t.Fatalf("models.default = %q, want ollama/big", cfg.Models.Default)
	}
	if cfg.Models.Fast != "ollama/small" {
		t.Fatalf("models.fast = %q, want ollama/small", cfg.Models.Fast)
	}
	if cfg.Models.Reviewer != "ollama/eye" {
		t.Fatalf("models.reviewer = %q, want ollama/eye", cfg.Models.Reviewer)
	}
	if cfg.Indexing.EmbeddingModel != "ollama/eye" {
		t.Fatalf("indexing.embedding_model = %q, want ollama/eye", cfg.Indexing.EmbeddingModel)
	}
}

// TestMigrateLegacyRoutingDoesNotCopyTheImplementerFallback guards the one
// mistake that silently pins background work: a fast or reviewer slot the
// profile never bound must stay empty, not inherit the implementer's preset.
func TestMigrateLegacyRoutingDoesNotCopyTheImplementerFallback(t *testing.T) {
	cfg := Default()
	cfg.Providers = map[string]ProviderConfig{"ollama": {BaseURL: "http://localhost:11434/v1"}}
	legacy := legacyFor(
		map[string]routing.ModelSpec{"ollama/big": {Provider: "ollama", Model: "big"}},
		"ollama/big",
		map[string]legacyProfile{"p": profileWith(map[routing.AgentRole]string{
			routing.RoleImplementer: "ollama/big",
		})},
	)
	legacy.profileDefault = "p"

	MigrateLegacyRouting(&cfg, legacy)
	if cfg.Models.Fast != "" || cfg.Models.Reviewer != "" {
		t.Fatalf("fast/reviewer = %q/%q, want both empty: only the implementer was bound",
			cfg.Models.Fast, cfg.Models.Reviewer)
	}
}

// TestMigrateLegacyRoutingKeepsExistingSlots: a config already on the new
// schema keeps its slots, and the legacy preset still contributes tuning.
func TestMigrateLegacyRoutingKeepsExistingSlots(t *testing.T) {
	cfg := Default()
	cfg.Providers = map[string]ProviderConfig{"ollama": {BaseURL: "http://localhost:11434/v1"}}
	cfg.Models.Default = "ollama/explicit"
	legacy := legacyFor(
		map[string]routing.ModelSpec{"ollama/legacy": {Provider: "ollama", Model: "legacy", Thinking: "high"}},
		"ollama/legacy",
		nil,
	)

	if !MigrateLegacyRouting(&cfg, legacy) {
		t.Fatal("the preset should still contribute an override")
	}
	if cfg.Models.Default != "ollama/explicit" {
		t.Fatalf("models.default = %q, want the already-set ollama/explicit", cfg.Models.Default)
	}
	if ov, ok := cfg.Models.Overrides["ollama/legacy"]; !ok || ov.Thinking != "high" {
		t.Fatalf("override = %#v, want thinking high", ov)
	}
}

// TestMigrateLegacyRoutingDropsBoilerplatePresets pins that a preset restating
// the synthesized defaults contributes no override entry.
func TestMigrateLegacyRoutingDropsBoilerplatePresets(t *testing.T) {
	cfg := Default()
	cfg.Providers = map[string]ProviderConfig{"ollama": {BaseURL: "http://localhost:11434/v1"}}
	MigrateLegacyRouting(&cfg, legacyFor(
		map[string]routing.ModelSpec{"ollama/plain": {Provider: "ollama", Model: "plain"}},
		"ollama/plain",
		nil,
	))
	if _, ok := cfg.Models.Overrides["ollama/plain"]; ok {
		t.Fatalf("a boilerplate preset left an override entry: %#v", cfg.Models.Overrides)
	}
}

func TestMigrateLegacyRoutingNamesACustomAgentsModel(t *testing.T) {
	cfg := Default()
	cfg.CustomAgents = map[string]routing.CustomAgent{"auditor": {Name: "auditor"}}
	legacy := legacyFor(
		map[string]routing.ModelSpec{"ollama/eye": {Provider: "ollama", Model: "eye"}},
		"",
		nil,
	)
	legacy.customAgentPresets = map[string]string{"auditor": "ollama/eye"}

	MigrateLegacyRouting(&cfg, legacy)
	if got := cfg.CustomAgents["auditor"].Model; got != "ollama/eye" {
		t.Fatalf("custom agent model = %q, want ollama/eye", got)
	}
}

func TestMigrateEmbeddingRoleBinding(t *testing.T) {
	legacy := legacyFor(nil, "", map[string]legacyProfile{
		"active": profileWith(map[routing.AgentRole]string{
			routing.RoleEmbedding: "ollama/nomic",
		}),
	})
	legacy.profileDefault = "active"

	if !MigrateEmbeddingRoleBinding(legacy) {
		t.Fatal("migration reported no change")
	}
	if legacy.embeddingPreset != "ollama/nomic" {
		t.Fatalf("embedding preset = %q, want ollama/nomic", legacy.embeddingPreset)
	}
	if _, ok := legacy.profiles["active"].roles[routing.RoleEmbedding]; ok {
		t.Fatal("the embedding role binding should be stripped")
	}
}

func TestMigrateEmbeddingRoleBindingKeepsAnExplicitPreset(t *testing.T) {
	legacy := legacyFor(nil, "", map[string]legacyProfile{
		"active": profileWith(map[routing.AgentRole]string{
			routing.RoleEmbedding: "ollama/legacy",
		}),
	})
	legacy.profileDefault = "active"
	legacy.embeddingPreset = "ollama/explicit"

	MigrateEmbeddingRoleBinding(legacy)
	if legacy.embeddingPreset != "ollama/explicit" {
		t.Fatalf("embedding preset = %q, want the explicit one to win", legacy.embeddingPreset)
	}
}
