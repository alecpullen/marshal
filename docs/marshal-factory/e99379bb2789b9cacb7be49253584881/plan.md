# M6 — Remove legacy preset/profile shims, update docs & full verification

- **Goal:** Delete all transitional preset/profile fields, methods, and wire types kept during M1–M5 across `internal/llm/routing`, `internal/app/config`, `internal/llm/pricing`, `internal/acp*`, `web/bridge/contract`, `web/bridge`, and `app/lib/src/client/contract.g.dart`—preserving **only** read-only load-time TOML migration (`file_types.go`/`migrate.go`) and historical Factory journal / `fleet.json` read compatibility—update `AGENTS.md` and `docs/ARCHITECTURE.md`, and run full verification.
- **Non-goals:**
  - Do **not** break load-time migration of existing `~/.config/marshal/config.toml` files that still contain `[profile]`, `[agent_profiles]`, `[models.presets]`, `[indexing] embedding_preset`, or `[custom_agents.*] preset`.
  - Do **not** break reading historical Factory journal entries or `fleet.json` watch rules written before this programme.
- **Assumptions:** M3, M4, and M5 are all merged. Both Go (`CGO_ENABLED=1`) and Flutter 3.50 are available.
- **Base commit:** `6f933be06` (runs after M3, M4, M5)
- **Spec:** [`../spec.md`](../spec.md) §7

## Contracts

Final clean runtime & wire shapes after removing transitional fields:

```go
// internal/llm/routing/types.go
// Deleted: ModelPreset (or renamed/replaced cleanly by resolved ModelSpec), RoleBinding,
//          AgentProfile, PresetRoleBinding, PresetRoleBindings, PresetRoleBindingsSorted,
//          SingleModelProfile (delete internal/llm/routing/profile.go + profile_test.go).
// Retained: AgentRole, AllRoles, FastRoles, ReviewerRoles, Slot*, ParseModelRef,
//           ModelOverride, ModelSpec, CustomAgent (with Model, no Preset), Route,
//           VisionFacts, Config (DefaultModel, FastModel, ReviewerModel, EmbeddingModel,
//           SessionThinking, Overrides, CustomAgents, ContextBudgets, ProviderBaseURLs,
//           RemoteAllowed).

// internal/llm/pricing/pricing.go
func Lookup(provider, model string, override *ModelPricing, logger *slog.Logger) ModelPricing
// Breaks the pricing -> routing import cycle; ModelOverride.Pricing and
// ModelSpec.Pricing become typed *pricing.ModelPricing (dropping `any` coercion).

// internal/app/config/types.go
// Deleted from Config: Profile ProfileConfig, AgentProfiles map[string]routing.AgentProfile.
// Deleted from ModelsConfig: Presets.
// Deleted from IndexingConfig: EmbeddingPreset.
// Deleted from SessionRouting: Profile, Overrides.
// Deleted from save.go / wirejson.go: SaveUserConfigPresets, UnmarshalPresetsJSON.

// internal/acpwire / internal/acpclient / internal/acp
// Deleted methods: config/set_presets, config/save_presets, config/prepare_presets,
//                  config/save_provenance.
// Deleted from acpwire.Route & session.RouteInfo: Profile, Preset.
// Deleted from acp.RoutingParams: Profile, Overrides.

// web/bridge/contract/models.go
// Deleted: Preset, PresetsUpdate, Binding.
// Deleted from ModelsConfig: Presets, Profiles, DefaultProfile, ActivePreset, Roles.
// Deleted from RoutingUpdate: Profiles, DefaultProfile, ActivePreset.
// Deleted from web/bridge/models.go: PUT /api/models/presets.
// Deleted from app/lib/src/client/bridge_client.dart: setPresets.
```

---

## Task 1: Remove transitional preset/profile fields from `internal/llm/routing`, `internal/llm/pricing`, `internal/app/config`, and `internal/app`

- **Goal:** Collapse `routing`, `pricing`, `config`, and `app` to the final direct-model runtime types while preserving load-time TOML migration in `file_types.go` / `merge.go` / `migrate.go`.
- **Files:**
  - `internal/llm/routing/types.go`
  - `internal/llm/routing/router.go`
  - `internal/llm/routing/profile.go` (delete)
  - `internal/llm/routing/profile_test.go` (delete)
  - `internal/llm/routing/router_test.go`
  - `internal/llm/routing/router_overrides_test.go`
  - `internal/llm/routing/temperature_test.go`
  - `internal/llm/routing/vision_test.go`
  - `internal/llm/pricing/pricing.go`
  - `internal/llm/pricing/pricing_test.go`
  - `internal/app/config/types.go`
  - `internal/app/config/defaults.go`
  - `internal/app/config/routing.go`
  - `internal/app/config/save.go`
  - `internal/app/config/hoist.go`
  - `internal/app/config/merge.go`
  - `internal/app/config/migrate.go`
  - `internal/app/config/layers.go`
  - `internal/app/config/project_layer.go`
  - `internal/app/config/diagnostics.go`
  - `internal/app/config/rename.go`
  - `internal/app/config/wirejson.go`
  - `internal/app/session/session.go`
  - `internal/app/app.go`
  - `internal/app/runtime.go`
  - `internal/app/embedding_warning.go`
  - `internal/agent/route.go`
  - `internal/agent/runner.go`
  - `internal/app/config/*_test.go` (update fixtures still asserting legacy runtime structs)
