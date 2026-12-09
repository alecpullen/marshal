package config

import (
	"fmt"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"

	"marshal/internal/llm/routing"
)

// Severity ranks a diagnostic. SeverityError < SeverityWarning < SeverityInfo
// so that sorting by severity places errors first, then warnings, then
// informational notes.
type Severity int

const (
	SeverityError   Severity = 0
	SeverityWarning Severity = 1
	SeverityInfo    Severity = 2
)

// Diagnostic is a single semantic check result on the merged config.
type Diagnostic struct {
	Severity Severity
	Path     string
	Message  string
	Source   string
}

// Diagnose runs semantic checks over the merged config and returns an
// ordered slice of diagnostics: errors first, then warnings, each group
// sorted by Path for stable output.
func Diagnose(cfg Config, layers Layers) []Diagnostic {
	var ds []Diagnostic

	// 1 & 2: provider BaseURL checks
	for name, pc := range cfg.Providers {
		path := "providers." + name + ".base_url"
		if pc.BaseURL == "" {
			ds = append(ds, Diagnostic{
				Severity: SeverityError,
				Path:     path,
				Message:  "provider " + name + " has an empty base_url",
				Source:   layers.ProvenanceOf(path).SetBy.String(),
			})
			continue
		}
		u, err := url.Parse(pc.BaseURL)
		if err != nil || u.Scheme == "" || u.Host == "" {
			ds = append(ds, Diagnostic{
				Severity: SeverityError,
				Path:     path,
				Message:  "provider " + name + " has an invalid base_url",
				Source:   layers.ProvenanceOf(path).SetBy.String(),
			})
		}
	}

	// 3: APIKeyEnv absent from environment (only relevant when no literal api_key is set)
	for name, pc := range cfg.Providers {
		if pc.APIKeyEnv == "" || pc.APIKey != "" {
			continue
		}
		path := "providers." + name + ".api_key_env"
		if v, ok := os.LookupEnv(pc.APIKeyEnv); !ok || v == "" {
			ds = append(ds, Diagnostic{
				Severity: SeverityWarning,
				Path:     path,
				Message:  "provider " + name + " references env var " + pc.APIKeyEnv + " which is not set",
				Source:   layers.ProvenanceOf(path).SetBy.String(),
			})
		}
	}

	// 4: preset Provider not in cfg.Providers
	for name, preset := range cfg.Models.Presets {
		path := "models.presets." + name + ".provider"
		if _, ok := cfg.Providers[preset.Provider]; !ok {
			ds = append(ds, Diagnostic{
				Severity: SeverityError,
				Path:     path,
				Message:  "preset " + name + " references provider " + preset.Provider + " which is not configured",
				Source:   layers.ProvenanceOf(path).SetBy.String(),
			})
		}
	}

	// 5: profile role bound to a Preset or CustomAgent not in config
	for profName, profile := range cfg.AgentProfiles {
		for role, binding := range profile.Roles {
			if binding.Preset != "" {
				path := "agent_profiles." + profName + "." + string(role) + ".preset"
				if _, ok := cfg.Models.Presets[binding.Preset]; !ok {
					ds = append(ds, Diagnostic{
						Severity: SeverityError,
						Path:     path,
						Message:  "profile " + profName + " role " + string(role) + " references preset " + binding.Preset + " which is not configured",
						Source:   layers.ProvenanceOf(path).SetBy.String(),
					})
				}
			}
			if binding.CustomAgent != "" {
				path := "agent_profiles." + profName + "." + string(role) + ".custom_agent"
				if _, ok := cfg.CustomAgents[binding.CustomAgent]; !ok {
					ds = append(ds, Diagnostic{
						Severity: SeverityError,
						Path:     path,
						Message:  "profile " + profName + " role " + string(role) + " references custom_agent " + binding.CustomAgent + " which is not configured",
						Source:   layers.ProvenanceOf(path).SetBy.String(),
					})
				}
			}
		}
	}

	// 6: literal APIKey in project config warns
	for name, pc := range cfg.Providers {
		if pc.APIKey == "" {
			continue
		}
		path := "providers." + name + ".api_key"
		p := layers.ProvenanceOf(path)
		if p.SetBy == LayerProject {
			ds = append(ds, Diagnostic{
				Severity: SeverityWarning,
				Path:     path,
				Message:  "provider " + name + " has a literal api_key in project config; consider using api_key_env instead",
				Source:   p.SetBy.String(),
			})
		}
	}

	// 6b: provider auth mode. merge() copies the field verbatim, so a
	// hand-edited config.toml can carry a value that is silently ignored at
	// runtime. Three cases matter:
	//
	//   - an unknown mode (only "" and "oauth" are accepted);
	//   - auth = "oauth" on a type that has no OAuth backend, where the
	//     setting does nothing and the provider would still demand a key;
	//   - auth = "oauth" alongside api_key/api_key_env, where the key is
	//     dead weight the user probably pasted by mistake.
	//
	// The last is an error rather than a warning because it is a genuine
	// contradiction: the user believes a key is in play and it is not.
	for name, pc := range cfg.Providers {
		path := "providers." + name + ".auth"
		source := layers.ProvenanceOf(path).SetBy.String()
		switch pc.Auth {
		case "":
		case "oauth":
			if pc.Type != "openai_codex" {
				ds = append(ds, Diagnostic{
					Severity: SeverityWarning,
					Path:     path,
					Message:  "provider " + name + " sets auth = \"oauth\" but its type is " + strconv.Quote(pc.Type) + "; auth is ignored for non-OAuth provider types",
					Source:   source,
				})
			}
			if pc.APIKey != "" || pc.APIKeyEnv != "" {
				ds = append(ds, Diagnostic{
					Severity: SeverityError,
					Path:     path,
					Message:  "provider " + name + " sets auth = \"oauth\" and also api_key/api_key_env; the key is unused when auth = \"oauth\"",
					Source:   source,
				})
			}
		default:
			ds = append(ds, Diagnostic{
				Severity: SeverityError,
				Path:     path,
				Message:  "provider " + name + " has unknown auth " + strconv.Quote(pc.Auth) + " (accepted: \"\", \"oauth\"); this setting is ignored",
				Source:   source,
			})
		}
	}

	// 7: legacy settings migrated at load (agent.provider/agent.model, and
	// the per-profile embedding role binding)
	if layers.Migrated {
		path := "agent.provider"
		p := layers.ProvenanceOf(path)
		source := p.SetBy.String()
		ds = append(ds, Diagnostic{
			Severity: SeverityWarning,
			Path:     path,
			Message:  "legacy settings were migrated for this session (agent.provider/agent.model, or the per-profile embedding role binding). The next config save will rewrite these settings.",
			Source:   source,
		})
	}

	// 8: hoist migration outcome. [providers]/[models.presets] in the project
	// config are deprecated (user-global only); LoadLayers moves what it can
	// and reports what it moved and what it could not reconcile.
	for _, name := range layers.HoistConflicts {
		ds = append(ds, Diagnostic{
			Severity: SeverityWarning,
			Path:     name,
			Message:  fmt.Sprintf("project config entry %q conflicts with the user config; kept project-local (deprecated) — resolve manually", name),
			Source:   LayerProject.String(),
		})
	}
	if n := len(layers.HoistedProviders); n > 0 {
		ds = append(ds, Diagnostic{
			Severity: SeverityInfo,
			Path:     "providers",
			Message:  fmt.Sprintf("moved %d provider(s) to the user config", n),
			Source:   LayerProject.String(),
		})
	}
	if n := len(layers.HoistedPresets); n > 0 {
		ds = append(ds, Diagnostic{
			Severity: SeverityInfo,
			Path:     "models.presets",
			Message:  fmt.Sprintf("moved %d preset(s) to the user config", n),
			Source:   LayerProject.String(),
		})
	}

	// 8b: [budgets] is user-global only; invalid values fall back to defaults.
	if layers.ProjectBudgetsIgnored {
		ds = append(ds, Diagnostic{
			Severity: SeverityWarning,
			Path:     "budgets",
			Message:  "[budgets] is user-global only; the project config's section was ignored",
			Source:   LayerProject.String(),
		})
	}
	// 8c: [models] slots are user-global only, like [budgets].
	if layers.ProjectModelsIgnored {
		ds = append(ds, Diagnostic{
			Severity: SeverityWarning,
			Path:     "models",
			Message:  "models.default/fast/reviewer are user-global only; the project config's slot values were ignored",
			Source:   LayerProject.String(),
		})
	}
	for _, path := range layers.BudgetFixes {
		ds = append(ds, Diagnostic{
			Severity: SeverityWarning,
			Path:     path,
			Message:  "invalid value; using the default",
			Source:   LayerUser.String(),
		})
	}

	// 9: MCP server auth mode. config.mcp.set validates this before writing,
	// but merge() copies the field verbatim, so a hand-edited config.toml could
	// carry a value that is silently ignored at runtime: an unknown mode, or
	// auth = "oauth" on a server with no url. The latter never reaches the
	// OAuth path, because manager.startRemote only consults Auth after the
	// transport has already resolved to "http" — so the user gets no feedback
	// that their entry does nothing. Reporting it as a config diagnostic (not
	// a merge error) keeps a typo from being fatal to startup while still
	// surfacing it.
	//
	// A url is the load-time proxy for "is the http transport": Transport's
	// http branch requires url to be set, so an empty url can never resolve to
	// http. The full Transport/ValidateRemoteServer rule lives in
	// internal/tools/mcp, which imports this package — checking it here would
	// be an import cycle, and duplicating the whole derivation would let the
	// two policies drift.
	for name, srv := range cfg.MCP.Servers {
		path := "mcp.servers." + name + ".auth"
		source := layers.ProvenanceOf(path).SetBy.String()
		switch srv.Auth {
		case "":
		case "oauth":
			if srv.URL == "" {
				ds = append(ds, Diagnostic{
					Severity: SeverityError,
					Path:     path,
					Message:  "mcp server " + name + " sets auth = \"oauth\" but has no url; OAuth requires the http transport, so this setting is ignored",
					Source:   source,
				})
			}
		default:
			ds = append(ds, Diagnostic{
				Severity: SeverityError,
				Path:     path,
				Message:  "mcp server " + name + " has unknown auth " + strconv.Quote(srv.Auth) + " (accepted: \"\", \"oauth\"); this setting is ignored",
				Source:   source,
			})
		}
	}

	// 10: [tui.side_panel] sizing keys. The side rail was removed in favour
	// of the Ctrl+B session sheet, so enabled/min_width/width_pct/min_cols/
	// max_cols still parse (existing files must keep loading) but do
	// nothing. One diagnostic however many layers set them; hidden keeps
	// its meaning as the sheet's section filter and is not reported.
	if len(layers.SidePanelIgnoredBy) > 0 {
		sources := make([]string, len(layers.SidePanelIgnoredBy))
		for i, l := range layers.SidePanelIgnoredBy {
			sources[i] = l.String()
		}
		ds = append(ds, Diagnostic{
			Severity: SeverityWarning,
			Path:     "tui.side_panel",
			Message:  "tui.side_panel.enabled/min_width/width_pct/min_cols/max_cols are ignored — the side rail was removed; use Ctrl+B for the session sheet",
			Source:   strings.Join(sources, ", "),
		})
	}

	// 11: [tui.transcript]. The density ladder and beat folding were removed:
	// the transcript has one level of detail. density and fold_finished_tasks
	// still parse (existing files must keep loading) but do nothing. One
	// diagnostic however many layers set them.
	if len(layers.TranscriptIgnoredBy) > 0 {
		sources := make([]string, len(layers.TranscriptIgnoredBy))
		for i, l := range layers.TranscriptIgnoredBy {
			sources[i] = l.String()
		}
		ds = append(ds, Diagnostic{
			Severity: SeverityWarning,
			Path:     "tui.transcript",
			Message:  "tui.transcript.density and fold_finished_tasks are ignored — the transcript has one level of detail; Enter or a click expands a row, Ctrl+G expands everything",
			Source:   strings.Join(sources, ", "),
		})
	}

	// 12: [tui.live_box]. The box became the tray, which has one layout.
	// layout still parses (existing files must keep loading) but does
	// nothing. One diagnostic however many layers set it.
	if len(layers.LiveBoxIgnoredBy) > 0 {
		sources := make([]string, len(layers.LiveBoxIgnoredBy))
		for i, l := range layers.LiveBoxIgnoredBy {
			sources[i] = l.String()
		}
		ds = append(ds, Diagnostic{
			Severity: SeverityWarning,
			Path:     "tui.live_box",
			Message:  "tui.live_box.layout is ignored — the live box became the tray, which has one layout",
			Source:   strings.Join(sources, ", "),
		})
	}

	// 13: snapshot storage budgets. Both are user-configurable byte sizes and
	// merge() copies them verbatim, so a hand-edited config can carry 0 or a
	// negative value. Zero does NOT disable budgets — an invalid limit fails
	// closed for storage — so it must be reported rather than silently
	// accepted, and never normalized to "unlimited". The write-time setters
	// (config.snapshots.set, the settings frame) enforce the same rule before
	// saving, so an invalid value is never persisted in the first place; this
	// catch covers files edited outside those paths.
	for _, d := range ValidateSnapshotLimits(cfg) {
		d.Source = layers.ProvenanceOf(d.Path).SetBy.String()
		ds = append(ds, d)
	}
	if layers.ProjectSnapshotGlobalIgnored {
		ds = append(ds, Diagnostic{
			Severity: SeverityWarning,
			Path:     "snapshots.global_max_bytes",
			Message:  "snapshots.global_max_bytes is user-global only; the project config's value is ignored",
			Source:   LayerProject.String(),
		})
	}
	if layers.ProjectPreferSharedIgnored {
		ds = append(ds, Diagnostic{
			Severity: SeverityWarning,
			Path:     "skills.prefer_shared",
			Message:  "skills.prefer_shared is user-global only; the project config's value is ignored",
			Source:   LayerProject.String(),
		})
	}
	if layers.ProjectExternalAgentsIgnored {
		ds = append(ds, Diagnostic{
			Severity: SeverityWarning,
			Path:     "external_agents",
			Message:  "[external_agents] in the project config is ignored; it belongs in the user config",
			Source:   LayerProject.String(),
		})
	}

	if layers.ProjectCredentialsIgnored {
		ds = append(ds, Diagnostic{
			Severity: SeverityWarning,
			Path:     "credentials",
			Message:  "[credentials] is user-global only; the project config's section was ignored",
			Source:   LayerProject.String(),
		})
	}
	// 14: sandbox env allowlist. An explicit-empty allowlist is a deliberate
	// opt-out, but it is also reachable by accident: the /settings list-drill
	// stores [] when its last entry is deleted, and the value is merged
	// wholesale, so once written it is indistinguishable from a curated list.
	// It strips HOME — and with it the GOPATH/GOMODCACHE that the Go toolchain
	// derives — so every `go` invocation in the shell breaks. That is too
	// consequential to leave unreported, hence a warning naming the layer that
	// set it rather than an error or a silent default.
	if al := cfg.Tools.Shell.Sandbox.EnvAllowlist; al != nil && len(al) == 0 {
		path := "tools.shell.sandbox.env_allowlist"
		ds = append(ds, Diagnostic{
			Severity: SeverityWarning,
			Path:     path,
			Message:  "sandbox env allowlist is explicitly empty — the child gets almost no environment, stripping HOME (and with it GOPATH/GOMODCACHE) so toolchain commands such as `go build` fail; restore the defaults or list the variables you need",
			Source:   layers.ProvenanceOf(path).SetBy.String(),
		})
	}

	// Interaction migration notices are source-specific and already carry
	// their layer; append them before the sort so they order with the rest.
	ds = append(ds, layers.InteractionNotices...)

	// 15: removed privacy.remote_limit_discovery. The third-party limits
	// table it gated is gone, so the key is dropped on the next save. Report
	// it once per load rather than letting an explicit opt-out vanish
	// silently — the same treatment as the dead tui.side_panel keys above.
	if len(layers.RemoteLimitDiscoverySetBy) > 0 {
		sources := make([]string, len(layers.RemoteLimitDiscoverySetBy))
		for i, l := range layers.RemoteLimitDiscoverySetBy {
			sources[i] = l.String()
		}
		ds = append(ds, Diagnostic{
			Severity: SeverityWarning,
			Path:     "privacy.remote_limit_discovery",
			Message:  "privacy.remote_limit_discovery is ignored — the third-party limits table was removed; context and output limits now come from the preset and a provider-reported probe only",
			Source:   strings.Join(sources, ", "),
		})
	}

	// 16: preset pointing at a local endpoint without local_only and without
	// an explicit window. Limits default off preset.LocalOnly, which config
	// loading never derives from the provider's base_url, so a hand-written
	// local preset silently resolves the remote 1M/128K pair: compaction then
	// effectively never fires on a model that serves 8k. Materialize and the
	// TUI set LocalOnly correctly, so this only catches configs written by
	// hand or by an older version.
	for name, preset := range cfg.Models.Presets {
		pc, ok := cfg.Providers[preset.Provider]
		if !ok || preset.ContextWindow != 0 || preset.LocalOnly {
			continue
		}
		if pc.BaseURL != "" && routing.IsLocalProvider(pc.BaseURL) {
			path := "models.presets." + name + ".local_only"
			ds = append(ds, Diagnostic{
				Severity: SeverityWarning,
				Path:     path,
				Message:  "preset " + name + " targets the local endpoint " + pc.BaseURL + " but does not set local_only or context_window, so it resolves the remote 1M-token default; set local_only = true or an explicit context_window",
				Source:   layers.ProvenanceOf(path).SetBy.String(),
			})
		}
	}

	// 17: direct model references ([models] slots, [indexing] embedding_model,
	// custom agents' model, and every [models.overrides] key) must parse as
	// canonical "<provider>/<model>" and name a configured provider. They need
	// no preset, so a typo here would otherwise only surface at resolve time.
	for _, ref := range []struct {
		path  string
		value string
	}{
		{"models.default", cfg.Models.Default},
		{"models.fast", cfg.Models.Fast},
		{"models.reviewer", cfg.Models.Reviewer},
		{"indexing.embedding_model", cfg.Indexing.EmbeddingModel},
	} {
		ds = append(ds, directModelDiagnostic(ref.path, ref.value, cfg,
			layers.ProvenanceOf(ref.path).SetBy.String())...)
	}
	agentNames := make([]string, 0, len(cfg.CustomAgents))
	for name := range cfg.CustomAgents {
		agentNames = append(agentNames, name)
	}
	sort.Strings(agentNames)
	for _, name := range agentNames {
		agent := cfg.CustomAgents[name]
		path := "custom_agents." + name + ".model"
		ds = append(ds, directModelDiagnostic(path, agent.Model, cfg,
			layers.ProvenanceOf(path).SetBy.String())...)
	}
	overrideRefs := make([]string, 0, len(cfg.Models.Overrides))
	for ref := range cfg.Models.Overrides {
		overrideRefs = append(overrideRefs, ref)
	}
	sort.Strings(overrideRefs)
	for _, ref := range overrideRefs {
		// The dotted-path walk cannot express this entry: a model reference
		// routinely contains dots ("deepseek-v4.1-flash"), which the path
		// splitter would read as further map keys. Look the map entry up
		// directly so the diagnostic names the layer that set it.
		ds = append(ds, directModelDiagnostic("models.overrides."+ref, ref, cfg,
			layers.ProvenanceOfModelOverride(ref).SetBy.String())...)
	}

	// 18: the flat slots bypass the profile chain, so a role the default
	// profile bound to a custom agent stops using that agent once
	// models.default/fast/reviewer are set — and load-time migration sets
	// models.default for essentially every legacy config. The binding is not
	// wrong, it is simply no longer consulted, so report it instead of
	// letting the agent quietly fall out of use.
	if cfg.Models.Default != "" || cfg.Models.Fast != "" || cfg.Models.Reviewer != "" {
		if profile, ok := cfg.AgentProfiles[cfg.Profile.Default]; ok {
			var roles []string
			for role, binding := range profile.Roles {
				if binding.CustomAgent != "" {
					roles = append(roles, string(role))
				}
			}
			if len(roles) > 0 {
				sort.Strings(roles)
				path := "agent_profiles." + cfg.Profile.Default
				ds = append(ds, Diagnostic{
					Severity: SeverityWarning,
					Path:     path,
					Message: "profile " + cfg.Profile.Default + " binds " + strings.Join(roles, ", ") +
						" to a custom_agent, but models.default/fast/reviewer select the model directly, so the binding is not used; set the agent's model on the slot, or run the agent by name",
					Source: layers.ProvenanceOf(path).SetBy.String(),
				})
			}
		}
	}

	// 19: a legacy [models.presets] entry and a [models.overrides] entry for
	// the same model. The override is authoritative (buildModelPreset), so
	// tuning the preset sets and the override leaves automatic is not used —
	// it is the price of "unset in the override means automatic", which is
	// what makes a reset in the override editor take effect. Migration derives
	// each override from its preset, so a migrated config never trips this; it
	// fires for a hand-written pair, and again when a field is reset in the
	// override while the preset still carries it.
	for _, ref := range overrideRefs {
		preset, ok := cfg.Models.Presets[ref]
		if !ok {
			continue
		}
		shadowed := shadowedPresetFields(&cfg, ref, preset, cfg.Models.Overrides[ref])
		if len(shadowed) == 0 {
			continue
		}
		ds = append(ds, Diagnostic{
			Severity: SeverityWarning,
			Path:     "models.presets." + ref,
			Message: "models.overrides." + ref + " is authoritative, so the preset's " +
				strings.Join(shadowed, ", ") +
				" is not used; set the value on the override entry or delete the override",
			Source: layers.ProvenanceOfModelOverride(ref).SetBy.String(),
		})
	}

	// Sort: errors before warnings, then by Path within each group.
	sort.SliceStable(ds, func(i, j int) bool {
		if ds[i].Severity != ds[j].Severity {
			return ds[i].Severity < ds[j].Severity
		}
		return ds[i].Path < ds[j].Path
	})

	return ds
}

