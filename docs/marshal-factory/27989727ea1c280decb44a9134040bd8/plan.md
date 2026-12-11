# M5 — Flutter Studio Models, Factory Handoff, Project Defaults & Watches

- **Goal:** Cut every Flutter Studio model and screen over to direct `"<provider>/<model>"` + per-pass thinking selection backed by `GET /api/models`'s `models`, `overrides`, and `discovered` cache, using only existing kit widgets (`Sheet`, `Field`, `Rows`, `RowItem`, `Menu`, `Btn`, `Box`, `Label`, `StateMessage`) so design rules, boundaries, and Linux-pinned goldens stay 100% intact.
- **Non-goals:**
  - Do **not** add or modify any widget in `app/lib/src/ui/kit/` or any token in `app/lib/src/ui/tokens.dart`.
  - Do **not** edit Go files under `internal/` or `web/bridge/` (M2 and M3 already ship the contract and bridge behavior; M6 deletes deprecated contract fields afterward).
  - Do **not** relax any assertion in `design_rules_test.dart`, `boundary_test.dart`, `tooltips_test.dart`, `states_test.dart`, `overflow_test.dart`, or `contrast_test.dart`.
- **Assumptions:** M2 and M3 are merged. Flutter 3.50 is installed (`cd app && flutter test`).
- **Base commit:** `6f933be06` (runs after M3; parallel-safe with M4)
- **Spec:** [`../spec.md`](../spec.md) §6

## Contracts

All Studio model-layer types obey `app/test/boundary_test.dart` (`model/` imports only `package:flutter/foundation.dart` from Flutter; `ui/` never imports `client/`).

### `app/lib/src/model/model_choices.dart` (new shared helper model)

```dart
/// One selectable `<provider>/<model>` choice surfaced by a host's
/// discovery cache or current config, plus its advertised thinking levels.
@immutable
class ModelChoice {
  const ModelChoice({
    required this.ref,            // canonical "<provider>/<model>"
    required this.provider,
    required this.model,
    this.contextWindow = 0,
    this.maxOutputTokens = 0,
    this.thinkingLevels = const [],
  });

  final String ref;
  final String provider;
  final String model;
  final int contextWindow;
  final int maxOutputTokens;
  final List<String> thinkingLevels;
}

/// Canonical `{model, thinking}` pair for a session or Factory pass.
@immutable
class RouteSpec {
  const RouteSpec({this.model = '', this.thinking = ''});

  final String model;
  final String thinking;

  bool get isEmpty => model.isEmpty && thinking.isEmpty;

  factory RouteSpec.of(Object? raw);
  Map<String, Object?> toJson(); // omits empty keys; {} if empty
  String get label; // e.g. "ollama-cloud/deepseek-v4.1-flash (high)" or "ollama-cloud/deepseek-v4.1-flash"
}

/// Thinking levels offered when a model does not advertise a specific list.
const defaultThinkingLevels = ['off', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max'];

/// Builds sorted, deduplicated ModelChoice entries from ModelsConfig
/// (discovered models unioned with models.{default,fast,reviewer,embedding}
/// and overrides keys).
List<ModelChoice> modelChoicesOf(ModelsConfig config);

/// Returns thinking levels to offer for [modelRef] (model's advertised
/// thinkingLevels if non-empty, else defaultThinkingLevels).
List<String> thinkingLevelsFor(List<ModelChoice> choices, String modelRef);
```

### `app/lib/src/ui/shared/model_picker_sheet.dart` (new shared screen-level sheet, kit-only)

```dart
/// Opens a scrollable kit Sheet containing a `Field` (direct `provider/model`
/// typing + live filter), an optional "Probe providers" button when [onProbe]
/// is supplied, and `Rows` of selectable `RowItem` choices.
/// Returns the chosen `provider/model` string, `''` if cleared (when
/// [allowClear] is true), or `null` if cancelled.
Future<String?> showModelPickerSheet(
  BuildContext context, {
  required String title,
  required String current,
  required List<ModelChoice> choices,
  bool allowClear = false,
  String clearLabel = 'Inherit',
  Future<List<ModelChoice>> Function()? onProbe,
});
```

---

## Task 1: Add `ModelChoice` / `RouteSpec` models and cut `ModelsModel` + `ModelsSection` over to flat slots and sparse overrides

