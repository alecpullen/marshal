# Implementation Plan: Studio Recipes Authoring, Input Runner, and Backend Validation

Follow `AGENTS.md` and `docs/studio-flutter/design-system.md`. Keep `web/` standard-library only (`TestWebIsStdlibOnly`), keep `app/lib/src/ui/` strictly on `../kit/kit.dart` and `../tokens.dart` (no Material/Cupertino, no `client/` imports), and keep `app/lib/src/model/` free of `dart:io` and browser APIs.

---

### Task 1: Fix backend recipe HTTP validation, canonical PUT response, and `lastJSONBlock` parsing

**Files:**
- `web/bridge/recipes_http.go`
- `web/bridge/reciperun.go`
- `web/bridge/recipes_test.go`
- `web/bridge/reciperun_test.go`

**Changes:**
1. In `web/bridge/recipes_http.go`:
   - In `recipePut` (lines 45-50): after `s.fleet.recipes.Put(rec)` succeeds, read back the canonical stored recipe with `stored, err := s.fleet.recipes.Get(rec.Name)` (if `err != nil`, call `writeErr(w, err)` and return) and write `stored` in `writeJSON(w, http.StatusOK, stored)`.
   - In `recipeRun` (lines 98-103): add an `else` branch for `body.RepoID != ""` that checks `if _, ok := s.fleet.ws.Repo(body.RepoID); !ok` and responds `writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown repo: " + body.RepoID})` before calling `s.fleet.RunRecipe`.
2. In `web/bridge/reciperun.go`:
   - Update `lastJSONBlock(text string) (string, bool)` (lines 298-312) so it finds the last terminated fenced block whose opening fence is ```` ``` ```` followed by optional spaces/tabs, case-insensitive `json` (`strings.EqualFold(info, "json")`), optional spaces/tabs, and `\n` (trimming optional `\r`). Ensure fences like ```` ```jsonl ```` or ```` ```javascript ```` do not match, and an unterminated trailing fence still falls back to an earlier complete block.
3. Add Go unit tests:
   - In `web/bridge/recipes_test.go`: verify `PUT /api/recipes/{name}` with a legacy mode spelling (e.g. `mode: "yolo"`) returns the canonicalized `mode`/`auto` in the HTTP response body, and verify `POST /api/recipes/{name}/run` with an unknown `repoId` returns `400 Bad Request`.
   - In `web/bridge/reciperun_test.go`: test `lastJSONBlock` with ```` ```json ````, ```` ```JSON ````, ```` ``` json ````, `\r\n` newlines, non-json fences (`jsonl`, `javascript`), and trailing unterminated fence fallback.

**Verify:**
```bash
go test ./web/bridge -run "TestRecipe|TestLastJSONBlock|TestParseRecipeOutput|TestWebIsStdlibOnly" -v
```

---

### Task 2: Return `agentId` from `BridgeClient.runRecipe` and extend `RecipesModel`

**Files:**
- `app/lib/src/client/bridge_client.dart`
- `app/lib/src/model/recipes_model.dart`
- `app/test/ui/automations_test.dart` (or dedicated model unit tests in `app/test/model/recipes_model_test.dart`)

**Changes:**
1. In `app/lib/src/client/bridge_client.dart`:
   - Update `runRecipe(String name, RecipeRun run)` (lines 630-631) to return `Future<String>`: send `POST /api/recipes/${Uri.encodeComponent(name)}/run` with body `run` via `_send(...)` and return `_object(response)['agentId'] as String? ?? ''` (handling an empty or non-object body gracefully only if empty, otherwise parsing JSON).
