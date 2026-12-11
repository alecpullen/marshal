# M3 — Bridge Factory, Project Defaults & Watch Reroutes on `{model, thinking}`

- **Goal:** Move `web/bridge`'s Factory preflight/retry/defaults/working-draft conversion, MCP factory tool schema, and Studio watch reroutes onto direct `{"model": "<provider>/<model>", "thinking"?: "..."}` and `{"slot": "default|fast|reviewer", "model": "<provider>/<model>"}` routing—with read compatibility for historical Factory journal records and pre-existing `fleet.json` watch rules.
- **Non-goals:**
  - Do **not** touch TUI packages (M4 — parallel-safe with M3) or Flutter Studio UI (M5).
  - Do **not** break `TestWebIsStdlibOnly` (`web/bridge/` remains strictly stdlib-only — parse `provider/model` locally without importing `marshal/internal/...`).
  - Do **not** remove legacy `PUT /api/models/presets` yet (M6 removes it after M5).
- **Assumptions:** M2 is merged.
- **Base commit:** `6f933be06` (runs after M2; parallel-safe with M4)
- **Spec:** [`../spec.md`](../spec.md) §4.3, §4.4

## Contracts

All Factory/session/project/recipe/spawn routing JSON objects in `web/bridge` use this exact shape:

```go
// Canonical routing JSON object (unexported bridge helper struct):
type directRouteSpec struct {
	Model    string `json:"model,omitempty"`
	Thinking string `json:"thinking,omitempty"`
}

// Helper functions in web/bridge/factory_routing.go:
// parseBridgeModelRef(ref string) (provider, model string, ok bool)
//   Splits ref on the first '/' only; requires non-empty provider (no whitespace) and model.
// factoryModelRouting(model, thinking string) json.RawMessage
//   Marshals {"model": model} or {"model": model, "thinking": thinking}.
// factoryRouteLabel(route json.RawMessage) string
//   Formats "provider/model" (or "provider/model (thinking: high)"), falling back to
//   legacy profile name if an old journal entry has only {"profile": "..."}, or "-".
```

Watch reroute record (`web/bridge/watches.go`):

```go
type Reroute struct {
	ID      string    `json:"id"`
	WatchID string    `json:"watchId"`
	Watch   string    `json:"watch"`
	Slot    string    `json:"slot"`
	From    string    `json:"from"`
	To      string    `json:"to"`
	At      time.Time `json:"at"`
	Undone  bool      `json:"undone,omitempty"`
}
```

---

## Task 1: Cut `web/bridge/factory_routing.go` over to `{model, thinking}` validation and formatting

- **Goal:** Replace profile/preset/implicit-default validation in `factoryValidateRoutes` with direct `{model, thinking}` validation against `modelConfig.Providers` and `modelConfig.Discovered`, and update route change history formatting.
- **Files:**
  - `web/bridge/factory_routing.go`
  - `web/bridge/factory_routing_test.go`
  - `web/bridge/factory_controller_test.go`
  - `web/bridge/factory_http_test.go`
  - `web/bridge/factory_workers_test.go`
  - `web/bridge/factory_snapshot_test.go`
  - `web/bridge/studio_factory_create_test.go`
  - `web/bridge/testdata/studio_factory_create.json`
