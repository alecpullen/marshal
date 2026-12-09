# Direct Models — Design Specification

**Status** — Approved design, 10 December 2026. Authored against `6f933be06`.

## 1. Problem & Goal

Marshal currently routes every model call through three stacked layers:

```
provider  ──►  [models.presets."<provider>/<model>"]  ──►  [agent_profiles.<name>]  ──►  14 AgentRoles
```

Presets are already forced to use canonical `<provider>/<model>` keys and `StaticRouter` already synthesizes defaults on the fly when a provider exists, yet the codebase still enforces preset materialization (`presetflow`, `presetsetup` + field provenance, `ValidateSessionRouting`, `factoryValidateRoutes`) and duplicates an "implicit default profile" shim (`active_preset` + `synthesizeSingleModelProfile`) across Go config, the web bridge, and Flutter Studio.

**Goal:** Eliminate model presets and named `agent_profiles`. Refer to models directly as canonical `"<provider>/<model>"` strings everywhere (config, CLI/TUI, ACP, bridge, Studio, Factory, watches, custom agents). Replace the 14-role routing matrix with three flat chat slots (`default`, `fast`, `reviewer`) plus `[indexing] embedding_model`, sparse optional per-model overrides (`[models.overrides."<provider>/<model>"]`), and `{model, thinking}` session/Factory routing so each Factory pass (implementer, reviewer) picks its exact model and thinking effort directly.

### Non-goals
- Do **not** remove `routing.AgentRole` from internal orchestration (`swarm`, `pipeline`, `agent`, `RoleDefaultTemperature`, `[agents.<role>.context]`): roles remain an internal behavioral concept, while model selection collapses onto the flat slots.
- Do **not** remove custom agents (`[custom_agents.<name>]`): they remain standalone prompt/tool/mode/budget specs that optionally set `model = "<provider>/<model>"` and `thinking`.
- Do **not** add new Flutter kit widgets (`app/lib/src/ui/kit/`): every Studio surface uses existing kit primitives (`Sheet`, `Field`, `Rows`, `RowItem`, `Menu`, `Btn`, `Box`, `Label`, `StateMessage`) so Linux-pinned gallery goldens require no regeneration.
- Do **not** break existing user `~/.config/marshal/config.toml` files, persisted `fleet.json` watch rules, or historical Factory journal records: load-time migration and legacy read compatibility handle them cleanly.

---

## 2. Canonical Model Reference & Locality

- Every model reference is a canonical `"<provider>/<model>"` string split on the **first** `/` only (model IDs such as `moonshotai/kimi-k2-instruct` or `qwen3:8b` legitimately contain `/` or `:`).
- `routing.ParseModelRef(ref string) (provider, model string, ok bool)` is the single parser: `ok` is true iff `strings.Cut(ref, "/")` yields non-empty `provider` and non-empty `model` (and `provider` contains no whitespace).
- **`LocalOnly` is always derived from the provider's `BaseURL`** via `routing.IsLocalProvider(baseURL)` (`""`, `localhost`, `127.0.0.1`, `0.0.0.0`, `::1`, `::1%*`). It is never persisted on a per-model override. All five runtime consumers of `LocalOnly` (remote privacy gate, `DefaultModelLimits(local)`, `RolloverConfig.EffectiveEnabled`, `LocalDefaultMaxToolIterations`, and UI local badges) read the derived value on `Route.Spec.LocalOnly`.

---

## 3. Configuration Schema (`~/.config/marshal/config.toml`)

### 3.1 Target TOML shape

```toml
[models]
default = "ollama-cloud/deepseek-v4.1-flash"
fast = "ollama/qwen3:8b"            # optional; falls back to default
reviewer = "anthropic/claude-opus"  # optional; falls back to default

# Optional sparse per-model overrides (user-global only).
# Absent entry = provider probe + modelcatalog + locality defaults.
[models.overrides."ollama-cloud/deepseek-v4.1-flash"]
context_window = 131072
max_output_tokens = 16384
tool_calling = "native"
vision = "auto"
thinking = "medium"
reasoning_history = "turn"
temperature = 0.2
verification_gate = false

[indexing]
embedding_model = "ollama/nomic-embed-text"

[custom_agents.auditor]
model = "anthropic/claude-sonnet-4-6"
thinking = "high"
temperature = 0.1
system_prompt = "..."
```

