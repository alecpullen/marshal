package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"marshal/internal/llm/routing"
)

// TestMigrateLegacyPresetsAndProfiles loads a config written against the old
// preset/profile schema and checks that the flat slots, the sparse overrides
// and the embedding/custom-agent model references all come out of it, while a
// boilerplate preset contributes no override entry.
func TestMigrateLegacyPresetsAndProfiles(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	writeFile(t, UserConfigPath(home), `
[profile]
default = "balanced"
active_preset = "ollama/big"

[providers.ollama]
type = "openai_compatible"
base_url = "http://localhost:11434/v1"

[providers.anthropic]
type = "anthropic"
base_url = "https://api.anthropic.com"

[models.presets."ollama/big"]
# Pure boilerplate: no field differs from the synthesized default.
context_window = 8192

[models.presets."ollama/small"]

[models.presets."ollama/tuned"]
thinking = "high"
temperature = 0.3

[agent_profiles.balanced]
implementer = "ollama/big"
fast = "ollama/small"
reviewer = "ollama/tuned"

[indexing]
embedding_preset = "ollama/embed"

[custom_agents.auditor]
preset = "anthropic/claude"
system_prompt = "audit"
`)

	l, err := LoadLayers(LoadOptions{HomeDir: home, WorkingDir: work})
	if err != nil {
		t.Fatalf("LoadLayers: %v", err)
	}
	if !l.Migrated {
		t.Fatal("Migrated should report the legacy schema was migrated")
	}
	cfg := l.Merged
	if cfg.Models.Default != "ollama/big" {
		t.Fatalf("models.default = %q, want the active preset ollama/big", cfg.Models.Default)
	}
	if cfg.Models.Fast != "ollama/small" {
		t.Fatalf("models.fast = %q, want the profile's fast binding ollama/small", cfg.Models.Fast)
	}
	if cfg.Models.Reviewer != "ollama/tuned" {
		t.Fatalf("models.reviewer = %q, want the profile's reviewer binding ollama/tuned", cfg.Models.Reviewer)
	}
	if cfg.Indexing.EmbeddingModel != "ollama/embed" {
		t.Fatalf("embedding_model = %q, want ollama/embed", cfg.Indexing.EmbeddingModel)
	}
	if got := cfg.CustomAgents["auditor"].Model; got != "anthropic/claude" {
		t.Fatalf("custom agent model = %q, want anthropic/claude", got)
	}

	// The tuned preset becomes a sparse override; the boilerplate one does not.
	ov, ok := cfg.Models.Overrides["ollama/tuned"]
	if !ok {
		t.Fatal("ollama/tuned should have migrated into [models.overrides]")
	}
	if ov.Thinking != "high" || ov.Temperature == nil || *ov.Temperature != 0.3 {
		t.Fatalf("override = %+v, want thinking high and temperature 0.3", ov)
	}
	if _, ok := cfg.Models.Overrides["ollama/big"]; ok {
		t.Fatal("a boilerplate preset must not become an override entry")
	}
	if _, ok := cfg.Models.Overrides["ollama/small"]; ok {
		t.Fatal("an empty preset must not become an override entry")
	}
}

// TestMigrateLegacyRoutingKeepsExistingSlots: a config already on the new
// schema is not rewritten.
func TestMigrateLegacyRoutingKeepsExistingSlots(t *testing.T) {
	cfg := Default()
	cfg.Providers = map[string]ProviderConfig{"ollama": {BaseURL: "http://localhost:11434/v1"}}
	cfg.Models.Default = "ollama/explicit"
	cfg.Models.Presets = map[string]routing.ModelPreset{
		"ollama/legacy": {Provider: "ollama", Model: "legacy", Thinking: "high"},
	}
	cfg.Profile.ActivePreset = "ollama/legacy"

	if !MigrateLegacyRouting(&cfg) {
		t.Fatal("the preset should still contribute an override")
	}
	if cfg.Models.Default != "ollama/explicit" {
		t.Fatalf("models.default = %q, want the already-set ollama/explicit", cfg.Models.Default)
	}
	if _, ok := cfg.Models.Overrides["ollama/legacy"]; !ok {
		t.Fatal("the legacy preset should have produced an override entry")
	}
}

