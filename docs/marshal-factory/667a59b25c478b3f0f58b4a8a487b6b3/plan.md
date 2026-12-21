# Studio Schedules UI: fix schedule creation, target/recipe/inputs pickers, and live observability — plan

**Factory key** `studio-cron-2-studio-ui`
**Needs** `key:studio-cron-1-backend`.
**Not alongside** None.
**Spec** `06-studio-cron-ui-spec.md` (included as this submission's spec).
**Authored against** `origin/main` at `29ded43f3`.
**Executed as** one commit per task, `studio-cron-2: task N — <title>`.

**Goal** Make creating and editing schedules work end-to-end in the Studio
(target project/repo + ref, recipe picker, dynamic recipe inputs, timezone) and
surface `nextRun`, `lastRun`, `diagnostic`, "Open last run", and live SSE
refresh in `SchedulesTab`.

**Tech stack** Flutter / Dart (`app/lib/src/model/`, `app/lib/src/ui/automations/`,
`app/lib/main.dart`, `app/test/`).

Read `AGENTS.md`, `docs/studio-flutter/design-system.md`,
`app/lib/src/model/schedules_model.dart`,
`app/lib/src/ui/automations/schedules_tab.dart`,
`app/lib/src/ui/automations/automations_place.dart`,
`app/lib/main.dart` (lines 1470–1530), `app/test/ui/automations_test.dart`, and
`app/test/support/screens.dart` before editing.

## Global constraints

- Build UI exclusively from `app/lib/src/ui/kit/kit.dart` and
  `app/lib/src/ui/tokens.dart` (no Material/Cupertino imports in `ui/`, no
  `client/` imports in `ui/`, no `dart:io` in `model/`).
- Every unlabelled control has a `Tip` tooltip.
- All Studio enforcement tests must pass:
  `design_rules_test.dart`, `tooltips_test.dart`, `states_test.dart`,
  `overflow_test.dart`, `boundary_test.dart`, and `ui/automations_test.dart`.

## Review focus

- Creating a new schedule in Studio populates a valid `project` (or `repoID` +
  `ref`), lets the user pick a recipe from `RecipesModel`, renders fields for
  every declared `RecipeInput`, and saves cleanly via `POST /api/schedules`.
- Switching recipes drops stale input keys from the previous recipe; switching
  target mode between Local project and Registered repo clears the other
  target's fields.
- Saved schedules show `nextRun`, `lastRun`, `lastResult`, `diagnostic` (when
  present), and an "Open last run" button when `lastRunAgent` is set.
- `Run it now` and `DeltaSchedules` refresh the list without clobbering an open
  unsaved edit.

## Task 1 — Extend `SchedulesModel` with repo listing, default project support, and live reload

**Files**
- `app/lib/src/model/schedules_model.dart`
- `app/lib/src/model/fleet_store.dart`
- `app/test/model/schedules_model_test.dart` (new)

- [ ] Add failing unit tests in `app/test/model/schedules_model_test.dart`:
  - `blank(project: '/home/u/app')` pre-populates `project` while keeping `id`
    empty.
  - `repos()` returns the bridge's registered repos (and returns `const []` on a
    fixture model).
  - `runNow(schedule)` posts `/api/schedules/{id}/run` and refreshes the list so
    updated `lastRun`/`lastRunAgent`/`lastResult` appear in `items`.
  - `refreshIfLoaded()` reloads when `items` were already fetched and preserves
    any unsaved `editing` state.
- [ ] Export `Repo` (or a small model-layer summary) through
  `app/lib/src/model/schedules_model.dart` so `ui/` never imports `client/`.
- [ ] Update `SchedulesModel.blank({String? project})` to accept an optional
  default project root.
- [ ] Override `@override bool get followsRows => true;` on `SchedulesModel`
  (leveraging `SectionModel`'s built-in `_followHeld()` so reloading after
  `runNow` or `DeltaSchedules` updates an open unedited detail sheet live while
  never overwriting an unsaved edit or a new schedule being created).
- [ ] Add `Future<List<Repo>> repos()` and `Future<void> refreshIfLoaded()` on
  `SchedulesModel`, and trigger a refresh after `runNow` completes.
- [ ] Ensure `FleetStore` exposes a clean listenable/callback for
  `DeltaKind.deltaSchedules` (per host) so `main.dart` can invoke
  `models.schedules.refreshIfLoaded()`.
- **Verify** `cd app && flutter test test/model/schedules_model_test.dart test/model/fleet_store_test.dart test/boundary_test.dart`

## Task 2 — Update `SchedulesTab` and `_ScheduleForm` with target, recipe picker, inputs, timezone, and run status

**Files**
- `app/lib/src/ui/automations/schedules_tab.dart`
- `app/lib/main.dart`
- `app/test/ui/automations_test.dart`
- `app/test/support/screens.dart`

- [ ] Add failing widget tests in `app/test/ui/automations_test.dart`:
  - Creating a new schedule with a selected local project, picked recipe with a
    required input (`since`), cron, and timezone sends a valid `POST /api/schedules`
    body containing `project`, `recipe`, `inputs: {"since": "1d"}`, `cron`, and
    `timezone`.
  - Switching target mode to "Registered repo" clears `project` and sends
    `repoId` and `ref`.
  - Switching recipes drops stale input keys not declared by the new recipe.
  - A saved schedule with `diagnostic`, `nextRun`, `lastRun`, and `lastRunAgent`
    renders the diagnostic banner, next/last run metadata, and an "Open last run"
    button that calls `onOpenAgent(schedule.lastRunAgent!)`.
- [ ] Extend `SchedulesTab` constructor and `SchedulesTab.create` with optional
  parameters (preserving backward compatibility for existing callers/tests):
  - `List<String> projects = const []` (or host project roots)
  - `RecipesModel? recipes`
  - `void Function(String agentId)? onOpenAgent`
- [ ] Update `_ScheduleForm` in `app/lib/src/ui/automations/schedules_tab.dart`
  using only kit components (`Field`, `Btn`, `Menu`, `ChoiceRow`/`Segments`,
  `Box`, `Label`, `Tokens`):
  - Target mode toggle (`Local project` / `Registered repo`), project picker/field
    and repo picker + `Ref` field.
  - Recipe picker (`Menu` populated from `recipes?.items`, with text `Field`
    fallback when `recipes` is null or empty) that triggers `recipes.load()` on
    open if not yet loaded.
  - Dynamic `Field` rows for every `RecipeInput` declared by the selected recipe
    (labeling required inputs clearly) writing into `Schedule.inputs`.
  - `Cron` (`mono: true`) and `Timezone` fields (hint `UTC or Australia/Sydney`).
  - Diagnostic `Box(tone: BoxTone.failing)` when `schedule.diagnostic` is
    non-empty.
  - Saved-schedule run summary (`Next run`, `Last run`, `Last result`) and
    `Open last run` button when `schedule.lastRunAgent` is non-empty and
    `onOpenAgent != null`.
- [ ] Wire `projects`, `models.recipes`, `onOpenAgent`, and `DeltaSchedules`
  refresh for `SchedulesTab` and `SchedulesTab.create` in `app/lib/main.dart`
  (lines 1497–1525).
- [ ] Update `_schedulesFixture()` in `app/test/support/screens.dart` to include
  project/repo targets, timezone, `nextRun`, `lastRun`, `lastRunAgent`, and a
  diagnostic example.
- **Verify** `cd app && flutter test test/ui/automations_test.dart test/design_rules_test.dart test/tooltips_test.dart test/states_test.dart test/overflow_test.dart test/boundary_test.dart`