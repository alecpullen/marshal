package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"marshal/internal/interaction"
	"marshal/internal/llm/routing"
	"marshal/internal/strutil"
)

// SaveProjectConfig writes the essential settings-editable sections of cfg to
// path (typically .marshal/config.toml). It preserves any unrelated sections
// already present in the file.
//
// [models] is never written here: its slots, sparse overrides and legacy
// presets are user-global only, so this save adds nothing to the section. A
// section the file already carries is preserved verbatim rather than
// dropped — the loader deliberately keeps ignored slot values and unresolved
// hoist conflicts on disk, and erasing them here would remove the evidence
// their diagnostics point at.
//
// layers carries the load-time snapshots (config.LoadLayers). Only values
// the project layer itself contributes are persisted: a section whose
// merged value equals the user-layer value came from the user config or
// defaults, so writing it here would bake machine-local state into a
// shared, often-committed file. A zero Layers (tests, callers without
// snapshots) preserves the historical behaviour.
func SaveProjectConfig(path string, cfg Config, layers Layers) error {
	file, err := loadFile(path)
	if err != nil {
		return fmt.Errorf("load existing project config: %w", err)
	}
	// Read this source's authored hooks layer before writeSections runs: the
	// legacy projection cannot express identified or extended definitions, so
	// the save reconciles cfg's legacy edits onto what the file already holds.
	fileHookLayer, hasFileHookLayer := captureHookLayer(file, "project", path)

	for name, p := range cfg.Providers {
		if err := validateProviderBaseURL(p.BaseURL); err != nil {
			return fmt.Errorf("provider %q: %w", name, err)
		}
		if err := ValidateProviderHeaders(p.Headers); err != nil {
			return fmt.Errorf("provider %q: %w", name, err)
		}
	}

	// [providers] is user-global only: writeSections never emits it, so API
	// keys cannot land in this shared, often-committed file (they live in the
	// user config; see SaveUserConfigProviderAPIKey and writeGlobalSections).
	//
	// [models] is user-global only too, and writeSections never emits it, so
	// a project save adds nothing to the section. It is deliberately NOT
	// cleared here: the loader strips the ignored slot values from the copy
	// it merges while leaving the raw mirror intact ("a value that is merely
	// ignored must stay on disk where its author put it"), and the hoist
	// leaves a conflicting [models.overrides]/[models.presets] entry in the
	// project file precisely so its HoistConflicts diagnostic can be acted
	// on. Dropping the section here would erase both before the user ever saw
	// them, so the loaded section is written back as-is.
	writeSections(&file, cfg, Default())
	// snapshots.global_max_bytes is user-global only: strip it before the
	// layer diff so it is never emitted into the project file, regardless of
	// whether a layer snapshot was supplied.
	stripProjectSnapshotGlobal(&file, cfg)
	// skills.prefer_shared is user-global only: strip it before the layer
	// diff so it is never emitted into the project file.
	stripProjectSkillsPreference(&file, cfg)
	// daemon.web_proxy_secret is a credential: strip it before the layer diff
	// so it is never emitted into the project file.
	stripProjectDaemonSecret(&file, cfg)
	applyProjectLayer(&file, cfg, layers)
	// Hooks are per-source: a project save writes only the project layer,
	// preserving what the file already carries and never the user's layer.
	saveHookTable(&file, fileHookLayer, hasFileHookLayer, cfg, layers.Merged.Hooks.Layers, "project", path)

	data, err := toml.Marshal(&file)
	if err != nil {
		return fmt.Errorf("marshal project config: %w", err)
	}

	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return fmt.Errorf("create config directory: %w", err)
	}
	if err := os.WriteFile(path, data, 0644); err != nil {
		return fmt.Errorf("write project config: %w", err)
	}
	return nil
}

// stripProjectSkillsPreference removes skills.prefer_shared from a
// project-file mirror. Which copy of a skill the agent runs is the user's
// choice, so a project file must never carry the preference and a project save
// can neither set nor clear it. When the remaining project-relevant fields all
// equal their built-in defaults — the section differed only by the stripped
// preference — the whole section is dropped rather than written with
// default-valued keys, matching stripProjectSnapshotGlobal. cfg is the merged
// config, so a project setting that really is set keeps the section.
func stripProjectSkillsPreference(file *configFile, cfg Config) {
	if file.Skills == nil {
		return
	}
	file.Skills.PreferShared = nil
	// The rest of [skills] is project-relevant: the section is dropped only
	// when nothing else in it differs from the defaults.
	rest, def := cfg.Skills, Default().Skills
	rest.PreferShared, def.PreferShared = nil, nil
	if reflect.DeepEqual(rest, def) {
		file.Skills = nil
	}
}

// stripProjectDaemonSecret removes daemon.web_proxy_secret from a
// project-file mirror. The proxy secret is a credential: it is what makes the
// proxy's identity header trustworthy on a loopback listener, and a project
// file is shared and often committed. Daemon settings are machine-local, so
// the strip is unconditional — the layer diff alone cannot keep the key out
// when the project file itself carries one. When the remaining daemon values
// all equal their built-in defaults the whole section is dropped rather than
// written with default-valued keys, matching stripProjectSkillsPreference;
// cfg is the merged config, so a project setting that really is set keeps the
// section.
func stripProjectDaemonSecret(file *configFile, cfg Config) {
	if file.Daemon == nil || file.Daemon.WebProxySecret == nil {
		return
	}
	file.Daemon.WebProxySecret = nil
	rest, def := cfg.Daemon, Default().Daemon
	// Retired is derived by the merge, and the write path nils it before
	// deciding whether the section differs from the default.
	rest.Retired, def.Retired = nil, nil
	rest.WebProxySecret = ""
	if reflect.DeepEqual(rest, def) {
		file.Daemon = nil
	}
}

// SaveVerifyCommands persists just the [sdd.verify] build/test fields to the
// project config at path, preserving all other sections and fields. It is
// used by the /sdd offer-to-fill flow; a write failure must not block the run.
func SaveVerifyCommands(path, build, test string) error {
	file, err := loadFile(path)
	if err != nil {
		return fmt.Errorf("load existing project config: %w", err)
	}
	if file.SDD == nil {
		file.SDD = &fileSDD{}
	}
	if file.SDD.Verify == nil {
		file.SDD.Verify = &fileSDDVerify{}
	}
	file.SDD.Verify.Build = strutil.Ptr(build)
	file.SDD.Verify.Test = strutil.Ptr(test)

	canonical, err := canonicalFileForSave(file, "project config")
	if err != nil {
		return err
	}
	data, err := toml.Marshal(&canonical)
	if err != nil {
		return fmt.Errorf("marshal project config: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create config directory: %w", err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("write project config: %w", err)
	}
	return nil
}

// SaveUserConfigSection writes the editable sections of cfg to the user-global
// config file at path, preserving unrelated sections already present. It
// mirrors SaveProjectConfig's section-preservation logic against the global
// file. Used by the agent config.* tools for global-scope writes.
//
// An optional baseline — the caller's load-time snapshot — reconciles the
// user-global sections ([providers], [models.presets]) instead of replacing
// them: entries persisted by another marshal process after the snapshot was
// taken survive, while entries the snapshot carried but the write omits are
// intentional deletions and stay gone. Without a baseline the historical
// replace semantics apply.
func SaveUserConfigSection(path string, cfg Config, baseline ...Config) error {
	saveUserConfigValueMu.Lock()
	defer saveUserConfigValueMu.Unlock()

	unlock, err := lockUserConfigFile(path)
	if err != nil {
		return err
	}
	defer unlock()

	file, err := loadFile(path)
	if err != nil {
		return fmt.Errorf("load existing user config: %w", err)
	}
	// Read the user's authored hooks layer before writeSections runs; the save
	// reconciles cfg's legacy edits onto it.
	fileHookLayer, hasFileHookLayer := captureHookLayer(file, "global", path)
	for name, p := range cfg.Providers {
		if err := validateProviderBaseURL(p.BaseURL); err != nil {
			return fmt.Errorf("provider %q: %w", name, err)
		}
		if err := ValidateProviderHeaders(p.Headers); err != nil {
			return fmt.Errorf("provider %q: %w", name, err)
		}
	}
	writeSections(&file, cfg, Default())
	// Hooks are per-source: a user save writes only the user's layer, never a
	// project layer carried in the merged config.
	snapshot := cfg.Hooks.Layers
	if len(snapshot) == 0 && len(baseline) > 0 {
		snapshot = baseline[0].Hooks.Layers
	}
	saveHookTable(&file, fileHookLayer, hasFileHookLayer, cfg, snapshot, "global", path)
	// [providers] and the [models] tables are user-global only —
	// SaveProjectConfig deliberately never calls writeGlobalSections.
	//
	// The flat slots are authored from cfg unless the file still derives them
	// from a legacy [profile] active_preset. Writing that derived value would
	// pin it: migration only fills empty slots, so a later hand-edit of
	// active_preset would silently stop taking effect. Every other case has to
	// write them, because a config whose model came from the legacy [agent]
	// provider/model pair would otherwise lose its model entirely — that pair
	// is not written back, and nothing else carries it.
	writeSlots := file.Profile == nil || file.Profile.ActivePreset == nil
	writeGlobalSections(&file, cfg, writeSlots, baseline...)
	data, err := toml.Marshal(&file)
	if err != nil {
		return fmt.Errorf("marshal user config: %w", err)
	}
	if _, statErr := os.Stat(path); os.IsNotExist(statErr) {
		header := "# Marshal global configuration\n"
		data = append([]byte(header), data...)
	}
	return writeUserConfigFile(path, data)
}

// putKey writes merged into dst when the file already carries the key
// (fileVal != nil) or when merged differs from the default. This prevents
// keys the user deleted from the file from reappearing when the running
// merged config happens to hold the default value.
func putKey[T comparable](dst **T, fileVal *T, merged, def T) {
	if fileVal != nil || merged != def {
		*dst = strutil.Ptr(merged)
	}
}

func fileField[T any](section any, name string) *T {
	if section == nil {
		return nil
	}
	v := reflect.ValueOf(section)
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return nil
		}
		v = v.Elem()
	}
	f := v.FieldByName(name)
	if !f.IsValid() || f.IsNil() {
		return nil
	}
	return f.Interface().(*T)
}

