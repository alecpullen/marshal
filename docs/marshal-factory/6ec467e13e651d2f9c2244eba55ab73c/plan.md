# M2 — ACP seam, discovery cache & bridge contract

- **Goal:** Expose direct model slots (`default`, `fast`, `reviewer`, `embedding`), sparse per-model overrides, provider-cached discovered models, and `{model, thinking}` `session/new` routing across ACP (`internal/acp`, `internal/acpwire`, `internal/acpclient`) and the bridge wire contract (`web/bridge/contract` + generated `app/lib/src/client/contract.g.dart`), while keeping existing Studio and bridge callers compiling until M3–M6 complete cutover.
- **Non-goals:**
  - Do **not** rewrite `web/bridge/factory_routing.go`, `factory_defaults.go`, or `watches.go` (M3).
  - Do **not** rewrite TUI panels or delete `presetflow`/`presetsetup` (M4).
  - Do **not** rewrite Flutter Studio screens/models (M5).
  - Do **not** remove transitional deprecated fields from `contract.ModelsConfig` or `acpclient.Host` yet (M6 removes them once M3–M5 no longer read them).
- **Assumptions:** M1 is merged. Flutter 3.50 is available to run `cd app && flutter test test/client/`.
- **Base commit:** `6f933be06` (runs after M1)
- **Spec:** [`../spec.md`](../spec.md) §4

## Contracts

### `internal/acp` (`session/new` & `config/*`)

```go
// internal/acp/session.go
type RoutingParams struct {
	Model    string `json:"model,omitempty"`    // canonical "<provider>/<model>"
	Thinking string `json:"thinking,omitempty"` // optional initial thinking effort
	// Deprecated: transitional fields accepted until M6.
	Profile   string            `json:"profile,omitempty"`
	Overrides map[string]string `json:"overrides,omitempty"`
}

// internal/acp/config.go
// New RPC method registered on acp.Server:
//   "config/set_overrides" -> ConfigManager.SetOverrides
// Updated RPCs:
//   "config/get"           -> returns Models, Overrides, Discovered (+ transitional legacy fields until M6)
//   "config/set_routing"   -> accepts {default?, fast?, reviewer?, embedding?} (+ legacy fields until M6)
//   "config/probe_provider"-> probes provider AND writes fresh models to modelcache
```

### `internal/acpwire` & `internal/acpclient`

```go
// internal/acpwire/settings.go
const (
	MethodSaveModelOverrides = "config/save_model_overrides"
	MethodSaveModels         = "config/save_models"
)

type SaveModelOverridesParams struct {
	SessionID string          `json:"sessionId"`
	Overrides json.RawMessage `json:"overrides"`
	Baseline  json.RawMessage `json:"baseline,omitempty"`
}

type SaveModelsParams struct {
	SessionID      string          `json:"sessionId"`
	Default        string          `json:"default,omitempty"`
	Fast           string          `json:"fast,omitempty"`
	Reviewer       string          `json:"reviewer,omitempty"`
	EmbeddingModel string          `json:"embeddingModel,omitempty"`
	Overrides      json.RawMessage `json:"overrides,omitempty"`
	Baseline       json.RawMessage `json:"baseline,omitempty"`
}

// internal/acpclient/acpclient.go — new methods on Host:
// SaveUserModelOverrides(ctx context.Context, overrides, baseline map[string]routing.ModelOverride) error
//   ACP: config/save_model_overrides
// SaveUserModels(ctx context.Context, models config.ModelsConfig, embeddingModel string, baseline map[string]routing.ModelOverride) error
//   ACP: config/save_models
```

### `web/bridge/contract`