2. In `app/lib/src/model/recipes_model.dart`:
   - Re-export `Recipe`, `RecipeInput`, `RecipeLimits`, `RecipeRun`, and `Repo` from `../client/contract.g.dart`.
   - Add `static Recipe blank()` returning a new recipe with `name: ''`, `kind: 'prompt'`, `mode: 'act'`, `prompt: ''`, `output: 'none'`.
   - Add `List<String> _projects` (initialized from optional `List<String> projects = const []` on both constructors) and `List<Repo> _repos` (initialized from optional `List<Repo> repos = const []` on `RecipesModel.fixture`, and loaded from `bridge.repos()` in `fetch()` catching `repos()` errors independently so a failing repos endpoint never blocks loading recipes).
   - Expose `List<String> get projects`, `List<Repo> get repos`, and `void setProjects(List<String> next)` (updating `_projects` and notifying listeners when the list changes).
   - Track whether the currently open detail started as a new recipe (`bool _creatingItem = false`, set in `@override void edit(Recipe item)` from `isNew(item)` and cleared on `cancel()`/`save()`). Update `persist(Recipe recipe)` to reject an empty trimmed `recipe.name` and, when `_creatingItem && items.any((held) => held.name == recipe.name)`, throw a clear `FormatException` (`A recipe named "${recipe.name}" already exists.`) so creating a recipe can never silently overwrite an existing one, while keeping the built-in guard.
   - Update `run(...)` to accept `{String project = '', String repoID = '', String ref = '', Map<String, String> inputs = const {}}` and return `Future<String>` from `_requireBridge().runRecipe(...)`.

**Verify:**
```bash
cd app && flutter test test/boundary_test.dart
```

---

### Task 3: Upgrade `RecipesTab` authoring form, input runner, target selector, and `AutomationsPlace` / `main.dart` wiring

**Files:**
- `app/lib/src/ui/automations/recipes_tab.dart`
- `app/lib/src/ui/automations/automations_place.dart`
- `app/lib/main.dart`
- `app/test/support/screens.dart`

