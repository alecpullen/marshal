# Studio Recipes: Authoring, Input Runner, and Backend Validation

## Problem

Recipes in Marshal Studio (`web/bridge/recipes*.go`, `app/lib/src/model/recipes_model.dart`, `app/lib/src/ui/automations/recipes_tab.dart`) are currently unusable for built-ins and severely limited for user-defined recipes:

1. **Every built-in recipe fails to run from Studio.** All four built-in recipes (`review-pr`, `fix-ci`, `summarize-changes`, `update-deps` in `web/bridge/recipes_builtin.go`) declare at least one `Required: true` input (`pr`, `check`, `since`, `ecosystem`). `_RecipeForm` in `app/lib/src/ui/automations/recipes_tab.dart` renders zero input fields and always sends `inputs: const {}`, causing `POST /api/recipes/{name}/run` to fail with `400 Bad Request` (`input "..." is required`).
2. **Incomplete run target and discarded agent ID.** `_RecipeForm` only offers a bare text `Field` (`Project to run it in`) with no project picker and no option to target a registered repository + ref (`repoId`/`ref`). Furthermore, `BridgeClient.runRecipe` (`app/lib/src/client/bridge_client.dart:630-631`) and `RecipesModel.run` (`app/lib/src/model/recipes_model.dart:59-66`) return `Future<void>`, discarding the `{"agentId": id}` body that `POST /api/recipes/{name}/run` returns (`web/bridge/recipes_http.go:111`), leaving no way to jump straight to the spawned agent.
3. **Crippled authoring in Studio.** `RecipesTab` has no create flow (`createLabel`/`blank` omitted from `SectionPage`, and `AutomationsPlace` only navigates to the tab instead of opening a new recipe form). `_RecipeForm` only edits `Title` and `Prompt`, leaving `description`, `kind` (`prompt`/`sdd`/`swarm`), `mode`/`auto`, `inputs`, `limits` (`maxMinutes`/`maxUsd`), and `output` (`none`/`review-findings`/`ci-result`) uneditable. Because `Recipe.Validate()` rejects any `{{param}}` not declared in `inputs`, adding a placeholder in Studio's prompt editor is impossible.
4. **Backend edge cases:**
   - `recipePut` (`web/bridge/recipes_http.go:45-50`) echoes the raw decoded `rec` instead of returning the canonicalized stored recipe written by `RecipeStore.Put` (which normalizes legacy `mode`/`auto` spellings and clears `diagnostic`).
   - `recipeRun` (`web/bridge/recipes_http.go:98-103`) validates `ValidateProjectRoot(body.Project)` when `body.RepoID == ""`, but does not validate that `body.RepoID` exists in `s.fleet.ws.Repo(body.RepoID)` before invoking `RunRecipe`, deferring an unknown-repo error into late spawn handling instead of returning an immediate `400 Bad Request`.
   - `lastJSONBlock` (`web/bridge/reciperun.go:298-312`) only searches for exact lowercase ```` ```json ````, missing valid model output formatted as ```` ```JSON ```` or ```` ``` json ```` (or with `\r\n` line endings).

## Goals & Decisions

1. **Backend correctness (stdlib-only under `web/bridge/`):**
   - `recipePut` returns the canonicalized recipe read back from `s.fleet.recipes.Get(rec.Name)` after `s.fleet.recipes.Put(rec)` succeeds.
   - `recipeRun` validates `if _, ok := s.fleet.ws.Repo(body.RepoID); !ok` when `body.RepoID != ""` and responds `400 Bad Request` (`unknown repo: <id>`).
   - `lastJSONBlock` parses the last terminated fenced block whose opening fence is ```` ``` ```` followed by optional horizontal whitespace, case-insensitive `json`, optional horizontal whitespace, and a newline (`\n` or `\r\n`), without matching prefixes like `jsonl` or `javascript`.