```go
// web/bridge/contract/models.go
type ModelOverride struct {
	ContextWindow    int      `json:"contextWindow,omitempty"`
	MaxOutputTokens  int      `json:"maxOutputTokens,omitempty"`
	ToolCalling      string   `json:"toolCalling,omitempty"`
	Vision           string   `json:"vision,omitempty"`
	Thinking         string   `json:"thinking,omitempty"`
	ReasoningHistory string   `json:"reasoningHistory,omitempty"`
	Temperature      *float64 `json:"temperature,omitempty"`
	VerificationGate *bool    `json:"verificationGate,omitempty"`
}

type ModelOverridesUpdate struct {
	Overrides map[string]*ModelOverride `json:"overrides"`
}

// Note: `dartgen` escapes the Dart keyword `default` as `default_` in `contract.g.dart`
// (`web/bridge/contract/dartgen/dartgen.go:800-805`), keeping JSON key `"default"`.
type ModelSlots struct {
	Default   string `json:"default,omitempty"`
	Fast      string `json:"fast,omitempty"`
	Reviewer  string `json:"reviewer,omitempty"`
	Embedding string `json:"embedding,omitempty"`
}

type DiscoveredModel struct {
	ID              string   `json:"id"`
	ContextWindow   int      `json:"contextWindow,omitempty"`
	MaxOutputTokens int      `json:"maxOutputTokens,omitempty"`
	ThinkingLevels  []string `json:"thinkingLevels,omitempty"`
}

// Additions to ModelsConfig (legacy fields retained until M6):
//   Models     ModelSlots                   `json:"models"`
//   Overrides  map[string]ModelOverride     `json:"overrides"`
//   Discovered map[string][]DiscoveredModel `json:"discovered"`

// Additions to RoutingUpdate (legacy fields retained until M6):
//   Default   *string `json:"default,omitempty"`
//   Fast      *string `json:"fast,omitempty"`
//   Reviewer  *string `json:"reviewer,omitempty"`
//   Embedding *string `json:"embedding,omitempty"`

// web/bridge/contract/drafts.go — additions to WorkingDraftContent:
//   ImplementerThinkingOverride string `json:"implementerThinkingOverride,omitempty"`
//   ReviewerThinkingOverride    string `json:"reviewerThinkingOverride,omitempty"`

// web/bridge/contract/watches.go — additions to RerouteRule:
//   Slot  string `json:"slot,omitempty"`
//   Model string `json:"model,omitempty"`
//   // Legacy Role and Preset retained with omitempty until M6.
```

---

## Task 1: Support `{model, thinking}` in ACP `session/new` and discovery-backed `config/get`, `config/set_routing`, `config/set_overrides`, and `config/probe_provider`

- **Goal:** Make `internal/acp` accept `{model, thinking}` on `session/new`, serve flat slots + sparse overrides + `modelcache` discovered models (with thinking levels) on `config/get`, persist overrides via `config/set_overrides`, and cache probed models on `config/probe_provider`.
- **Files:**
  - `internal/acp/session.go`
  - `internal/acp/config.go`
  - `internal/acp/host.go`
  - `internal/acp/config_test.go`
  - `internal/acp/routing_test.go`
- **Steps:**
  1. In `internal/acp/session.go`:
     - Add `Model string` and `Thinking string` to `RoutingParams` (`L201-204`).
     - In `SessionManager.Create` (`L469-475`), if `p.Routing != nil && (p.Routing.Model != "" || p.Routing.Thinking != "")`, append `app.WithSessionModelRouting(p.Routing.Model, p.Routing.Thinking)` (falling back to legacy `app.WithSessionRouting` when only `Profile`/`Overrides` are provided).
  2. In `internal/acp/config.go`:
     - Add `modelOverrideWire`, `modelSlotsWire`, and `discoveredModelWire` matching the Contracts section.
     - In `ConfigManager.snapshot(cfg)`:
       - Populate `Models: modelSlotsWire{Default: cfg.Models.Default, Fast: cfg.Models.Fast, Reviewer: cfg.Models.Reviewer, Embedding: cfg.Indexing.EmbeddingModel}`.
       - Populate `Overrides` from `cfg.Models.Overrides`.
       - Populate `Discovered` by loading `modelcache.Load(config.DataDir(m.home))`: for each configured provider `name, pc := range cfg.Providers`, look up the entry matching `modelcache.HashProvider(pc)` (even if TTL expired, so cached models stay available in pickers), convert each `schema.ModelInfo` to `discoveredModelWire{ID, ContextWindow, MaxOutputTokens, ThinkingLevels}` using `schema.ResolveThinkingOptions(pc.Type, mi.ID, nil, models)` to populate `ThinkingLevels` when non-nil.
       - Keep populating legacy `Presets`, `Profiles`, `DefaultProfile`, `ActivePreset`, `Roles` until M6.
     - Add `ConfigManager.SetOverrides(ctx, raw)` for `config/set_overrides`:
       - Decode `{"overrides": map[string]*modelOverrideWire}`.
       - For each key: validate `routing.ParseModelRef(key)` and that `cfg.Providers[provider]` exists. A `nil` value or `IsZero()` override deletes the key; otherwise merge onto `cfg.Models.Overrides[key]` (preserving non-zero `ContextWindow`/`MaxOutputTokens` when omitted on the wire if desired, or applying exact fields).
       - Save via `config.SaveUserConfigModelOverrides(m.path(), next, baseline)` and call `m.reportWrite()`.
     - Update `ConfigManager.SetRouting(ctx, raw)` (`L406-470`):
       - Accept `default`, `fast`, `reviewer`, `embedding` (`*string`) in addition to legacy fields.
       - For each non-nil slot pointer: `""` clears the slot (reject clearing `default` only if invalid; empty `fast`/`reviewer`/`embedding` is valid); non-empty value must satisfy `routing.ParseModelRef` and name an existing provider in `cfg.Providers`.
       - Persist via `config.SaveUserConfigModels(m.path(), cfg.Models, cfg.Indexing.EmbeddingModel)` and call `m.reportWrite()`.
     - Update `ConfigManager.ProbeProvider(ctx, raw)` (`L515`): after probing `p.Models(ctx)` succeeds, update `modelcache` (`Load` → set `Providers[name]` with `HashProvider(pc)`, `Models`, `FetchedAt: time.Now()` → `Save`) so subsequent `config/get` calls return the freshly discovered models immediately.
  3. In `internal/acp/host.go` (`L719-723`), register `"config/set_overrides"` → `cfgMgr.SetOverrides`.
  4. In `internal/acp/config_test.go` and `internal/acp/routing_test.go`, add tests:
     - `TestConfigGetIncludesSlotsOverridesAndDiscoveredCache`: seeds `modelcache` for a provider and verifies `config/get` returns `models`, `overrides`, and `discovered` (including `thinkingLevels`) with no network call.
     - `TestConfigSetOverridesAddUpdateDelete`: verifies `config/set_overrides` validates `provider/model`, persists sparse overrides, and deletes on `null` or empty override.
     - `TestConfigSetRoutingDirectSlots`: verifies `config/set_routing` sets `default`, `fast`, `reviewer`, `embedding`, allows clearing optional slots, and rejects unknown providers.
     - `TestConfigProbeProviderPopulatesModelCache`: verifies `config/probe_provider` writes discovered models to `modelcache` and a subsequent `config/get` returns them.
     - `TestSessionNewDirectModelAndThinking`: verifies `session/new` with `{"routing": {"model": "p/m", "thinking": "high"}}` starts on `p/m` with `Thinking == "high"`, and rejects unknown provider or invalid thinking with JSON-RPC `-32602`.
