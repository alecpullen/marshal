package config

import (
	"strings"

	"marshal/internal/llm/routing"
)

// legacyDefaultProfileName is the profile name Default() supplied before the
// direct-models migration. A config file whose [agent_profiles] entries are
// keyed by it, with no [profile] table of its own, meant that profile, so the
// migration has to read it as the default when the file names none.
const legacyDefaultProfileName = "local_balanced"

// defaultProfileName is the profile name the file's [profile] table names, or
// the historical Default() value when it names none. A config that carried
// [agent_profiles.local_balanced] and no [profile] table of its own meant that
// profile by default, so the migration has to read it as the default.
func (l *legacyRouting) defaultProfileName() string {
	if l.profileDefault != "" {
		return l.profileDefault
	}
	return legacyDefaultProfileName
}

// rewriteReferences rekeys every reference in cfg that names a legacy preset
// key onto the canonical "<provider>/<model>" form mergeLegacy rekeyed it to:
// the flat slots, the embedding slot, and each custom agent's model. Without
// this a hand-written model = "big" keeps naming a preset entry that no longer
// exists under that name, and the route fails to resolve.
func (l *legacyRouting) rewriteReferences(cfg *Config) {
	if len(l.renames) == 0 {
		return
	}
	rewrite := func(ref string) string {
		if ref == "" {
			return ""
		}
		if canon, ok := l.renames[ref]; ok {
			return canon
		}
		return ref
	}
	cfg.Models.Default = rewrite(cfg.Models.Default)
	cfg.Models.Fast = rewrite(cfg.Models.Fast)
	cfg.Models.Reviewer = rewrite(cfg.Models.Reviewer)
	cfg.Indexing.EmbeddingModel = rewrite(cfg.Indexing.EmbeddingModel)
	for name, agent := range cfg.CustomAgents {
		if agent.Model == "" {
			continue
		}
		if canon := rewrite(agent.Model); canon != agent.Model {
			agent.Model = canon
			cfg.CustomAgents[name] = agent
		}
	}
}

// legacyRouting is the pre-direct-models view of a config file: the [profile]
// table, [agent_profiles], [models.presets], the [indexing] embedding_preset
// and each custom agent's legacy preset reference.
//
// It exists only between decoding and migration. Nothing outside this
// package's load path sees it: Config carries the flat slots, the sparse
// override table and each custom agent's model reference, and that is all the
// runtime ever reads. The struct is here so an old ~/.config/marshal/config.toml
// still loads and auto-migrates instead of silently losing its model.
type legacyRouting struct {
	// profileDefault and activePreset are the [profile] table's
	// default/active_preset keys.
	profileDefault string
	activePreset   string
	// presets is the [models.presets] table, keyed canonically.
	presets map[string]routing.ModelSpec
	// profiles is the [agent_profiles] table.
	profiles map[string]legacyProfile
	// embeddingPreset is [indexing] embedding_preset.
	embeddingPreset string
	// customAgentPresets is each [custom_agents.<name>] preset reference, by
	// agent name.
	customAgentPresets map[string]string
	// renames is the legacy-name -> canonical-reference map built while
	// decoding, accumulated across layers. A hand-written reference in a
	// custom agent's model, a flat slot or the embedding slot names an old
	// preset key, which mergeLegacy rekeys away, so those references have to
	// be rewritten too or they dangle.
	renames map[string]string
}

// legacyProfile is one [agent_profiles.<name>] entry: the role→binding map
// that used to decide what each role ran on.
type legacyProfile struct {
	name  string
	roles map[routing.AgentRole]legacyBinding
}

// legacyBinding is one role binding: a preset name, or a custom agent name.
type legacyBinding struct {
	preset      string
	customAgent string
}

// mergeLegacy decodes one file mirror's legacy sections into legacy. Later
// layers overwrite earlier ones, exactly as merge does for the modern fields.
//
// A legacy non-canonical preset key ("fast", "coder") is rekeyed to its
// canonical "<provider>/<model>" form here, and every reference to it — in the
// profile bindings, active_preset and embedding_preset — is rewritten in the
// same pass, so migration never sees a name whose entry was rekeyed away.
func mergeLegacy(legacy *legacyRouting, file configFile) {
	if legacy.presets == nil {
		legacy.presets = map[string]routing.ModelSpec{}
	}
	if file.Profile != nil {
		if file.Profile.Default != nil {
			legacy.profileDefault = *file.Profile.Default
		}
		if file.Profile.ActivePreset != nil {
			legacy.activePreset = *file.Profile.ActivePreset
		}
	}
	if file.Indexing != nil && file.Indexing.EmbeddingPreset != nil {
		legacy.embeddingPreset = *file.Indexing.EmbeddingPreset
	}
	renames := map[string]string{}
	if file.Models != nil && file.Models.Presets != nil {
		for name, preset := range file.Models.Presets {
			if !routing.IsCanonicalPresetName(name) && preset.Provider != "" && preset.Model != "" {
				canonical := preset.Provider + "/" + preset.Model
				renames[name] = canonical
				if _, exists := legacy.presets[canonical]; !exists {
					legacy.presets[canonical] = preset
				}
				continue
			}
			if routing.IsCanonicalPresetName(name) && preset.Provider == "" && preset.Model == "" {
				preset.Provider, preset.Model, _ = strings.Cut(name, "/")
			}
			legacy.presets[name] = preset
		}
	}
	if file.AgentProfilesRaw != nil {
		if legacy.profiles == nil {
			legacy.profiles = map[string]legacyProfile{}
		}
		for name, rawRoles := range file.AgentProfilesRaw {
			roles := map[routing.AgentRole]legacyBinding{}
			for roleKey, roleVal := range rawRoles {
				role := routing.AgentRole(roleKey)
				var b legacyBinding
				if s, ok := roleVal.(string); ok {
					b.preset = s
				} else if m, ok := roleVal.(map[string]any); ok {
					if ca, ok := m["custom_agent"].(string); ok {
						b.customAgent = ca
					}
					if p, ok := m["preset"].(string); ok {
						b.preset = p
					}
				}
				roles[role] = b
			}
			legacy.profiles[name] = legacyProfile{name: name, roles: roles}
		}
	}
	if file.CustomAgents != nil {
		if legacy.customAgentPresets == nil {
			legacy.customAgentPresets = map[string]string{}
		}
		for name, a := range file.CustomAgents {
			if a.Preset != "" {
				legacy.customAgentPresets[name] = a.Preset
			}
		}
	}
	if len(renames) == 0 {
		return
	}
	if legacy.renames == nil {
		legacy.renames = map[string]string{}
	}
	for old, canon := range renames {
		legacy.renames[old] = canon
	}
	rewrite := func(ref string) string {
		if canon, ok := renames[ref]; ok {
			return canon
		}
		return ref
	}
	legacy.activePreset = rewrite(legacy.activePreset)
	legacy.embeddingPreset = rewrite(legacy.embeddingPreset)
	for name, profile := range legacy.profiles {
		for role, b := range profile.roles {
			if b.preset != "" {
				b.preset = rewrite(b.preset)
				profile.roles[role] = b
			}
		}
		legacy.profiles[name] = profile
	}
	for name, preset := range legacy.customAgentPresets {
		legacy.customAgentPresets[name] = rewrite(preset)
	}
}
