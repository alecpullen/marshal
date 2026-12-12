package config

import (
	"strings"

	"marshal/internal/llm/routing"
)

// MigrateLegacyAgentModel folds a legacy [agent] provider+model pair onto the
// default model slot. It returns true when it made a change.
//
// The provider and model are passed as explicit arguments (read from the raw
// file mirror in LoadLayers) because the fields no longer exist on
// AgentConfig. The pair only decides the slot when nothing more specific
// already has: an explicit models.default, an active preset, or a stored
// default profile all win, and the legacy pair is left alone.
//
// "A stored default profile" means the name in legacy.profileDefault resolves
// to an entry in legacy.profiles — not merely that the string is empty.
func MigrateLegacyAgentModel(cfg *Config, legacy *legacyRouting, provider, model string) bool {
	if provider == "" || model == "" {
		return false
	}
	if cfg.Models.Default != "" {
		return false
	}
	if legacy != nil {
		if _, ok := legacy.profiles[legacy.defaultProfileName()]; ok {
			return false
		}
		// If the config already names an active preset (e.g. from a project
		// config that has moved to the [profile] active_preset format), don't
		// let the legacy [agent] provider/model pair override it.
		if legacy.activePreset != "" {
			return false
		}
	}
	cfg.Models.Default = provider + "/" + model
	return true
}

// MigrateLegacyRouting moves a config written against the old preset and
// profile schema onto the flat model slots. It runs after
// MigrateLegacyAgentModel and MigrateEmbeddingRoleBinding, so those have
// already populated the legacy state it reads.
//
// It fills [models] default/fast/reviewer, [indexing] embedding_model, each
// custom agent's model, and — for every [models.presets] entry carrying real
// tuning — the matching sparse [models.overrides] entry. Pure boilerplate
// presets (which only restate the synthesized defaults) are dropped rather
// than copied, so the migrated config stays minimal. Returns true when any
// legacy section contributed a value.
//
// Existing values always win: the migration only fills what is empty, so a
// file that has already been migrated is untouched.
func MigrateLegacyRouting(cfg *Config, legacy *legacyRouting) bool {
	if legacy == nil {
		return false
	}
	changed := false

	// Rekey any reference that still names a legacy preset key before the
	// slots are filled, so a hand-written models.default = "big" or a custom
	// agent's model = "big" points at the canonical entry rather than at a
	// name mergeLegacy just rekeyed away.
	legacy.rewriteReferences(cfg)

	defaultProfile := legacy.profiles[legacy.defaultProfileName()]
	// boundPreset reads the default profile's binding for role *explicitly*.
	//
	// It must not walk an inheritance chain: an unbound fast or reviewer slot
	// would then look exactly like one bound to the implementer's preset, and
	// migration would copy the implementer model into [models] fast/reviewer.
	// That state is reachable in practice — a later /models or /connect switch
	// changes active_preset and the stale bindings remain — so copying the
	// fallback would silently pin background (title/router/summarizer/
	// repo_scout) and reviewer work to the model the user just moved away from.
	//
	// A CustomAgent binding contributes nothing here: a flat slot can only
	// name a model reference, and Diagnose reports the binding it shadows.
	boundPreset := func(role routing.AgentRole) string {
		b, ok := defaultProfile.roles[role]
		if !ok {
			return ""
		}
		return b.preset
	}

	// [models] default: the active preset, else the default profile's
	// implementer binding, else the sole preset when there is exactly one.
	// Every candidate is canonicalized first: a pre-canonical file names its
	// presets "fast"/"coder", and copying such a name into the slot would seed
	// a reference the router cannot resolve.
	if cfg.Models.Default == "" {
		switch {
		case legacy.activePreset != "":
			cfg.Models.Default = canonicalModelRef(legacy, legacy.activePreset)
		case boundPreset(routing.RoleImplementer) != "":
			cfg.Models.Default = canonicalModelRef(legacy, boundPreset(routing.RoleImplementer))
		case len(legacy.presets) == 1:
			for name := range legacy.presets {
				cfg.Models.Default = canonicalModelRef(legacy, name)
			}
		}
		if cfg.Models.Default != "" {
			changed = true
		}
	}

	// [models] fast and reviewer: only when the default profile bound that
	// slot explicitly and its preset differs from the default slot, which is
	// exactly the information the flat slot needs to preserve. A profile that
	// spelled the fast split out by binding the FastRoles members
	// individually carries the same information, so that is the fallback.
	if cfg.Models.Fast == "" {
		fast := canonicalModelRef(legacy, boundPreset(routing.RoleFast))
		if fast == "" || fast == cfg.Models.Default {
			if u := canonicalModelRef(legacy, uniformFastPreset(defaultProfile)); u != "" {
				fast = u
			}
		}
		if fast != "" && fast != cfg.Models.Default {
			cfg.Models.Fast = fast
			changed = true
		}
	}
	if cfg.Models.Reviewer == "" {
		if p := canonicalModelRef(legacy, boundPreset(routing.RoleReviewer)); p != "" && p != cfg.Models.Default {
			cfg.Models.Reviewer = p
			changed = true
		}
	}

	// [indexing] embedding_model: the legacy embedding preset. The
	// profile-binding form was already folded in by MigrateEmbeddingRoleBinding.
	if cfg.Indexing.EmbeddingModel == "" && legacy.embeddingPreset != "" {
		if ref := canonicalModelRef(legacy, legacy.embeddingPreset); ref != "" {
			cfg.Indexing.EmbeddingModel = ref
			changed = true
		}
	}

	// [custom_agents.*] model: the legacy preset reference.
	for name, ref := range legacy.customAgentPresets {
		agent, ok := cfg.CustomAgents[name]
		if !ok || agent.Model != "" {
			continue
		}
		if canonical := canonicalModelRef(legacy, ref); canonical != "" {
			agent.Model = canonical
			cfg.CustomAgents[name] = agent
			changed = true
		}
	}

	// [models.overrides]: only the fields that differ from what resolution
	// would synthesize anyway. A preset that only restates the defaults is
	// boilerplate and contributes nothing.
	if len(legacy.presets) > 0 && cfg.Models.Overrides == nil {
		cfg.Models.Overrides = map[string]routing.ModelOverride{}
	}
	for ref, preset := range legacy.presets {
		ov, differs := presetOverride(cfg, ref, preset)
		if !differs {
			continue
		}
		if _, exists := cfg.Models.Overrides[ref]; exists {
			continue
		}
		cfg.Models.Overrides[ref] = ov
		changed = true
	}

	return changed
}

