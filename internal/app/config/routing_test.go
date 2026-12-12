package config

import (
	"testing"

	"marshal/internal/llm/routing"
)

// TestRoutingConfigCopiesTheSlots pins that the router's view carries the flat
// chat slots, the embedding slot, the sparse override table and the custom
// agents, with nothing pre-registered anywhere.
func TestRoutingConfigCopiesTheSlots(t *testing.T) {
	cfg := Default()
	cfg.Models.Default = "ollama/big"
	cfg.Models.Fast = "ollama/small"
	cfg.Models.Reviewer = "ollama/eye"
	cfg.Indexing.EmbeddingModel = "ollama/nomic"
	cfg.Models.Overrides = map[string]routing.ModelOverride{
		"ollama/big": {ContextWindow: 32768},
	}
	cfg.CustomAgents = map[string]routing.CustomAgent{
		"auditor": {Name: "auditor", Model: "ollama/big"},
	}
	cfg.Providers = map[string]ProviderConfig{
		"ollama": {BaseURL: "http://localhost:11434/v1"},
	}
	cfg.Agents = map[routing.AgentRole]AgentRoleConfig{
		routing.RoleImplementer: {Context: routing.ContextBudget{MaxRepoContextTokens: 48000}},
	}

	rc := cfg.RoutingConfig()

	if rc.DefaultModel != "ollama/big" || rc.FastModel != "ollama/small" || rc.ReviewerModel != "ollama/eye" {
		t.Fatalf("slots = %q/%q/%q", rc.DefaultModel, rc.FastModel, rc.ReviewerModel)
	}
	if rc.EmbeddingModel != "ollama/nomic" {
		t.Fatalf("embedding model = %q, want ollama/nomic", rc.EmbeddingModel)
	}
	if rc.Overrides["ollama/big"].ContextWindow != 32768 {
		t.Fatalf("override not carried: %#v", rc.Overrides)
	}
	if rc.CustomAgents["auditor"].Model != "ollama/big" {
		t.Fatalf("custom agent not carried: %#v", rc.CustomAgents)
	}
	if rc.ProviderBaseURLs["ollama"] != "http://localhost:11434/v1" {
		t.Fatalf("provider base URL not carried: %#v", rc.ProviderBaseURLs)
	}
	if rc.ContextBudgets[routing.RoleImplementer].MaxRepoContextTokens != 48000 {
		t.Fatalf("context budget not carried: %#v", rc.ContextBudgets)
	}
}

// TestRoutingConfigASessionModelReplacesTheDefaultSlot: a session that named
// its own model overrides models.default for its turns, while the fast and
// reviewer slots keep serving background work.
func TestRoutingConfigASessionModelReplacesTheDefaultSlot(t *testing.T) {
	cfg := Default()
	cfg.Models.Default = "ollama/big"
	cfg.Models.Fast = "ollama/small"
	cfg.SessionRouting = SessionRouting{Model: "openai/gpt-4o", Thinking: "high"}

	rc := cfg.RoutingConfig()

	if rc.DefaultModel != "openai/gpt-4o" {
		t.Fatalf("default model = %q, want the session's openai/gpt-4o", rc.DefaultModel)
	}
	if rc.FastModel != "ollama/small" {
		t.Fatalf("fast model = %q, want the untouched ollama/small", rc.FastModel)
	}
	if rc.SessionThinking != "high" {
		t.Fatalf("session thinking = %q, want high", rc.SessionThinking)
	}
}