- **Steps:**
  1. In `internal/llm/pricing/pricing.go`: change `Lookup` signature to `Lookup(provider, model string, override *ModelPricing, logger *slog.Logger) ModelPricing`, removing the `"marshal/internal/llm/routing"` import. Update callers in `internal/app/`, `internal/agent/`, and `internal/llm/pricing/pricing_test.go`.
  2. In `internal/llm/routing/`:
     - Delete `profile.go` and `profile_test.go`.
     - Delete `RoleBinding`, `AgentProfile`, `PresetRoleBinding`, `PresetRoleBindings`, `PresetRoleBindingsSorted`, `ErrProfileNotFound`, `ErrPresetNotFound`, `resolveProfileRole`, `resolvePresetBinding`, `resolveAgentBinding`, and `WithRoleOverride` (if unused; keep `WithRoleOverride` only if `swarm`/`pipeline` per-run overrides still pass `map[AgentRole]string`, renamed to `WithRoleModelOverrides` on `StaticRouter`).
     - Rename/replace `ModelPreset` with resolved `ModelSpec` (`Provider`, `Model`, `LocalOnly`, `ContextWindow`, `MaxOutputTokens`, `ToolCalling`, `Vision`, `Thinking`, `ThinkingOptions`, `ReasoningHistory`, `Temperature`, `VerificationGate`, `Pricing *pricing.ModelPricing`), and remove `Profile` from `Route` and `Preset` from `CustomAgent`.
     - Update `router_test.go`, `router_overrides_test.go`, `temperature_test.go`, and `vision_test.go`.
  3. In `internal/app/config/`:
     - Delete `ProfileConfig`, `Config.Profile`, `Config.AgentProfiles`, `ModelsConfig.Presets`, `IndexingConfig.EmbeddingPreset`, `SessionRouting.Profile`, `SessionRouting.Overrides`, `implicitDefaultProfile`, `synthesizeSingleModelProfile`, `SaveUserConfigPresets`, `UnmarshalPresetsJSON`, and `diagnostics.go` check #16 (stale `LocalOnly` on presets).
     - Keep legacy TOML decoding fields (`fileProfile`, `fileModels.Presets`, `fileIndexing.EmbeddingPreset`, `fileCustomAgent.Preset`, `configFile.AgentProfilesRaw`) strictly inside `file_types.go`, `merge.go`, `hoist.go`, and `migrate.go` so old `~/.config/marshal/config.toml` files still load and auto-migrate cleanly into `Config.Models` / `Config.Indexing.EmbeddingModel` / `Config.CustomAgents`.
     - Update affected tests in `internal/app/config/*_test.go` (retaining explicit migration tests in `migrate_test.go` and `direct_models_test.go`).
  4. In `internal/app/session/session.go`, `internal/app/app.go`, `runtime.go`, `embedding_warning.go`, `internal/agent/route.go`, `runner.go`:
     - Remove `Profile` and `Preset` fields from `session.RouteInfo`.
     - Delete legacy `app.WithSessionRouting(profile, overrides)` and keep `app.WithSessionModelRouting(model, thinking string) Option` as the sole session-routing option.
     - Remove remaining `Models.Presets` fallback branches in `SetSessionEffort` and `resolveRoute`.
- **Verify:** `scripts/test.sh quick ./internal/llm/... ./internal/app/config/... ./internal/app/... ./internal/agent/...` — all tests pass.
- **Commit:** `dm-6: task 1 — remove transitional preset and profile fields from routing, pricing, config, and app`

---

## Task 2: Remove deprecated ACP methods and bridge contract fields, and regenerate `contract.g.dart`

- **Goal:** Remove `config/set_presets`, `config/save_presets`, `config/prepare_presets`, `config/save_provenance`, `PUT /api/models/presets`, and all deprecated preset/profile wire fields from ACP, `web/bridge/contract`, `web/bridge`, and `app/lib/src/client/`.
- **Files:**
  - `internal/acpwire/config.go` (delete if empty after removing `PresetSetup`)
  - `internal/acpwire/settings.go`
  - `internal/acpwire/status.go`
  - `internal/acpclient/acpclient.go`
  - `internal/acpclient/methods.go`
  - `internal/acpclient/rpc/settings.go`
  - `internal/acpclient/imports_test.go`
  - `internal/acpclient/rpc/imports_test.go`
  - `internal/acp/config.go`
  - `internal/acp/session.go`
  - `internal/acp/host.go`
  - `internal/acp/settings.go`
  - `internal/acp/memory.go`
  - `internal/acp/service/config.go`
  - `internal/acp/service/service.go`
  - `internal/acp/service/intelligence.go`
  - `internal/acp/*_test.go`
  - `web/bridge/contract/models.go`
  - `web/bridge/contract/watches.go`
  - `web/bridge/contract/session.go`
  - `web/bridge/contract/fixture_test.go`
  - `web/bridge/contract/dartgen/dartgen.go` (prune dead `map[string]map[string]Binding` codegen helper if now unused)
  - `web/bridge/models.go`
  - `web/bridge/models_test.go`
  - `app/lib/src/client/contract.g.dart` (regenerated)
  - `app/lib/src/client/bridge_client.dart`
  - `app/test/client/contract_fixture_test.dart`
