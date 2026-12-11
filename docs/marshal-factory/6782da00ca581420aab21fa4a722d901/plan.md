# M1 — Core routing, flat model slots, sparse overrides & config migration

- **Goal:** Add direct `"<provider>/<model>"` routing with flat slots (`default`, `fast`, `reviewer`, `embedding`), sparse per-model overrides (`[models.overrides."<provider>/<model>"]`), `{model, thinking}` `SessionRouting`, derived `LocalOnly`, provider rename prefix rewriting, user-global save/hoist paths, and automatic load-time migration from legacy presets/profiles—while keeping every existing package compiling and green until M6 removes legacy shims.
- **Non-goals:**
  - Do **not** delete `Config.Profile`, `Config.AgentProfiles`, `ModelsConfig.Presets`, `IndexingConfig.EmbeddingPreset`, or `CustomAgent.Preset` yet (M2–M5 still read them; M6 deletes them).
  - Do **not** change ACP wire methods, `web/bridge`, TUI panels, or Flutter Studio (those belong to M2–M5).
  - Do **not** remove `internal/app/presetsetup/` or `internal/app/tui/presetflow/` (M4 deletes them).
- **Assumptions:** C toolchain available (`CGO_ENABLED=1`). Every test uses `internal/testenv.Run(m)` or `t.TempDir()`.
- **Base commit:** `6f933be06`
- **Spec:** [`../spec.md`](../spec.md) §2, §3

## Contracts

Every later plan (M2–M6) depends on these exact declarations.

### `internal/llm/routing`

```go
// Slot identifies a user-facing model slot.
type Slot string

const (
	SlotDefault   Slot = "default"
	SlotFast      Slot = "fast"
	SlotReviewer  Slot = "reviewer"
	SlotEmbedding Slot = "embedding"
)

// ReviewerRoles are the internal roles that resolve through ReviewerModel
// before falling back to DefaultModel.
var ReviewerRoles = map[AgentRole]bool{
	RoleReviewer:          true,
	RoleSecurityReviewer:  true,
	RoleSDDReviewer:       true,
	RoleSDDBranchReviewer: true,
}

// ParseModelRef splits a canonical "<provider>/<model>" reference on the
// first slash only. ok is false if provider or model is empty, or if
// provider contains whitespace.
func ParseModelRef(ref string) (provider, model string, ok bool)

// ModelOverride holds optional sparse per-model tuning under
// [models.overrides."<provider>/<model>"]. LocalOnly is never stored here;
// it is derived from the provider's BaseURL at resolution time.
type ModelOverride struct {
	ContextWindow    int                     `toml:"context_window,omitempty" json:"contextWindow,omitempty"`
	MaxOutputTokens  int                     `toml:"max_output_tokens,omitempty" json:"maxOutputTokens,omitempty"`
	ToolCalling      string                  `toml:"tool_calling,omitempty" json:"toolCalling,omitempty"`
	Vision           string                  `toml:"vision,omitempty" json:"vision,omitempty"`
	Thinking         string                  `toml:"thinking,omitempty" json:"thinking,omitempty"`
	ThinkingOptions  *schema.ThinkingOptions `toml:"thinking_options,omitempty" json:"thinkingOptions,omitempty"`
	ReasoningHistory string                  `toml:"reasoning_history,omitempty" json:"reasoningHistory,omitempty"`
	Temperature      *float64                `toml:"temperature,omitempty" json:"temperature,omitempty"`
	VerificationGate *bool                   `toml:"verification_gate,omitempty" json:"verificationGate,omitempty"`
	Pricing          any                     `toml:"pricing,omitempty" json:"pricing,omitempty"`
}

func (o ModelOverride) IsZero() bool

// Additions to routing.CustomAgent (internal/llm/routing/types.go):
// Model string `toml:"model,omitempty"` (preferred over legacy Preset)

// Additions to routing.Config (internal/llm/routing/types.go):
// DefaultModel    string
// FastModel       string
// ReviewerModel   string
// EmbeddingModel  string
// SessionThinking string
// Overrides       map[string]ModelOverride

// ValidSlot reports whether s is one of SlotDefault, SlotFast, SlotReviewer.
func ValidSlot(s string) bool

// RoleSlot returns the dedicated slot for role: SlotFast for FastRoles,
// SlotReviewer for ReviewerRoles, SlotEmbedding for RoleEmbedding, and
// SlotDefault for all other chat roles.
func RoleSlot(role AgentRole) Slot
```