func TestSaveUserConfigModelOverridesPrunesZero(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	temp := 0.3
	base := map[string]routing.ModelOverride{
		"ollama/keep": {ContextWindow: 32768},
		"ollama/zero": {},
		"ollama/temp": {Temperature: &temp},
	}
	if err := SaveUserConfigModelOverrides(path, base); err != nil {
		t.Fatalf("SaveUserConfigModelOverrides: %v", err)
	}
	file, err := loadFile(path)
	if err != nil {
		t.Fatalf("loadFile: %v", err)
	}
	if _, ok := file.Models.Overrides["ollama/zero"]; ok {
		t.Fatal("a zero-value override must not be written")
	}
	if file.Models.Overrides["ollama/keep"].ContextWindow != 32768 {
		t.Fatal("a real override must be written")
	}

	// Resetting every override prunes the keys and drops the empty table.
	allZero := map[string]routing.ModelOverride{
		"ollama/keep": {},
		"ollama/temp": {},
	}
	if err := SaveUserConfigModelOverrides(path, allZero); err != nil {
		t.Fatalf("SaveUserConfigModelOverrides: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if strings.Contains(string(data), "ollama/keep") || strings.Contains(string(data), "ollama/temp") {
		t.Fatalf("reset overrides survived the save:\n%s", data)
	}
}

func TestSaveUserConfigModelOverridesPreservesConcurrentAdditions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	// The snapshot the writer loaded: only ollama/old.
	baseline := map[string]routing.ModelOverride{
		"ollama/old": {ContextWindow: 1024},
	}
	// Another process then wrote ollama/foreign to the same file.
	disk := map[string]routing.ModelOverride{
		"ollama/old":     {ContextWindow: 1024},
		"ollama/foreign": {ContextWindow: 2048},
	}
	writeOverridesFile(t, path, disk)

	// Our write deletes ollama/old and adds ollama/new.
	next := map[string]routing.ModelOverride{
		"ollama/new": {ContextWindow: 4096},
	}
	if err := SaveUserConfigModelOverrides(path, next, baseline); err != nil {
		t.Fatalf("SaveUserConfigModelOverrides: %v", err)
	}
	file, err := loadFile(path)
	if err != nil {
		t.Fatalf("loadFile: %v", err)
	}
	if _, ok := file.Models.Overrides["ollama/old"]; ok {
		t.Fatal("a baseline-only entry is an intentional deletion and must stay gone")
	}
	if _, ok := file.Models.Overrides["ollama/foreign"]; !ok {
		t.Fatal("an entry another process persisted after the snapshot must survive")
	}
	if file.Models.Overrides["ollama/new"].ContextWindow != 4096 {
		t.Fatal("the new entry must be written")
	}
}

func TestSaveUserConfigModelsRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	models := ModelsConfig{
		Default:  "ollama/big",
		Fast:     "ollama/small",
		Reviewer: "anthropic/critic",
		Overrides: map[string]routing.ModelOverride{
			"ollama/big":           {ContextWindow: 131072, MaxOutputTokens: 16384},
			"ollama/reset-to-none": {},
		},
	}
	if err := SaveUserConfigModels(path, models, "ollama/embed"); err != nil {
		t.Fatalf("SaveUserConfigModels: %v", err)
	}
	file, err := loadFile(path)
	if err != nil {
		t.Fatalf("loadFile: %v", err)
	}
	if file.Models == nil {
		t.Fatal("[models] must be written")
	}
	if file.Models.Default == nil || *file.Models.Default != "ollama/big" {
		t.Fatalf("models.default = %v, want ollama/big", file.Models.Default)
	}
	if file.Models.Fast == nil || *file.Models.Fast != "ollama/small" {
		t.Fatalf("models.fast = %v, want ollama/small", file.Models.Fast)
	}
	if file.Models.Reviewer == nil || *file.Models.Reviewer != "anthropic/critic" {
		t.Fatalf("models.reviewer = %v, want anthropic/critic", file.Models.Reviewer)
	}
	if file.Models.Overrides["ollama/big"].ContextWindow != 131072 {
		t.Fatal("the override must round-trip")
	}
	if _, ok := file.Models.Overrides["ollama/reset-to-none"]; ok {
		t.Fatal("a zero override must be pruned")
	}
	if file.Indexing == nil || file.Indexing.EmbeddingModel == nil || *file.Indexing.EmbeddingModel != "ollama/embed" {
		t.Fatalf("indexing.embedding_model = %v, want ollama/embed", file.Indexing)
	}

	// A project save never carries [models].
	projectPath := filepath.Join(t.TempDir(), ".marshal", "config.toml")
	cfg := Default()
	cfg.Models = models
	cfg.Indexing.EmbeddingModel = "ollama/embed"
	if err := SaveProjectConfig(projectPath, cfg, Layers{}); err != nil {
		t.Fatalf("SaveProjectConfig: %v", err)
	}
	data, err := os.ReadFile(projectPath)
	if err != nil {
		t.Fatalf("read project config: %v", err)
	}
	if strings.Contains(string(data), "[models") {
		t.Fatalf("a project save must not emit [models]:\n%s", data)
	}
}

func TestRenameProviderRewritesDirectModelRefs(t *testing.T) {
	temp := 0.2
	cfg := Default()
	cfg.Providers = map[string]ProviderConfig{
		"old": {Type: "openai_compatible", BaseURL: "http://localhost:11434/v1"},
	}
	cfg.Models.Default = "old/big"
	cfg.Models.Fast = "old/small"
	cfg.Models.Reviewer = "old/critic"
	cfg.Models.Overrides = map[string]routing.ModelOverride{
		"old/tuned": {ToolCalling: "native", Temperature: &temp},
	}
	cfg.Indexing.EmbeddingModel = "old/embed"
	cfg.CustomAgents = map[string]routing.CustomAgent{
		"auditor": {Name: "auditor", Model: "old/audit"},
	}

	if err := RenameProvider(&cfg, "old", "new", nil); err != nil {
		t.Fatalf("RenameProvider: %v", err)
	}
	if cfg.Models.Default != "new/big" || cfg.Models.Fast != "new/small" || cfg.Models.Reviewer != "new/critic" {
		t.Fatalf("slots = %q/%q/%q, want the new/ prefix", cfg.Models.Default, cfg.Models.Fast, cfg.Models.Reviewer)
	}
	if _, ok := cfg.Models.Overrides["new/tuned"]; !ok {
		t.Fatalf("override keys = %v, want new/tuned", cfg.Models.Overrides)
	}
	if _, ok := cfg.Models.Overrides["old/tuned"]; ok {
		t.Fatal("the old override key must be gone")
	}
	if cfg.Indexing.EmbeddingModel != "new/embed" {
		t.Fatalf("embedding_model = %q, want new/embed", cfg.Indexing.EmbeddingModel)
	}
	if got := cfg.CustomAgents["auditor"].Model; got != "new/audit" {
		t.Fatalf("custom agent model = %q, want new/audit", got)
	}
}

