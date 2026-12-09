package config

import (
	"strings"

	"marshal/internal/llm/routing"
)

// MigrateLegacyAgentModel rewrites a legacy [agent] provider+model pair into
// a single-model profile and preset. It returns true when it made changes.
//
// The provider and model are passed as explicit arguments (read from the raw
// file mirror in LoadLayers) because the fields no longer exist on AgentConfig.
// The migration creates a preset named "<provider>/<model>", sets
// Profile.Default = "single" and Profile.ActivePreset to the preset name,
// and inserts a single-model profile into AgentProfiles so the router can
// resolve every role through it.
//
// "No usable default profile" means the name in cfg.Profile.Default does not
// resolve to an entry in cfg.AgentProfiles — not merely that the string is
// empty. Default() supplies Profile.Default = "local_balanced", so a config
// that omits [profile] entirely still arrives here naming a profile nothing
// defines.
//
// Existing presets and profiles are never disturbed.
func MigrateLegacyAgentModel(cfg *Config, provider, model string) bool {
	if provider == "" || model == "" {
		return false
	}
	if _, ok := cfg.AgentProfiles[cfg.Profile.Default]; ok {
		return false
	}
	// If the config already names an active preset (e.g. from a project config
	// that has moved to the new [profile] active_preset format), don't let the
	// legacy [agent] provider/model pair override it. The active preset wins.
	if cfg.Profile.ActivePreset != "" {
		return false
	}

	presetName := provider + "/" + model

	// Insert preset, preserving existing entries.
	if cfg.Models.Presets == nil {
		cfg.Models.Presets = make(map[string]routing.ModelPreset)
	}
	if _, exists := cfg.Models.Presets[presetName]; !exists {
		// Carry local-ness onto the preset. The deleted legacyRoute gated on
		// !RemoteAllowed && !isLocalProvider(LegacyProvider); presets gate on
		// preset.LocalOnly instead. Without this a local-only user — the
		// default, since remote_providers_allowed is false — migrates into a
		// preset the remote gate immediately blocks.
		//
		// The base URL is the real signal, so a provider with no configured
		// entry is never assumed local: guessing wrong here would let a
		// remote endpoint past a privacy gate the user did not open.
		localOnly := false
		if pc, ok := cfg.Providers[provider]; ok && pc.BaseURL != "" {
			localOnly = routing.IsLocalProvider(pc.BaseURL)
		}
		cfg.Models.Presets[presetName] = routing.ModelPreset{
			Name:      presetName,
			Provider:  provider,
			Model:     model,
			LocalOnly: localOnly,
		}
	}

	// Insert single-model profile, preserving existing entries.
	if cfg.AgentProfiles == nil {
		cfg.AgentProfiles = make(map[string]routing.AgentProfile)
	}
	if _, exists := cfg.AgentProfiles["single"]; !exists {
		cfg.AgentProfiles["single"] = routing.SingleModelProfile("single", presetName)
	}

	cfg.Profile.Default = "single"
	cfg.Profile.ActivePreset = presetName

	return true
}