// directModelDiagnostic validates one canonical "<provider>/<model>"
// reference from the flat model schema. An empty reference is fine (the slot
// is simply unset); a malformed one or an unconfigured provider is an error,
// because neither can ever resolve.
//
// source is the layer attribution, passed in rather than derived from path so
// callers whose path is not a walkable dotted path — [models.overrides] keys
// are model references and routinely contain dots — can supply the layer they
// looked up themselves.
func directModelDiagnostic(path, ref string, cfg Config, source string) []Diagnostic {
	if ref == "" {
		return nil
	}
	provider, _, ok := routing.ParseModelRef(ref)
	if !ok {
		return []Diagnostic{{
			Severity: SeverityError,
			Path:     path,
			Message:  ref + " is not a canonical <provider>/<model> reference",
			Source:   source,
		}}
	}
	if _, known := cfg.Providers[provider]; !known {
		return []Diagnostic{{
			Severity: SeverityError,
			Path:     path,
			Message:  ref + " names provider " + provider + " which is not configured",
			Source:   source,
		}}
	}
	return nil
}

// shadowedPresetFields names the tuning a legacy [models.presets] entry sets
// that the model's (authoritative) [models.overrides] entry leaves automatic,
// and which resolution therefore ignores.
//
// It compares against presetOverride, the same projection the load-time
// migration writes into [models.overrides], so a config migration produced
// reports nothing: every field the preset really differs by is already on the
// override.
func shadowedPresetFields(cfg *Config, ref string, preset routing.ModelPreset, override routing.ModelOverride) []string {
	fromPreset, differs := presetOverride(cfg, ref, preset)
	if !differs {
		return nil
	}
	var out []string
	add := func(name string, presetSets, overrideSets bool) {
		if presetSets && !overrideSets {
			out = append(out, name)
		}
	}
	add("context_window", fromPreset.ContextWindow > 0, override.ContextWindow > 0)
	add("max_output_tokens", fromPreset.MaxOutputTokens > 0, override.MaxOutputTokens > 0)
	add("tool_calling", fromPreset.ToolCalling != "", override.ToolCalling != "")
	add("vision", fromPreset.Vision != "", override.Vision != "")
	add("thinking", fromPreset.Thinking != "", override.Thinking != "")
	add("thinking_options", fromPreset.ThinkingOptions != nil, override.ThinkingOptions != nil)
	add("reasoning_history", fromPreset.ReasoningHistory != "", override.ReasoningHistory != "")
	add("temperature", fromPreset.Temperature != nil, override.Temperature != nil)
	add("verification_gate", fromPreset.VerificationGate != nil, override.VerificationGate != nil)
	add("pricing", fromPreset.Pricing != nil, override.Pricing != nil)
	return out
}