// fileSlice returns the file's value for a *[]T field, or nil when the key is
// absent. Pointer-ness is what carries "absent": a bare []T decodes an explicit
// "[]" and an absent key to the same nil, so the save path could not tell them
// apart (see sandboxFile in file_types.go).
func fileSlice[T any](section any, name string) *[]T {
	if section == nil {
		return nil
	}
	v := reflect.ValueOf(section)
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return nil
		}
		v = v.Elem()
	}
	f := v.FieldByName(name)
	if !f.IsValid() || f.IsNil() {
		return nil
	}
	return f.Interface().(*[]T)
}

// putSlice writes merged into dst when the file already carries the key or when
// merged differs from the default (using DeepEqual for slices).
//
// Presence is tested as fileVal != nil, not len(fileVal) > 0: [] is a
// *meaningful* value for a slice key (for tools.shell.sandbox.env_allowlist it
// means "deny-all env" — see sandbox.Restricted.buildEnv), so a
// present-but-empty entry in the file must count as the user having set the
// key. Under the old len() rule a settings "reset to defaults" wrote nothing
// at all, because merged == def, and an explicit-empty list recorded elsewhere
// then survived the merge and won again on the next load — the reset silently
// appeared to do nothing. Absent (nil) still writes nothing, so an ordinary
// save does not start baking defaults into a shared project config.
//
// The pointers exist because a bare []T cannot express "absent": go-toml/v2
// encodes a nil slice as "[]", so an ordinary save used to resurrect empty
// arrays for keys the file never carried, silently overriding non-empty
// defaults on the next load.
func putSlice[T any](dst **[]T, fileVal, merged, def *[]T) {
	if fileVal != nil || !reflect.DeepEqual(merged, def) {
		*dst = merged
	}
}