func TestValidateSessionRoutingDirectModelAndThinking(t *testing.T) {
	cfg := Default()
	cfg.Providers = map[string]ProviderConfig{
		"ollama": {Type: "openai_compatible", BaseURL: "http://localhost:11434/v1"},
	}

	// A canonical reference on a configured provider validates with no preset
	// and no override entry.
	if err := cfg.ValidateSessionRouting(SessionRouting{Model: "ollama/qwen3:8b", Thinking: "high"}); err != nil {
		t.Fatalf("valid direct routing refused: %v", err)
	}
	if err := cfg.ValidateSessionRouting(SessionRouting{Model: "ollama/qwen3:8b", Thinking: "xhigh"}); err != nil {
		t.Fatalf("an unknown-but-well-formed level should be the provider's call: %v", err)
	}
	// Thinking alone is valid too.
	if err := cfg.ValidateSessionRouting(SessionRouting{Thinking: "low"}); err != nil {
		t.Fatalf("thinking alone refused: %v", err)
	}

	for _, tc := range []struct {
		name string
		r    SessionRouting
	}{
		{"unknown provider", SessionRouting{Model: "ghost/model"}},
		{"malformed ref", SessionRouting{Model: "noslash"}},
		{"empty model half", SessionRouting{Model: "ollama/"}},
		{"whitespace thinking", SessionRouting{Thinking: "very high"}},
	} {
		if err := cfg.ValidateSessionRouting(tc.r); err == nil {
			t.Fatalf("%s: expected an error for %+v", tc.name, tc.r)
		}
	}
}

func TestHoistProjectModelOverrides(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	userPath := UserConfigPath(home)
	projectPath := ProjectConfigPath(work)
	writeFile(t, projectPath, `
[providers.ollama]
type = "openai_compatible"
base_url = "http://localhost:11434/v1"

[models.overrides."ollama/big"]
context_window = 32768
`)

	l, err := LoadLayers(LoadOptions{HomeDir: home, WorkingDir: work})
	if err != nil {
		t.Fatalf("LoadLayers: %v", err)
	}
	if l.HoistError != nil {
		t.Fatalf("HoistError: %v", l.HoistError)
	}
	if len(l.HoistedOverrides) != 1 || l.HoistedOverrides[0] != "ollama/big" {
		t.Fatalf("HoistedOverrides = %v, want [ollama/big]", l.HoistedOverrides)
	}
	if len(l.HoistConflicts) != 0 {
		t.Fatalf("HoistConflicts = %v", l.HoistConflicts)
	}

	userFile, err := loadFile(userPath)
	if err != nil {
		t.Fatalf("loadFile user: %v", err)
	}
	if userFile.Models == nil || userFile.Models.Overrides["ollama/big"].ContextWindow != 32768 {
		t.Fatalf("the override should have been hoisted into the user config: %+v", userFile.Models)
	}
	projectFile, err := loadFile(projectPath)
	if err != nil {
		t.Fatalf("loadFile project: %v", err)
	}
	if projectFile.Models != nil {
		t.Fatalf("the project file should no longer carry [models]: %+v", projectFile.Models)
	}
}

func TestHoistProjectModelOverrideConflict(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	writeFile(t, UserConfigPath(home), `
[models.overrides."ollama/big"]
context_window = 8192
`)
	writeFile(t, ProjectConfigPath(work), `
[providers.ollama]
type = "openai_compatible"
base_url = "http://localhost:11434/v1"

[models.overrides."ollama/big"]
context_window = 32768
`)

	l, err := LoadLayers(LoadOptions{HomeDir: home, WorkingDir: work})
	if err != nil {
		t.Fatalf("LoadLayers: %v", err)
	}
	if l.HoistError != nil {
		t.Fatalf("HoistError: %v", l.HoistError)
	}
	want := "models.overrides.ollama/big"
	found := false
	for _, c := range l.HoistConflicts {
		if c == want {
			found = true
		}
	}
	if !found {
		t.Fatalf("HoistConflicts = %v, want %s", l.HoistConflicts, want)
	}
	// The conflicting project entry stays where its author put it.
	projectFile, err := loadFile(ProjectConfigPath(work))
	if err != nil {
		t.Fatalf("loadFile project: %v", err)
	}
	if projectFile.Models == nil || projectFile.Models.Overrides["ollama/big"].ContextWindow != 32768 {
		t.Fatal("a conflicting project override must stay in the project file")
	}
}