### `internal/app/config`

```go
// Additions to ModelsConfig (internal/app/config/types.go):
type ModelsConfig struct {
	Default   string                           `toml:"default,omitempty"`
	Fast      string                           `toml:"fast,omitempty"`
	Reviewer  string                           `toml:"reviewer,omitempty"`
	Overrides map[string]routing.ModelOverride `toml:"overrides,omitempty"`
	// Deprecated: transitional field populated alongside Overrides until M6.
	Presets map[string]routing.ModelPreset `toml:"presets,omitempty"`
}

// Addition to IndexingConfig (internal/app/config/types.go):
// EmbeddingModel string `toml:"embedding_model,omitempty"`

// Updated SessionRouting (internal/app/config/types.go):
type SessionRouting struct {
	Model    string // canonical "<provider>/<model>"; overrides DefaultModel for this session
	Thinking string // optional initial thinking effort ("off", "low", "medium", "high", etc.)
	// Deprecated: transitional fields accepted by legacy callers until M6.
	Profile   string
	Overrides map[routing.AgentRole]string
}

// New persistence & JSON helpers (internal/app/config):
func SaveUserConfigModels(path string, models ModelsConfig, embeddingModel string, baseline ...map[string]routing.ModelOverride) error
func SaveUserConfigModelOverrides(path string, overrides map[string]routing.ModelOverride, baseline ...map[string]routing.ModelOverride) error
func UnmarshalModelOverridesJSON(data []byte, overrides *map[string]routing.ModelOverride) error
func ValidThinkingToken(level string) bool
```

### `internal/app`

```go
// WithSessionModelRouting configures a session's model and optional initial
// thinking level (the replacement for WithSessionRouting(profile, overrides)).
func WithSessionModelRouting(model, thinking string) Option
```

---

## Task 1: Add `ParseModelRef`, `ModelOverride`, flat slots, and derived `LocalOnly` to `internal/llm/routing`

- **Goal:** Teach `StaticRouter` to resolve models directly from `DefaultModel` / `FastModel` / `ReviewerModel` / `EmbeddingModel` and sparse `Overrides` with `LocalOnly` derived from `ProviderBaseURLs`, while preserving backward compatibility when callers still populate legacy `Profiles`/`Presets`.
- **Files:**
  - `internal/llm/routing/types.go`
  - `internal/llm/routing/router.go`
  - `internal/llm/routing/router_direct_test.go` (new)