// writeSections applies every editable section of cfg onto file in place,
// preserving sections that are absent from cfg (nil in file) and equal to
// Default. Shared by SaveProjectConfig and SaveUserConfigSection so both
// files get identical section-preservation semantics.
func writeSections(file *configFile, cfg Config, def Config) {
	if file.Tools == nil {
		file.Tools = &fileTools{}
	}
	agent := &fileAgent{}
	putKey(&agent.MaxToolIterations, fileField[int](file.Agent, "MaxToolIterations"), cfg.Agent.MaxToolIterations, def.Agent.MaxToolIterations)
	putKey(&agent.MaxRetries, fileField[int](file.Agent, "MaxRetries"), cfg.Agent.MaxRetries, def.Agent.MaxRetries)
	putKey(&agent.MaxTurnContextTokens, fileField[int](file.Agent, "MaxTurnContextTokens"), cfg.Agent.MaxTurnContextTokens, def.Agent.MaxTurnContextTokens)
	putKey(&agent.ReconnectMaxWaitSeconds, fileField[int](file.Agent, "ReconnectMaxWaitSeconds"), cfg.Agent.ReconnectMaxWaitSeconds, def.Agent.ReconnectMaxWaitSeconds)
	putKey(&agent.IdleTimeoutSeconds, fileField[int](file.Agent, "IdleTimeoutSeconds"), cfg.Agent.IdleTimeoutSeconds, def.Agent.IdleTimeoutSeconds)
	putKey(&agent.RequestCeilingSeconds, fileField[int](file.Agent, "RequestCeilingSeconds"), cfg.Agent.RequestCeilingSeconds, def.Agent.RequestCeilingSeconds)
	putKey(&agent.MaxToolResultChars, fileField[int](file.Agent, "MaxToolResultChars"), cfg.Agent.MaxToolResultChars, def.Agent.MaxToolResultChars)
	putKey(&agent.MaxStructuredOutputChars, fileField[int](file.Agent, "MaxStructuredOutputChars"), cfg.Agent.MaxStructuredOutputChars, def.Agent.MaxStructuredOutputChars)
	putKey(&agent.PlanFirst, fileField[bool](file.Agent, "PlanFirst"), cfg.Agent.PlanFirst, def.Agent.PlanFirst)
	putKey(&agent.NarrationPrompt, fileField[bool](file.Agent, "NarrationPrompt"), cfg.Agent.NarrationPrompt, def.Agent.NarrationPrompt)
	putKey(&agent.IntentNudge, fileField[bool](file.Agent, "IntentNudge"), cfg.Agent.IntentNudge, def.Agent.IntentNudge)
	putKey(&agent.SubtaskIterations, fileField[int](file.Agent, "SubtaskIterations"), cfg.Agent.SubtaskIterations, def.Agent.SubtaskIterations)
	putKey(&agent.Mode, fileField[interaction.Mode](file.Agent, "Mode"), cfg.Agent.Mode, def.Agent.Mode)
	putKey(&agent.Auto, fileField[bool](file.Agent, "Auto"), cfg.Agent.Auto, def.Agent.Auto)
	putKey(&agent.HistoryBudgetTokens, fileField[int](file.Agent, "HistoryBudgetTokens"), cfg.Agent.HistoryBudgetTokens, def.Agent.HistoryBudgetTokens)
	// ParseRepairFeedback is a *bool (tri-state). putKey can't infer a **bool
	// target, so mirror its "write if file had it OR merged differs from
	// default" semantics manually; the default is nil, so "differs" collapses
	// to merged != nil.
	if fileField[bool](file.Agent, "ParseRepairFeedback") != nil || cfg.Agent.ParseRepairFeedback != nil {
		agent.ParseRepairFeedback = cfg.Agent.ParseRepairFeedback
	}
	// VerificationGate is a *bool (tri-state, default off) — same manual
	// putKey treatment as ParseRepairFeedback above.
	if fileField[bool](file.Agent, "VerificationGate") != nil || cfg.Agent.VerificationGate != nil {
		agent.VerificationGate = cfg.Agent.VerificationGate
	}
	putKey(&agent.MaxTouchedFileBytes, fileField[int](file.Agent, "MaxTouchedFileBytes"), cfg.Agent.MaxTouchedFileBytes, def.Agent.MaxTouchedFileBytes)
	putKey(&agent.ThinkingBudgetMargin, fileField[int](file.Agent, "ThinkingBudgetMargin"), cfg.Agent.ThinkingBudgetMargin, def.Agent.ThinkingBudgetMargin)
	putKey(&agent.MaxConcurrentSubagents, fileField[int](file.Agent, "MaxConcurrentSubagents"), cfg.Agent.MaxConcurrentSubagents, def.Agent.MaxConcurrentSubagents)
	file.Agent = agent

	privacy := &filePrivacy{}
	putKey(&privacy.RemoteProvidersAllowed, fileField[bool](file.Privacy, "RemoteProvidersAllowed"), cfg.Privacy.RemoteProvidersAllowed, def.Privacy.RemoteProvidersAllowed)
	putKey(&privacy.RedactSecrets, fileField[bool](file.Privacy, "RedactSecrets"), cfg.Privacy.RedactSecrets, def.Privacy.RedactSecrets)
	putKey(&privacy.IncludeGitignoredFiles, fileField[bool](file.Privacy, "IncludeGitignoredFiles"), cfg.Privacy.IncludeGitignoredFiles, def.Privacy.IncludeGitignoredFiles)
	if cfg.Privacy.ModelsDevEnrichment != nil {
		privacy.ModelsDevEnrichment = cfg.Privacy.ModelsDevEnrichment
	}
	file.Privacy = privacy

	if file.Tools.Shell == nil {
		file.Tools.Shell = &fileShell{}
	}
	shell := &fileShell{}
	putKey(&shell.DefaultTimeoutSeconds, fileField[int](file.Tools.Shell, "DefaultTimeoutSeconds"), cfg.Tools.Shell.DefaultTimeoutSeconds, def.Tools.Shell.DefaultTimeoutSeconds)
	putKey(&shell.ForegroundWaitSeconds, fileField[int](file.Tools.Shell, "ForegroundWaitSeconds"), cfg.Tools.Shell.ForegroundWaitSeconds, def.Tools.Shell.ForegroundWaitSeconds)
	putKey(&shell.MaxOutputBytes, fileField[int](file.Tools.Shell, "MaxOutputBytes"), cfg.Tools.Shell.MaxOutputBytes, def.Tools.Shell.MaxOutputBytes)
	putKey(&shell.MaxBackgroundJobs, fileField[int](file.Tools.Shell, "MaxBackgroundJobs"), cfg.Tools.Shell.MaxBackgroundJobs, def.Tools.Shell.MaxBackgroundJobs)
	putKey(&shell.BackgroundRetention, fileField[string](file.Tools.Shell, "BackgroundRetention"), cfg.Tools.Shell.BackgroundRetention.String(), def.Tools.Shell.BackgroundRetention.String())
	putKey(&shell.AllowNetwork, fileField[bool](file.Tools.Shell, "AllowNetwork"), cfg.Tools.Shell.AllowNetwork, def.Tools.Shell.AllowNetwork)
	// auto_approve and guardrail_dynamic_argv0 are retired: they are never
	// emitted by an explicit save. Authored floor/allow/confirm/deny rules
	// below are retained.
	putSlice(&shell.FloorCommands, fileSlice[string](file.Tools.Shell, "FloorCommands"), strutil.Ptr(cfg.Tools.Shell.FloorCommands), strutil.Ptr(def.Tools.Shell.FloorCommands))

	if file.Tools.Shell.Sandbox == nil {
		file.Tools.Shell.Sandbox = &sandboxFile{}
	}
	sandbox := &sandboxFile{}
	putKey(&sandbox.Backend, fileField[string](file.Tools.Shell.Sandbox, "Backend"), cfg.Tools.Shell.Sandbox.Backend, def.Tools.Shell.Sandbox.Backend)
	putKey(&sandbox.MemoryLimitMB, fileField[int](file.Tools.Shell.Sandbox, "MemoryLimitMB"), cfg.Tools.Shell.Sandbox.MemoryLimitMB, def.Tools.Shell.Sandbox.MemoryLimitMB)
	putKey(&sandbox.CPUSeconds, fileField[int](file.Tools.Shell.Sandbox, "CPUSeconds"), cfg.Tools.Shell.Sandbox.CPUSeconds, def.Tools.Shell.Sandbox.CPUSeconds)
	putKey(&sandbox.MaxProcesses, fileField[int](file.Tools.Shell.Sandbox, "MaxProcesses"), cfg.Tools.Shell.Sandbox.MaxProcesses, def.Tools.Shell.Sandbox.MaxProcesses)
	putKey(&sandbox.FileSizeLimitMB, fileField[int](file.Tools.Shell.Sandbox, "FileSizeLimitMB"), cfg.Tools.Shell.Sandbox.FileSizeLimitMB, def.Tools.Shell.Sandbox.FileSizeLimitMB)
	putKey(&sandbox.ContainerRuntime, fileField[string](file.Tools.Shell.Sandbox, "ContainerRuntime"), cfg.Tools.Shell.Sandbox.ContainerRuntime, def.Tools.Shell.Sandbox.ContainerRuntime)
	putKey(&sandbox.ContainerImage, fileField[string](file.Tools.Shell.Sandbox, "ContainerImage"), cfg.Tools.Shell.Sandbox.ContainerImage, def.Tools.Shell.Sandbox.ContainerImage)
	putKey(&sandbox.AllowFallback, fileField[bool](file.Tools.Shell.Sandbox, "AllowFallback"), cfg.Tools.Shell.Sandbox.AllowFallback, def.Tools.Shell.Sandbox.AllowFallback)
	putKey(&sandbox.UnsafePassthrough, fileField[bool](file.Tools.Shell.Sandbox, "UnsafePassthrough"), cfg.Tools.Shell.Sandbox.UnsafePassthrough, def.Tools.Shell.Sandbox.UnsafePassthrough)
	putSlice(&sandbox.EnvAllowlist, fileSlice[string](file.Tools.Shell.Sandbox, "EnvAllowlist"), strutil.Ptr(cfg.Tools.Shell.Sandbox.EnvAllowlist), strutil.Ptr(def.Tools.Shell.Sandbox.EnvAllowlist))
	putSlice(&sandbox.EnvDenylist, fileSlice[string](file.Tools.Shell.Sandbox, "EnvDenylist"), strutil.Ptr(cfg.Tools.Shell.Sandbox.EnvDenylist), strutil.Ptr(def.Tools.Shell.Sandbox.EnvDenylist))
	shell.Allow = file.Tools.Shell.Allow
	shell.Confirm = file.Tools.Shell.Confirm
	shell.Deny = file.Tools.Shell.Deny
	shell.Sandbox = sandbox
	file.Tools.Shell = shell

	// Guard policy: profile/agent/privacy/shell/sandbox sections are written
	// per-key so a deleted key is not resurrected when the merged config
	// holds the default. Every other section is written only when the file
	// already has it or the value differs from Default(). Callers pass
	// merged user+project config, so primary sections can still bake
	// user-global values into the project file when those values differ
	// from default.

	if !reflect.DeepEqual(cfg.Project, def.Project) {
		file.Project = &fileProject{Name: strutil.Ptr(cfg.Project.Name), Languages: cfg.Project.Languages}
	}
	if cfg.Commands != def.Commands {
		file.Commands = &fileCommands{Test: strutil.Ptr(cfg.Commands.Test), Format: strutil.Ptr(cfg.Commands.Format), Vet: strutil.Ptr(cfg.Commands.Vet)}
	}
	if !reflect.DeepEqual(cfg.Indexing, def.Indexing) {
		file.Indexing = &fileIndexing{
			UseTreesitter:          strutil.Ptr(cfg.Indexing.UseTreesitter),
			UseEmbeddings:          strutil.Ptr(cfg.Indexing.UseEmbeddings),
			SummariseFiles:         strutil.Ptr(cfg.Indexing.SummariseFiles),
			Ignore:                 cfg.Indexing.Ignore,
			MaxIndexableFileBytes:  strutil.Ptr(cfg.Indexing.MaxIndexableFileBytes),
			MaxTotalContentBytes:   strutil.Ptr(cfg.Indexing.MaxTotalContentBytes),
			MaxSearchableFileBytes: strutil.Ptr(cfg.Indexing.MaxSearchableFileBytes),
			Watch:                  cfg.Indexing.Watch,
			WatchDebounceMs:        strutil.Ptr(cfg.Indexing.WatchDebounceMs),
			EmbeddingModel:         strutil.Ptr(cfg.Indexing.EmbeddingModel),
		}
	}
	if !reflect.DeepEqual(cfg.Skills, def.Skills) {
		file.Skills = &fileSkills{
			Autoload:                cfg.Skills.Autoload,
			MaxActive:               strutil.Ptr(cfg.Skills.MaxActive),
			BodyFullTurns:           strutil.Ptr(cfg.Skills.BodyFullTurns),
			LoadGateThresholdTokens: strutil.Ptr(cfg.Skills.LoadGateThresholdTokens),
			PreferShared:            cfg.Skills.PreferShared,
		}
	}
	// Retired is *derived* by the merge — it names the retired keys a file
	// still sets — while the default's is nil, so comparing the structs as
	// they are makes the list alone fire the predicate: a user config that
	// sets only studio_addr/join_url/join_name/join_ca_file, with every real
	// daemon value at its default, would write a default-valued [daemon]
	// table into the project config and pin today's defaults there. A save
	// never writes a retired key (fileDaemon carries none of them), so the
	// list has no say in whether the section is written. DeepEqual, not ==,
	// because the struct carries a slice.
	daemon, defDaemon := cfg.Daemon, def.Daemon
	daemon.Retired, defDaemon.Retired = nil, nil
	if !reflect.DeepEqual(daemon, defDaemon) {
		file.Daemon = &fileDaemon{
			IdleSessionTimeout:    strutil.Ptr(cfg.Daemon.IdleSessionTimeout.String()),
			Egress:                strutil.Ptr(cfg.Daemon.Egress),
			WebListen:             strutil.Ptr(cfg.Daemon.WebListen),
			WebGroup:              strutil.Ptr(cfg.Daemon.WebGroup),
			WebURL:                strutil.Ptr(cfg.Daemon.WebURL),
			WebIdentityHeader:     strutil.Ptr(cfg.Daemon.WebIdentityHeader),
			WebIdentityNameHeader: strutil.Ptr(cfg.Daemon.WebIdentityNameHeader),
			WebProxySecret:        strutil.Ptr(cfg.Daemon.WebProxySecret),
			PreviewListen:         strutil.Ptr(cfg.Daemon.PreviewListen),
			PreviewURL:            strutil.Ptr(cfg.Daemon.PreviewURL),
			ProjectsDir:           strutil.Ptr(cfg.Daemon.ProjectsDir),
			AgentTransport:        strutil.Ptr(cfg.Daemon.AgentTransport),
			StudioDrainControl:    strutil.Ptr(cfg.Daemon.StudioDrainControl),
			AuditRetentionDays:    strutil.Ptr(cfg.Daemon.AuditRetentionDays),
		}
	}
	if cfg.Web != def.Web {
		file.Web = &fileWeb{
			Enabled:        strutil.Ptr(cfg.Web.Enabled),
			FetchTimeout:   strutil.Ptr(cfg.Web.FetchTimeout.String()),
			SearchProvider: strutil.Ptr(cfg.Web.SearchProvider),
			SearchURL:      strutil.Ptr(cfg.Web.SearchURL),
			SearchKey:      strutil.Ptr(cfg.Web.SearchKey),
		}
	}
	if !reflect.DeepEqual(cfg.Desktop, def.Desktop) {
		file.Desktop = &fileDesktop{
			Enabled:          strutil.Ptr(cfg.Desktop.Enabled),
			Mode:             strutil.Ptr(cfg.Desktop.Mode),
			Headless:         strutil.Ptr(cfg.Desktop.Headless),
			CDPURL:           strutil.Ptr(cfg.Desktop.CDPURL),
			URLAllowlist:     cfg.Desktop.URLAllowlist,
			URLDenylist:      cfg.Desktop.URLDenylist,
			DefaultTimeout:   strutil.Ptr(cfg.Desktop.DefaultTimeout.String()),
			ScreenshotFormat: strutil.Ptr(cfg.Desktop.ScreenshotFormat),
		}
	}
	if !reflect.DeepEqual(cfg.TUI, def.TUI) {
		file.TUI = &fileTUI{
			Theme:        strutil.Ptr(cfg.TUI.Theme),
			Depth:        strutil.Ptr(cfg.TUI.Depth),
			Palette:      cfg.TUI.Palette,
			Mode:         strutil.Ptr(cfg.TUI.Mode),
			MouseCapture: strutil.Ptr(cfg.TUI.MouseCapture),
			Suggestions:  strutil.Ptr(cfg.TUI.Suggestions),
		}
		// Only hidden is still meaningful. Writing the deprecated sizing keys
		// would make every later load warn about a file the app wrote itself.
		if len(cfg.TUI.SidePanel.Hidden) > 0 {
			file.TUI.SidePanel = &fileSidePanel{Hidden: cfg.TUI.SidePanel.Hidden}
		}
	}
	if !reflect.DeepEqual(cfg.Swarm, def.Swarm) {
		file.Swarm = &fileSwarm{Budget: &fileSwarmBudget{
			MaxFixRounds:   strutil.Ptr(cfg.Swarm.Budget.MaxFixRounds),
			MaxTotalTokens: strutil.Ptr(cfg.Swarm.Budget.MaxTotalTokens),
			ToolIters:      cfg.Swarm.Budget.ToolIters,
		}}
	}
	if !reflect.DeepEqual(cfg.SDD, def.SDD) {
		file.SDD = &fileSDD{
			AutoWorktree:    strutil.Ptr(cfg.SDD.AutoWorktree),
			MaxFixRounds:    strutil.Ptr(cfg.SDD.MaxFixRounds),
			DispatchRetries: strutil.Ptr(cfg.SDD.DispatchRetries),
			PlansDir:        strutil.Ptr(cfg.SDD.PlansDir),
			VerifyTimeoutMS: strutil.Ptr(cfg.SDD.VerifyTimeoutMS),
			CleanupAtStart:  strutil.Ptr(cfg.SDD.CleanupAtStart),
			MaxTotalTokens:  strutil.Ptr(cfg.SDD.MaxTotalTokens),
			Verify: &fileSDDVerify{
				Build: strutil.Ptr(cfg.SDD.Verify.Build),
				Test:  strutil.Ptr(cfg.SDD.Verify.Test),
			},
		}
	}
	// [mcp] is written when the merged value differs from the default OR the
	// file already carries a section. writeSections replaces file.MCP
	// wholesale rather than merging, so "the file has [mcp]" is a complete
	// trigger: deleting the last server leaves cfg.MCP equal to the default,
	// and without the file clause the on-disk entry would survive the delete.
	if file.MCP != nil || !reflect.DeepEqual(cfg.MCP, def.MCP) {
		servers := map[string]fileMCPServer{}
		for name, srv := range cfg.MCP.Servers {
			servers[name] = fileMCPServer{
				Command: strutil.Ptr(srv.Command),
				Args:    srv.Args,
				Env:     srv.Env,
				Trust:   strutil.Ptr(srv.Trust),
				URL:     strutil.Ptr(srv.URL),
				Headers: srv.Headers,
				Type:    strutil.Ptr(srv.Type),
				Auth:    strutil.Ptr(srv.Auth),
			}
		}
		file.MCP = &fileMCP{
			Servers:                  servers,
			Policies:                 cfg.MCP.Policies,
			DisclosureThresholdTools: strutil.Ptr(cfg.MCP.DisclosureThresholdTools),
		}
	}
	if cfg.Snapshots != def.Snapshots {
		file.Snapshots = &fileSnapshots{
			Enabled:           strutil.Ptr(cfg.Snapshots.Enabled),
			RetentionDays:     strutil.Ptr(cfg.Snapshots.RetentionDays),
			MaxFileBytes:      strutil.Ptr(cfg.Snapshots.MaxFileBytes),
			WorkspaceMaxBytes: strutil.Ptr(cfg.Snapshots.WorkspaceMaxBytes),
			GlobalMaxBytes:    strutil.Ptr(cfg.Snapshots.GlobalMaxBytes),
		}
	}
	if cfg.Titling != def.Titling {
		file.Titling = &fileTitling{Enabled: strutil.Ptr(cfg.Titling.Enabled), TimeoutMs: strutil.Ptr(cfg.Titling.TimeoutMs)}
	}
	if cfg.Watch != def.Watch {
		file.Watch = &fileWatch{ResumeEnabled: strutil.Ptr(cfg.Watch.ResumeEnabled)}
	}
	if cfg.Postmortem != def.Postmortem {
		file.Postmortem = &filePostmortem{OnExit: strutil.Ptr(cfg.Postmortem.OnExit)}
	}
	// [learning] is user-global only and writeSections never writes it:
	// whether the agent learns locally is the user's choice, not a
	// repository's. writeGlobalSections emits it into the user config, and
	// applyProjectLayer clears a project file that still carries one.
	// A pristine file omits a default-valued section, and since the default
	// rule set is no longer empty, "has rules" no longer means "differs from
	// the default". The file clause keeps a cleared rule set explicit: the
	// user deleting every rule must write rules = [], because a nil rules key
	// on load would otherwise restore the default set.
	if file.Permissions != nil || !reflect.DeepEqual(cfg.Permissions, def.Permissions) {
		file.Permissions = &filePermissions{Rules: cfg.Permissions.Rules}
	}
	if !reflect.DeepEqual(cfg.Diagnostics, def.Diagnostics) {
		file.Diagnostics = &fileDiagnostics{Commands: cfg.Diagnostics.Commands}
	}
	// [hooks] is written per source by saveHookTable, never from the flattened
	// projection here, so identified or extended definitions in the file are
	// preserved and the timeout-absent vs timeout=0 distinction survives.
	if file.CustomAgents != nil || len(cfg.CustomAgents) > 0 {
		file.CustomAgents = map[string]fileCustomAgent{}
		for name, a := range cfg.CustomAgents {
			file.CustomAgents[name] = customAgentFile(a)
		}
	}
	// Sections below were previously merged on load but never written
	// back, so the per-section config write tools reported success and lost
	// their values on restart. Those tools are gone (settings are edited
	// through /settings, /models and /connect), but the rule they needed
	// still holds for hand-edited files: write when the file already
	// carries the section or the merged value differs from Default().
	if file.Session != nil || !reflect.DeepEqual(cfg.Session, def.Session) {
		session := &fileSession{}
		if file.Session != nil && file.Session.Rollover != nil {
			session.Rollover = file.Session.Rollover
		} else {
			session.Rollover = &fileRollover{}
		}
		r := cfg.Session.Rollover
		dr := def.Session.Rollover
		putKey(&session.Rollover.Enabled, fileField[bool](session.Rollover, "Enabled"), r.Enabled, dr.Enabled)
		putKey(&session.Rollover.Policy, fileField[string](session.Rollover, "Policy"), r.Policy, dr.Policy)
		putKey(&session.Rollover.ContextPercentThreshold, fileField[int](session.Rollover, "ContextPercentThreshold"), r.ContextPercentThreshold, dr.ContextPercentThreshold)
		putKey(&session.Rollover.TurnCountThreshold, fileField[int](session.Rollover, "TurnCountThreshold"), r.TurnCountThreshold, dr.TurnCountThreshold)
		putKey(&session.Rollover.TokenCounter, fileField[string](session.Rollover, "TokenCounter"), r.TokenCounter, dr.TokenCounter)
		putKey(&session.Rollover.DigestModel, fileField[string](session.Rollover, "DigestModel"), r.DigestModel, dr.DigestModel)
		putKey(&session.Rollover.DigestProvider, fileField[string](session.Rollover, "DigestProvider"), r.DigestProvider, dr.DigestProvider)
		putKey(&session.Rollover.RecallToolEnabled, fileField[string](session.Rollover, "RecallToolEnabled"), r.RecallToolEnabled, dr.RecallToolEnabled)
		putKey(&session.Rollover.Retention, fileField[string](session.Rollover, "Retention"), r.Retention, dr.Retention)
		putKey(&session.Rollover.BlobThresholdBytes, fileField[int](session.Rollover, "BlobThresholdBytes"), r.BlobThresholdBytes, dr.BlobThresholdBytes)
		if session.Rollover.Calibration == nil {
			session.Rollover.Calibration = &fileCalibration{}
		}
		putKey(&session.Rollover.Calibration.Enabled, fileField[bool](session.Rollover.Calibration, "Enabled"), r.Calibration.Enabled, dr.Calibration.Enabled)
		file.Session = session
	}
	if file.LSP != nil || (cfg.LSP.Enabled != nil && !*cfg.LSP.Enabled) || len(cfg.LSP.Servers) > 0 {
		lsp := &fileLSP{}
		if file.LSP != nil {
			lsp.Enabled = file.LSP.Enabled
			if file.LSP.Servers != nil {
				lsp.Servers = map[string]fileLSPServer{}
				for name, srv := range file.LSP.Servers {
					lsp.Servers[name] = srv
				}
			}
		}
		// LSPConfig.Enabled is nil-means-true; only an explicit false
		// differs from the default and needs persisting.
		if cfg.LSP.Enabled != nil && !*cfg.LSP.Enabled {
			lsp.Enabled = strutil.Ptr(false)
		}
		if len(cfg.LSP.Servers) > 0 {
			if lsp.Servers == nil {
				lsp.Servers = map[string]fileLSPServer{}
			}
			for name, srv := range cfg.LSP.Servers {
				entry := fileLSPServer{Args: srv.Args}
				if srv.Command != "" {
					entry.Command = strutil.Ptr(srv.Command)
				}
				if srv.Disabled {
					entry.Disabled = strutil.Ptr(true)
				}
				lsp.Servers[name] = entry
			}
		}
		file.LSP = lsp
	}
	if file.History != nil || cfg.History.Enabled != def.History.Enabled {
		file.History = &fileHistory{Enabled: strutil.Ptr(cfg.History.Enabled)}
	}
	if file.Scratchpad != nil || !reflect.DeepEqual(cfg.Scratchpad, def.Scratchpad) {
		file.Scratchpad = &fileScratchpad{
			MaxEntries:          strutil.Ptr(cfg.Scratchpad.MaxEntries),
			MaxTotalTokens:      strutil.Ptr(cfg.Scratchpad.MaxTotalTokens),
			MaxEntryTokens:      strutil.Ptr(cfg.Scratchpad.MaxEntryTokens),
			ProjectionMaxTokens: strutil.Ptr(cfg.Scratchpad.ProjectionMaxTokens),
		}
	}
	if file.Agents != nil || len(cfg.Agents) > 0 {
		agents := map[routing.AgentRole]fileAgentEntry{}
		if file.Agents != nil {
			for role, entry := range file.Agents {
				agents[role] = entry
			}
		}
		for role, agentCfg := range cfg.Agents {
			agents[role] = fileAgentEntry{Context: agentCfg.Context}
		}
		file.Agents = agents
	}
}

