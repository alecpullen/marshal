# Studio cron scheduler: reliability, restart recovery, live updates, and richer cron

**Factory key** `studio-cron-1-backend`
**Authored against** `origin/main` at `29ded43f3`.

## Problem

The Studio's cron scheduler (`web/bridge/schedules.go`, `web/bridge/cron.go`,
`web/bridge/contract/schedules.go`) has several operational gaps and UX blockers:

1. **Unaligned ticker & uncancellable spawn context.**
   `StartScheduler` (`schedules.go:144-163`) uses `time.NewTicker(time.Minute)`
   starting at daemon boot time, so fires can land up to 59s late every minute.
   `schedulerTick` launches `f.runSchedule(context.Background(), id, now)`, so a
   daemon shutdown (`<-f.done`) does not cancel in-flight schedule starts.
2. **Prolonged drain causes a thundering herd.**
   While `f.intakeGateClosed()` is true (`schedules.go:168-174`), `lastTick`
   stays frozen. That is helpful across a brief restart/drain (a few minutes),
   but if a drain lasts hours, lifting it triggers every schedule that had any
   fire during the outage simultaneously, contradicting `StartScheduler`'s
   contract that missed ticks during downtime are not replayed.
3. **Stuck `"running"` status after daemon restart.**
   `f.sched.inflight` (`schedules.go:106-110`) is memory-only. If the daemon
   restarts while a scheduled run is active, `LastResult` remains `"running"`
   forever until the next cron fire, and the lost `OnDone` callback never
   reconciles it.
4. **No live SSE updates.**
   `updateSchedule`, `scheduleSave`, and `scheduleDelete` persist changes to
   `Workspace` without emitting a fleet SSE delta, so open Studio tabs stay
   stale when scheduled runs start, finish, or fail.
5. **Cron & contract ergonomics.**
   - `cron.go` only supports UTC, numeric fields, and `@hourly`/`@daily`/`@weekly`
     (no IANA timezone, no `@monthly`/`@yearly`/`@annually`/`@midnight`, no
     `MON`–`SUN` / `JAN`–`DEC` names).
   - `GET /api/schedules` does not include computed `nextRun` or a `diagnostic`
     warning when a schedule's recipe or registered repo has been deleted since
     creation.

## Decisions

### D1 — Minute-aligned ticker and fleet-cancellable run context

- In `StartScheduler`, align the first tick to the next UTC minute boundary
  (using `time.NewTimer` until `nextMinute - now`, then ticking at each minute
  boundary, re-checking against `clock()` so drift never accumulates).
- Derive a cancellable context tied to `f.done` (cancelled when `f.done` closes)
  and pass it to `f.runSchedule` in `schedulerTick` instead of
  `context.Background()`.

### D2 — Cap drain catch-up window

- Define `const scheduleDrainCatchUpMax = 5 * time.Minute` (short drains retain
  one due fire as existing drain tests expect; long drains do not replay hours
  of stale fires).
- When `f.intakeGateClosed()` is true, leave `lastTick` unchanged only while
  `now.Sub(lastTick) <= scheduleDrainCatchUpMax`. Once `now.Sub(lastTick)`
  exceeds the cap, advance `lastTick` to `now.Truncate(time.Minute)` so
  reopening admission resumes cleanly from the current minute without a
  thundering herd.

### D3 — Reconcile stale `"running"` schedules at startup

- Add `f.reconcileSchedulesOnStart()` invoked at the beginning of
  `StartScheduler`:
  - For every stored schedule whose `LastResult == "running"` (or starts with
    `skippedResultPrefix`), check whether `LastRunAgent` is currently tracked as
    live in `f.sched.inflight` or active in the fleet runtime.
  - Because `f.sched.inflight` is empty on a fresh boot, if the recorded agent
    is no longer live/running, update `LastResult` to `"interrupted: daemon restarted"`
    (preserving `LastRun` and `LastRunAgent`).

### D4 — Emit `DeltaSchedules` on schedule mutations and run transitions

- Add `const DeltaSchedules DeltaKind = "schedules"` and:
  ```go
  type SchedulesDelta struct {
      Kind       DeltaKind `json:"kind"`
      ScheduleID string    `json:"scheduleId,omitempty"`
  }
  ```
  in `web/bridge/contract/stream.go`, and regenerate
  `app/lib/src/client/contract.g.dart`.
- Update any exhaustive `DeltaKind` switch in `app/lib/src/model/fleet_store.dart`
  to handle `DeltaKind.deltaSchedules` (forwarding to an optional listener or
  ignoring it cleanly so `flutter test` stays green before Plan 6 wires UI
  refresh).
- Emit `f.emit(contract.SchedulesDelta{Kind: contract.DeltaSchedules, ScheduleID: id})`
  in `f.updateSchedule`, `scheduleSave`, and `scheduleDelete`.

### D5 — Richer cron syntax, optional IANA timezone, computed `nextRun`, and `diagnostic`

- Extend `web/bridge/cron.go`:
  - Aliases: add `@midnight` (`0 0 * * *`), `@monthly` (`0 0 1 * *`), `@yearly`
    and `@annually` (`0 0 1 1 *`).
  - Case-insensitive 3-letter names for months (`JAN`–`DEC` → `1`–`12`) and days
    of week (`SUN`–`SAT` → `0`–`6`), supporting lists, ranges (`MON-FRI`), and
    steps (`MON-FRI/2`).
  - Add `NextIn(after time.Time, loc *time.Location) time.Time` (with `Next`
    delegating to `NextIn(after, time.UTC)`), evaluating month/day/hour/minute
    in `loc` and returning the UTC instant. Handle DST gaps/repeats cleanly
    (step minute-by-minute in UTC around transitions without infinite loops).
- Extend `Schedule` (`web/bridge/schedules.go` and `web/bridge/contract/schedules.go`):
  - `Timezone string \`json:"timezone,omitempty"\`` — optional IANA timezone
    name (e.g. `"Australia/Sydney"`, `"America/New_York"`, or `""` / `"UTC"` for
    UTC). Validated in `validateSchedule` via `time.LoadLocation`.
  - `NextRun time.Time \`json:"nextRun,omitzero"\`` (contract: `NextRun string \`json:"nextRun,omitempty"\``) —
    computed on read (`GET /api/schedules` and `POST`/`PUT` responses) for
    enabled valid schedules, never persisted to disk as stale state.
  - `Diagnostic string \`json:"diagnostic,omitempty"\`` — computed on read when
    the schedule's recipe is missing/invalid, its registered repo is missing, or
    its cron/timezone fails validation, so broken schedules are visible before
    they fail at 3am.
- Update `schedulerTick` to evaluate each schedule's cron in its configured
  `Timezone` (defaulting to `time.UTC`).

## Constraints

- `web/` stays standard library only (`TestWebIsStdlibOnly`; `time.LoadLocation`
  is stdlib).
- Regenerate `app/lib/src/client/contract.g.dart` via
  `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
- Stored `fleet.json` schedules without `timezone` load cleanly and continue
  running in UTC.
- Existing tests in `web/bridge/schedules_test.go`, `web/bridge/cron_test.go`,
  and drain intake tests must stay green.