**Changes:**
1. In `app/lib/src/ui/automations/recipes_tab.dart`:
   - Add optional `final ValueChanged<String>? onOpenAgent;` to `RecipesTab` and `_RecipeForm`.
   - Pass `createLabel: 'New recipe'`, `blank: RecipesModel.blank`, and `detailTitle: (recipe) => recipe.name.isEmpty ? 'New recipe' : _name(recipe)` to `SectionPage<Recipe>`.
   - Add `static void create(BuildContext context, RecipesModel model, {ValueChanged<String>? onOpenAgent})` calling `openSectionDetail<Recipe>(...)` with `RecipesModel.blank()` and title `'New recipe'` (mirroring `SchedulesTab.create`).
   - In `_RecipeForm`:
     - Preserve `widget.recipe.routing`, `workspace`, `builtin`, and `diagnostic` across edits.
     - **Authoring section** (all editing controls disabled/read-only when `_builtin`; snapshot `late final bool _creating = widget.model.isCreating;` in `initState` so typing an existing name never flips the form out of create mode mid-keystroke):
       - When `_creating`: show `Field(label: 'Name', hint: 'nightly-gate', mono: true, ...)` with an inline `error` if the typed name already exists in `widget.model.items`.
       - `Title` (`Field`), `Description` (`Field`), `Prompt` (`Field.multiline`).
       - `Kind` selector (`prompt`, `sdd`, `swarm`) using `Btn.primary` for the selected option and `Btn` for the others (matching `watch_form.dart`'s button-row pattern).
       - `Mode` selector (`act`, `ask`, `plan`) plus an `Auto` toggle (`On` / `Off`, shown when `mode == 'act'`, matching `canonicalModeTuple`).
       - `Output` selector (`none`, `review-findings`, `ci-result`).
       - `Limits`: `Time limit, in minutes` and `Spend limit, in dollars` `Field`s (invalid non-negative numbers show inline `error` and keep limits clean when blank).
       - `Inputs` editor: for each declared `RecipeInput`, render its `Name`, `Label`, `Required` toggle (`Btn`), and `Remove` button (`Btn('Remove')`); when `!_builtin`, render an `Add input` `Btn`.
     - **Run section** (hidden while `_creating` since an unsaved recipe cannot be run yet; available for both built-ins and saved user recipes):
       - For every `RecipeInput` in `widget.recipe.inputs`, maintain a `TextEditingController` (synced safely in `didUpdateWidget` and disposed in `dispose`) and render a `Field` labelled with `(input.label?.isNotEmpty ?? false) ? input.label! : input.name` (plus `' (required)'` when `input.required == true`). Validate that all required inputs are non-empty before calling `model.run`, setting `_error` inline if any is missing.
       - Target mode selector (`Project` vs `Repository` when `model.repos.isNotEmpty`, defaulting to `Project`):
         - `Project` mode: if `model.projects.isNotEmpty`, offer a `Menu` picker over `model.projects` (pre-selecting the first project if empty, or letting the user pick/type in the `Project to run it in` `Field`).
         - `Repository` mode: offer a `Menu` picker over `model.repos` plus a `Ref` `Field` (`hint: 'main'`).
       - When `_run()` succeeds, store `_lastAgentId` from `await widget.model.run(...)`. Display the confirmation note AND, if `_lastAgentId != null && _lastAgentId!.isNotEmpty && widget.onOpenAgent != null`, show a `Btn('Open agent', onTap: () => widget.onOpenAgent!(_lastAgentId!))`.
     - Keep Copy (`Copy it as` / `Copy it`, hidden while creating) and Delete (`Delete this recipe` with `ConfirmAction`, hidden for built-ins and while creating).
2. In `app/lib/src/ui/automations/automations_place.dart`:
   - Update `hasOwnNew` (line 107) to `_tab == 1 || _tab == 2 || _tab == 3` so Recipes draws its own `New recipe` header button instead of the generic `New automation` dropdown.
   - Update the `Recipe` `MenuChoice` in `AutomationsPlace` (lines 132-136) to describe `'A saved prompt, with its inputs and limits'` and invoke `widget.onNew?.call(3, context)` (falling back to `_select(3)` only if `widget.onNew == null`).
3. In `app/lib/main.dart`:
   - Pass `projects: _rootsOf(host)` to `RecipesModel` inside `_Automations`.
   - In `_Sections._projectsChanged()`, also call `_automations.of(name).recipes.setProjects(_rootsOf(name))`.
   - In `_Sections.automations(...)`, pass `onOpenAgent: (id) => _open?.call(Place(PlaceKind.thread, host: host, id: id))` to `RecipesTab`, and add `case 3: RecipesTab.create(context, models.recipes, onOpenAgent: (id) => _open?.call(Place(PlaceKind.thread, host: host, id: id)));` to `onNew`.
4. Check `app/test/support/screens.dart`: update `_recipesFixture()` if needed so the Recipes fixture has realistic inputs/limits for gallery/states/overflow checks without breaking existing tests.

**Verify:**
```bash
cd app && flutter test test/design_rules_test.dart test/tooltips_test.dart test/states_test.dart test/overflow_test.dart test/boundary_test.dart
```

---

### Task 4: Update and expand Flutter tests for Recipes

**Files:**
- `app/test/ui/automations_test.dart`

**Changes:**
1. Update existing tests affected by the new fields/create flow:
   - In `'a built-in recipe is copy only'`, use label-based field lookup for `'Copy it as'` instead of positional `EditableText.at(3)`.
   - Update `'New automation'` Recipe test to verify selecting `Recipe` invokes `onNew` with tab `3` and opens the `'New recipe'` form (with `Save` enabled after filling Name and Prompt).
2. Add widget tests covering:
   - Creating a new recipe from `New recipe` with name, title, description, kind, mode, output, limits, declared input, and prompt sends `PUT /api/recipes/<name>` with the full payload and stores it in `RecipesModel`.
   - Running a built-in recipe with a required input refuses with an inline error when the input is blank, sends `POST /api/recipes/<name>/run` with the filled `inputs` map and selected project (and a second case with `repoId` + `ref`), and renders an `Open agent` button that calls `onOpenAgent` with the returned `agentId`.

**Verify:**
```bash
go test ./web/bridge/...
cd app && flutter test
```