// writeGlobalSections applies the user-global-only sections of cfg onto file
// in place: [providers], [models.presets], [models.overrides] and — when
// writeModelSlots is true — the flat chat slots. Only SaveUserConfigSection
// and the targeted SaveUserConfig* writers may persist these — project saves
// never emit them, so credentials cannot leak into a shared, often-committed
// project file.
//
// writeModelSlots decides whether the flat slots may be *authored* from cfg.
// It is false for the general-purpose section save and true for an explicit
// models write. The distinction exists because load-time migration fills the
// slots from profile.active_preset: persisting that derived value would pin
// the old model, and since migration only fills empty slots every later load
// would keep the pin — so a legacy writer that switches profile.active_preset
// (the TUI's /models and /connect paths until they write the new schema, and
// config/set_routing) would silently stop changing the model, and that save
// would re-pin the stale value. Left unwritten, the slot is re-derived from
// whatever active_preset says on each load, which is exactly the legacy
// behaviour those paths expect. A slot the file already carries is preserved
// either way: once models.default is on disk the user (or an explicit models
// save) wrote it, and it outranks the legacy pointer.
//
// Provider entries are persisted including API keys. This is intentional:
// the TUI /settings flow needs to save provider configuration to disk so it
// survives restart. Keys are only persisted in the user-global config
// (~/.config/marshal/config.toml), which writeUserConfigFile writes with
// owner-only 0600 permissions. If a user does not want keys persisted, they
// should use api_key_env to reference an environment variable instead of
// embedding the key directly.
func writeGlobalSections(file *configFile, cfg Config, writeModelSlots bool, baseline ...Config) {
	// [budgets] is user-global only. A section equal to the defaults is
	// removed so resetting a cap does not leave the old value on disk.
	if cfg.Budgets == Default().Budgets {
		file.Budgets = nil
	} else {
		file.Budgets = &fileBudgets{
			DailyUSD:    &cfg.Budgets.DailyUSD,
			PerAgentUSD: &cfg.Budgets.PerAgentUSD,
			OnDailyCap:  &cfg.Budgets.OnDailyCap,
			OnAgentCap:  &cfg.Budgets.OnAgentCap,
		}
	}
	// [credentials] is user-global only. A section equal to the default is
	// removed so the file states a choice only when the user made one, and
	// each key is written only when it differs from its default.
	if cfg.Credentials == Default().Credentials {
		file.Credentials = nil
	} else {
		creds := &fileCredentials{}
		if d := Default().Credentials; cfg.Credentials.AgentKeys != d.AgentKeys {
			creds.AgentKeys = &cfg.Credentials.AgentKeys
		}
		if d := Default().Credentials; cfg.Credentials.SignIns != d.SignIns {
			creds.SignIns = &cfg.Credentials.SignIns
		}
		file.Credentials = creds
	}
	// [learning] is user-global only: a project file never chooses what the
	// user's agent learns locally. The table is removed when it holds the
	// default so a reset writes no stale value.
	if cfg.Learning == Default().Learning {
		file.Learning = nil
	} else {
		file.Learning = &fileLearning{PreferenceInference: strutil.Ptr(cfg.Learning.PreferenceInference)}
	}
	// [verification] is user-global only. The catalog owns the commands the
	// host may run for an approved Factory check, so it is persisted only in
	// the user config and never written by a project save (writeSections does
	// not touch it, and applyProjectLayer leaves an existing section alone).
	if len(cfg.Verification.Profiles) == 0 {
		file.Verification = nil
	} else {
		v := &fileVerification{Profiles: make([]fileVerificationProfile, 0, len(cfg.Verification.Profiles))}
		for _, p := range cfg.Verification.Profiles {
			v.Profiles = append(v.Profiles, fileVerificationProfile{
				Name:           p.Name,
				Command:        append([]string(nil), p.Command...),
				Projects:       append([]string(nil), p.Projects...),
				TimeoutSeconds: p.TimeoutSeconds,
				Capability:     p.Capability,
				Image:          p.Image,
				Cases:          append([]string(nil), p.Cases...),
			})
		}
		file.Verification = v
	}
	// The section is written when the caller has entries or carried a
	// baseline for it — a baseline map without matching entries is an
	// intentional clear (e.g. the last key deleted), which must persist.
	if len(cfg.Providers) > 0 || (len(baseline) > 0 && baseline[0].Providers != nil) {
		merged := mergeMap(file.Providers, cfg.Providers, baselineProviders(baseline))
		if len(merged) == 0 {
			file.Providers = nil
		} else {
			file.Providers = merged
		}
	}
	// [models] is user-global only. The flat slots and the sparse override
	// table are written alongside the legacy preset map: an empty slot is
	// removed from the file rather than written as "", and a zero-value
	// override is pruned so the file stays minimal.
	//
	// The slots are carried over from the file as they are unless
	// writeModelSlots authorizes authoring them from cfg. The migration fills
	// them from profile.active_preset on every load, so writing that derived
	// value from a general-purpose save would pin the model the user has
	// since switched away from — see the function comment.
	writeModels := len(cfg.Models.Overrides) > 0 ||
		writeModelSlots ||
		(len(baseline) > 0 && baseline[0].Models.Overrides != nil)
	if writeModels {
		models := &fileModels{}
		if file.Models != nil {
			models.Default = file.Models.Default
			models.Fast = file.Models.Fast
			models.Reviewer = file.Models.Reviewer
			models.Marshal = file.Models.Marshal
			models.Thread = file.Models.Thread
		}
		if writeModelSlots {
			models.Default = nil
			if cfg.Models.Default != "" {
				models.Default = strutil.Ptr(cfg.Models.Default)
			}
			models.Fast = nil
			if cfg.Models.Fast != "" {
				models.Fast = strutil.Ptr(cfg.Models.Fast)
			}
			models.Reviewer = nil
			if cfg.Models.Reviewer != "" {
				models.Reviewer = strutil.Ptr(cfg.Models.Reviewer)
			}
			models.Marshal = nil
			if cfg.Models.Marshal != "" {
				models.Marshal = strutil.Ptr(cfg.Models.Marshal)
			}
			models.Thread = nil
			if cfg.Models.Thread != "" {
				models.Thread = strutil.Ptr(cfg.Models.Thread)
			}
		}
		if len(cfg.Models.Overrides) > 0 || (len(baseline) > 0 && baseline[0].Models.Overrides != nil) {
			var diskOverrides map[string]routing.ModelOverride
			if file.Models != nil {
				diskOverrides = file.Models.Overrides
			}
			merged := prunedOverrides(mergeMap(diskOverrides, cfg.Models.Overrides, baselineOverrides(baseline)))
			models.Overrides = merged
		}
		if fileModelsIsEmpty(models) {
			file.Models = nil
		} else {
			file.Models = models
		}
	}
	// [external_agents] is user-global only, and a Config that crossed the
	// client seam as JSON carries no Env (it is json:"-"): an entry already on
	// disk keeps its environment when the incoming one has none, so a save
	// from a browser cannot erase secrets it was never shown.
	if len(cfg.ExternalAgents) > 0 || (len(baseline) > 0 && baseline[0].ExternalAgents != nil) {
		next := cfg.ExternalAgents
		if len(next) > 0 {
			next = make(map[string]ExternalAgentConfig, len(cfg.ExternalAgents))
			for name, a := range cfg.ExternalAgents {
				if a.Env == nil {
					if onDisk, ok := file.ExternalAgents[name]; ok && onDisk.Env != nil {
						a.Env = onDisk.Env
					}
				}
				next[name] = a
			}
		}
		merged := mergeMap(file.ExternalAgents, next, baselineExternalAgents(baseline))
		if len(merged) == 0 {
			file.ExternalAgents = nil
		} else {
			file.ExternalAgents = merged
		}
	}
	// [ocr] is user-global only. Write it when the caller has profiles or
	// carried a baseline for it (an intentional clear), and drop the table
	// entirely when nothing is left so a config with OCR off stays empty.
	if len(cfg.OCR.Profiles) > 0 || (len(baseline) > 0 && len(baseline[0].OCR.Profiles) > 0) {
		var disk map[string]OCRProfileConfig
		if file.OCR != nil {
			disk = file.OCR.Profiles
		}
		merged := mergeMap(disk, cfg.OCR.Profiles, baselineOCRProfiles(baseline))
		if len(merged) == 0 {
			file.OCR = nil
		} else {
			file.OCR = &fileOCR{Profiles: merged}
		}
	}
}