// MigrateLegacyRouting moves a config written against the old preset and
// profile schema onto the flat model slots. It runs after
// MigrateLegacyAgentModel and MigrateEmbeddingRoleBinding, so those have
// already populated the legacy fields it reads.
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
func MigrateLegacyRouting(cfg *Config) bool {
	changed := false

	defaultProfile := cfg.AgentProfiles[cfg.Profile.Default]
	// boundPreset reads the default profile's binding for role *explicitly*.
	//
	// It must not go through EffectiveBinding: that resolves the inheritance
	// chain, and every chat role falls back to RoleImplementer there. An
	// unbound fast or reviewer slot would then look exactly like one bound to
	// the implementer preset, and migration would copy the implementer model
	// into [models] fast/reviewer. That state is reachable in practice —
	// MigrateLegacyAgentModel persists a profile bound to the old model, a
	// later /models or /connect switch changes active_preset, and the stale
	// bindings remain — so copying the fallback would silently pin background
	// (title/router/summarizer/repo_scout) and reviewer work to the model the
	// user just moved away from, because the filled slots bypass the profile
	// chain that used to keep them current.
	//
	// A CustomAgent binding contributes nothing here: a flat slot can only
	// name a model reference, and Diagnose reports the binding it shadows.
	boundPreset := func(role routing.AgentRole) string {
		binding, ok := defaultProfile.Roles[role]
		if !ok {
			return ""
		}
		return binding.Preset
	}

	// [models] default: the active preset, else the default profile's
	// implementer binding, else the sole preset when there is exactly one.
	// Every candidate is canonicalized first: a pre-canonical file names its
	// presets "fast"/"coder", and copying such a name into the slot would
	// seed a reference the router cannot resolve — and would switch the
	// config into direct-model mode, bypassing the profile chain that used
	// to handle it.
	if cfg.Models.Default == "" {
		switch {
		case cfg.Profile.ActivePreset != "":
			cfg.Models.Default = canonicalModelRef(cfg, cfg.Profile.ActivePreset)
		case boundPreset(routing.RoleImplementer) != "":
			cfg.Models.Default = canonicalModelRef(cfg, boundPreset(routing.RoleImplementer))
		case len(cfg.Models.Presets) == 1:
			for name := range cfg.Models.Presets {
				cfg.Models.Default = canonicalModelRef(cfg, name)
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
		fast := canonicalModelRef(cfg, boundPreset(routing.RoleFast))
		if fast == "" || fast == cfg.Models.Default {
			// No explicit "fast" binding, or one that only restates the
			// default: a uniform FastRoles binding is the other way a
			// profile can express the same split.
			if u := canonicalModelRef(cfg, uniformFastPreset(defaultProfile)); u != "" {
				fast = u
			}
		}
		if fast != "" && fast != cfg.Models.Default {
			cfg.Models.Fast = fast
			changed = true
		}
	}
	if cfg.Models.Reviewer == "" {
		if p := canonicalModelRef(cfg, boundPreset(routing.RoleReviewer)); p != "" && p != cfg.Models.Default {
			cfg.Models.Reviewer = p
			changed = true
		}
	}

	// [indexing] embedding_model: the legacy embedding preset. The
	// profile-binding form was already moved into EmbeddingPreset by
	// MigrateEmbeddingRoleBinding.
	if cfg.Indexing.EmbeddingModel == "" && cfg.Indexing.EmbeddingPreset != "" {
		if ref := canonicalModelRef(cfg, cfg.Indexing.EmbeddingPreset); ref != "" {
			cfg.Indexing.EmbeddingModel = ref
			changed = true
		}
	}

	// [custom_agents.*] model: the legacy preset reference.
	for name, ca := range cfg.CustomAgents {
		if ca.Model == "" && ca.Preset != "" {
			if ref := canonicalModelRef(cfg, ca.Preset); ref != "" {
				ca.Model = ref
				cfg.CustomAgents[name] = ca
				changed = true
			}
		}
	}

	// [models.overrides]: only the fields that differ from what resolution
	// would synthesize anyway. A preset that only restates the defaults is
	// boilerplate and contributes nothing.
	if cfg.Models.Overrides == nil {
		cfg.Models.Overrides = map[string]routing.ModelOverride{}
	}
	for ref, preset := range cfg.Models.Presets {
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
// resolves to neither yields "": an unset slot leaves the legacy profile
// chain in charge, whereas an unresolvable slot would switch the config into
// direct-model mode and break every role.
func canonicalModelRef(cfg *Config, ref string) string {
	if ref == "" {
		return ""
	}
	if _, _, ok := routing.ParseModelRef(ref); ok {
		return ref
	}
	if preset, ok := cfg.Models.Presets[ref]; ok && preset.Provider != "" && preset.Model != "" {
		return preset.Provider + "/" + preset.Model
	}
	return ""
}

// uniformFastPreset returns the preset every explicitly-bound FastRoles
// member names, when they agree on one. A legacy profile sometimes spelled
// the fast split out by binding title/router/repo_scout/summarizer
// individually instead of binding the "fast" rung, and that split is the same
// information [models] fast carries. Returns "" when nothing is bound or the
// bindings disagree.
func uniformFastPreset(profile routing.AgentProfile) string {
	found := ""
	for role := range routing.FastRoles {
		binding, ok := profile.Roles[role]
		if !ok || binding.Preset == "" {
			continue
		}
		if found != "" && binding.Preset != found {
			return ""
		}
		found = binding.Preset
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
// would make the next resolution re-guess them. Such an entry is not
// boilerplate, but it is also not user intent — spec §3.5 step 5 asks for
// exactly this comparison, and the file converges on minimal once presets
// themselves are gone (M6), because a model with no entry falls back to the
// probe and the catalog anyway.
func presetOverride(cfg *Config, ref string, preset routing.ModelPreset) (ov routing.ModelOverride, differs bool) {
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
// binding ([agent_profiles.<name>.roles] embedding = "<preset>") to the
// structural [indexing] embedding_preset field. The role binding sat on the
// active profile, so profile synthesis, /models and /connect (which force
// Profile.Default = "single"), and the config.agent_profiles.set tool could
// all silently drop it. Returns true when it changed anything.
//
// Like MigrateLegacyAgentModel this runs in memory at load; the legacy key
// disappears from the file on the next config save. When several profiles
// bind embedding, the active profile's binding wins (it was the one actually
// in effect); an existing embedding_preset always wins over any binding. A
// binding that names a CustomAgent (rather than a Preset) is stripped but
// does not set EmbeddingPreset — a custom agent cannot embed.
func MigrateEmbeddingRoleBinding(cfg *Config) bool {
	var active string
	changed := false
	for name, profile := range cfg.AgentProfiles {
		b, ok := profile.Roles[routing.RoleEmbedding]
		if !ok {
			continue
		}
		if name == cfg.Profile.Default {
			active = b.Preset
		} else if active == "" {
			active = b.Preset
		}
		delete(profile.Roles, routing.RoleEmbedding)
		cfg.AgentProfiles[name] = profile
		changed = true
	}
	if cfg.Indexing.EmbeddingPreset == "" && active != "" {
		cfg.Indexing.EmbeddingPreset = active
	}
	return changed
}
