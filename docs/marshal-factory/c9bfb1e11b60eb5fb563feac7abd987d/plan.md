# Studio cron scheduler: reliability, restart recovery, live updates, and richer cron — plan

**Factory key** `studio-cron-1-backend`
**Needs** None.
**Not alongside** None.
**Spec** `05-studio-cron-backend-spec.md` (included as this submission's spec).
**Authored against** `origin/main` at `29ded43f3`.
**Executed as** one commit per task, `studio-cron-1: task N — <title>`.

**Goal** Harden the Studio cron scheduler backend (minute-aligned ticks,
fleet-cancellable run context, bounded drain catch-up, startup reconciliation of
stuck `"running"` schedules, live `DeltaSchedules` SSE events) and enrich cron +
API responses with IANA timezones, named weekdays/months, `@monthly`/`@yearly`/
`@midnight`, computed `nextRun`, and `diagnostic`.

**Tech stack** Go (`web/bridge`, `web/bridge/contract`, stdlib only) + Dart
contract regeneration (`app/lib/src/client/contract.g.dart`, `fleet_store.dart`).

Read `AGENTS.md`, `web/bridge/schedules.go`, `web/bridge/schedules_test.go`,
`web/bridge/cron.go`, `web/bridge/cron_test.go`, `web/bridge/contract/schedules.go`,
`web/bridge/contract/stream.go`, and `app/lib/src/model/fleet_store.dart` before
editing.

## Global constraints

- `web/` is standard library only (`TestWebIsStdlibOnly`).
- Wire changes regenerate `app/lib/src/client/contract.g.dart`
  (`go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`).
- Schedules saved before this change (no `timezone`) default to UTC and keep
  identical behavior.
- Tests use injected clocks (`clock func() time.Time`), never wall-clock sleeps.

## Review focus

- `Cron.NextIn` handles UTC, named IANA timezones, and DST spring-forward /
  fall-back transitions cleanly without looping or skipping indefinitely.
- Short drains (`<= 5m`) still retain one due fire (existing drain tests pass);
  long drains (`> 5m`) advance `lastTick` instead of firing a thundering herd.
- A schedule left in `LastResult == "running"` across daemon restart is
  reconciled to `"interrupted: daemon restarted"` on `StartScheduler`.
- `GET /api/schedules` returns computed `nextRun` (omitted when disabled or
  invalid) and `diagnostic` (when recipe/repo/cron/timezone is broken), without
  persisting those transient fields to `fleet.json`.
- `DeltaSchedules` is emitted on save, delete, and run status updates, and
  `app/lib/src/model/fleet_store.dart` handles the new `DeltaKind` cleanly.

## Task 1 — Enrich `cron.go` with named weekdays/months, aliases, and timezone-aware `NextIn`

**Files**
- `web/bridge/cron.go`
- `web/bridge/cron_test.go`

- [ ] Add failing tests in `web/bridge/cron_test.go`:
  - `TestParseCronNamesAndAliases`: `@midnight`, `@monthly`, `@yearly`,
    `@annually`, `0 9 * * MON-FRI`, `0 8 1 JAN,JUL *`, case-insensitive names
    (`mon-fri`), and rejection of invalid names.
  - `TestCronNextInTimezoneAndDST`: schedule `0 9 * * MON-FRI` in
    `America/New_York` across EST/EDT and `Australia/Sydney` across AEST/AEDT,
    plus a `02:30` schedule across spring-forward (skipped wall time) and
    fall-back (repeated wall time), verifying monotonic UTC instants and no
    hangs.
- [ ] Extend `cronAliases` in `web/bridge/cron.go` with `@midnight`, `@monthly`,
  `@yearly`, and `@annually`.
- [ ] Add optional name maps (`JAN`–`DEC`, `SUN`–`SAT`) to `parseCronField`
  (case-insensitive, supporting single values, ranges, lists, and steps).
- [ ] Implement `func (c Cron) NextIn(after time.Time, loc *time.Location) time.Time`
  returning the next matching instant in UTC (with `Next(after)` calling
  `c.NextIn(after, time.UTC)`).
- **Verify** `scripts/test.sh quick ./web/bridge -run 'TestParseCron|TestCron'`

## Task 2 — Harden `StartScheduler`, drain catch-up cap, startup reconciliation, and `nextRun`/`diagnostic`

**Files**
- `web/bridge/schedules.go`
- `web/bridge/schedules_test.go`
- `web/bridge/contract/schedules.go`
- `web/bridge/contract/stream.go`
- `app/lib/src/client/contract.g.dart` (regenerated)
- `app/lib/src/model/fleet_store.dart`

- [ ] Add failing tests in `web/bridge/schedules_test.go`:
  - `TestSchedulerTimezoneValidationAndFiring`: schedule with `Timezone: "Australia/Sydney"`
    fires at the right UTC instant; invalid timezone is rejected with 400.
  - `TestSchedulerDrainCatchUpBounded`: short drain (`2m`) still retains the due
    fire once lifted; prolonged drain (`30m`) advances `lastTick` and does not
    replay stale missed fires.
  - `TestSchedulerReconcilesStaleRunningOnStart`: a schedule stored with
    `LastResult: "running"` and a dead/missing `LastRunAgent` becomes
    `"interrupted: daemon restarted"` when `StartScheduler` runs.
  - `TestScheduleListComputesNextRunAndDiagnostic`: `GET /api/schedules` sets
    `nextRun` for enabled valid schedules, omits it for disabled schedules, and
    sets `diagnostic` when the referenced recipe or repo was deleted (without
    writing `nextRun`/`diagnostic` into `fleet.json`).
  - `TestScheduleMutationsEmitDelta`: save, delete, and run completion emit
    `contract.DeltaSchedules` on the fleet stream.
- [ ] Add `Timezone`, `NextRun`, and `Diagnostic` to `Schedule` in
  `web/bridge/schedules.go` and `web/bridge/contract/schedules.go`.
- [ ] Add `DeltaSchedules` + `SchedulesDelta` to `web/bridge/contract/stream.go`
  and regenerate `app/lib/src/client/contract.g.dart` with
  `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
- [ ] Update `app/lib/src/model/fleet_store.dart` so `DeltaKind.deltaSchedules`
  is handled in `_applyDelta` (notifying a lightweight `schedulesVersion` /
  callback or `ChangeNotifier` hook for Plan 6, and keeping `_applyFleetDelta`
  exhaustive).
- [ ] Update `web/bridge/schedules.go`:
  - Validate `s.Timezone` in `validateSchedule` using `scheduleLocation(s.Timezone)`.
  - Implement `reconcileSchedulesOnStart()` and call it from `StartScheduler`.
  - Align `StartScheduler` ticks to minute boundaries and pass a `f.done`-backed
    cancellable context into `runSchedule`.
  - Bound `intakeGateClosed()` window retention in `schedulerTick` to
    `scheduleDrainCatchUpMax = 5 * time.Minute`.
  - Evaluate `c.NextIn(last, loc)` per schedule in `schedulerTick`.
  - Compute `NextRun` and `Diagnostic` on read via a `decorateSchedule(s, now)`
    helper used by `scheduleList` and `scheduleSave` responses (never persisted
    in `Workspace`).
  - Emit `contract.SchedulesDelta` from `updateSchedule`, `scheduleSave`, and
    `scheduleDelete`.
- **Verify** `scripts/test.sh quick ./web/bridge ./web/bridge/contract/dartgen -run 'TestSched|TestCron|TestDartContractIsCurrent|TestWebIsStdlibOnly'` and `cd app && flutter test test/model/fleet_store_test.dart test/boundary_test.dart`