- **Goal:** Build the shared `ModelChoice` / `RouteSpec` / `showModelPickerSheet` helpers and rewrite Settings → *Models and routing* (`ModelsModel` + `ModelsSection`) to edit `Default`, `Fast`, `Reviewer`, `Embedding`, sparse `Overrides` (create/edit/delete), `Keys`, and `Spending`.
- **Files:**
  - `app/lib/src/model/model_choices.dart` (new)
  - `app/test/model/model_choices_test.dart` (new)
  - `app/lib/src/ui/shared/model_picker_sheet.dart` (new)
  - `app/lib/src/model/models_model.dart`
  - `app/lib/src/ui/settings/models_section.dart`
  - `app/lib/src/ui/settings/connections_section.dart` (copy at `L398`)
  - `app/lib/src/ui/settings/placeholder.dart` (copy at `L15`)
  - `app/test/ui/settings_models_test.dart`
  - `app/test/ui/settings_connections_test.dart`
- **Steps:**
  1. Create `app/lib/src/model/model_choices.dart` implementing `ModelChoice`, `RouteSpec`, `defaultThinkingLevels`, `modelChoicesOf`, and `thinkingLevelsFor` per Contracts.
  2. Create `app/lib/src/ui/shared/model_picker_sheet.dart` using ONLY `../kit/kit.dart`, `../tokens.dart`, and `../../model/model_choices.dart`: a `Sheet(scrollable: true)` with a `Field` for direct typing/filtering, optional `Btn('Probe providers', ...)` (calling `onProbe` and updating the filtered list), optional clear action (`allowClear`), and `Rows` of `RowItem(name: c.ref, description: ..., selected: c.ref == current, mono: true)`.
  3. Update `app/lib/src/model/models_model.dart`:
     - Replace `ModelRowKind` with `slot`, `override`, `key`, `capAmount`, `capBehaviour`.
     - Replace `ModelEditor` with `modelPicker`, `overrideEditor`, `amount`, `secret`.
     - Build `slot` rows for `Default`, `Fast` (optional; shows `'Follows default'` when empty), `Reviewer` (optional; shows `'Follows default'` when empty), and `Embedding` (optional; shows `'Not set'` when empty).
     - Build `override` rows from `config.overrides` (sorted by `provider/model`), carrying editable fields (`thinking`, `contextWindow`, `maxOutputTokens`, `toolCalling`, `vision`, `temperature`, `verificationGate`) and a delete/reset action. Support creating a new override row for any `provider/model`.
     - Expose `List<ModelChoice> get choices` and `Future<List<ModelChoice>> probeAllProviders()` calling `client.probeProvider(name)` for each provider then reloading `client.models()`.
     - In `persist(ModelRow)`:
       - `slot` calls `client.setRouting(RoutingUpdate(default_: ..., fast: ..., reviewer: ..., embedding: ...))`.
       - `override` calls `client.setModelOverrides(ModelOverridesUpdate(overrides: {subject: overrideOrNull}))`.
       - `key` and `cap*` stay as today (`setProviderKey`, `saveBudgets`).
     - Route all caught exceptions through `describeFailure(...)`.
  4. Update `app/lib/src/ui/settings/models_section.dart`:
     - Update `_GlobalConfigNote` copy to refer to "Providers, model slots, overrides and caps" (no mention of presets or roles).
     - Map groups: `slot` → `'Models'`, `override` → `'Overrides'`, `key` → `'Keys'`, `cap*` → `'Spending'`.
     - Wire `SectionPage.createLabel: 'Add override'` so users can add a sparse override for any `provider/model`, and render `_ModelDetail` for `modelPicker` (inline `Field` + `Btn('Probe providers')` + `Rows` of `ModelChoice`s) and `overrideEditor` (`Field`s for `context_window` / `max_output_tokens` / `temperature`, `Menu` for `thinking` / `vision` / `tool_calling`, `Btn` for `Remove override`).
  5. Update copy in `connections_section.dart:398` and `placeholder.dart:15`.
  6. Add `app/test/model/model_choices_test.dart` (`modelChoicesOf` deduplication, `RouteSpec.of`/`toJson`, `thinkingLevelsFor`) and update `app/test/ui/settings_models_test.dart` and `app/test/ui/settings_connections_test.dart`.
- **Verify:** `cd app && flutter test test/model/model_choices_test.dart test/ui/settings_models_test.dart test/ui/settings_connections_test.dart test/boundary_test.dart test/design_rules_test.dart` — all pass.
- **Commit:** `dm-5: task 1 — add ModelChoice/RouteSpec and cut Studio Models settings over to flat slots and overrides`

---

## Task 2: Cut Project Defaults, Factory Handoff, and Recovery Retry over to `{model, thinking}`

