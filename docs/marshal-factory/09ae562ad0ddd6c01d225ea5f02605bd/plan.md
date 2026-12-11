# M4 — TUI direct models, commands & roster cleanup

- **Goal:** Move every TUI surface (`/models`, `/connect`, `/options`, `/agents`, `/settings`, `Alt+M`, preflight castlist, status bar), slash command (`/route`, `/config`, `/context`, `/trust`), and agent roster prompt (`RenderAgentRosterWithDiscovered`) onto direct `"<provider>/<model>"` strings, flat slots (`default`, `fast`, `reviewer`, `embedding`), and sparse `ModelOverride` entries—and delete `/profiles`, `internal/app/tui/presetflow/`, and `internal/app/presetsetup/`.
- **Non-goals:**
  - Do **not** edit `web/bridge/` or `app/` (M3 and M5 own them; M4 is parallel-safe with both).
  - Do **not** delete legacy fields from `config.Config`, `routing.Config`, or `acpclient.Host` yet—stop calling `SaveUserPresets`, `PreparePresets`, and `SaveProvenance` here so M6 can delete them cleanly.
  - Do **not** violate `TestTUIStaysOnTheClientSeam` (`internal/app/tui/boundary_test.go`).
- **Assumptions:** M2 is merged (`Host.SaveUserModelOverrides` and `Host.SaveUserModels` exist).
- **Base commit:** `6f933be06` (runs after M2; parallel-safe with M3 and M5)
- **Spec:** [`../spec.md`](../spec.md) §5

## Contracts

Consumes M1/M2 contracts (`routing.ParseModelRef`, `routing.ModelOverride`, `config.ModelsConfig.{Default,Fast,Reviewer,Overrides}`, `config.IndexingConfig.EmbeddingModel`, `Host.SaveUserModelOverrides`, `Host.SaveUserModels`).

Updated TUI panel contracts:

```go
// internal/app/tui/modeloptions/panel.go
type ChangedMsg struct {
	ModelKey string // canonical "<provider>/<model>"
	FieldID  string
	OldValue string
	NewValue string
	Config   config.Config
}

func New(cfg config.Config, modelKey string, reasoningCapable bool, thinkingOpts *schema.ThinkingOptions) *Panel
func (p *Panel) ModelKey() string
func (p *Panel) SetThinkingOptions(opts *schema.ThinkingOptions)

// internal/app/tui/connect/connect.go
type DoneMsg struct {
	Provider      string
	Model         string
	ProviderCfg   config.ProviderConfig
	EnabledRemote bool
}
```

---

## Task 1: Cut `/models`, `/connect`, `/options`, `Alt+M`, preflight castlist, and status bar over to direct `provider/model`

- **Goal:** Eliminate preset materialization and bulk preset preparation from `/connect`, `/models`, `/options`, `Alt+M`, preflight castlist, status bar, and effort options; operate directly on `provider/model`, `Models.Default`, and sparse `Models.Overrides`.
- **Files:**
  - `internal/app/tui/modeloptions/panel.go`
  - `internal/app/tui/modeloptions/panel_test.go`
  - `internal/app/tui/model_options.go`
  - `internal/app/tui/model_options_test.go`
  - `internal/app/tui/connect/connect.go`
  - `internal/app/tui/connect/connect_test.go`
  - `internal/app/tui/model.go`
  - `internal/app/tui/model_test.go`
  - `internal/app/tui/commands_dispatch.go`
  - `internal/app/tui/status.go`
  - `internal/app/tui/effort.go`
  - `internal/app/tui/castlist/castlist.go`
  - `internal/app/tui/smoke_pickers_test.go`
  - `internal/app/tui/effort_test.go`
