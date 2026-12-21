# Studio Schedules UI: fix schedule creation, target/recipe/inputs pickers, and live observability

**Factory key** `studio-cron-2-studio-ui`
**Authored against** `origin/main` at `29ded43f3`.
**Depends on** `studio-cron-1-backend`.

## Problem

In Studio (`app/lib/src/ui/automations/schedules_tab.dart`), the Schedules tab
is currently broken for creating new schedules and lacks basic observability:

1. **Creating any new schedule always fails.**
   `_ScheduleForm` (`schedules_tab.dart:171-202`) only renders `Name`, `Recipe`,
   and `Cron, in UTC`. It has no fields for `project`, `repoID`, `ref`, or
   recipe `inputs`. `SchedulesModel.blank()` leaves all four null, so clicking
   Save always hits `POST /api/schedules` → `validateSchedule` → `400 Bad Request`
   (`project root "" must be an absolute path`).
2. **No recipe picker or declared input fields.**
   Recipe is a bare text field with no way to browse available recipes from
   `RecipesModel`, and recipes with declared `Recipe.inputs` (especially
   `required: true` inputs) cannot be configured at all.
3. **Missing run visibility & navigation.**
   `Schedule` exposes `lastRun`, `lastRunAgent`, `lastResult`, and (from
   `studio-cron-1-backend`) `timezone`, `nextRun`, and `diagnostic`, yet
   `SchedulesTab` hides `lastRun`, `lastRunAgent`, `nextRun`, `timezone`, and
   `diagnostic`, and does not refresh when `Run it now` starts or when a
   `DeltaSchedules` SSE event arrives.

## Decisions

### D1 — Complete the schedule form with target, recipe picker, dynamic inputs, and timezone

Extend `SchedulesTab` and `_ScheduleForm` using **only kit components** from
`app/lib/src/ui/kit/kit.dart` and tokens from `app/lib/src/ui/tokens.dart`:

- **Target selector (`ChoiceRow` / `Segments`):**
  - Mode 1: **Local project** — select from the host's projects (supplied via
    `List<ProjectStatus>` or project paths from `FleetStore.projects(host: host)`,
    with a fallback text `Field` when entering a custom path or when the list is
    empty). Clears `repoID`/`ref` when chosen.
  - Mode 2: **Registered repo** — select from the host's registered repos
    (loaded lazily via `SchedulesModel.repos()` → `BridgeClient.repos()`, with
    optional `Ref` text `Field` e.g. `main`). Clears `project` when chosen.
  - Default a newly created schedule to the host's current/first project when
    one exists so a user can create a valid schedule immediately.
- **Recipe selector (`Menu` or `ChoiceRow` + fallback):**
  - Read available recipes from `RecipesModel` (passed in alongside
    `SchedulesModel` from `main.dart`, optional so existing unit tests and
    fixtures continue to work with zero boilerplate).
  - Show recipe name/title and short description in a `Menu` picker (falling
    back to a `Field` if no recipes list is supplied).
- **Dynamic recipe `inputs`:**
  - When the selected recipe declares `inputs`, render one `Field` per
    `RecipeInput` using `input.label ?? input.name` (marking required inputs
    clearly in the label/hint), reading/writing `Schedule.inputs`.
  - When switching recipes, drop stale input keys not declared by the newly
    chosen recipe so `render()` does not reject unknown inputs.
- **Cron & Timezone:**
  - Keep the `Cron` `Field` (monospace, hint `0 9 * * MON-FRI` or `@daily`).
  - Add a `Timezone` `Field` (or quick-choice chips `UTC` / browser local TZ /
    custom IANA zone, hint `UTC or Australia/Sydney`).

### D2 — Surface `nextRun`, `lastRun`, `diagnostic`, and "Open last run"

- **Row (`RowItem`):**
  - When `schedule.diagnostic` is non-empty, surface a clear warning in the row
    description/value (e.g. prefix or `Needs attention`).
  - Show recipe, cron (+ timezone if non-UTC), and target basename in
    `_about(schedule)`.
- **Detail sheet (`_ScheduleForm`):**
  - If `schedule.diagnostic` is non-empty, show a `Box(tone: BoxTone.failing)`
    warning banner explaining the problem.
  - For saved schedules, show a compact status summary (using kit `Label`/`Text`
    and `tokens.dart`):
    - **Next run:** formatted `schedule.nextRun` (when enabled and non-empty),
      or `Paused`.
    - **Last run:** formatted `schedule.lastRun` and `schedule.lastResult`.
    - **Open last run** button (`Btn`) when `schedule.lastRunAgent` is
      non-empty, invoking an optional `void Function(String agentId)? onOpenAgent`
      callback wired in `main.dart` to open that agent's thread in the Studio.
- **Live refresh:**
  - After `Run it now` succeeds, call `model.load()` so `lastRun`,
    `lastRunAgent`, and `lastResult` update immediately.
  - Wire `FleetStore`'s `DeltaSchedules` notification in `main.dart` to call
    `models.schedules.load()` when the Schedules tab/model is loaded (without
    clobbering an open unsaved edit — `SectionModel.load()` with `followsRows => true`
    updates unedited open details cleanly and never overwrites unsaved edits).

## Constraints

- Follow `docs/studio-flutter/design-system.md` strictly:
  - Build screens only from `app/lib/src/ui/kit/kit.dart` and
    `app/lib/src/ui/tokens.dart`. No Material/Cupertino imports in `ui/`.
  - `model/` never imports `dart:io`, browser APIs, or UI widgets.
  - `ui/` never imports `client/`.
  - Every unlabelled control has a tooltip (`tooltips_test.dart`).
  - All states (`loading`, `empty`, `stale`, `error`, `unavailable`) continue to
    pass `states_test.dart`, `overflow_test.dart`, `design_rules_test.dart`, and
    `boundary_test.dart`.
- Update `app/test/support/screens.dart` fixtures with realistic target,
  `timezone`, `nextRun`, `lastRun`, `lastRunAgent`, and `diagnostic` coverage.