// baselineProviders adapts the Config-form baseline to mergeMap's
// slice form: nil slice means no baseline (whole-replace), a one-element
// slice carrying a nil map means the section was empty at snapshot time.
func baselineProviders(baseline []Config) []map[string]ProviderConfig {
	if len(baseline) == 0 {
		return nil
	}
	return []map[string]ProviderConfig{baseline[0].Providers}
}

// baselineOverrides adapts the Config-form baseline to mergeMap's slice form,
// mirroring baselineProviders.
func baselineOverrides(baseline []Config) []map[string]routing.ModelOverride {
	if len(baseline) == 0 {
		return nil
	}
	return []map[string]routing.ModelOverride{baseline[0].Models.Overrides}
}

// baselineExternalAgents adapts the Config-form baseline to mergeMap's slice
// form, mirroring baselineProviders.
func baselineExternalAgents(baseline []Config) []map[string]ExternalAgentConfig {
	if len(baseline) == 0 {
		return nil
	}
	return []map[string]ExternalAgentConfig{baseline[0].ExternalAgents}
}

// baselineOCRProfiles adapts the Config-form baseline to mergeMap's slice form
// for the user-global [ocr] table, mirroring baselineExternalAgents.
func baselineOCRProfiles(baseline []Config) []map[string]OCRProfileConfig {
	if len(baseline) == 0 {
		return nil
	}
	return []map[string]OCRProfileConfig{baseline[0].OCR.Profiles}
}