- **Steps:**
  1. In `internal/app/tui/modeloptions/panel.go`:
     - Replace `PresetName` with `ModelKey` (`provider/model`) on `ChangedMsg`, `Panel`, `New`, and `ModelKey()`.
     - Edit `p.cfg.Models.Overrides[p.modelKey]` (a `routing.ModelOverride`); removing `local_only` from `descriptors()` since `LocalOnly` is derived from `Provider.BaseURL`, keeping `context_window`, `max_output_tokens`, `tool_calling`, `vision`, `thinking`, `temperature`, `verification_gate`.
     - If editing returns an override to `ov.IsZero()`, delete `p.modelKey` from `p.cfg.Models.Overrides`.
     - Update `cloneConfig` (`L318-329`) to clone `cfg.Models.Overrides`.
     - Update `internal/app/tui/modeloptions/panel_test.go` for `ModelKey` and zero-override pruning.
  2. In `internal/app/tui/model_options.go`:
     - Update `pendingModelOptionsState`, `resolveReasoningSupport`, `openModelOptions`, `openModelOptionsForProvider`, `handleModelOptionsChanged`, `saveModelOverridesAndReload` (replaces `savePresetsAndReload`), `flushPendingModelOptions`, `modelThinkingOptions`, and `probeThinkingOptions` to use `modelKey = route.Provider + "/" + route.Model` and `cfg.Models.Overrides` (never requiring a pre-existing entry to open `/options`).
     - Persist via `m.host.SaveUserModelOverrides(m.ctx, msg.Config.Models.Overrides, cfg.Models.Overrides)` instead of `SaveUserPresets`.
     - In `openModelOptionsForProvider(providerName)`, build picker items from `m.discovered[providerName]` unioned with any keys in `cfg.Models.Overrides` and active slots (`Default`, `Fast`, `Reviewer`, `EmbeddingModel`) for `providerName`.
  3. In `internal/app/tui/connect/connect.go`:
     - Remove `stepConsent`, `stepPreparing`, `prepareCmd()`, `PreparedMsg`, `"marshal/internal/llm/routing"` import, `Presets` / `Setup` / `EnrichmentConsent` fields on `DoneMsg`, and the preset-count summary lines (`L701-705`).
     - Picking a model in `/models` completes directly; `/connect` moves straight to `enterSummary()`.
     - Update `internal/app/tui/connect/connect_test.go` to remove `PreparePresets` / `stepPreparing` expectations and assert clean `DoneMsg{Provider, Model, ProviderCfg, EnabledRemote}`.
  4. In `internal/app/tui/model.go`, `commands_dispatch.go`, `status.go`, `effort.go`, and `castlist/castlist.go`:
     - Remove `presetflow` import (`L51`), `singleModelProfileName` (`L143`), `case presetflow.CapabilityProbedMsg:` (`L2348-2352`), and `case "profiles":` in `commands_dispatch.go` (`L586-590`).
     - Replace `switchModelPreset` with `switchModel(pair string)`: validate `routing.ParseModelRef(pair)` + `cfg.Providers[provider]`, set `newCfg.Models.Default = pair`, persist via `m.host.SaveUserModels(...)`, and reload.
     - Simplify `applyConnectDone` (`L7526-7666`): remove `presetflow.Materialize`, `SaveUserPresets`, and `SaveProvenance`; save provider via `SaveUserProviders` and set `newCfg.Models.Default = msg.Provider + "/" + msg.Model` via `SaveUserModels`.
     - Update `cycleModel`, `resolveModelArg`, `sortedModelRefs` (replaces `sortedPresetNames`), and `modelPickerItems` to build candidates from `m.discovered` unioned with `cfg.Models.{Default,Fast,Reviewer,Overrides}`.
     - Update `routeTextOnly` (`L4428-4431`), `openRunPreflight` (`L4130-4272`), `probe.ResultMsg`/`handleModelsProbeResult`, `status.go:342` (`active.Provider != turn.Provider || active.Model != turn.Model`), and `effort.go:15` (`route.Provider + "/" + route.Model`).
     - Update `model_test.go`, `model_options_test.go`, `smoke_pickers_test.go`, and `effort_test.go`.
- **Verify:** `scripts/test.sh quick ./internal/app/tui/...` — all tests including `TestTUIStaysOnTheClientSeam` pass.
- **Commit:** `dm-4: task 1 — cut TUI /models, /connect, /options, and status over to direct provider/model`

---

## Task 2: Simplify `/agents` roster and `/settings` (replace `Profiles` with `Models`)