// TestMigrateLegacyNonCanonicalPresetName: a pre-canonical file names its
// presets "fast"/"big", and merge rekeys them to "<provider>/<model>". The
// migration must copy the canonical form into the slot — a verbatim legacy
// name resolves to nothing, and because it switches the config into
// direct-model mode it also bypasses the profile chain that used to handle it.
func TestMigrateLegacyNonCanonicalPresetName(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	writeFile(t, UserConfigPath(home), `
[profile]
default = "single"
active_preset = "fast"

[providers.ollama]
type = "openai_compatible"
base_url = "http://localhost:11434/v1"

[models.presets.fast]
provider = "ollama"
model = "qwen3"
`)

	l, err := LoadLayers(LoadOptions{HomeDir: home, WorkingDir: work})
	if err != nil {
		t.Fatalf("LoadLayers: %v", err)
	}
	cfg := l.Merged
	if cfg.Models.Default != "ollama/qwen3" {
		t.Fatalf("models.default = %q, want the canonical ollama/qwen3", cfg.Models.Default)
	}

	// The slot must actually resolve, and the config must not carry an error
	// diagnostic complaining that its own default is unresolvable.
	r := routing.NewStaticRouter(cfg.RoutingConfig())
	route, err := r.ResolveRole(routing.RoleImplementer)
	if err != nil {
		t.Fatalf("ResolveRole(implementer) on a migrated config: %v", err)
	}
	if route.Preset.Provider != "ollama" || route.Preset.Model != "qwen3" {
		t.Fatalf("resolved %s/%s, want ollama/qwen3", route.Preset.Provider, route.Preset.Model)
	}
	for _, d := range Diagnose(cfg, l) {
		if d.Severity == SeverityError {
			t.Fatalf("migrated config raised %v at %s: %s", d.Severity, d.Path, d.Message)
		}
	}
}

// TestMigrateLegacyCustomAgentModelIsRewritten: a custom agent's model key
// takes a canonical "<provider>/<model>" reference, but a hand-written
// model = "fast" names a preset key — and merge rekeys that preset away. The
// model reference has to be rewritten in the same pass as the legacy preset
// field, or the agent points at a name that no longer exists.
func TestMigrateLegacyCustomAgentModelIsRewritten(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	writeFile(t, UserConfigPath(home), `
[profile]
default = "single"
active_preset = "big"

[providers.ollama]
type = "openai_compatible"
base_url = "http://localhost:11434/v1"

[models.presets.big]
provider = "ollama"
model = "qwen3"

[custom_agents.by_model]
model = "big"
system_prompt = "audit"

[custom_agents.by_preset]
preset = "big"
system_prompt = "audit"
`)

	l, err := LoadLayers(LoadOptions{HomeDir: home, WorkingDir: work})
	if err != nil {
		t.Fatalf("LoadLayers: %v", err)
	}
	cfg := l.Merged
	if got := cfg.CustomAgents["by_model"].Model; got != "ollama/qwen3" {
		t.Fatalf("custom agent model = %q, want the rewritten ollama/qwen3", got)
	}
	if got := cfg.CustomAgents["by_preset"].Model; got != "ollama/qwen3" {
		t.Fatalf("custom agent model from its preset = %q, want ollama/qwen3", got)
	}
	// The migrated reference must resolve rather than name a missing preset.
	r := routing.NewStaticRouter(cfg.RoutingConfig())
	route, err := r.ResolveCustomAgent("by_model", routing.RoleImplementer)
	if err != nil {
		t.Fatalf("ResolveCustomAgent(by_model): %v", err)
	}
	if route.Preset.Provider != "ollama" || route.Preset.Model != "qwen3" {
		t.Fatalf("resolved %s/%s, want ollama/qwen3", route.Preset.Provider, route.Preset.Model)
	}
}

// TestMigrateLegacyUniformFastRolesBinding: a profile that spelled the fast
// split out by binding the FastRoles members individually — without binding
// the "fast" rung — carries the same information as models.fast.
func TestMigrateLegacyUniformFastRolesBinding(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	writeFile(t, UserConfigPath(home), `
[profile]
default = "balanced"

[providers.ollama]
type = "openai_compatible"
base_url = "http://localhost:11434/v1"

[models.presets."ollama/big"]

[models.presets."ollama/small"]

[agent_profiles.balanced]
implementer = "ollama/big"
title = "ollama/small"
router = "ollama/small"
repo_scout = "ollama/small"
summarizer = "ollama/small"
`)

	l, err := LoadLayers(LoadOptions{HomeDir: home, WorkingDir: work})
	if err != nil {
		t.Fatalf("LoadLayers: %v", err)
	}
	cfg := l.Merged
	if cfg.Models.Default != "ollama/big" {
		t.Fatalf("models.default = %q, want ollama/big", cfg.Models.Default)
	}
	if cfg.Models.Fast != "ollama/small" {
		t.Fatalf("models.fast = %q, want the uniformly-bound ollama/small", cfg.Models.Fast)
	}
}