- **Goal:** Replace profile selection in Project Defaults, Factory Handoff, and Recovery Retry with direct `provider/model` + per-pass thinking controls (`{model, thinking}`), wired through `Shell`, `WorkItemScreen`, `ItemAsks`, and `FloorInspector`.
- **Files:**
  - `app/lib/src/model/handoff_choices.dart`
  - `app/lib/src/model/handoff_model.dart`
  - `app/lib/src/model/project_model.dart`
  - `app/lib/src/model/factory_store.dart`
  - `app/lib/src/model/work_item_model.dart`
  - `app/lib/main.dart`
  - `app/lib/src/ui/project/defaults_tab.dart`
  - `app/lib/src/ui/factory/handoff_sheet.dart`
  - `app/lib/src/ui/factory/recovery_form.dart`
  - `app/lib/src/ui/factory/item_asks.dart`
  - `app/lib/src/ui/factory/work_item_screen.dart`
  - `app/lib/src/ui/floor/floor_inspector.dart`
  - `app/lib/src/ui/shell/shell.dart`
  - `app/test/model/handoff_choices_test.dart`
  - `app/test/model/handoff_model_test.dart`
  - `app/test/model/handoff_wire_test.dart`
  - `app/test/model/project_model_test.dart`
  - `app/test/model/factory_store_test.dart`
  - `app/test/model/support.dart`
  - `app/test/ui/factory/handoff_sheet_test.dart`
  - `app/test/ui/factory/item_asks_test.dart`
  - `app/test/ui/factory/f6_2_e2e_test.dart`
  - `app/test/ui/factory/planning_test.dart`
  - `app/test/ui/project/project_page_test.dart`
  - `app/test/ui/shell/handoff_passthrough_test.dart`
- **Steps:**
  1. In `app/lib/src/model/handoff_choices.dart`:
     - Replace `profiles` / `defaultProfile` / `hasProfile` with `List<ModelChoice> models`, `String defaultModel`, `String reviewerModel`, and `Set<String> configuredProviders` (from `models.providers.keys`), plus `bool hasProviderFor(String modelRef)`.
     - Derive `models = modelChoicesOf(modelsConfig)`, `defaultModel = modelsConfig.models.default_`, `reviewerModel = modelsConfig.models.reviewer.isNotEmpty ? modelsConfig.models.reviewer : modelsConfig.models.default_`.
  2. In `app/lib/src/model/project_model.dart`:
     - Update `ProjectField` (`agentModel`, `implementerRoute`, `reviewerRoute` replacing `agentProfile`, `implementerProfile`, `reviewerProfile`).
     - Update `ProjectDraft` to hold `RouteSpec agentRoute`, `RouteSpec implementerRoute`, `RouteSpec reviewerRoute` (parsed via `RouteSpec.of(settings.routing)` / `factory?.implementerRouting` / `factory?.reviewerRouting` and serialized via `toJson()`, preserving unrelated unknown keys).
     - Update `ProjectModel` setters (`setAgentRoute`, `setImplementerRoute`, `setReviewerRoute`, `reset`).
  3. In `app/lib/src/model/handoff_model.dart`:
     - Update `HandoffField` to `implementerModel`, `implementerThinking`, `reviewerModel`, `reviewerThinking`.
     - Resolve defaults: implementer inherits `projectDefaults.implementerRoute` → `projectDefaults.agentRoute` → `RouteSpec(model: choices.defaultModel)`; reviewer inherits `projectDefaults.reviewerRoute` → `projectDefaults.agentRoute` → `RouteSpec(model: choices.reviewerModel)`.
     - Populate `WorkingDraftContent` with `implementerOverride`, `implementerThinkingOverride`, `reviewerOverride`, `reviewerThinkingOverride`.
     - Populate `FactoryConfig.implementerRouting` / `reviewerRouting` with `RouteSpec(model: ..., thinking: ...).toJson()`.
     - Update `blockers` to require valid `provider/model` on a configured provider (`choices.hasProviderFor(...)`) for both passes.
  4. In `app/lib/src/model/factory_store.dart` and `work_item_model.dart`:
     - Replace `FactoryStore.retry(..., {String? profile})` with `RouteSpec? implementerRoute` (writing `'implementerRouting': implementerRoute.toJson()` when non-empty).
     - Replace `retryProfiles(BridgeClient)` in `work_item_model.dart` with `retryModelChoices(BridgeClient)` returning `Future<List<ModelChoice>>` from `modelChoicesOf(await client.models())`.
  5. In `app/lib/src/ui/project/defaults_tab.dart`:
     - Replace `'Model profile'`, `'Implementer profile'`, `'Reviewer profile'` rows with `'Default model'` (opens `showModelPickerSheet` + thinking `Menu`), `'Implementer pass'`, and `'Reviewer pass'` (displaying `route.label` + inherited/overridden provenance and `Reset`).
  6. In `app/lib/src/ui/factory/handoff_sheet.dart`:
     - Render `Implementer model` (opens `showModelPickerSheet`), `Implementer thinking` (`Menu` over `thinkingLevelsFor(choices.models, implModel)` with `'Default'` first), `Reviewer model`, and `Reviewer thinking`, each preserving the existing `Inherited` / `Overridden` + `Reset` pattern.
  7. In `app/lib/src/ui/factory/recovery_form.dart`, `item_asks.dart`, `work_item_screen.dart`, `floor_inspector.dart`, and `shell.dart`:
     - Update `RecoveryChoice` from `profile` to `RouteSpec route` (`model`, `thinking`), replace `keepProfileLabel` with `keepModelLabel = 'Keep current model'`, update `RecoveryForm` to accept `List<ModelChoice> models` with a model picker button (`showModelPickerSheet`) + thinking `Menu` (enabled when overriding or changing thinking), and thread `List<ModelChoice> models` through `ItemAsks`, `WorkItemScreen`, `FloorInspector`, and `Shell` (calling `retryModelChoices`).
  8. Update all listed unit and widget tests (`handoff_choices_test.dart`, `handoff_model_test.dart`, `handoff_wire_test.dart`, `project_model_test.dart`, `factory_store_test.dart`, `support.dart`, `handoff_sheet_test.dart`, `item_asks_test.dart`, `f6_2_e2e_test.dart`, `planning_test.dart`, `project_page_test.dart`, `handoff_passthrough_test.dart`).