- **Goal:** Remove the `Profile` picker and 14-role table from `/agents`, replace `frames_profiles.go` with `frames_models.go` (flat `Default`, `Fast`, `Reviewer` slots), remove the confirm-limits capability-probe modal from `BrowserPanel`, and move `CustomAgents` and `Indexing` to direct `provider/model`.
- **Files:**
  - `internal/app/tui/agents/panel.go`
  - `internal/app/tui/agents/panel_test.go`
  - `internal/app/tui/settings/frames_profiles.go` (delete)
  - `internal/app/tui/settings/frames_profiles_test.go` (delete)
  - `internal/app/tui/settings/frames_models.go` (new)
  - `internal/app/tui/settings/frames_models_test.go` (new)
  - `internal/app/tui/settings/frames_agent.go`
  - `internal/app/tui/settings/frames_agent_test.go`
  - `internal/app/tui/settings/frames_basic.go`
  - `internal/app/tui/settings/frames_basic_test.go`
  - `internal/app/tui/settings/frames_custom_agents.go`
  - `internal/app/tui/settings/frames_collections.go`
  - `internal/app/tui/settings/sections.go`
  - `internal/app/tui/settings/state.go`
  - `internal/app/tui/settings/state_test.go`
  - `internal/app/tui/settings/browser.go`
  - `internal/app/tui/settings/browser_test.go`
  - `internal/app/tui/settings/reset.go`
  - `internal/app/tui/settings/registry_test.go`
- **Steps:**
  1. In `internal/app/tui/settings/`:
     - Delete `frames_profiles.go` and `frames_profiles_test.go`.
     - Create `frames_models.go` exporting `modelsFrame(s *state) *frame` plus shared picker helpers (`unsetModelValue`, `probeAllProviders`, `modelPickerItems(s *state, includeUnset bool) []picker.Item`, `limitDetail`). `modelsFrame` exposes 3 pickers (`models.default`, `models.fast`, `models.reviewer`) with `PickAllowCustom: true`, validating `routing.ParseModelRef` + configured provider.
     - In `sections.go` (`L15`), replace `{ID: "profiles", Title: "Profiles", Root: profilesFrame}` with `{ID: "models", Title: "Models", Root: modelsFrame}`.
     - In `frames_agent.go`, delete `getActivePreset`, `activePresetNameFor`, `agent.default_profile`, and `agent.preset`.
     - In `frames_basic.go`: update `indexingFrame` (`L192-241`) to edit `cfg.Indexing.EmbeddingModel` (`indexing.embedding_model`) via `modelPickerItems(s, true)` with `PickAllowCustom: true`; update `privacy.models_dev_enrichment` copy.
     - In `frames_custom_agents.go`: replace `custom_agents.<name>.preset` with `custom_agents.<name>.model` editing `ca.Model` via `modelPickerItems(s, true)` with `PickAllowCustom: true`.
     - In `frames_collections.go`: update `providers.<k>.name` and `providers.<k>.options` descriptions.
     - In `state.go`: delete `pendingMaterialization`, `requestMaterialization`, `takePendingMaterialization`, `SetStateProfileDefault`; update `cloneConfig` to clone `cfg.Models.Overrides`.
     - In `browser.go`: remove `presetflow` import, delete `confirm`, `confirmTarget`, `detectingCaps`, `capProbeID`, `cancelCapProbe`, `canProbeMsg`, `startConfirm`, `handleCanProbeAnswered`, `handleCapabilityProbed`, `handleConfirmKey`, `cancelCapabilityProbe`, `finishCapabilityProbe`, and confirm rendering (`L1013-1025`). In `flushChanges` (`L811-862`), persist user-global `Models` / `Models.Overrides` via `host.SaveUserModels` / `host.SaveUserModelOverrides` instead of `SaveUserPresets`.
     - In `reset.go`: delete `case "presets"` and `case "profiles"`; remove `cfg.Profile = def.Profile` from `case "agent"`; add `case "models": cfg.Models = def.Models`.
     - Add `frames_models_test.go` (`TestModelsFrameSetsAndClearsSlots`, `TestModelsFrameRejectsUnknownProvider`) and update `browser_test.go`, `frames_agent_test.go`, `frames_basic_test.go`, `state_test.go`, `registry_test.go`.
  2. In `internal/app/tui/agents/panel.go`:
     - Delete `roster.profile` header field (`L134-160`) and the 3-section 14-role cast table.
     - Render `Model Slots` (`Default`, `Fast`, `Reviewer` — each picking a `provider/model` from `discovered` + overrides with allow-custom, writing `cfg.Models.{Default,Fast,Reviewer}`), followed by `Custom Agents` (using `ca.Model` instead of `ca.Preset` at `L204, 209, 342-359`) and `Swarm / SDD Budgets`.
     - Update legend (`L763-766`) and `resolveGlyph` (`L830-838`) wording to slot/model terminology.
     - Update `internal/app/tui/agents/panel_test.go`.