- **Steps:**
  1. In `web/bridge/factory_routing.go`:
     - Add `parseBridgeModelRef(ref string) (provider, model string, ok bool)` (same rule as `routing.ParseModelRef`, stdlib-only) and `factoryModelRouting(model, thinking string) json.RawMessage`.
     - Replace `factoryValidateRoutes` (`L134-201`):
       - Decode `providers` (`hasKey`, `type`, `apiKeyEnv`), `models` (`default`, `fast`, `reviewer`), and `discovered` (`id`, `thinkingLevels`) from `controlCall(ctx, "config/get", nil, false)`.
       - For each pass (`implementer`, `reviewer`), unmarshal `directRouteSpec` (`model`, `thinking`) plus transitional `profile` (for mixed-version read compat before M5 lands: if `model == ""` and `profile != ""`, resolve `model` from `modelConfig.Models.Default` only when a legacy profile string is supplied—or refuse cleanly if `Models.Default == ""`).
       - Require non-empty `model` matching `parseBridgeModelRef`; otherwise return `errFactoryConfig: explicit <role> model required` (or `invalid <role> model`).
       - Require `provider` in `modelConfig.Providers` with `provider.Type != ""`, and check credential (`provider.Type != "openai_codex" && (provider.Type == "anthropic" || provider.APIKeyEnv != "") && !provider.HasKey`).
       - If `thinking != ""`: reject whitespace; if `modelConfig.Discovered[provider]` contains `model` with non-empty `ThinkingLevels`, require `thinking` to be in `ThinkingLevels` (returning `errFactoryConfig: invalid <role> thinking level`).
     - Delete `factoryImplicitDefaultBindings`, `factoryRolePreset`, `factoryRouteBinding`, and `factoryRoutePreset` (no longer needed once preflight checks `model` directly).
     - Update `factoryRouteChangeMessage` (`L301-316`) to use `factoryRouteLabel(r.old)` and `factoryRouteLabel(r.next)` so history records show `"implementer route ollama-cloud/deepseek-v4.1-flash -> anthropic/claude-opus-4-6 (thinking: high)"`.
  2. Update `web/bridge/factory_routing_test.go` and the factory fixture tests (`factory_controller_test.go`, `factory_http_test.go`, `factory_workers_test.go`, `factory_snapshot_test.go`, `studio_factory_create_test.go`, `testdata/studio_factory_create.json`) to use `{"model": "provider/model", "thinking"?: "..."}` and add tests:
     - `TestFactoryValidateRoutesDirectModel`: valid `provider/model` passes without any preset entry; unknown provider fails; missing credential fails; invalid `model` without slash fails.
     - `TestFactoryValidateRoutesThinkingLevel`: valid thinking passes; invalid thinking rejected when provider advertises `thinkingLevels`; unknown model accepts any non-whitespace thinking token.
     - `TestFactoryRouteChangeMessageIncludesThinking`: verifies route change log formats model and thinking transitions accurately.
     - `TestFactoryRouteOnlyRetryChangesThinkingOnly`: verifies retrying with the same model and a different `thinking` level appends a new approval revision and respawns the implementer.
- **Verify:** `scripts/test.sh quick ./web/bridge -run 'TestFactory|TestStudioFactory'` — all tests pass.
- **Commit:** `dm-3: task 1 — move Factory route validation and retry diffs to {model, thinking}`

---

## Task 2: Update `factory_defaults.go`, `working_draft_convert.go`, and `mcp_factory_tools.go` for `{model, thinking}`

- **Goal:** Make project defaults inheritance, working-draft conversion, and MCP factory tool schemas read and emit `{"model": ..., "thinking"?: ...}` for both passes.
- **Files:**
  - `web/bridge/factory_defaults.go`
  - `web/bridge/working_draft_convert.go`
  - `web/bridge/mcp_factory_tools.go`
  - `web/bridge/factory_defaults_test.go`
  - `web/bridge/factory_defaults_http_test.go`
  - `web/bridge/working_draft_convert_test.go`
  - `web/bridge/working_draft_integration_test.go`
  - `web/bridge/mcp_factory_tools_test.go`
- **Steps:**
  1. In `web/bridge/factory_defaults.go`:
     - Replace `factoryApplyProjectAgentDefaults` (`L106-126`), `projectRoutingProfileRoute`, `factoryProfileRouting`, and `factoryProjectRoutingProfile` so when `ps.Routing` carries `{"model": "...", "thinking"?: "..."}`, any unset `ImplementerRouting` or `ReviewerRouting` inherits that `{model, thinking}` JSON object (dropping unknown keys cleanly, and preserving read-compat if an old project settings record still stores `{"profile": "..."}`).
     - In `factoryValidateDefaults` (`L359-383`), validate that any non-empty `d.ImplementerRouting` / `d.ReviewerRouting` is a valid JSON object whose `model` (when present) satisfies `parseBridgeModelRef` and `thinking` (when present) has no whitespace.
  2. In `web/bridge/working_draft_convert.go` (`L373-402`):
     - When `content.ImplementerOverride != ""` or `content.ImplementerThinkingOverride != ""`, construct `config.ImplementerRouting`: if `ImplementerOverride != ""` use it as `model`, else inherit `model` from resolved project defaults (if thinking-only override is set) and overlay `thinking = strings.TrimSpace(content.ImplementerThinkingOverride)`. Apply the identical rule for `ReviewerOverride` / `ReviewerThinkingOverride`.
  3. In `web/bridge/mcp_factory_tools.go` (`L1327-1328`):
     - Document `"properties": {"model": {"type": "string"}, "thinking": {"type": "string"}}` inside `implementerRouting` and `reviewerRouting` in `factoryMCPToolDefinitions`.
  4. Update `factory_defaults_test.go`, `factory_defaults_http_test.go`, `working_draft_convert_test.go`, `working_draft_integration_test.go`, and `mcp_factory_tools_test.go` to assert `{model, thinking}` inheritance, thinking-only override on working drafts, and MCP schema properties.