// mergeMap reconciles three maps: disk (as just loaded), next (the caller's
// write), and baseline (the caller's load-time snapshot, as a slice so the
// caller can distinguish "no baseline" — historical whole-replace — from an
// explicitly nil map, meaning the section was empty when the snapshot was
// taken). next wins for its own keys; a key in the baseline but absent from
// next is an intentional deletion; a key on disk that is in neither was
// persisted by another marshal process after the snapshot and survives.
func mergeMap[T any](disk, next map[string]T, baseline []map[string]T) map[string]T {
	if baseline == nil {
		return next
	}
	base := baseline[0]
	out := make(map[string]T, len(next)+len(disk))
	for k, v := range next {
		out[k] = v
	}
	for k, diskVal := range disk {
		if _, inNext := next[k]; inNext {
			continue
		}
		if base != nil {
			if _, inBase := base[k]; inBase {
				continue // intentional deletion: snapshot had it, write does not
			}
		}
		// Foreign entry: absent from both the snapshot and the write —
		// another process persisted it after the snapshot was captured.
		out[k] = diskVal
	}
	return out
}

// userConfigFileMode and userConfigDirMode are the permissions for the
// user-global config, which stores provider API keys inline
// (SaveUserConfigProviderAPIKey). Every writer of that file must go through
// writeUserConfigFile.
//
// These were 0644/0755, which left plaintext credentials readable by every
// other user on the machine. The project config is exempt because providers
// (and therefore keys) are never written to it — it is a shared,
// often-committed file by design.
const (
	userConfigFileMode = 0o600
	userConfigDirMode  = 0o700
)

// writeUserConfigFile writes the user-global config with owner-only
// permissions, tightening the file first if it already exists with broader
// ones.
//
// The re-tighten matters: os.WriteFile only applies its mode when creating a
// file, so a config written by an older build keeps its 0644 forever
// otherwise, and the leak silently survives the fix.
func writeUserConfigFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), userConfigDirMode); err != nil {
		return err
	}
	if info, err := os.Stat(path); err == nil {
		if info.Mode().Perm()&0o077 != 0 {
			if cerr := os.Chmod(path, userConfigFileMode); cerr != nil {
				return fmt.Errorf("tighten config permissions: %w", cerr)
			}
		}
	}
	return os.WriteFile(path, data, userConfigFileMode)
}