### 3.2 User-global boundary
- `[providers]` and `[models]` (slots and `overrides`) are **user-global only**. Project `.marshal/config.toml` never persists `[providers]` or `[models]`.
- `SaveProjectConfig` omits `[providers]` and `[models]`.
- `hoistProjectGlobals` hoists legacy `[models.presets]` and any `[models.overrides]` from a trusted project config into user `[models.overrides]` (reconciling conflicts under the existing `HoistConflicts` diagnostic mechanism).
- A `ModelOverride` whose fields are all zero (`IsZero() == true`) is automatically pruned on save so `config.toml` stays minimal.

### 3.3 Slot-to-role resolution (`internal/llm/routing`)

| Internal `AgentRole` | Slot | Fallback |
|---|---|---|
| `RoleRouter`, `RoleTitle`, `RoleSummarizer`, `RoleRepoScout` | `fast` | `default` |
| `RoleReviewer`, `RoleSecurityReviewer`, `RoleSDDReviewer`, `RoleSDDBranchReviewer` | `reviewer` | `default` |
| `RoleImplementer`, `RolePlanner`, `RoleTester`, `RoleSubtask`, `RoleSDDImplementer`, `RoleSDDPlanAuthor`, `RoleKnowledge` | `default` | *(none — `ErrNoModelConfigured`)* |
| `RoleEmbedding` | `indexing.embedding_model` | *(none — `ErrEmbeddingNotConfigured`)* |

- `ResolveRoleIfBound(role)` returns `(route, true)` only when the role's dedicated slot is explicitly configured (`FastModel != ""` for `FastRoles`, `ReviewerModel != ""` for `ReviewerRoles`, `DefaultModel != ""` for `RoleImplementer`). A reviewer call when `ReviewerModel == ""` returns `ok = false` so `/review` and `agent.run(role=...)` use the caller's active model.
- `RoleDefaultTemperature(role)` applies to the **requested** role whenever neither the `ModelOverride` nor `CustomAgent` sets an explicit `Temperature` (applied consistently in both `ResolveRole` and `ResolveExplicitModel`).
- `ResolveModel(ref string, asRole AgentRole)` resolves any valid `"provider/model"` on a configured provider: merges `DefaultModelLimits(local)` with `Overrides[ref]` (if present), enforces `RemoteAllowed`, computes vision via `VisionFacts`, and applies `RoleDefaultTemperature(asRole)`. No pre-registration is required.
- `Pricing` import-cycle cleanup: `pricing.Lookup(provider, model string, override *ModelPricing, logger *slog.Logger) ModelPricing` removes `pricing`'s import of `routing` (or accepts the resolved override directly), while `ModelOverride.Pricing` remains `*pricing.ModelPricing` (or `any` coerced on load if import ordering requires it; M1 settles the exact package boundary with zero cycles).

### 3.4 Session-level routing (`config.SessionRouting`)

```go
type SessionRouting struct {
    Model    string // canonical "provider/model"; overrides default slot for this session
    Thinking string // optional initial thinking effort ("off", "minimal", "low", "medium", "high", "xhigh", "max")
}
```

- `ValidateSessionRouting(r SessionRouting)`:
  - If `r.Model != ""`: `ParseModelRef(r.Model)` must succeed and `provider` must exist in `c.Providers`. (Does **not** require an override entry.)
  - If `r.Thinking != ""`: must be a valid non-whitespace thinking level validated via `provider.ValidEffortLevel(ThinkingOptionsFor(...), r.Thinking)` (when options are known) and against `ValidThinkingToken(r.Thinking)` (non-empty ASCII token without spaces).