- **Verify:** `scripts/test.sh quick ./internal/acp/...` — all tests pass.
- **Commit:** `dm-2: task 1 — add direct model slots, overrides, discovery cache, and {model, thinking} to ACP`

---

## Task 2: Add `SaveUserModelOverrides` and `SaveUserModels` to `internal/acpwire`, `internal/acpclient`, and `internal/acp/service`

- **Goal:** Give the TUI client seam (`acpclient.Host`) direct persistence methods for flat model slots and sparse per-model overrides so M4 can drop `SaveUserPresets`, `PreparePresets`, and `SaveProvenance`.
- **Files:**
  - `internal/acpwire/settings.go`
  - `internal/acpclient/acpclient.go`
  - `internal/acpclient/methods.go`
  - `internal/acpclient/rpc/settings.go`
  - `internal/acp/settings.go`
  - `internal/acp/service/config.go`
  - `internal/acp/conformance_settings_test.go`
  - `internal/acpclient/rpc/settings_test.go`
- **Steps:**
  1. In `internal/acpwire/settings.go`, add `MethodSaveModelOverrides`, `MethodSaveModels`, `SaveModelOverridesParams`, and `SaveModelsParams` from Contracts.
  2. In `internal/acp/service/config.go`, implement `Host.SaveUserModelOverrides(ctx, overrides, baseline)` (calls `config.SaveUserConfigModelOverrides`, `reportConfigWrite`, refreshes layers) and `Host.SaveUserModels(ctx, models, embeddingModel, baseline)` (calls `config.SaveUserConfigModels`, `reportConfigWrite`, refreshes layers).
  3. In `internal/acp/settings.go`, add `SettingsManager.SaveModelOverrides` (`config/save_model_overrides`, decoding via `config.UnmarshalModelOverridesJSON`) and `SettingsManager.SaveModels` (`config/save_models`), and register both in `registerSettings`.
  4. In `internal/acpclient/acpclient.go`, `internal/acpclient/methods.go`, and `internal/acpclient/rpc/settings.go`, add `SaveUserModelOverrides` and `SaveUserModels` to `Host`, the `Methods` table, and the RPC client (plus any test fakes in `internal/acp/acptest/` or `internal/app/tui/` that implement `acpclient.Host`—check with `go test ./internal/acpclient/... ./internal/app/tui/...`).
  5. Add RPC and conformance tests:
     - `TestSaveUserModelOverridesRoundTrip` in `internal/acp/conformance_settings_test.go` and `internal/acpclient/rpc/settings_test.go` (including pricing `*pricing.ModelPricing` preservation and zero-entry pruning).
     - `TestSaveUserModelsRoundTrip` in `internal/acp/conformance_settings_test.go` and `internal/acpclient/rpc/settings_test.go`.