// SaveUserConfigProviderAPIKey persists the given ProviderConfig for
// providerName in the user-global config. Callers pass either a full config
// carrying the provider's metadata (type, base_url, template, capabilities)
// or a credential-only value when they know an entry already exists.
//
// Issue #9: persisting only the key for a brand-new provider used to create
// a zero-value skeleton ([providers.x] with type = "" and base_url = "")
// that only worked in the project whose .marshal/config.toml supplied the
// real metadata. A global credential must stay usable from any repository,
// so callers that know the full provider config pass it here; the save then
// behaves as a credential overlay:
//
//   - when the incoming value is "full" (Type set), every field is taken
//     exactly as provided — including turning capabilities such as
//     tool_calling off. This matches re-connect through the connect flow,
//     which owns the authoritative provider definition;
//   - otherwise (credential-only update) non-credential fields are
//     preserved from the existing entry and only credentials are written;
//   - credentials always come from the incoming value (api_key is stored,
//     api_key_env cleared so a stale env reference cannot shadow the key).
func SaveUserConfigProviderAPIKey(path, providerName string, pc ProviderConfig) error {
	saveUserConfigValueMu.Lock()
	defer saveUserConfigValueMu.Unlock()

	unlock, err := lockUserConfigFile(path)
	if err != nil {
		return err
	}
	defer unlock()

	file, err := loadFile(path)
	if err != nil {
		return fmt.Errorf("load user config: %w", err)
	}
	if file.Providers == nil {
		file.Providers = make(map[string]ProviderConfig, 1)
	}

	in := pc
	existing := file.Providers[providerName]
	merged := existing
	if in.Type != "" {
		// Full provider definition: take every field exactly as provided so
		// the caller can also downgrade capabilities (e.g. a probe on
		// re-connect found no tool support).
		merged.Type = in.Type
		merged.BaseURL = in.BaseURL
		merged.Template = in.Template
		merged.ToolCalling = in.ToolCalling
		merged.KeepAlive = in.KeepAlive
		merged.ThinkingBudget = in.ThinkingBudget
		merged.ReasoningSummary = in.ReasoningSummary
		merged.ReasoningField = in.ReasoningField
		// A full definition that omits headers keeps the stored map: an
		// older client does not model them. An explicit empty map clears.
		if in.Headers != nil {
			if err := ValidateProviderHeaders(in.Headers); err != nil {
				return fmt.Errorf("provider %q: %w", providerName, err)
			}
			merged.Headers = in.Headers
		}
	} else {
		// Credential-only update of an existing entry: preserve its
		// non-credential metadata.
		if in.BaseURL != "" {
			merged.BaseURL = in.BaseURL
		}
		if in.ToolCalling {
			merged.ToolCalling = true
		}
		if in.ThinkingBudget != 0 {
			merged.ThinkingBudget = in.ThinkingBudget
		}
		if in.ReasoningSummary {
			merged.ReasoningSummary = true
		}
		if in.ReasoningField != "" {
			merged.ReasoningField = in.ReasoningField
		}
	}
	merged.APIKey = in.APIKey
	merged.APIKeyEnv = "" // clear stale env-var reference when switching to inline
	file.Providers[providerName] = merged

	canonical, err := canonicalFileForSave(file, "user config")
	if err != nil {
		return err
	}
	data, err := toml.Marshal(&canonical)
	if err != nil {
		return fmt.Errorf("marshal user config: %w", err)
	}
	// Prepend a minimal header if the file is being created for the first time.
	// loadFile returns an empty configFile when the file does not exist, so we
	// check whether the file exists on disk.
	if _, statErr := os.Stat(path); os.IsNotExist(statErr) {
		header := "# Marshal global configuration\n"
		data = append([]byte(header), data...)
	}
	return writeUserConfigFile(path, data)
}

// SaveUserConfigProviders writes the [providers] section of the user-global
// config at path, credentials included. Without a baseline it replaces the
// section wholesale — an empty or nil map removes it — the historical
// contract. With a baseline (the caller's load-time snapshot), entries that
// exist on disk but are in neither the write nor the baseline were persisted
// by another marshal process after the snapshot was taken and survive, while
// baseline-only entries are intentional deletions. This closes the
// cross-process clobber window: a long-lived TUI saving its provider section
// can no longer erase a provider another session added meanwhile.
func SaveUserConfigProviders(path string, providers map[string]ProviderConfig, baseline ...map[string]ProviderConfig) error {
	saveUserConfigValueMu.Lock()
	defer saveUserConfigValueMu.Unlock()

	unlock, err := lockUserConfigFile(path)
	if err != nil {
		return err
	}
	defer unlock()

	file, err := loadFile(path)
	if err != nil {
		return fmt.Errorf("load user config: %w", err)
	}
	for name, p := range providers {
		if err := validateProviderBaseURL(p.BaseURL); err != nil {
			return fmt.Errorf("provider %q: %w", name, err)
		}
		if err := ValidateProviderHeaders(p.Headers); err != nil {
			return fmt.Errorf("provider %q: %w", name, err)
		}
	}
	if len(baseline) == 0 {
		if len(providers) == 0 {
			file.Providers = nil
		} else {
			file.Providers = providers
		}
	} else {
		merged := mergeMap(file.Providers, providers, baseline)
		if len(merged) == 0 {
			file.Providers = nil
		} else {
			file.Providers = merged
		}
	}
	return writeUserConfig(path, &file)
}

// SaveUserConfigModelOverrides writes the sparse [models.overrides] table of
// the user-global config at path. Zero-value entries are pruned on the way
// out, so resetting a model's tuning removes its key rather than leaving an
// empty table behind.
//
// With a baseline (the caller's load-time snapshot), entries persisted by
// another marshal process after the snapshot survive and baseline-only
// entries count as intentional deletions; see SaveUserConfigProviders and
// mergeMap. Without one the section is replaced wholesale.
func SaveUserConfigModelOverrides(path string, overrides map[string]routing.ModelOverride, baseline ...map[string]routing.ModelOverride) error {
	saveUserConfigValueMu.Lock()
	defer saveUserConfigValueMu.Unlock()

	unlock, err := lockUserConfigFile(path)
	if err != nil {
		return err
	}
	defer unlock()

	file, err := loadFile(path)
	if err != nil {
		return fmt.Errorf("load user config: %w", err)
	}
	next := prunedOverrides(overrides)
	var disk map[string]routing.ModelOverride
	if file.Models != nil {
		disk = file.Models.Overrides
	}
	var merged map[string]routing.ModelOverride
	if len(baseline) == 0 {
		merged = next
	} else {
		merged = prunedOverrides(mergeMap(disk, next, baseline))
	}
	if file.Models == nil {
		file.Models = &fileModels{}
	}
	file.Models.Overrides = nil
	if len(merged) > 0 {
		file.Models.Overrides = merged
	}
	if fileModelsIsEmpty(file.Models) {
		file.Models = nil
	}
	return writeUserConfig(path, &file)
}

// SaveUserConfigModels writes the flat chat slots, the sparse override table
// and the embedding model slot of the user-global config at path. This is the
// single call a /models or /connect surface makes: it needs no preset to be
// materialized first.
//
// The override table is reconciled against the baseline like the other
// user-global sections, so a concurrent writer's entries survive. Writing
// embedding_model retires the legacy embedding_preset key, because the new
// slot supersedes it and leaving both would make the file ambiguous; an empty
// embeddingModel clears the slot only and leaves that legacy key alone.
func SaveUserConfigModels(path string, models ModelsConfig, embeddingModel string, baseline ...map[string]routing.ModelOverride) error {
	saveUserConfigValueMu.Lock()
	defer saveUserConfigValueMu.Unlock()

	unlock, err := lockUserConfigFile(path)
	if err != nil {
		return err
	}
	defer unlock()

	file, err := loadFile(path)
	if err != nil {
		return fmt.Errorf("load user config: %w", err)
	}
	if file.Models == nil {
		file.Models = &fileModels{}
	}
	file.Models.Default = nil
	if models.Default != "" {
		file.Models.Default = strutil.Ptr(models.Default)
	}
	file.Models.Fast = nil
	if models.Fast != "" {
		file.Models.Fast = strutil.Ptr(models.Fast)
	}
	file.Models.Reviewer = nil
	if models.Reviewer != "" {
		file.Models.Reviewer = strutil.Ptr(models.Reviewer)
	}
	file.Models.Marshal = nil
	if models.Marshal != "" {
		file.Models.Marshal = strutil.Ptr(models.Marshal)
	}
	file.Models.Thread = nil
	if models.Thread != "" {
		file.Models.Thread = strutil.Ptr(models.Thread)
	}

	next := prunedOverrides(models.Overrides)
	var disk map[string]routing.ModelOverride
	if file.Models != nil {
		disk = file.Models.Overrides
	}
	var merged map[string]routing.ModelOverride
	if len(baseline) == 0 {
		merged = next
	} else {
		merged = prunedOverrides(mergeMap(disk, next, baseline))
	}
	file.Models.Overrides = nil
	if len(merged) > 0 {
		file.Models.Overrides = merged
	}

	// Writing an embedding model retires the legacy embedding_preset key: the
	// slot supersedes it, and leaving both would make the file ambiguous.
	// An empty embeddingModel clears only the slot. It says nothing about the
	// legacy key, and deleting that would discard a working embedding
	// configuration from a caller that meant to change the chat slots and
	// passed "" because it never read [indexing] at all. The legacy key keeps
	// resolving, and the next load re-derives the slot from it.
	if file.Indexing == nil {
		file.Indexing = &fileIndexing{}
	}
	file.Indexing.EmbeddingModel = nil
	if embeddingModel != "" {
		file.Indexing.EmbeddingModel = strutil.Ptr(embeddingModel)
		file.Indexing.EmbeddingPreset = nil
	}

	if fileModelsIsEmpty(file.Models) {
		file.Models = nil
	}
	return writeUserConfig(path, &file)
}