- **Steps:**
  1. In `internal/acpwire/`, `internal/acpclient/`, `internal/acpclient/rpc/`, `internal/acp/`, and `internal/acp/service/`:
     - Delete `MethodSavePresets`, `MethodPreparePresets`, `MethodSaveProvenance`, `SavePresetsParams`, `PreparePresetsParams`, `PreparedPresets`, `ProvenanceParams`, `PresetSetup`.
     - Delete `SaveUserPresets`, `PreparePresets`, `SaveProvenance` from `acpclient.Host`, `acpclient.Methods`, `rpc.Host`, `SettingsManager`, `acp.Server` registration, and `service.Host`.
     - Delete `Profile` and `Preset` from `acpwire.Route`, `acp.RoutingParams`, and `acp.RosterRole` (in `memory.go`).
     - Delete `config/set_presets`, `presetWire`, `bindingWire`, and legacy fields (`Presets`, `Profiles`, `DefaultProfile`, `ActivePreset`, `Roles`) from `ConfigGetResult` and `ConfigManager.SetRouting`.
     - Update `internal/acp/service/intelligence.go` to read `cfg.Indexing.EmbeddingModel`.
  2. In `web/bridge/contract/`:
     - Delete `Preset`, `PresetsUpdate`, `Binding` from `models.go`, and remove legacy fields from `ModelsConfig`, `RoutingUpdate`, `RerouteRule` (`Role`, `Preset`), and `RosterRole` (`Profile`, `PresetName`).
     - Update `web/bridge/contract/fixture_test.go`.
  3. In `web/bridge/models.go`: remove `sectionPresets` and `PUT /api/models/presets`.
  4. Regenerate Dart contract: run `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
  5. In `app/lib/src/client/bridge_client.dart`: remove `setPresets`. Update `app/test/client/contract_fixture_test.dart` and affected ACP/bridge tests.
- **Verify:**
  - `scripts/test.sh quick ./internal/acp... ./web/bridge/...`
  - `cd app && flutter test`
- **Commit:** `dm-6: task 2 — remove deprecated preset/profile ACP methods and contract types`

---

## Task 3: Update `AGENTS.md` and `docs/ARCHITECTURE.md` and run full verification

- **Goal:** Bring repository instructions and architecture documentation into agreement with direct models (`[models]`, `[models.overrides]`, `{model, thinking}` routing), and verify the full Go, Flutter, and Studio web build.
- **Files:**
  - `AGENTS.md`
  - `docs/ARCHITECTURE.md`
- **Steps:**
  1. In `AGENTS.md`:
     - Replace references to `[models.presets]` being user-global with `[providers]` and `[models]` (slots and `[models.overrides]`) being user-global only.
     - Remove `presetflow` from the `internal/app/tui/` directory map and update `internal/llm/routing/` description from "model presets, role profiles" to "direct model slots, sparse overrides, role defaults".
  2. In `docs/ARCHITECTURE.md`: update the routing/config narrative to describe direct `"<provider>/<model>"` routing, flat slots (`default`, `fast`, `reviewer`, `embedding`), sparse overrides, and `{model, thinking}` session/Factory routing.
- **Verify:** Run the full verification block below.
- **Commit:** `dm-6: task 3 — update AGENTS.md and ARCHITECTURE.md for direct models`

---

## Final Verification

```bash
CGO_ENABLED=1 go build ./cmd/marshal
go build ./cmd/webbridge
go vet ./...
scripts/test.sh full
cd app && flutter test
cd app && flutter build web --base-href / --no-web-resources-cdn --output ../share/marshal/studio
```

Expected outcome:
- Both Go binaries (`marshal`, `webbridge`) and the Flutter web Studio bundle build cleanly with no CDN URLs.
- `go vet ./...` reports zero issues.
- `scripts/test.sh full` passes completely (`TestWebIsStdlibOnly`, `TestTUIStaysOnTheClientSeam`, `TestDartContractIsCurrent`, `TestMethodTableCoversTheInterfaces`, `TestACPClientMethodTableMatchesTheServer`, `TestPromptPrefixStableAcrossSteps` all green).
- `cd app && flutter test` passes completely (`design_rules_test`, `boundary_test`, `tooltips_test`, `states_test`, `overflow_test`, `contrast_test`, `fonts_test`).
- `rg "presetflow|presetsetup|AgentProfiles|ActivePreset|SaveUserPresets|PreparePresets" internal/ web/ app/lib/` returns only load-time config migration code in `internal/app/config/{file_types,merge,migrate,hoist}.go` and tests for it.