- **Verify:** `scripts/test.sh quick ./internal/acpwire/... ./internal/acpclient/... ./internal/acp/... ./internal/app/tui/...` — `TestMethodTableCoversTheInterfaces` and `TestACPClientMethodTableMatchesTheServer` both pass.
- **Commit:** `dm-2: task 2 — add SaveUserModelOverrides and SaveUserModels to ACP client seam`

---

## Task 3: Extend `web/bridge/contract`, expose `PUT /api/models/overrides`, and regenerate `contract.g.dart`

- **Goal:** Add the direct-model contract types (`ModelOverride`, `ModelOverridesUpdate`, `ModelSlots`, `DiscoveredModel`, updated `ModelsConfig`, `RoutingUpdate`, `WorkingDraftContent`, `RerouteRule`), wire `PUT /api/models/overrides` in `web/bridge/models.go`, and regenerate `app/lib/src/client/contract.g.dart` with zero Flutter regressions.
- **Files:**
  - `web/bridge/contract/models.go`
  - `web/bridge/contract/drafts.go`
  - `web/bridge/contract/watches.go`
  - `web/bridge/contract/fixture_test.go`
  - `web/bridge/models.go`
  - `web/bridge/models_test.go`
  - `app/lib/src/client/contract.g.dart` (regenerated)
  - `app/lib/src/client/bridge_client.dart`
  - `app/test/client/contract_fixture_test.dart`
- **Steps:**
  1. In `web/bridge/contract/models.go`, add `ModelOverride`, `ModelOverridesUpdate`, `ModelSlots`, `DiscoveredModel`, and add `Models`, `Overrides`, `Discovered` to `ModelsConfig` and `Default`, `Fast`, `Reviewer`, `Embedding` to `RoutingUpdate` (retaining legacy fields until M6).
  2. In `web/bridge/contract/drafts.go`, add `ImplementerThinkingOverride string` (`json:"implementerThinkingOverride,omitempty"`) and `ReviewerThinkingOverride string` (`json:"reviewerThinkingOverride,omitempty"`) to `WorkingDraftContent`.
  3. In `web/bridge/contract/watches.go`, add `Slot string` (`json:"slot,omitempty"`) and `Model string` (`json:"model,omitempty"`) to `RerouteRule` (marking `Role` and `Preset` `omitempty` until M6).
  4. In `web/bridge/models.go`, add `sectionOverrides = "overrides"` and register `PUT /api/models/overrides` → `s.modelsMutation(sectionOverrides, "config/set_overrides")` in `modelsRoutes()`.
  5. Update `web/bridge/contract/fixture_test.go` to cover `ModelOverride`, `ModelOverridesUpdate`, `ModelSlots`, `DiscoveredModel`, and the new fields on `ModelsConfig`, `RoutingUpdate`, `WorkingDraftContent`, and `RerouteRule`.
  6. Regenerate Dart contract: run `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
  7. In `app/lib/src/client/bridge_client.dart`, add `setModelOverrides(ModelOverridesUpdate)` calling `PUT /api/models/overrides` (keeping `setPresets` until M5/M6). Update `app/test/client/contract_fixture_test.dart` with fixture round-trip assertions for the new contract types.
  8. In `web/bridge/models_test.go`, add `TestModelsOverridesRouteProxiesToConfigSetOverrides` asserting `PUT /api/models/overrides` forwards verbatim to `config/set_overrides` and audits `models_changed` with detail `"overrides"`.
- **Verify:**
  - `go test ./web/bridge/contract/... ./web/bridge -run 'TestDartContractIsCurrent|TestWebIsStdlibOnly|TestModels'`
  - `cd app && flutter test test/client/ test/boundary_test.dart`
- **Commit:** `dm-2: task 3 — extend bridge contract, add PUT /api/models/overrides, and regenerate contract.g.dart`

---

## Final Verification

```bash
go vet ./internal/acp... ./web/bridge/...
scripts/test.sh quick ./internal/acp... ./web/bridge/...
cd app && flutter test
```

Expected outcome: `TestDartContractIsCurrent`, `TestWebIsStdlibOnly`, `TestMethodTableCoversTheInterfaces`, `TestACPClientMethodTableMatchesTheServer`, and all Go and Flutter tests pass.