- **Steps:**
  1. In `internal/llm/routing/types.go`, declare `Slot`, `SlotDefault`, `SlotFast`, `SlotReviewer`, `SlotEmbedding`, `ReviewerRoles`, `ValidSlot`, `RoleSlot`, and `ModelOverride` with `IsZero() bool` matching the Contracts section.
  2. Add `Model string` (`toml:"model,omitempty"`) to `CustomAgent`, and add `DefaultModel`, `FastModel`, `ReviewerModel`, `EmbeddingModel`, `SessionThinking`, and `Overrides map[string]ModelOverride` to `routing.Config`.
  3. In `internal/llm/routing/router.go`, implement `ParseModelRef(ref string) (provider, model string, ok bool)`: split on the first `/` with `strings.Cut`, require `provider != ""`, `model != ""`, and `!strings.ContainsAny(provider, " \t\r\n")`.
  4. Add helper `(r *StaticRouter) buildModelPreset(ref string) (ModelPreset, error)` that parses `ref` via `ParseModelRef`, verifies `baseURL, known := r.config.ProviderBaseURLs[provider]` (returning `ErrUnknownProvider` / `ErrPresetNotFound` if unknown), derives `local := IsLocalProvider(baseURL)` and `ctx, out := DefaultModelLimits(local)`, and overlays any matching `r.config.Overrides[ref]` (falling back to `r.config.Presets[ref]` if no override entry exists, while still setting `LocalOnly = local` when synthesized from `Overrides`).
  5. Update `StaticRouter.ResolveRole(role)`:
     - When `r.config.DefaultModel != ""` or `r.config.FastModel != ""` or `r.config.ReviewerModel != ""` (direct-model mode), resolve via `RoleSlot(role)`:
       - `SlotFast`: use `FastModel` if non-empty, else `DefaultModel`.
       - `SlotReviewer`: use `ReviewerModel` if non-empty, else `DefaultModel`.
       - `SlotDefault`: use `DefaultModel`.
       - If empty, return `ErrNoModelConfigured`.
     - Build the resolved `ModelPreset` via `buildModelPreset`, enforce `!preset.LocalOnly && !r.config.RemoteAllowed`, overlay `r.config.SessionThinking` when non-empty (over `ModelOverride.Thinking`, unless `CustomAgent` overrides it), apply `RoleDefaultTemperature(role)` when `preset.Temperature == nil`, attach `ContextBudgets[role]`, and run `finalizeVision`.
     - When none of `DefaultModel`/`FastModel`/`ReviewerModel` are set, fall through to the existing `resolveProfileRole(role)` path so legacy tests stay green until M6.
  6. Update `StaticRouter.ResolveRoleIfBound(role)`:
     - In direct-model mode: return `(route, true)` iff `(FastRoles[role] && FastModel != "") || (ReviewerRoles[role] && ReviewerModel != "") || (role == RoleImplementer && DefaultModel != "")`. Return `(Route{}, false)` when a fast or reviewer role would fall back to `DefaultModel`.
  7. Update `StaticRouter.ResolveEmbedding()`: check `r.config.EmbeddingModel` first (via `buildModelPreset` + privacy check), then legacy `r.config.EmbeddingPreset`, then legacy profile `RoleEmbedding`.
  8. Update `StaticRouter.ResolveExplicitModel(pair, asRole)`: resolve via `buildModelPreset(pair)` (checking `Overrides` first, then `Presets`, then provider synthesis) and apply `RoleDefaultTemperature(asRole)` when `preset.Temperature == nil`.
  9. Update `StaticRouter.ResolveCustomAgent(name, asRole)`: prefer `agent.Model` over `agent.Preset`; resolve via `buildModelPreset` when non-empty (so custom agents no longer fail on un-materialized `provider/model` refs); overlay `agent.Context`, `agent.Temperature`, `agent.Thinking`.
  10. In `internal/llm/routing/router_direct_test.go`, add unit tests:
      - `TestParseModelRef`: accepts `"ollama-cloud/deepseek-v4.1-flash"`, `"openrouter/moonshotai/kimi-k2-instruct"`, `"ollama/qwen3:8b"`; rejects `""`, `"noslash"`, `"/model"`, `"provider/"`, `"bad provider/model"`.
      - `TestDirectSlotResolution`: verifies `RoleTitle`/`RoleRepoScout` use `FastModel` and fall back to `DefaultModel`; `RoleReviewer`/`RoleSDDReviewer`/`RoleSecurityReviewer`/`RoleSDDBranchReviewer` use `ReviewerModel` and fall back to `DefaultModel`; `RoleImplementer`/`RolePlanner` use `DefaultModel`; empty slots return `ErrNoModelConfigured`.
      - `TestDirectResolveRoleIfBound`: returns `false` for `RoleReviewer` when only `DefaultModel` is set, and `true` when `ReviewerModel` is set; same for `RoleTitle` and `FastModel`.
      - `TestDirectLocalOnlyDerivedFromProviderURL`: localhost provider gets `LocalOnly = true` and `8192/4096` defaults; remote provider gets `LocalOnly = false`, `1000000/128000` defaults, and `ErrRemoteProviderBlocked` when `RemoteAllowed == false`.
      - `TestDirectOverridesAndSessionThinking`: `ModelOverride` values overlay defaults; `SessionThinking` overrides `ModelOverride.Thinking`; `CustomAgent.Thinking` wins for custom agents; `RoleDefaultTemperature` applies in both `ResolveRole` and `ResolveExplicitModel`.
      - `TestDirectEmbeddingModel`: resolves `EmbeddingModel` with no chat fallback; returns `ErrEmbeddingNotConfigured` when unset.
- **Verify:** `scripts/test.sh quick ./internal/llm/routing/...` — all existing and new tests pass.
- **Commit:** `dm-1: task 1 — add direct model slots, ModelOverride, and derived LocalOnly to routing`

---

## Task 2: Add flat model slots, sparse overrides, and automatic load-time migration to `internal/app/config`