// prunedOverrides drops entries that change nothing, so an empty table never
// reaches the file.
func prunedOverrides(overrides map[string]routing.ModelOverride) map[string]routing.ModelOverride {
	if len(overrides) == 0 {
		return nil
	}
	out := make(map[string]routing.ModelOverride, len(overrides))
	for ref, ov := range overrides {
		if ov.IsZero() {
			continue
		}
		out[ref] = ov
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// fileModelsIsEmpty reports whether the [models] mirror carries nothing worth
// writing, so the section can be dropped instead of emitted empty.
func fileModelsIsEmpty(m *fileModels) bool {
	if m == nil {
		return true
	}
	return m.Default == nil && m.Fast == nil && m.Reviewer == nil && m.Marshal == nil && m.Thread == nil &&
		len(m.Overrides) == 0 && len(m.Presets) == 0
}

// SaveUserConfigExternalAgents writes the [external_agents] section of the
// user-global config at path. Without a baseline it replaces the section
// wholesale — an empty or nil map removes it — as SaveUserConfigProviders
// does. An entry already on disk keeps its Env when the one given has none: a
// Config that crossed the client seam as JSON carries no Env (json:"-"), and a
// save from a browser must not erase variables it was never shown.
func SaveUserConfigExternalAgents(path string, agents map[string]ExternalAgentConfig) error {
	saveUserConfigValueMu.Lock()
	defer saveUserConfigValueMu.Unlock()

	unlock, err := lockUserConfigFile(path)
	if err != nil {
		return err
	}
	defer unlock()

	file, err := loadFile(path)
	if err != nil {
		return fmt.Errorf("load user config: %w", err)
	}
	if len(agents) == 0 {
		file.ExternalAgents = nil
	} else {
		next := make(map[string]ExternalAgentConfig, len(agents))
		for name, a := range agents {
			if a.Env == nil {
				if onDisk, ok := file.ExternalAgents[name]; ok && onDisk.Env != nil {
					a.Env = onDisk.Env
				}
			}
			next[name] = a
		}
		file.ExternalAgents = next
	}
	return writeUserConfig(path, &file)
}

// writeUserConfig marshals file and writes it to path via writeUserConfigFile,
// prepending the standard header when the file is being created.
func writeUserConfig(path string, file *configFile) error {
	canonical, err := canonicalFileForSave(*file, "user config")
	if err != nil {
		return err
	}
	data, err := toml.Marshal(&canonical)
	if err != nil {
		return fmt.Errorf("marshal user config: %w", err)
	}
	if _, statErr := os.Stat(path); os.IsNotExist(statErr) {
		header := "# Marshal global configuration\n"
		data = append([]byte(header), data...)
	}
	return writeUserConfigFile(path, data)
}

// validateProviderBaseURL returns an error if the base URL is not a
// parseable HTTP/HTTPS URL with a non-empty host. See F-SEC-30.
func validateProviderBaseURL(raw string) error {
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		// Never echo the URL: a malformed one may still carry userinfo.
		var uerr *url.Error
		if errors.As(err, &uerr) {
			err = uerr.Err
		}
		return fmt.Errorf("provider base_url: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("provider base_url: scheme must be http or https")
	}
	if u.Host == "" {
		return fmt.Errorf("provider base_url: empty host")
	}
	if u.User != nil {
		return fmt.Errorf("provider base_url: must not contain credentials")
	}
	return nil
}

// ProviderExistsError is the refusal of a create-only provider write when a
// provider of that name already exists. The existing endpoint and credentials
// are left untouched.
type ProviderExistsError struct{ Name string }

func (e *ProviderExistsError) Error() string {
	return fmt.Sprintf("provider %q already exists", e.Name)
}

// staticHeaderRefused names the headers a static provider header may not
// set: authentication, framing, hop-by-hop and connection-management
// headers. Keys are lower case.
var staticHeaderRefused = map[string]bool{
	"authorization":       true,
	"proxy-authorization": true,
	"www-authenticate":    true,
	"proxy-authenticate":  true,
	"x-api-key":           true,
	"api-key":             true,
	"cookie":              true,
	"set-cookie":          true,
	"connection":          true,
	"keep-alive":          true,
	"proxy-connection":    true,
	"te":                  true,
	"trailer":             true,
	"transfer-encoding":   true,
	"upgrade":             true,
	"content-length":      true,
	"host":                true,
	"expect":              true,
}

// ValidateProviderHeaders returns an error if a static provider request
// header is not acceptable: an invalid name, a duplicate ignoring case, a
// refused authentication or connection-management name, or a value carrying a
// newline or other control character.
func ValidateProviderHeaders(headers map[string]string) error {
	seen := make(map[string]string, len(headers))
	for name, value := range headers {
		if !validHeaderName(name) {
			return fmt.Errorf("header %q: invalid name", name)
		}
		lower := strings.ToLower(name)
		if prev, dup := seen[lower]; dup {
			return fmt.Errorf("header %q: duplicates %q ignoring case", name, prev)
		}
		seen[lower] = name
		if staticHeaderRefused[lower] {
			return fmt.Errorf("header %q: not an allowed static header", name)
		}
		if err := validateHeaderValue(value); err != nil {
			return fmt.Errorf("header %q: %w", name, err)
		}
	}
	return nil
}

// validHeaderName reports whether name is an RFC 7230 header-field name:
// one or more token characters.
func validHeaderName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9':
		case strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0:
		default:
			return false
		}
	}
	return true
}

// validateHeaderValue rejects a value with a newline, NUL or other control
// character: it could split the header out of the request.
func validateHeaderValue(value string) error {
	for i := 0; i < len(value); i++ {
		c := value[i]
		if c == '\t' {
			continue
		}
		if c < 0x20 || c == 0x7f {
			return fmt.Errorf("invalid control character in value")
		}
	}
	return nil
}

// ValidateProviderForCreate applies the current global provider rules to one
// provider a client is about to create: a supported type, the Anthropic key
// requirement and the OAuth combination rules.
func ValidateProviderForCreate(name string, pc ProviderConfig) error {
	switch pc.Type {
	case "", "openai_compatible", "ollama", "anthropic", "openai_codex":
	default:
		return fmt.Errorf("provider %q: unsupported type %q", name, pc.Type)
	}
	if pc.Auth != "" && pc.Auth != "oauth" {
		return fmt.Errorf("provider %q: unknown auth %q", name, pc.Auth)
	}
	if pc.Auth == "oauth" {
		if pc.Type != "openai_codex" {
			return fmt.Errorf("provider %q: auth \"oauth\" needs the openai_codex type", name)
		}
		if pc.APIKey != "" || pc.APIKeyEnv != "" {
			return fmt.Errorf("provider %q: auth \"oauth\" and api_key/api_key_env are mutually exclusive", name)
		}
	}
	if pc.Type == "anthropic" && pc.Auth != "oauth" && pc.APIKey == "" && pc.APIKeyEnv == "" {
		return fmt.Errorf("provider %q: anthropic providers require api_key or api_key_env", name)
	}
	return nil
}

// SaveUserConfigCreateProvider adds the provider called name to the
// user-global config in one create-only write. A provider that already
// exists — including one created concurrently — is a ProviderExistsError
// and leaves the existing endpoint and credentials untouched. The existence
// check and the write are one read-modify-write under the config writers'
// lock.
func SaveUserConfigCreateProvider(path, name string, pc ProviderConfig) error {
	if name == "" {
		return fmt.Errorf("provider name is required")
	}
	if err := validateProviderBaseURL(pc.BaseURL); err != nil {
		return fmt.Errorf("provider %q: %w", name, err)
	}
	if err := ValidateProviderHeaders(pc.Headers); err != nil {
		return fmt.Errorf("provider %q: %w", name, err)
	}
	if err := ValidateProviderForCreate(name, pc); err != nil {
		return err
	}
	saveUserConfigValueMu.Lock()
	defer saveUserConfigValueMu.Unlock()
	unlock, err := lockUserConfigFile(path)
	if err != nil {
		return err
	}
	defer unlock()
	file, err := loadFile(path)
	if err != nil {
		return fmt.Errorf("load user config: %w", err)
	}
	if _, exists := file.Providers[name]; exists {
		return &ProviderExistsError{Name: name}
	}
	if file.Providers == nil {
		file.Providers = map[string]ProviderConfig{}
	}
	file.Providers[name] = pc
	return writeUserConfig(path, &file)
}

func SaveUserConfigRule(path string, rule PermissionRule) error {
	saveUserConfigValueMu.Lock()
	defer saveUserConfigValueMu.Unlock()

	unlock, err := lockUserConfigFile(path)
	if err != nil {
		return err
	}
	defer unlock()

	file, err := loadFile(path)
	if err != nil {
		return fmt.Errorf("load user config: %w", err)
	}
	if file.Permissions == nil {
		file.Permissions = &filePermissions{}
	}
	for _, existing := range file.Permissions.Rules {
		if existing.Permission == rule.Permission && existing.Pattern == rule.Pattern && existing.Action == rule.Action {
			return nil
		}
	}
	file.Permissions.Rules = append(file.Permissions.Rules, rule)
	data, err := toml.Marshal(&file)
	if err != nil {
		return fmt.Errorf("marshal user config: %w", err)
	}
	return writeUserConfigFile(path, data)
}