- **Verify:** `scripts/test.sh quick ./internal/app/tui/agents/... ./internal/app/tui/settings/...` — all tests pass.
- **Commit:** `dm-4: task 2 — replace TUI Profiles and 14-role roster with flat Models slots`

---

## Task 3: Update `/route`, `/config`, `/models`, `RenderAgentRoster`, and delete `presetflow/` and `presetsetup/`

- **Goal:** Clean up slash commands and agent roster prompt rendering for direct models, and delete the now-unused `internal/app/tui/presetflow/` and `internal/app/presetsetup/` packages (keeping ACP `PreparePresets` / `SaveProvenance` as inert stubs until M6 removes them from the wire table, or removing `presetsetup` call from `Host.PreparePresets` right here).
- **Files:**
  - `internal/commands/commands.go`
  - `internal/commands/commands_test.go`
  - `internal/agent/prompts.go`
  - `internal/agent/prompts_test.go`
  - `internal/app/tui/presetflow/` (delete all 10 files)
  - `internal/app/presetsetup/` (delete all 5 files)
  - `internal/acp/service/config.go` (remove `presetsetup` import; return empty stub from `PreparePresets`/`SaveProvenance` until M6 removes the methods)
  - `internal/acp/conformance_settings_test.go` (update/remove `presetsetup` import)
- **Steps:**
  1. In `internal/commands/commands.go` and `commands_test.go`:
     - Delete `/profiles` command registration (`L416-420`).
     - Update `/models` (`L403-408`) description and args to `"[provider/model]"`.
     - Update `/route` (`L223-240`) to print `Role`, `Provider`, `Model`, `Thinking` (when set), and local-only badge—dropping `Profile:` and `Preset:` lines.
     - Update `/config` (`L422-436`) to print active/default model (`provider/model`) instead of `Profile:`.
     - Update `/context` (`L261`) and `/trust` (`L598`) wording to replace `"model preset"` with `"/options"` / `"model settings"`.
  2. In `internal/agent/prompts.go` and `prompts_test.go`:
     - Delete `presetRoleNote` (`L156-200`) and remove the call to `routing.PresetRoleBindingsSorted(rc)` (`L323`).
     - Replace with `modelSlotNote(ref string, cfg config.Config) string` tagging a model with `default`, `fast`, and/or `reviewer`.
     - Update `pricingNote` and `modelFactNote` (replaces `presetFactNote`) to take `(provider, model string, ov routing.ModelOverride, local bool)` instead of `routing.ModelPreset`.
     - Update `RenderAgentRosterWithDiscovered` (`L285-426`) to list `CustomAgents` (reading `agent.Model`), configured models (union of `Models.{Default,Fast,Reviewer}` and `Models.Overrides` keys, excluding `Indexing.EmbeddingModel`), and deduplicated `discovered` models.
  3. Delete every file in `internal/app/tui/presetflow/` (10 files) and `internal/app/presetsetup/` (5 files).
  4. In `internal/acp/service/config.go` (`L15, L203-270`), remove the `"marshal/internal/app/presetsetup"` import (leaving `PreparePresets` and `SaveProvenance` returning empty/nil until M6 deletes those wire methods), and remove the `presetsetup` import from `internal/acp/conformance_settings_test.go`.
- **Verify:**
  - `scripts/test.sh quick ./internal/commands/... ./internal/agent/... ./internal/app/tui/... ./internal/acp/...`
  - `rg "presetflow|presetsetup" internal/` returns zero code matches.
- **Commit:** `dm-4: task 3 — clean up slash commands, agent roster prompt, and delete presetflow and presetsetup`

---

## Final Verification

```bash
go vet ./internal/app/... ./internal/commands/... ./internal/agent/... ./internal/acp/...
scripts/test.sh quick ./internal/app/tui/... ./internal/commands/... ./internal/agent/... ./internal/acp/...
```

Expected outcome: `TestTUIStaysOnTheClientSeam` passes, `presetflow` and `presetsetup` are completely removed, and all TUI/command/agent/ACP tests pass.