- **Goal:** Extend `config.Config`, TOML decoding, merging, migration, hoisting, validation, provider renaming, and persistence so new configs use `[models]` + `[models.overrides]` + `[indexing] embedding_model` + `[custom_agents.*] model`, while legacy configs auto-migrate on load.
- **Files:**
  - `internal/app/config/types.go`
  - `internal/app/config/file_types.go`
  - `internal/app/config/defaults.go`
  - `internal/app/config/merge.go`
  - `internal/app/config/migrate.go`
  - `internal/app/config/layers.go`
  - `internal/app/config/load.go`
  - `internal/app/config/hoist.go`
  - `internal/app/config/save.go`
  - `internal/app/config/project_layer.go`
  - `internal/app/config/rename.go`
  - `internal/app/config/diagnostics.go`
  - `internal/app/config/wirejson.go`
  - `internal/app/config/interaction.go`
  - `internal/app/config/direct_models_test.go` (new)
- **Steps:**
  1. In `types.go` and `file_types.go`:
     - Add `Default`, `Fast`, `Reviewer`, `Overrides map[string]routing.ModelOverride` to `ModelsConfig` and `fileModels` (`toml:"default,omitempty"`, `toml:"fast,omitempty"`, `toml:"reviewer,omitempty"`, `toml:"overrides,omitempty"`).
     - Add `EmbeddingModel string` (`toml:"embedding_model,omitempty"`) to `IndexingConfig` and `fileIndexing`.
     - Add `Model string` (`toml:"model,omitempty"`) to `fileCustomAgent` and copy it in `interaction.go:fileCustomAgent.runtime` (falling back to legacy `Preset` if `Model == ""`).
     - Update `SessionRouting` in `types.go` with `Model string` and `Thinking string` (keeping transitional `Profile` and `Overrides`), update `SessionRouting.Empty()`, add `ValidThinkingToken(level string) bool`, and update `Config.ValidateSessionRouting(r)` so `r.Model` validates via `routing.ParseModelRef` + `c.Providers[provider]` existence (no preset required), `r.Thinking` validates via `ValidThinkingToken`, and legacy `r.Profile`/`r.Overrides` continue validating when set.
  2. In `defaults.go`, initialize `Models.Overrides = map[string]routing.ModelOverride{}`.
  3. In `merge.go`:
     - Merge `file.Models.Default`, `Fast`, `Reviewer`, and `Overrides` (skipping zero-value overrides).
     - Merge `file.Indexing.EmbeddingModel`.
     - Update `rewritePresetReferences` to also rewrite any legacy non-canonical preset names in `Models.Default`, `Fast`, `Reviewer`, `Indexing.EmbeddingModel`, and `CustomAgents[*].Model`.
  4. In `migrate.go`, add `MigrateLegacyRouting(cfg *Config) bool` (called from `LoadLayers` in `layers.go` right after `MigrateLegacyAgentModel` and `MigrateEmbeddingRoleBinding`, and after `coercePresetPricing`):
     - Populate `cfg.Models.Default` (if empty) from `cfg.Profile.ActivePreset`, else default profile's `RoleImplementer` preset, else sole `cfg.Models.Presets` entry when `len == 1`.
     - Populate `cfg.Models.Fast` (if empty) from default profile's `RoleFast` preset (when distinct from `Default`).
     - Populate `cfg.Models.Reviewer` (if empty) from default profile's `RoleReviewer` preset (when distinct from `Default`).
     - Populate `cfg.Indexing.EmbeddingModel` (if empty) from `cfg.Indexing.EmbeddingPreset`.
     - Populate `cfg.CustomAgents[k].Model` (if empty) from `ca.Preset`.
     - For each `k, p := range cfg.Models.Presets`: derive `local := routing.IsLocalProvider(cfg.Providers[p.Provider].BaseURL)` and `defCtx, defOut := routing.DefaultModelLimits(local)`. Build a `routing.ModelOverride` containing only fields that differ from defaults (keep `ContextWindow` only if `> 0 && != defCtx`, `MaxOutputTokens` only if `> 0 && != defOut`, and any non-zero `ToolCalling`, `Vision`, `Thinking`, `ThinkingOptions`, `ReasoningHistory`, `Temperature`, `VerificationGate`, `Pricing`). If `!ov.IsZero()` and `cfg.Models.Overrides[k]` does not already exist, insert into `cfg.Models.Overrides[k]`.
     - Return `true` if any field was migrated from legacy config (setting `layers.Migrated = true`).
  5. In `load.go` and `wirejson.go`:
     - Extend `coercePresetPricing` (or add `coerceModelOverridePricing`) so `ModelOverride.Pricing` (`map[string]any` from TOML) is coerced into `*pricing.ModelPricing`.
     - Add `UnmarshalModelOverridesJSON` and extend `restorePresetPricing` in `wirejson.go` to also restore `ModelOverride.Pricing` on JSON unmarshal of `Config` and `Layers`.
  6. In `hoist.go`: extend `hoistProjectGlobals` to hoist `[models.overrides]` from a trusted project config into user `[models.overrides]` using the same move/equal/conflict logic as `[models.presets]`.
  7. In `save.go` and `project_layer.go`:
     - Add `SaveUserConfigModelOverrides(path, overrides, baseline...)` (3-way `mergeMap`, strips zero-value overrides via `IsZero()`, acquires `saveUserConfigValueMu`, runs `canonicalFileForSave`, writes `0600`).
     - Add `SaveUserConfigModels(path, models, embeddingModel, baseline...)` to persist `models.default`, `models.fast`, `models.reviewer`, `models.overrides` (3-way merged and zero-pruned), and `indexing.embedding_model`.
     - In `writeGlobalSections`, persist `Models.Default`, `Models.Fast`, `Models.Reviewer`, and pruned `Models.Overrides` (while keeping transitional `Models.Presets` write only when non-empty until M6). In `writeSections`, write `Indexing.EmbeddingModel` and `CustomAgents[*].Model`.
     - Ensure `SaveProjectConfig` never writes `[models]` (`file.Models = nil`).
  8. In `rename.go`: update `RenameProvider` to rewrite `"old/"` prefixes across `Models.Default`, `Models.Fast`, `Models.Reviewer`, `Models.Overrides`, `Indexing.EmbeddingModel`, and `CustomAgents[*].Model` (in addition to legacy `Presets`/`ActivePreset`/`EmbeddingPreset`), rejecting collisions in `Models.Overrides`.
  9. In `diagnostics.go`:
     - Validate that any non-empty `Models.Default`, `Fast`, `Reviewer`, `Indexing.EmbeddingModel`, `CustomAgents[*].Model`, and every key in `Models.Overrides` parses via `routing.ParseModelRef` and names a configured provider in `cfg.Providers`.
  10. In `internal/app/config/direct_models_test.go`, add tests:
      - `TestMigrateLegacyPresetsAndProfiles`: verifies `active_preset`, default profile `fast`/`reviewer`, `embedding_preset`, `custom_agents.preset`, and custom vs boilerplate presets migrate cleanly into `Models.Default`/`Fast`/`Reviewer`/`Overrides`, `Indexing.EmbeddingModel`, `CustomAgents.Model`, dropping boilerplate presets.
      - `TestSaveUserConfigModelOverridesPrunesZero`: verifies saving an all-zero override removes the key from `config.toml` and preserves concurrent additions via 3-way merge.
      - `TestSaveUserConfigModelsRoundTrip`: verifies `default`, `fast`, `reviewer`, `overrides`, and `embedding_model` round-trip cleanly and `SaveProjectConfig` omits `[models]`.
      - `TestRenameProviderRewritesDirectModelRefs`: verifies renaming `"old"` → `"new"` updates `Default`, `Fast`, `Reviewer`, `EmbeddingModel`, `CustomAgents[*].Model`, and `Models.Overrides` keys.
      - `TestValidateSessionRoutingDirectModelAndThinking`: verifies valid `provider/model` + thinking passes without any preset/override entry, unknown provider fails, malformed ref fails, whitespace thinking fails.
      - `TestHoistProjectModelOverrides`: verifies `[models.overrides]` in a trusted project config hoists to user config and reports conflicts cleanly.