// canonicalModelRef maps a legacy preset name onto the canonical
// "<provider>/<model>" reference migration writes into a flat slot. A
// reference that is already canonical is returned unchanged; a preset still
// keyed by its legacy name contributes its provider/model pair. A name that
// resolves to neither yields "": an unset slot leaves the model unconfigured,
// whereas an unresolvable slot would fail every resolution.
func canonicalModelRef(legacy *legacyRouting, ref string) string {
	if ref == "" {
		return ""
	}
	if _, _, ok := routing.ParseModelRef(ref); ok {
		return ref
	}
	if legacy == nil {
		return ""
	}
	if preset, ok := legacy.presets[ref]; ok && preset.Provider != "" && preset.Model != "" {
		return preset.Provider + "/" + preset.Model
	}
	return ""
}

// uniformFastPreset returns the preset every explicitly-bound FastRoles member
// names, when they agree on one. A legacy profile sometimes spelled the fast
// split out by binding title/router/repo_scout/summarizer individually instead
// of binding the "fast" rung, and that split is the same information
// [models] fast carries. Returns "" when nothing is bound or the bindings
// disagree.
func uniformFastPreset(profile legacyProfile) string {
	found := ""
	for role := range routing.FastRoles {
		b, ok := profile.roles[role]
		if !ok || b.preset == "" {
			continue
		}
		if found != "" && b.preset != found {
			return ""
		}
		found = b.preset
	}
	return found
}

// presetOverride expresses the parts of a legacy preset that differ from the
// synthesized default as a sparse ModelOverride. differs is false when the
// preset says nothing beyond what the provider and locality already imply.
//
// "Differs" is judged against the synthesized default, not against where the
// value came from, so a preset that /connect materialized from a provider
// probe keeps the probed limits, tool calling and pricing as an override
// entry: they genuinely differ from DefaultModelLimits, and dropping them
// would make the next resolution re-guess them. A model with no entry falls
// back to the probe and the catalogue anyway.
func presetOverride(cfg *Config, ref string, preset routing.ModelSpec) (ov routing.ModelOverride, differs bool) {
	provider := preset.Provider
	if provider == "" {
		provider, _, _ = strings.Cut(ref, "/")
	}
	local := routing.IsLocalProvider(cfg.Providers[provider].BaseURL)
	defCtx, defOut := routing.DefaultModelLimits(local)

	if preset.ContextWindow > 0 && preset.ContextWindow != defCtx {
		ov.ContextWindow = preset.ContextWindow
	}
	if preset.MaxOutputTokens > 0 && preset.MaxOutputTokens != defOut {
		ov.MaxOutputTokens = preset.MaxOutputTokens
	}
	ov.ToolCalling = preset.ToolCalling
	ov.Vision = preset.Vision
	ov.Thinking = preset.Thinking
	ov.ThinkingOptions = preset.ThinkingOptions
	ov.ReasoningHistory = preset.ReasoningHistory
	ov.Temperature = preset.Temperature
	ov.VerificationGate = preset.VerificationGate
	ov.Pricing = preset.Pricing
	return ov, !ov.IsZero()
}

// MigrateEmbeddingRoleBinding moves the legacy per-profile embedding role
// binding ([agent_profiles.<name>.roles] embedding = "<preset>") onto the
// structural [indexing] embedding_model slot. The role binding sat on the
// active profile, so profile synthesis, /models and /connect (which used to
// force a "single" profile), and the config.agent_profiles.set tool could all
// silently drop it. Returns true when it changed anything.
//
// Like MigrateLegacyAgentModel this runs in memory at load; the legacy key
// disappears from the file on the next config save. When several profiles bind
// embedding, the active profile's binding wins (it was the one actually in
// effect); an existing embedding_preset always wins over any binding. A
// binding that names a CustomAgent (rather than a preset) is stripped but does
// not set the embedding preset — a custom agent cannot embed.
func MigrateEmbeddingRoleBinding(legacy *legacyRouting) bool {
	if legacy == nil {
		return false
	}
	var active string
	changed := false
	for name, profile := range legacy.profiles {
		b, ok := profile.roles[routing.RoleEmbedding]
		if !ok {
			continue
		}
		if name == legacy.defaultProfileName() {
			active = b.preset
		} else if active == "" {
			active = b.preset
		}
		delete(profile.roles, routing.RoleEmbedding)
		legacy.profiles[name] = profile
		changed = true
	}
	if legacy.embeddingPreset == "" && active != "" {
		legacy.embeddingPreset = active
	}
	return changed
}
