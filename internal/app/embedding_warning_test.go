package app

import (
	"strings"
	"testing"

	"marshal/internal/app/config"
)

// embeddingWarningBase returns a config with semantic indexing enabled and
// nothing else configured — the genuine "no embedding preset" state.
func embeddingWarningBase() config.Config {
	cfg := config.Default()
	cfg.Indexing.UseEmbeddings = true
	return cfg
}

func TestEmbeddingStartupWarningSilentWhenEmbeddingsDisabled(t *testing.T) {
	cfg := embeddingWarningBase()
	cfg.Indexing.UseEmbeddings = false
	// Even with an unresolvable preset name set, disabling embeddings must
	// silence the warning entirely.
	cfg.Indexing.EmbeddingModel = "ollama/nomic-embed-text"
	if msg, ok := embeddingStartupWarning(cfg); ok {
		t.Fatalf("embeddingStartupWarning(cfg) = (%q, true), want no warning when indexing.use_embeddings is false", msg)
	}
}

func TestEmbeddingStartupWarningSilentWhenResolvable(t *testing.T) {
	cfg := embeddingWarningBase()
	// Canonical name with a configured local provider: the router
	// synthesizes the preset, so there is nothing to warn about.
	cfg.Indexing.EmbeddingModel = "ollama/nomic-embed-text"
	cfg.Providers = map[string]config.ProviderConfig{
		"ollama": {Type: "ollama", BaseURL: "http://localhost:11434"},
	}
	if msg, ok := embeddingStartupWarning(cfg); ok {
		t.Fatalf("embeddingStartupWarning(cfg) = (%q, true), want no warning when the embedding route resolves", msg)
	}
}

func TestEmbeddingStartupWarningSaysNotConfiguredWhenNothingSet(t *testing.T) {
	cfg := embeddingWarningBase()
	msg, ok := embeddingStartupWarning(cfg)
	if !ok {
		t.Fatal("embeddingStartupWarning(cfg) = no warning, want one when use_embeddings is true and no preset is set")
	}
	if !strings.Contains(msg, "no embedding model is configured") {
		t.Fatalf("warning = %q, want it to say no embedding model is configured", msg)
	}
	if !strings.Contains(msg, "using lexical matching") {
		t.Fatalf("warning = %q, want it to say code search still works", msg)
	}
}

// TestEmbeddingStartupWarningNamesUnresolvablePreset pins the regression
// masked for three days in Sep 2026: [indexing] embedding_preset kept the
// name 'ollama/nomic-embed-text' while a stale rewrite removed both
// [providers.ollama] and the [models.presets] entry. ResolveEmbedding
// returned ErrPresetNotFound, but the startup warning claimed "no embedding
// preset is configured" — pointing the user away from the actual problem.
func TestEmbeddingStartupWarningNamesUnresolvablePreset(t *testing.T) {
	cfg := embeddingWarningBase()
	cfg.Indexing.EmbeddingModel = "ollama/nomic-embed-text"
	msg, ok := embeddingStartupWarning(cfg)
	if !ok {
		t.Fatal("embeddingStartupWarning(cfg) = no warning, want one when the named preset cannot resolve")
	}
	if strings.Contains(msg, "no embedding preset is configured") {
		t.Fatalf("warning = %q, must not claim nothing is configured when a preset name IS set", msg)
	}
	if !strings.Contains(msg, "ollama/nomic-embed-text") {
		t.Fatalf("warning = %q, want it to name the configured preset", msg)
	}
	if !strings.Contains(msg, "ollama") {
		t.Fatalf("warning = %q, want it to point at the missing provider entry", msg)
	}
	if !strings.Contains(msg, "using lexical matching") {
		t.Fatalf("warning = %q, want it to say code search still works", msg)
	}
}

func TestEmbeddingStartupWarningMentionsRemoteGate(t *testing.T) {
	cfg := embeddingWarningBase()
	cfg.Indexing.EmbeddingModel = "openai/text-embedding-3-small"
	cfg.Providers = map[string]config.ProviderConfig{
		"openai": {Type: "openai_compatible", BaseURL: "https://api.openai.com/v1"},
	}

	msg, ok := embeddingStartupWarning(cfg)
	if !ok {
		t.Fatal("embeddingStartupWarning(cfg) = no warning, want one when a remote embedding preset is blocked")
	}
	if !strings.Contains(msg, "remote_providers_allowed") {
		t.Fatalf("warning = %q, want it to name the privacy.remote_providers_allowed gate", msg)
	}
	if !strings.Contains(msg, "using lexical matching") {
		t.Fatalf("warning = %q, want it to say code search still works", msg)
	}
}