- When `SessionRouting.Model != ""`, `Config.RoutingConfig()` overrides `DefaultModel = SessionRouting.Model` (so the session's primary turn—including both Factory implementer and Factory reviewer workers—runs on `SessionRouting.Model`), while `FastModel` continues to serve background titling/summaries unless unset.
- **Thinking precedence** inside a turn:
  1. Interactive `session.State.EffortOverride` (set live via `/effort` or `Alt+E` for the matching `Provider`/`Model`),
  2. Subagent `Runner.ThinkingOverride` (`agent.run` `thinking` arg or `CustomAgent.Thinking`),
  3. `SessionRouting.Thinking` (the Factory pass or session start setting; preserved across `reloadAgentRuntime`),
  4. `ModelOverride.Thinking` (from `[models.overrides."provider/model"]`),
  5. `""` (provider default).
- When `SessionRouting` is preserved across `reloadAgentRuntime`, both `Model` and `Thinking` survive config reload.

### 3.5 Automatic load-time migration (`internal/app/config/migrate.go`)

When loading an existing `config.toml` containing legacy sections (`[profile]`, `[agent_profiles]`, `[models.presets]`, `[indexing] embedding_preset`, `[custom_agents.*] preset`, or `[agent] provider/model`):
1. Resolve legacy non-canonical preset names (e.g. `fast` → `provider/model`) first.
2. Populate `[models] default`:
   - If `[models] default` is empty: use `[profile] active_preset`, else the default profile's `implementer` preset, else legacy `[agent] provider/model`, else the sole entry in `[models.presets]` if `len == 1`.
3. Populate `[models] fast` and `[models] reviewer`:
   - If `[models] fast` is empty and the default profile explicitly bound `fast` (or a `FastRoles` member uniformly), copy that canonical `provider/model`.
   - If `[models] reviewer` is empty and the default profile explicitly bound `reviewer` (distinct from `default`), copy that canonical `provider/model`.
4. Populate `[indexing] embedding_model`:
   - If empty: copy `[indexing] embedding_preset`, else strip legacy `embedding` role from `agent_profiles`.
5. Populate `[models.overrides]`:
   - For each `[models.presets."p/m"]`, compute the synthesized default (`DefaultModelLimits(local)` and zero optional fields). Only copy into `Models.Overrides["p/m"]` if at least one field differs from defaults (explicit `thinking`, `temperature`, `vision`, `tool_calling`, `reasoning_history`, `verification_gate`, `pricing`, `thinking_options`, or non-default `context_window`/`max_output_tokens`). Drop pure boilerplate presets.
6. Populate `[custom_agents.<name>] model`:
   - If empty and legacy `preset` is set, copy `preset` into `Model`.
7. Mark `Layers.Migrated = true` whenever any legacy section contributed values. Saving writes only the new schema.

---

## 4. Model Discovery & Wire Contract (`internal/acp/`, `web/bridge/contract/`)

### 4.1 Discovery-backed `GET /api/models` (`config/get`)
- Without presets in `config.toml`, clients need model choices without waiting on live network calls on every page load.
- `ConfigManager.Get` reads `modelcache.Load(dataDir)` for every configured provider (matching `modelcache.HashProvider(pc)` regardless of TTL so stale-but-present lists still populate pickers; fresh TTL is still used by automatic probes), returning `discovered: map[string][]DiscoveredModel` right inside `config/get` / `GET /api/models`.
- `ConfigManager.ProbeProvider` (`POST /api/models/probe`) probes the provider AND writes the fresh `[]schema.ModelInfo` back into `modelcache` (`modelcache.Save`), so the next `GET /api/models` immediately surfaces newly discovered models.
- Every Studio & TUI model picker offers:
  1. Discovered models (`"<provider>/<id>"`) across configured providers,
  2. Unioned with any models currently referenced in `models` (`default`, `fast`, `reviewer`, `embedding`) and `overrides`,
  3. Plus direct free-text entry of any `"<provider>/<model>"` string.

### 4.2 Wire endpoints & shapes
- `GET /api/models` → `contract.ModelsConfig`:
  - `providers: map[string]ProviderView`
  - `models: ModelSlots` (`{default?, fast?, reviewer?, embedding?}`)
  - `overrides: map[string]ModelOverride`
  - `discovered: map[string][]DiscoveredModel` (`{id, contextWindow?, maxOutputTokens?, thinkingLevels?}`)
  - `customAgents: []string`
  - `budgets: Budgets`
- `PUT /api/models/routing` (`config/set_routing`) → `contract.RoutingUpdate`:
  - `{default?, fast?, reviewer?, embedding?}` (`*string`; omitted leaves unchanged, `""` clears optional slot).
- `PUT /api/models/overrides` (`config/set_overrides`) → `contract.ModelOverridesUpdate`:
  - `{overrides: map[string]*ModelOverride}` (`nil` or zero-value deletes the override).
- `PUT /api/models/providers`, `PUT /api/models/providers/{name}/key`, `POST /api/models/probe`, `PUT /api/budgets` — unchanged.
- Marshal TUI client seam (`internal/acpclient`):
  - Replace `SaveUserPresets` (`config/save_presets`) with `SaveUserModelOverrides` (`config/save_model_overrides`) and `SaveUserModels` (`config/save_models`, or via `SaveUserValue` for `models.default`/`models.fast`/`models.reviewer`).
  - Delete `PreparePresets` (`config/prepare_presets`) and `SaveProvenance` (`config/save_provenance`).

### 4.3 Factory, Session, Project, Recipe & Spawn `routing` JSON
Canonical JSON object everywhere `routing` is passed or stored (`session/new`, `FactoryConfig.ImplementerRouting`, `FactoryConfig.ReviewerRouting`, `FactoryDefaults`, `FactoryCommand`, `ProjectSettings.Routing`, `SpawnRequest.Routing`, `Recipe.Routing`, `ReviewBotSettings.Routing`):

```json
{
  "model": "ollama-cloud/deepseek-v4.1-flash",
  "thinking": "high"
}
```

- `model` is required on Factory routes (`implementerRouting`, `reviewerRouting`); optional on project/session defaults (absent = inherit).
- `thinking` is always optional (`""` or omitted = model override / provider default).
- **Factory preflight validation (`factoryValidateRoutes`)**:
  - For each pass (`implementer`, `reviewer`): require non-empty `model` matching `provider/model`; verify `provider` exists in `modelConfig.Providers` with non-empty `type`; verify credential (`hasKey` when required); if `thinking != ""`, verify it is a valid thinking token (no whitespace; matches `thinkingLevels` when the provider advertises them for that model).
- **Factory pass history & change messages (`factoryRouteChangeMessage`)**:
  - Formats `<role> route <old> -> <new>` as `"provider/model"` (or `"provider/model (thinking: high)"` when thinking is set).
- **Factory working drafts (`WorkingDraftContent`)**:
  - `ImplementerOverride` / `ReviewerOverride` hold canonical `"provider/model"` strings; add `ImplementerThinkingOverride` and `ReviewerThinkingOverride` (empty = inherit from project defaults / model default).
- **Legacy read compatibility for stored Factory approvals & project settings**:
  - When a stored `routing` JSON object has `{"profile": "..."}` and no `model` key (pre-migration journal or project settings), `factoryResolveLegacyRoute` falls back to `modelConfig.Models.Default` (for reading/display/migration) while new approvals and edits always write `{"model": ..., "thinking"?: ...}`.

### 4.4 Watch Reroutes (`web/bridge/watches.go`, `contract/watches.go`)
- `RerouteRule`: `{ "slot": "default" | "fast" | "reviewer", "model": "<provider>/<model>" }`.
- `Reroute`: `{ id, watchId, watch, slot, from, to, at, undone? }` where `from` and `to` are plain model strings (`""` if previously unset).
- `applyReroute` mutates `slot` via `config/set_routing`; `UndoReroute` verifies the current slot still equals `rr.To` and restores `rr.From`.
- Persisted `fleet.json` watch rules containing legacy `{role, preset}` migrate on load (`fast`/`title`/`router`/`summarizer`/`repo_scout` → `slot: "fast"`, `*reviewer*` → `slot: "reviewer"`, else `slot: "default"`; `preset` → `model`).

---

## 5. TUI & Commands (`internal/app/tui/`, `internal/commands/`, `internal/agent/`)

- `/models [provider/model]` switches `models.default` directly (or opens the model picker from connected/discovered providers). No preset materialization.
- `/connect` connects a provider, lets the user pick a default model (`provider/model`), and writes `[providers.<name>]` + `[models] default`. Removes `stepPreparing` bulk preset creation, `presetflow`, and `presetsetup`.
- `/options` (`/model-options`) opens the sparse `ModelOverride` editor for the active `provider/model` even if no override entry exists yet; resetting all fields to automatic prunes the override entry.
- `/agents` removes the `Profile` picker and 14-role table; shows the 3 flat slots (`Default`, `Fast`, `Reviewer`) + `Custom Agents` (with `Model` = `provider/model`) + Swarm/SDD budgets.
- `/settings` replaces the `Profiles` section (`frames_profiles.go`) with a `Models` section (`default`, `fast`, `reviewer`) and updates `Indexing` (`embedding_model`) and `Custom Agents` (`model`). Removes the confirm-limits capability-probe modal from `BrowserPanel`.
- `/profiles` slash command is removed. `/route`, `/config`, `/context`, `/trust` drop profile/preset wording.
- `internal/agent/prompts.go` (`RenderAgentRosterWithDiscovered`) replaces the `Model presets` + `PresetRoleBindings` section with configured slots (`default` / `fast` / `reviewer`) + discovered models.
- `internal/app/tui/presetflow/` (10 files) and `internal/app/presetsetup/` (5 files) are deleted.

---

## 6. Flutter Studio (`app/`)

All Studio UI updates stay strictly on the existing kit (`app/lib/src/ui/kit/kit.dart`) and `Ember` tokens (`app/lib/src/ui/tokens.dart`):

- **Model + Thinking picker pattern (shared UI convention across Studio)**:
  - **Model selection**: `Sheet(scrollable: true)` containing `Field.search` / `Field` (supports typing an arbitrary `provider/model` *and* live-filtering the list) above `Rows` of selectable `RowItem`s populated from `discovered` ∪ referenced models, plus a `Probe providers` action button when a provider has no cached models yet. (Avoids `Menu`'s fixed `252px` non-scrolling column for long model lists.)
  - **Thinking selection**: `Menu` (or `Wrap` of `Btn` chips) over `['Default', 'Off', 'Minimal', 'Low', 'Medium', 'High', 'XHigh', 'Max']` (filtered to the model's advertised `thinkingLevels` when available, always keeping `'Default'` = `""` and `'Off'` when supported).
- **Settings → Models and routing (`ModelsSection`, `ModelsModel`)**:
  - Groups: `Models` (`Default`, `Fast`, `Reviewer`, `Embedding`), `Overrides` (sparse list of customized `provider/model` overrides + `Add override` action via `SectionPage.createLabel`), `Keys`, `Spending`.
- **Project → Defaults (`DefaultsTab`, `ProjectModel`)**:
  - `Agent defaults`: `Default model` (`provider/model` + optional `Thinking`).
  - `Factory defaults`: `Implementer pass` (`Model` + `Thinking`) and `Reviewer pass` (`Model` + `Thinking`), each with `Inherited` / `Overridden` provenance and `Reset`.
- **Factory Handoff (`HandoffSheet`, `HandoffModel`, `HandoffChoices`)**:
  - `Implementer model` + `Implementer thinking` and `Reviewer model` + `Reviewer thinking` (inheriting from project defaults → global `models.default` / `models.reviewer`).
- **Factory Recovery Retry (`RecoveryForm`, `ItemAsks`, `WorkItemScreen`, `FloorInspector`, `Shell`)**:
  - Optional override for implementer `Model` (default: `'Keep current'`) + optional `Thinking` override, submitted as `implementerRouting: {'model': ..., 'thinking': ...}`.
- **Automations → Watches (`WatchForm`, `WatchesTab`, `WatchesModel`)**:
  - Reroute rule picks `Slot` (`default` / `fast` / `reviewer`) and `Model` (`provider/model`), displaying `'Reroutes <slot> to <model>'` and preserving Undo.

---

## 7. Phased Rollout & Transitional Compatibility

To keep every commit and every Factory PR independently green (`scripts/test.sh` + `cd app && flutter test`):
1. **M1–M5** introduce the new types, wire fields, and UIs while retaining thin deprecated legacy fields (`ProfileConfig`, `AgentProfiles`, `Models.Presets`, legacy contract fields) solely so downstream packages that have not yet cut over continue to compile and pass tests.
2. **M6** removes every transitional legacy field/method from runtime structs, ACP, and `web/bridge/contract` (regenerating `contract.g.dart`), keeping **only** the read-only TOML config migration (`file_types.go` / `migrate.go`) and historical Factory journal / `fleet.json` read compatibility.