- **Verify:** `cd app && flutter test test/model/ test/ui/factory/ test/ui/project/ test/ui/shell/` — all pass.
- **Commit:** `dm-5: task 2 — move Studio Project Defaults, Handoff, and Recovery Retry to {model, thinking}`

---

## Task 3: Cut Studio Watch Reroutes and `test/support/screens.dart` fixtures over to `{slot, model}`

- **Goal:** Move Studio watch reroute creation/display to `{slot, model}` (`default` | `fast` | `reviewer` → `provider/model`) and update `app/test/support/screens.dart` so every Studio enforcement test (`states_test`, `tooltips_test`, `overflow_test`, `design_rules_test`, `boundary_test`, `contrast_test`) passes.
- **Files:**
  - `app/lib/src/model/watches_model.dart`
  - `app/lib/src/ui/automations/watch_form.dart`
  - `app/lib/src/ui/automations/watches_tab.dart`
  - `app/test/ui/watches_test.dart`
  - `app/test/support/screens.dart`
- **Steps:**
  1. In `app/lib/src/model/watches_model.dart`:
     - Update `WatchChoices` to `{List<String> slots, List<ModelChoice> models}` with `slots = const ['default', 'fast', 'reviewer']` and `models = modelChoicesOf(config)`.
     - Update `WatchesModel.describeOnTrip` to return `'Reroutes ${reroute.slot} to ${reroute.model}'` (falling back to legacy `role`/`preset` only if empty).
  2. In `app/lib/src/ui/automations/watch_form.dart` and `watches_tab.dart`:
     - Replace role/preset selectors with a `Slot` choice row (`['default', 'fast', 'reviewer']`) and a `Model` button opening `showModelPickerSheet(choices: widget.choices.models)`, constructing `RerouteRule(slot: _slot, model: _model)`.
     - Update helper copy from `"Changes the active profile."` to `"Changes the global model slot. Applies to agents started after it fires."`.
  3. In `app/test/support/screens.dart`:
     - Update `_watchesFixture` (`L566`) and `_overview` (`L481`) to `RerouteRule(slot: 'default', model: 'ollama-cloud/deepseek-v4.1-flash')`.
     - Update `_settingsModels` (`L1248-1270`) to build `ModelsConfig` using `models: ModelSlots(...)`, `overrides: {...}`, and `discovered: {...}` (zero reliance on deprecated `presets`/`profiles`).
     - Update Work item fixture (`L2154`) to pass `models: const [ModelChoice(...)]` and Project fixture (`L2295`) to use `'routing': {'model': 'ollama-cloud/deepseek-v4.1-flash'}`.
  4. Update `app/test/ui/watches_test.dart`.
- **Verify:** `cd app && flutter test` — the entire Flutter test suite (`design_rules_test`, `boundary_test`, `tooltips_test`, `states_test`, `overflow_test`, `contrast_test`, `fonts_test`, `client/`, `model/`, `ui/`) passes.
- **Commit:** `dm-5: task 3 — move Studio Watch Reroutes and screen fixtures to {slot, model} and direct models`

---

## Final Verification

```bash
cd app && flutter test
cd app && flutter build web --base-href / --no-web-resources-cdn --output ../share/marshal/studio
```

Expected outcome: every Flutter test passes, zero design-rule or boundary violations, and the web Studio bundle builds cleanly with no CDN URLs.