package config

import (
	"testing"

	"marshal/internal/llm/routing"
	"marshal/internal/llm/schema"
)

func TestRenameProviderRekeysProviderAndPresets(t *testing.T) {
	cfg := Config{
		Providers: map[string]ProviderConfig{
			"ollama": {Type: "openai_compatible", BaseURL: "http://localhost:11434/v1"},
		},
		Models: ModelsConfig{
			Default: "ollama/qwen2.5-coder:7b",
			Overrides: map[string]routing.ModelOverride{
				"ollama/qwen": {Thinking: "high"},
				"other/gpt":   {},
			},
		},
	}
	discovered := map[string][]schema.ModelInfo{
		"ollama": {{ID: "qwen2.5-coder:7b"}},
	}

	if err := RenameProvider(&cfg, "ollama", "my-ollama", discovered); err != nil {
		t.Fatalf("RenameProvider: %v", err)
	}

	if _, ok := cfg.Providers["ollama"]; ok {
		t.Fatal("old provider key should be deleted")
	}
	if _, ok := cfg.Providers["my-ollama"]; !ok {
		t.Fatal("new provider key should exist")
	}
	if cfg.Models.Default != "my-ollama/qwen2.5-coder:7b" {
		t.Fatalf("models.default = %q, want the renamed reference", cfg.Models.Default)
	}
	if _, ok := cfg.Models.Overrides["my-ollama/qwen"]; !ok {
		t.Fatalf("override key not renamed: %#v", cfg.Models.Overrides)
	}
	if _, ok := cfg.Models.Overrides["ollama/qwen"]; ok {
		t.Fatal("old override key should be renamed")
	}
	if _, ok := cfg.Models.Overrides["other/gpt"]; !ok {
		t.Fatal("unrelated override should be preserved")
	}
	if _, ok := discovered["my-ollama"]; !ok {
		t.Fatal("discovered entry should be renamed")
	}
	if _, ok := discovered["ollama"]; ok {
		t.Fatal("old discovered entry should be deleted")
	}
}

func TestRenameProviderRejectsEmptyAndCollision(t *testing.T) {
	cfg := Config{Providers: map[string]ProviderConfig{
		"a": {}, "b": {},
	}}
	if err := RenameProvider(&cfg, "a", "", nil); err == nil {
		t.Fatal("empty name should error")
	}
	if err := RenameProvider(&cfg, "a", "b", nil); err == nil {
		t.Fatal("collision should error")
	}
	if err := RenameProvider(&cfg, "a", "a", nil); err != nil {
		t.Fatal("rename to same name should be a no-op")
	}
}

func TestRenameProviderRejectsPresetCollision(t *testing.T) {
	// The target provider "new" does not exist, so the provider-level
	// collision check passes; only the pair-keyed override "new/gpt" collides.
	cfg := Config{
		Providers: map[string]ProviderConfig{"old": {}, "new": {}},
		Models: ModelsConfig{Overrides: map[string]routing.ModelOverride{
			"old/gpt": {Thinking: "high"},
			"new/gpt": {Thinking: "low"},
		}},
	}
	if err := RenameProvider(&cfg, "old", "new", nil); err == nil {
		t.Fatal("renaming onto an existing pair-keyed override should error")
	}
	// The original entries must be left untouched on failure.
	if _, ok := cfg.Models.Overrides["old/gpt"]; !ok {
		t.Fatal("old override should be preserved on collision")
	}
	if _, ok := cfg.Models.Overrides["new/gpt"]; !ok {
		t.Fatal("new override should be preserved on collision")
	}
}