2. **Client & model (`app/lib/src/client/bridge_client.dart`, `app/lib/src/model/recipes_model.dart`):**
   - `BridgeClient.runRecipe` parses `{"agentId": ...}` from the `202 Accepted` response and returns `Future<String>` (empty string if absent). No `web/bridge/contract/` schema change is required.
   - `RecipesModel` exports `Recipe`, `RecipeInput`, `RecipeLimits`, `RecipeRun`, and `Repo` so `ui/` stays off `client/`.
   - `RecipesModel.blank()` builds a fresh user recipe (`name: ''`, `kind: 'prompt'`, `mode: 'act'`, `prompt: ''`, `output: 'none'`).
   - `RecipesModel` tracks the host's projects (`projects` constructor param + `setProjects(List<String>)`) and loads registered repositories (`bridge.repos()`) during `fetch()` (with graceful fallback to empty list if `repos()` fails, and `repos` parameter on `RecipesModel.fixture(...)`).
   - `RecipesModel.run(...)` accepts `{String project = '', String repoID = '', String ref = '', Map<String, String> inputs = const {}}` and returns `Future<String>` (`agentId`).
3. **Studio Recipes UI (`app/lib/src/ui/automations/recipes_tab.dart`, `automations_place.dart`, `app/lib/main.dart`):**
   - Strictly built from `app/lib/src/ui/kit/kit.dart` and `app/lib/src/ui/tokens.dart` (no Material/Cupertino imports, no raw colors/numbers, tooltips on any unlabelled controls).
   - `RecipesTab` supports creating a new recipe (`createLabel: 'New recipe'`, `blank: RecipesModel.blank`, `static void create(...)`) and accepts optional `ValueChanged<String>? onOpenAgent`.
   - `AutomationsPlace` treats Recipes (`_tab == 3`) as having its own New action (`hasOwnNew = _tab == 1 || _tab == 2 || _tab == 3`), and the `Recipe` choice in Bots' `New automation` menu calls `widget.onNew?.call(3, context)`.
   - `_RecipeForm` lets users author every core field when `!_builtin`:
     - `Name` (editable only while creating a new recipe, matching `[a-z0-9][a-z0-9-]{0,40}`), `Title`, `Description`.
     - `Kind` (`prompt`, `sdd`, `swarm`), `Mode` (`act`, `ask`, `plan`) with `Auto` toggle when `mode == 'act'`, and `Output` (`none`, `review-findings`, `ci-result`).
     - `Limits`: `Time limit, in minutes` and `Spend limit, in dollars` (validated as non-negative integer/number on edit/save; blank clears the limit).
     - `Inputs` editor: list declared inputs with `Name`, `Label`, `Required` toggle, `Remove` button, and an `Add input` button.
     - `Prompt` (`Field.multiline`).
     - Built-in recipes keep all authoring fields read-only/disabled and `Save` disabled; Copy and Run remain available.
   - `_RecipeForm` Run section:
     - Renders one `Field` per declared input in `recipe.inputs` (showing label or name, marking required inputs, and validating required values before sending).
     - Lets the user run against a **Project** (picker `Menu` over `model.projects` when available, plus path `Field`) or a **Repository** (picker `Menu` over `model.repos` when available, plus `Ref` `Field`).
     - On success, shows the started note and an `Open agent` `Btn` calling `onOpenAgent(agentId)` when `onOpenAgent != null && agentId.isNotEmpty`.
   - `app/lib/main.dart` passes `projects: _rootsOf(host)` into `RecipesModel`, keeps it updated in `_projectsChanged()`, wires `onOpenAgent: (id) => _open?.call(Place(PlaceKind.thread, host: host, id: id))`, and handles `case 3` in `AutomationsPlace.onNew`.

## Non-Goals

- Changing the on-disk recipe JSON schema or adding new fields to `web/bridge/contract/recipes.go`.
- Adding a raw JSON routing override editor to `_RecipeForm` (existing `recipe.routing` is preserved untouched across edits).
- Editing built-in recipes in place (built-ins remain copy-only).

## Verification

- `go test ./web/bridge/...` passes, including `TestWebIsStdlibOnly` and new tests for canonical `PUT` responses, unknown `repoId` rejection, and case-insensitive/whitespace-tolerant `lastJSONBlock`.
- `cd app && flutter test` passes, including `test/ui/automations_test.dart`, `test/boundary_test.dart`, `test/design_rules_test.dart`, `test/tooltips_test.dart`, `test/states_test.dart`, and `test/overflow_test.dart`.
