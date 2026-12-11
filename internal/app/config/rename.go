package config

import (
	"fmt"
	"strings"

	"marshal/internal/llm/routing"
	"marshal/internal/llm/schema"
)

// RenameProvider rekeys a provider in cfg, updates every preset and direct
// model reference that names it, renames pair-keyed presets of the form
// old/<model>, and renames the in-memory discovered entry. The caller is
// responsible for renaming any on-disk model cache entry.
//
// Direct references rewritten: [models] default/fast/reviewer, the
// [models.overrides] keys, [indexing] embedding_model and every custom
// agent's model. A rewrite that would collide with an existing override key,
// preset key or provider name is rejected rather than silently overwriting.
func RenameProvider(cfg *Config, old, new string, discovered map[string][]schema.ModelInfo) error {
	if new == "" {
		return fmt.Errorf("name cannot be empty")
	}
	if old == new {
		return nil
	}
	pc, ok := cfg.Providers[old]
	if !ok {
		return fmt.Errorf("provider %q not found", old)
	}
	if _, exists := cfg.Providers[new]; exists {
		return fmt.Errorf("provider %q already exists", new)
	}
	if err := checkModelRefRenameCollisions(cfg, old, new); err != nil {
		return err
	}

	delete(cfg.Providers, old)
	cfg.Providers[new] = pc

	if cfg.Models.Presets != nil {
		renamed := make(map[string]routing.ModelPreset, len(cfg.Models.Presets))
		for name, preset := range cfg.Models.Presets {
			if preset.Provider == old {
				preset.Provider = new
			}
			newName := name
			if prefix := old + "/"; strings.HasPrefix(name, prefix) {
				newName = new + "/" + strings.TrimPrefix(name, prefix)
				// Reject collisions: renaming old/model onto an existing
				// new/model would silently overwrite one preset. Check the
				// original map (not the in-progress rebuilt map) so the
				// result is independent of iteration order.
				if _, exists := cfg.Models.Presets[newName]; exists {
					return fmt.Errorf("preset %q already exists", newName)
				}
				// Keep the in-memory Name in sync with the rekeyed map key
				// so routing reports the new name without a reload.
				preset.Name = newName
			}
			renamed[newName] = preset
		}
		cfg.Models.Presets = renamed
	}

	cfg.Models.Default = renameModelRef(cfg.Models.Default, old, new)
	cfg.Models.Fast = renameModelRef(cfg.Models.Fast, old, new)
	cfg.Models.Reviewer = renameModelRef(cfg.Models.Reviewer, old, new)
	cfg.Indexing.EmbeddingModel = renameModelRef(cfg.Indexing.EmbeddingModel, old, new)
	if len(cfg.Models.Overrides) > 0 {
		renamed := make(map[string]routing.ModelOverride, len(cfg.Models.Overrides))
		for ref, ov := range cfg.Models.Overrides {
			renamed[renameModelRef(ref, old, new)] = ov
		}
		cfg.Models.Overrides = renamed
	}
	for name, agent := range cfg.CustomAgents {
		if agent.Model != "" {
			agent.Model = renameModelRef(agent.Model, old, new)
			cfg.CustomAgents[name] = agent
		}
	}

	if discovered != nil {
		if models, ok := discovered[old]; ok {
			discovered[new] = models
			delete(discovered, old)
		}
	}

	return nil
}

// checkModelRefRenameCollisions rejects a rename that would map one override
// key onto another that is already present, before anything is mutated.
//
// The chat slots need no check: two slots legitimately holding the same model
// is allowed (fast and reviewer fall back to default by design), so a rename
// collapsing them onto one another changes nothing.
func checkModelRefRenameCollisions(cfg *Config, old, new string) error {
	prefix := old + "/"
	for ref := range cfg.Models.Overrides {
		if !strings.HasPrefix(ref, prefix) {
			continue
		}
		renamed := new + "/" + strings.TrimPrefix(ref, prefix)
		if _, exists := cfg.Models.Overrides[renamed]; exists {
			return fmt.Errorf("model reference %q already exists", renamed)
		}
	}
	return nil
}

// renameModelRef rewrites the provider half of a canonical "old/<model>"
// reference. Any other reference is returned unchanged.
func renameModelRef(ref, old, new string) string {
	prefix := old + "/"
	if strings.HasPrefix(ref, prefix) {
		return new + "/" + strings.TrimPrefix(ref, prefix)
	}
	return ref
}