- **Verify:** `scripts/test.sh quick ./web/bridge -run 'TestFactoryDefaults|TestWorkingDraft|TestMCPFactory'` — all tests pass.
- **Commit:** `dm-3: task 2 — inherit {model, thinking} in factory defaults, working drafts, and MCP schema`

---

## Task 3: Cut Studio Watch Reroutes (`watches.go` & `workspace.go`) over to `{slot, model}`

- **Goal:** Move Studio watch reroute rules, execution, undo, and `fleet.json` migration from `{role, preset}` on an active profile to `{slot, model}` (`default` | `fast` | `reviewer` → `"provider/model"`).
- **Files:**
  - `web/bridge/workspace.go`
  - `web/bridge/watches.go`
  - `web/bridge/watches_test.go`
  - `web/bridge/workspace_test.go`
- **Steps:**
  1. In `web/bridge/workspace.go`:
     - Update `RerouteRule` (`L358-361`) to align with `contract.RerouteRule` (`Slot`, `Model`, plus legacy `Role`, `Preset` read on load).
     - Add a load-time normalizer `normalizeRerouteRule(r *RerouteRule)` called when loading `fleet.json`: if `r.Slot == "" && r.Role != ""`, map `fast`/`title`/`router`/`summarizer`/`repo_scout` → `"fast"`, `reviewer`/`security_reviewer`/`sdd_reviewer`/`sdd_branch_reviewer` → `"reviewer"`, all other roles → `"default"`, clear `r.Role`; if `r.Model == "" && r.Preset != ""`, copy `r.Preset` into `r.Model`, clear `r.Preset`.
  2. In `web/bridge/watches.go`:
     - Update `Reroute` (`L36-46`) to `{ID, WatchID, Watch, Slot, From, To, At, Undone}` with plain string `From`/`To`.
     - Update `routingSnapshot` (`L154-174`) to decode `providers` and `models` (`default`, `fast`, `reviewer`) from `config/get`.
     - Update `validateReroute` (`L529-547`): normalize legacy `{role, preset}` if received from an older client before M5; verify `slot` ∈ `{"default", "fast", "reviewer"}`, `model` satisfies `parseBridgeModelRef`, and `provider` exists in `snap.Providers`.
     - Update `applyReroute` / `rerouteSlot` (`L200-249`): read `from` from `snap.Models[slot]`, write `slot: rule.Model` via `config/set_routing`, record `Reroute{Slot, From, To: rule.Model}`, emit `rerouteDelta` with `From` and `To` strings directly (delete `bindingLabel`).
     - Update `UndoReroute` (`L293-316`): verify current `snap.Models[rr.Slot] == rr.To` (else return `errRerouteConflict`), then restore `rr.Slot = rr.From` via `config/set_routing`.
  3. Update `web/bridge/watches_test.go` and `web/bridge/workspace_test.go`:
     - Update existing reroute tests to `{slot, model}` (`TestWatchesRerouteIsAllowedOnlyOnStudioWatches`, `TestRerouteAppliesOnFireAndUndoRestores`, `TestWatchesListCarriesTheRerouteItsUndoNeeds`, `TestRerouteUndoRefusesToOverwriteALaterEdit`, `TestRerouteRuleIsValidatedAtCreation`).
     - Add `TestWorkspaceMigratesLegacyWatchRerouteRule` asserting a persisted `fleet.json` rule with `{role: "reviewer", preset: "anthropic/claude-opus"}` loads as `{slot: "reviewer", model: "anthropic/claude-opus"}`.
- **Verify:** `scripts/test.sh quick ./web/bridge -run 'TestWatch|TestReroute|TestWorkspace'` — all tests pass.
- **Commit:** `dm-3: task 3 — move watch reroutes to {slot, model} with fleet.json migration`

---

## Final Verification

```bash
go vet ./web/bridge/...
scripts/test.sh quick ./web/bridge/...
```

Expected outcome: `TestWebIsStdlibOnly` and the entire `web/bridge` suite pass with zero failures.