// TestProjectModelSlotsIgnored: [models] slots are user-global only, so a
// repository cannot choose the model the user's agent runs on. The values stay
// on disk where their author put them (they are merely ignored) and the user
// config wins.
func TestProjectModelSlotsIgnored(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	writeFile(t, UserConfigPath(home), `
[providers.ollama]
type = "openai_compatible"
base_url = "http://localhost:11434/v1"
`)
	writeFile(t, ProjectConfigPath(work), `
[models]
default = "ollama/pinned-by-repo"
fast = "ollama/also-pinned"
`)

	l, err := LoadLayers(LoadOptions{HomeDir: home, WorkingDir: work})
	if err != nil {
		t.Fatalf("LoadLayers: %v", err)
	}
	if l.Merged.Models.Default != "" || l.Merged.Models.Fast != "" {
		t.Fatalf("project slots were applied: default=%q fast=%q",
			l.Merged.Models.Default, l.Merged.Models.Fast)
	}
	if !l.ProjectModelsIgnored {
		t.Fatal("ProjectModelsIgnored should report the ignored slot values")
	}
	found := false
	for _, d := range Diagnose(l.Merged, l) {
		if d.Path == "models" && d.Severity == SeverityWarning {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected a warning diagnostic at models, got %v", Diagnose(l.Merged, l))
	}

	// The ignored values stay on disk: a merely-ignored key is not deleted.
	projectFile, err := loadFile(ProjectConfigPath(work))
	if err != nil {
		t.Fatalf("loadFile project: %v", err)
	}
	if projectFile.Models == nil || projectFile.Models.Default == nil || *projectFile.Models.Default != "ollama/pinned-by-repo" {
		t.Fatalf("the project's slot values should stay on disk: %+v", projectFile.Models)
	}
}

// writeOverridesFile writes a user config carrying the given override table.
func writeOverridesFile(t *testing.T, path string, overrides map[string]routing.ModelOverride) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := SaveUserConfigModelOverrides(path, overrides); err != nil {
		t.Fatalf("seed overrides: %v", err)
	}
}

// TestMigrateLegacyFastReviewerNeedExplicitBinding: fast and reviewer come
// only from bindings the profile spells out. Reading them through the
// inheritance chain instead would hand an unbound slot the implementer
// binding, and because the filled slots bypass the profile chain, background
// and reviewer work would silently run on the old model after a switch.
func TestMigrateLegacyFastReviewerNeedExplicitBinding(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	// The shape MigrateLegacyAgentModel leaves behind when /models or
	// /connect later switches active_preset: the profile still binds the
	// implementer to the old model, and nothing binds fast or reviewer.
	writeFile(t, UserConfigPath(home), `
[profile]
default = "balanced"
active_preset = "ollama/current"

[providers.ollama]
type = "openai_compatible"
base_url = "http://localhost:11434/v1"

[models.presets."ollama/current"]

[models.presets."ollama/stale"]

[agent_profiles.balanced]
implementer = "ollama/stale"
`)

	l, err := LoadLayers(LoadOptions{HomeDir: home, WorkingDir: work})
	if err != nil {
		t.Fatalf("LoadLayers: %v", err)
	}
	cfg := l.Merged
	if cfg.Models.Default != "ollama/current" {
		t.Fatalf("models.default = %q, want the active preset ollama/current", cfg.Models.Default)
	}
	if cfg.Models.Fast != "" {
		t.Fatalf("models.fast = %q, want empty: the profile never bound fast", cfg.Models.Fast)
	}
	if cfg.Models.Reviewer != "" {
		t.Fatalf("models.reviewer = %q, want empty: the profile never bound reviewer", cfg.Models.Reviewer)
	}

	// Background work follows the active model, as it did through the profile
	// chain before the slots were filled.
	r := routing.NewStaticRouter(cfg.RoutingConfig())
	route, err := r.ResolveRole(routing.RoleTitle)
	if err != nil {
		t.Fatalf("ResolveRole(title): %v", err)
	}
	if route.Preset.Model != "current" {
		t.Fatalf("title resolved %q, want the active ollama/current", route.Preset.Model)
	}
}

// TestSaveProjectConfigPreservesProjectModels: a project save adds nothing to
// [models], but it must not delete what is already there either. The loader
// keeps ignored slot values and unresolved hoist conflicts on disk so the
// diagnostics that report them stay actionable.
func TestSaveProjectConfigPreservesProjectModels(t *testing.T) {
	path := ProjectConfigPath(t.TempDir())
	writeFile(t, path, `
[models]
default = "ollama/pinned-by-repo"

[models.overrides."ollama/tuned"]
thinking = "high"
`)

	cfg := Default()
	cfg.Project.Name = "pinned"
	if err := SaveProjectConfig(path, cfg, Layers{}); err != nil {
		t.Fatalf("SaveProjectConfig: %v", err)
	}
	file, err := loadFile(path)
	if err != nil {
		t.Fatalf("loadFile: %v", err)
	}
	if file.Models == nil {
		t.Fatal("the project's [models] section must survive a project save")
	}
	if file.Models.Default == nil || *file.Models.Default != "ollama/pinned-by-repo" {
		t.Fatalf("models.default = %v, want the repository's own value preserved", file.Models.Default)
	}
	if file.Models.Overrides["ollama/tuned"].Thinking != "high" {
		t.Fatalf("the project's override must survive: %+v", file.Models.Overrides)
	}

	// A save over a project file with no [models] adds none.
	bare := ProjectConfigPath(t.TempDir())
	if err := SaveProjectConfig(bare, cfg, Layers{}); err != nil {
		t.Fatalf("SaveProjectConfig: %v", err)
	}
	data, err := os.ReadFile(bare)
	if err != nil {
		t.Fatalf("read project config: %v", err)
	}
	if strings.Contains(string(data), "[models") {
		t.Fatalf("a project save must not emit [models]:\n%s", data)
	}
}