- **Verify:** `scripts/test.sh quick ./internal/app/config/...` — all tests pass.
- **Commit:** `dm-1: task 2 — add direct model config schema, migration, save, hoist, and rename`

---

## Task 3: Wire `Config.RoutingConfig()`, `WithSessionModelRouting`, `SetSessionEffort`, and runtime `Thinking` precedence in `internal/app`

- **Goal:** Connect `Config.RoutingConfig()` and `internal/app` runtime construction to flat slots, sparse overrides, and session-level `{model, thinking}` routing, and unify router `VisionFacts` wiring.
- **Files:**
  - `internal/app/config/routing.go`
  - `internal/app/config/session_routing_test.go`
  - `internal/app/app.go`
  - `internal/app/runtime.go`
  - `internal/app/effort_test.go`
  - `internal/app/runtime_test.go`
- **Steps:**
  1. In `internal/app/config/routing.go`:
     - Populate `rc.DefaultModel = c.Models.Default`, `rc.FastModel = c.Models.Fast`, `rc.ReviewerModel = c.Models.Reviewer`, `rc.EmbeddingModel = c.Indexing.EmbeddingModel`, and `rc.Overrides = c.Models.Overrides`.
     - When `c.SessionRouting.Model != ""`: set `rc.DefaultModel = c.SessionRouting.Model` (and skip legacy `SessionRouting.Profile` / `synthesizeSingleModelProfile` synthesis for this session).
     - Set `rc.SessionThinking = c.SessionRouting.Thinking`.
  2. In `internal/app/app.go`:
     - Add `WithSessionModelRouting(model, thinking string) Option` setting `o.sessionRouting = config.SessionRouting{Model: model, Thinking: thinking}`.
     - Ensure `newRoutedProviderResolver` accepts optional `routing.VisionFacts` (or wires `Vision` onto `resolver.router` in `buildAgentRunnerWithLock` and preserves it across `withSessionID` and `withRoleOverrides`) so the main runner and subagent factory share identical vision resolution.
     - In `reloadAgentRuntime` (`app.go:2917-2919`), verify `SessionRouting` preservation carries both `Model` and `Thinking` across config reloads.
  3. In `internal/app/runtime.go`:
     - In `StartRuntime` (`runtime.go:1756-1761`), validate `runOpts.sessionRouting` via `cfg.ValidateSessionRouting` AND when `runOpts.sessionRouting.Thinking != ""` and the target model's `ThinkingOptionsFor` returns non-nil options, verify `provider.ValidEffortLevel(opts, runOpts.sessionRouting.Thinking)` (wrapping `ErrInvalidSessionRouting` on failure).
     - In `SetSessionEffort` (`runtime.go:1108-1146`), look up `modelKey := active.Provider + "/" + active.Model`: read `override, hasOv := cfg.Models.Overrides[modelKey]` (falling back to `cfg.Models.Presets[active.Preset]` if `!hasOv`) for `ThinkingOptions` and fallback `effective` thinking (respecting `cfg.SessionRouting.Thinking` before `override.Thinking` when clearing an interactive effort override!).
  4. Update `internal/app/config/session_routing_test.go`, `internal/app/effort_test.go`, and `internal/app/runtime_test.go` with tests:
     - `TestSessionRoutingDirectModelAndThinking`: verifies `SessionRouting{Model, Thinking}` routes `RoleImplementer` to the session model with session thinking, keeps `FastModel` for `RoleTitle`, and survives `reloadAgentRuntime`.
     - `TestSetSessionEffortReadsModelOverrideAndSessionThinking`: verifies clearing interactive effort restores `SessionRouting.Thinking` (if set), else `ModelOverride.Thinking`, else `""`, without requiring any entry in `Models.Presets`.
     - `TestStartRuntimeRejectsInvalidSessionModelOrThinking`: verifies unknown provider or invalid effort level fails with `ErrInvalidSessionRouting`.
- **Verify:** `scripts/test.sh quick ./internal/app/... ./internal/llm/routing/... ./internal/agent/...` — all tests pass.
- **Commit:** `dm-1: task 3 — wire flat slots and session {model, thinking} routing in runtime`

---

## Final Verification

Run the affected suites and static checks before completing M1:

```bash
go vet ./internal/llm/... ./internal/app/... ./internal/agent/...
scripts/test.sh quick ./internal/llm/... ./internal/app/config/... ./internal/app/... ./internal/agent/... ./internal/acp/... ./web/bridge/...
```

Expected outcome: zero compile errors, zero vet warnings, all existing and new Go tests pass.