// TestDiagnoseReportsShadowedCustomAgentBinding: the flat slots bypass the
// profile chain, so a role bound to a custom agent stops using it. Silent
// loss is the problem; the binding gets a warning naming the role.
func TestDiagnoseReportsShadowedCustomAgentBinding(t *testing.T) {
	cfg := Default()
	cfg.Providers = map[string]ProviderConfig{
		"ollama": {Type: "openai_compatible", BaseURL: "http://localhost:11434/v1"},
	}
	cfg.Models.Default = "ollama/big"
	cfg.CustomAgents = map[string]routing.CustomAgent{
		"auditor": {Name: "auditor", Model: "ollama/big"},
	}
	cfg.AgentProfiles = map[string]routing.AgentProfile{
		cfg.Profile.Default: {
			Name: cfg.Profile.Default,
			Roles: map[routing.AgentRole]routing.RoleBinding{
				routing.RoleImplementer: {Preset: "ollama/big"},
				routing.RoleReviewer:    {CustomAgent: "auditor"},
			},
		},
	}

	found := false
	for _, d := range Diagnose(cfg, Layers{}) {
		if d.Path != "agent_profiles."+cfg.Profile.Default || d.Severity != SeverityWarning {
			continue
		}
		if !strings.Contains(d.Message, "reviewer") || !strings.Contains(d.Message, "custom_agent") {
			t.Fatalf("diagnostic does not name the shadowed role: %q", d.Message)
		}
		found = true
	}
	if !found {
		t.Fatalf("expected a warning about the shadowed custom_agent binding, got %v", Diagnose(cfg, Layers{}))
	}

	// With no slot set the profile chain is in charge and there is nothing to
	// report.
	cfg.Models.Default = ""
	for _, d := range Diagnose(cfg, Layers{}) {
		if d.Path == "agent_profiles."+cfg.Profile.Default && d.Severity == SeverityWarning {
			t.Fatalf("unexpected warning without direct-model routing: %q", d.Message)
		}
	}
}

// TestSaveUserConfigModelsKeepsLegacyEmbeddingPreset: clearing the embedding
// slot must not delete the legacy embedding_preset key. A caller that changes
// only the chat slots passes "" because it never read [indexing] at all, and a
// working embedding configuration must survive that.
func TestSaveUserConfigModelsKeepsLegacyEmbeddingPreset(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	writeFile(t, path, `
[indexing]
embedding_preset = "ollama/legacy-embed"
use_embeddings = true
`)

	if err := SaveUserConfigModels(path, ModelsConfig{Default: "ollama/big"}, ""); err != nil {
		t.Fatalf("SaveUserConfigModels: %v", err)
	}
	file, err := loadFile(path)
	if err != nil {
		t.Fatalf("loadFile: %v", err)
	}
	if file.Indexing == nil || file.Indexing.EmbeddingPreset == nil ||
		*file.Indexing.EmbeddingPreset != "ollama/legacy-embed" {
		t.Fatalf("the legacy embedding_preset was deleted: %+v", file.Indexing)
	}
	if file.Indexing.EmbeddingModel != nil {
		t.Fatalf("embedding_model = %v, want it cleared when no model is written", file.Indexing.EmbeddingModel)
	}

	// Writing a model retires the legacy key, which it now supersedes.
	if err := SaveUserConfigModels(path, ModelsConfig{Default: "ollama/big"}, "ollama/new-embed"); err != nil {
		t.Fatalf("SaveUserConfigModels: %v", err)
	}
	file, err = loadFile(path)
	if err != nil {
		t.Fatalf("loadFile: %v", err)
	}
	if file.Indexing.EmbeddingModel == nil || *file.Indexing.EmbeddingModel != "ollama/new-embed" {
		t.Fatalf("embedding_model = %v, want ollama/new-embed", file.Indexing.EmbeddingModel)
	}
	if file.Indexing.EmbeddingPreset != nil {
		t.Fatalf("embedding_preset = %v, want it retired by the slot", *file.Indexing.EmbeddingPreset)
	}
}

// TestDiagnoseModelOverrideProvenanceWithDottedModelID: an override key is a
// model reference and routinely contains dots, so the dotted-path walk cannot
// address it — the diagnostic must still name the layer that set it.
func TestDiagnoseModelOverrideProvenanceWithDottedModelID(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	writeFile(t, UserConfigPath(home), `
[providers.ollama]
type = "openai_compatible"
base_url = "http://localhost:11434/v1"

[models.overrides."ghost/deepseek-v4.1-flash"]
thinking = "high"
`)

	l, err := LoadLayers(LoadOptions{HomeDir: home, WorkingDir: work})
	if err != nil {
		t.Fatalf("LoadLayers: %v", err)
	}
	const path = "models.overrides.ghost/deepseek-v4.1-flash"
	for _, d := range Diagnose(l.Merged, l) {
		if d.Path != path {
			continue
		}
		if d.Severity != SeverityError {
			t.Fatalf("%s severity = %v, want an error for the unconfigured provider", path, d.Severity)
		}
		if d.Source != LayerUser.String() {
			t.Fatalf("%s source = %q, want %q", path, d.Source, LayerUser.String())
		}
		return
	}
	t.Fatalf("no diagnostic at %s: %v", path, Diagnose(l.Merged, l))
}

// TestLegacyActivePresetSwitchSurvivesSave is the round-5 blocking case: the
// load-time migration fills models.default from profile.active_preset, and a
// general-purpose section save (config/set_routing, config/set_budgets, the
// TUI's /models and /connect paths until they write the new schema) must not
// persist that derived value. If it does, the slot pins the old model, a later
// active_preset switch changes nothing because migration only fills empty
// slots, and every role keeps resolving to the model the user moved away from.
func TestLegacyActivePresetSwitchSurvivesSave(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	path := UserConfigPath(home)
	writeFile(t, path, `
[profile]
active_preset = "ollama/old"

[providers.ollama]
type = "openai_compatible"
base_url = "http://localhost:11434/v1"

[models.presets."ollama/old"]

[models.presets."ollama/new"]
`)

	l, err := LoadLayers(LoadOptions{HomeDir: home, WorkingDir: work})
	if err != nil {
		t.Fatalf("LoadLayers: %v", err)
	}
	if got := l.Merged.Models.Default; got != "ollama/old" {
		t.Fatalf("models.default = %q, want the active preset ollama/old", got)
	}

	// The legacy switch: active_preset changes, nothing else does.
	cfg := l.Merged
	cfg.Profile.ActivePreset = "ollama/new"
	if err := SaveUserConfigSection(path, cfg, l.Merged); err != nil {
		t.Fatalf("SaveUserConfigSection: %v", err)
	}

	file, err := loadFile(path)
	if err != nil {
		t.Fatalf("loadFile: %v", err)
	}
	if file.Models != nil && file.Models.Default != nil {
		t.Fatalf("the save pinned models.default = %q; a derived slot must stay off disk or the next active_preset switch is silently ignored",
			*file.Models.Default)
	}

	l, err = LoadLayers(LoadOptions{HomeDir: home, WorkingDir: work})
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if got := l.Merged.Models.Default; got != "ollama/new" {
		t.Fatalf("models.default = %q after the switch, want ollama/new", got)
	}
	route, err := routing.NewStaticRouter(l.Merged.RoutingConfig()).ResolveRole(routing.RoleImplementer)
	if err != nil {
		t.Fatalf("ResolveRole: %v", err)
	}
	if route.Preset.Name != "ollama/new" {
		t.Fatalf("implementer resolved to %q, want the switched model ollama/new", route.Preset.Name)
	}
}

// TestSaveUserConfigSectionPreservesAuthoredSlots is the other side of the same
// rule: a slot an explicit models save (or the user) put on disk is not
// disturbed by a general-purpose section save.
func TestSaveUserConfigSectionPreservesAuthoredSlots(t *testing.T) {
	path := UserConfigPath(t.TempDir())
	if err := SaveUserConfigModels(path, ModelsConfig{
		Default:   "ollama/big",
		Fast:      "ollama/small",
		Overrides: map[string]routing.ModelOverride{"ollama/big": {Thinking: "high"}},
	}, "ollama/embed"); err != nil {
		t.Fatalf("SaveUserConfigModels: %v", err)
	}

	cfg := Default()
	cfg.Providers = map[string]ProviderConfig{
		"ollama": {Type: "openai_compatible", BaseURL: "http://localhost:11434/v1"},
	}
	cfg.Models.Default = "ollama/big"
	cfg.Models.Fast = "ollama/small"
	cfg.Models.Overrides = map[string]routing.ModelOverride{"ollama/big": {Thinking: "high"}}
	cfg.Indexing.EmbeddingModel = "ollama/embed"
	cfg.Budgets.DailyUSD = 12
	if err := SaveUserConfigSection(path, cfg); err != nil {
		t.Fatalf("SaveUserConfigSection: %v", err)
	}

	file, err := loadFile(path)
	if err != nil {
		t.Fatalf("loadFile: %v", err)
	}
	if file.Models == nil || file.Models.Default == nil || *file.Models.Default != "ollama/big" {
		t.Fatalf("models.default was lost by the section save: %+v", file.Models)
	}
	if file.Models.Fast == nil || *file.Models.Fast != "ollama/small" {
		t.Fatalf("models.fast was lost by the section save: %+v", file.Models)
	}
	if ov, ok := file.Models.Overrides["ollama/big"]; !ok || ov.Thinking != "high" {
		t.Fatalf("the override entry was lost by the section save: %+v", file.Models.Overrides)
	}
	if file.Indexing == nil || file.Indexing.EmbeddingModel == nil || *file.Indexing.EmbeddingModel != "ollama/embed" {
		t.Fatalf("embedding_model was lost by the section save: %+v", file.Indexing)
	}
	if file.Budgets == nil || file.Budgets.DailyUSD == nil || *file.Budgets.DailyUSD != 12 {
		t.Fatalf("the budget change did not reach the file: %+v", file.Budgets)
	}
}

// TestSaveUserConfigPresetsPreservesSlots: the legacy preset writer owns the
// preset map only. A config/set_presets call that saves no presets used to
// replace the whole [models] section, erasing the flat slots and the override
// table along with it.
func TestSaveUserConfigPresetsPreservesSlots(t *testing.T) {
	path := UserConfigPath(t.TempDir())
	if err := SaveUserConfigModels(path, ModelsConfig{
		Default:   "ollama/big",
		Reviewer:  "ollama/critic",
		Overrides: map[string]routing.ModelOverride{"ollama/big": {Thinking: "high"}},
	}, ""); err != nil {
		t.Fatalf("SaveUserConfigModels: %v", err)
	}
	if err := SaveUserConfigPresets(path, nil); err != nil {
		t.Fatalf("SaveUserConfigPresets: %v", err)
	}
	file, err := loadFile(path)
	if err != nil {
		t.Fatalf("loadFile: %v", err)
	}
	if file.Models == nil || file.Models.Default == nil || *file.Models.Default != "ollama/big" {
		t.Fatalf("models.default was erased by the preset save: %+v", file.Models)
	}
	if file.Models.Reviewer == nil || *file.Models.Reviewer != "ollama/critic" {
		t.Fatalf("models.reviewer was erased by the preset save: %+v", file.Models)
	}
	if _, ok := file.Models.Overrides["ollama/big"]; !ok {
		t.Fatalf("the override entry was erased by the preset save: %+v", file.Models.Overrides)
	}
	if len(file.Models.Presets) != 0 {
		t.Fatalf("presets = %v, want the section's preset map cleared", file.Models.Presets)
	}
}

// TestDiagnoseReportsShadowedPresetFields: an override entry is authoritative,
// so tuning a legacy preset sets and the override leaves automatic is dropped.
// Migration derives the override from the preset, so a migrated config reports
// nothing; a hand-written pair that disagrees is called out instead of silently
// resolving to something the file does not appear to say.
func TestDiagnoseReportsShadowedPresetFields(t *testing.T) {
	newCfg := func() Config {
		cfg := Default()
		cfg.Providers = map[string]ProviderConfig{
			"ollama": {Type: "openai_compatible", BaseURL: "http://localhost:11434/v1"},
		}
		cfg.Models.Default = "ollama/big"
		cfg.Models.Presets = map[string]routing.ModelPreset{
			"ollama/big": {Name: "ollama/big", Provider: "ollama", Model: "big", ContextWindow: 32768, ToolCalling: "native"},
		}
		return cfg
	}

	t.Run("hand-written pair", func(t *testing.T) {
		cfg := newCfg()
		cfg.Models.Overrides = map[string]routing.ModelOverride{"ollama/big": {Thinking: "high"}}

		var found bool
		for _, d := range Diagnose(cfg, Layers{}) {
			if d.Path != "models.presets.ollama/big" {
				continue
			}
			if d.Severity != SeverityWarning {
				t.Fatalf("severity = %v, want a warning", d.Severity)
			}
			if !strings.Contains(d.Message, "context_window") || !strings.Contains(d.Message, "tool_calling") {
				t.Fatalf("diagnostic does not name the shadowed fields: %q", d.Message)
			}
			if strings.Contains(d.Message, "thinking") {
				t.Fatalf("diagnostic names thinking, which the override sets: %q", d.Message)
			}
			found = true
		}
		if !found {
			t.Fatalf("expected a warning about the shadowed preset fields, got %v", Diagnose(cfg, Layers{}))
		}
	})

	t.Run("migrated config stays quiet", func(t *testing.T) {
		home, work := t.TempDir(), t.TempDir()
		writeFile(t, UserConfigPath(home), `
[profile]
active_preset = "ollama/big"

[providers.ollama]
type = "openai_compatible"
base_url = "http://localhost:11434/v1"

[models.presets."ollama/big"]
context_window = 32768
tool_calling = "native"
thinking = "high"
`)
		l, err := LoadLayers(LoadOptions{HomeDir: home, WorkingDir: work})
		if err != nil {
			t.Fatalf("LoadLayers: %v", err)
		}
		if _, ok := l.Merged.Models.Overrides["ollama/big"]; !ok {
			t.Fatal("migration should have derived an override entry from the tuned preset")
		}
		for _, d := range Diagnose(l.Merged, l) {
			if strings.HasPrefix(d.Path, "models.presets.") {
				t.Fatalf("a migrated config reports shadowed preset fields: %s: %s", d.Path, d.Message)
			}
		}
	})
}
