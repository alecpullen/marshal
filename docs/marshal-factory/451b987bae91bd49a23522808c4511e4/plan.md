# Factory pass watchdog — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md)
**Factory key** `factory-pass-watchdog`
**Needs** None. **Not alongside** None.
**Authored against** `main` at `65b115caf`. Re-find the anchors on your base.
**Skill:** `marshal-writing-plans`

## Goal

A scheduler pass that doesn't return:
- names the step it is stuck in;
- leaves a goroutine dump;
- restarts the bridge at most twice an hour;
- after that, reports `scheduler: "stuck"` so a person is told.

Slow steps are logged.

## Non-goals

- Cancelling steps, concurrent items, drain coordinator changes, or an
  on-demand dump endpoint (spec Non-goals).

## Assumptions

- `runOnePass` (`web/bridge/factory_controller.go`) calls `c.beginPass()`
  (`factory_health.go`), which starts `go c.watchPass(start, done)`. The watch
  loop waits on `c.passWatchAfter(wait)`, an injectable seam that defaults to
  `time.After`, and calls `c.noteStuckPass(start)`. The first wait is
  `factoryPassStuckAfter` (5m), then `factoryPassStuckRepeat` (5m).
- `noteStuckPass` sets `c.health.passWarnedAt`, `failures`, `lastError` and
  `lastErrorAt` under `c.healthMu`, then logs, adding the attribute
  `"doing", work` when `c.health.passWork != ""`.
- `notePassWork(what)` is called only in the scheduler loop
  (`c.notePassWork("item " + item.ID)` before `c.scheduleItem`).
- `tick` runs these steps in order, each written `if err := c.X(ctx); err != nil { return err }`:
  `refreshPause`, `refreshHostReach`, `refreshCapacities`,
  `releaseReturnedHosts`, `advanceHostLosses`, `reconcileHosts`,
  `reconcileRevisionFollowUps`, `advanceRevisionPauses`,
  `deliverAuthorizedRevisions`, `activateRevisionAtSafeBoundary`,
  `answerRecommendedQuestions`, `refuseWorkerRequests`, `carryMergeRequests`,
  `advanceCompletionBatches` and `settleCompletionStops`. After those come
  `c.store.List()`, `c.prefetchTickObservations(ctx, items)`, the closure loop
  (`for _, item := range items {` right after the prefetch) and the scheduler
  loop.
- The health scheduler states are the constants `factorySchedulerWaiting`,
  `Running`, `Stopped` and `Paused` (`factory_health.go`), served in
  `contract.FactoryHealth.Scheduler` (`contract/factory_status.go`).
- The Studio checks the scheduler in two places:
  - `app/lib/src/model/floor_list_model.dart`, the set
    `{'running', 'waiting', 'stopped'}`;
  - `app/lib/src/model/floor_model.dart`, `health.scheduler == 'stopped'`, which
    adds a `HealthRow('Scheduler', …)`.
- The store's directory is `FactoryStore.dir` (`factory_store.go`), which is
  `<state>/factory/v1`.
- The forced restart is `Fleet.fireSelfRestart(ctx, reason, recheck=false, forced=true)`
  (`selfrestart.go`), called under `f.sweepMu`, as `requestRestart` does when
  `now` is true. `Fleet.SetFactoryController` (`fleet.go`) installs the
  controller's fleet seams.

## Contracts

```go
// web/bridge/factory_watchdog.go (new)
const (
	factoryPassSlowStep      = 30 * time.Second
	factoryPassRestartAfter  = 15 * time.Minute
	factoryPassRestartCap    = 2               // per rolling hour
	factoryStuckDumpKeep     = 10
	factorySchedulerStuck    = "stuck"         // joins the scheduler vocabulary
)

// passStep runs one named step of a pass: it names it for the watchdog, and
// logs it when it takes longer than factoryPassSlowStep.
func (c *FactoryController) passStep(name string, fn func() error) error

// SetSelfRestart installs how the controller asks for a forced restart of the
// running build. nil (the default) means the watchdog only dumps and reports.
func (c *FactoryController) SetSelfRestart(fn func(reason string))

// writeStuckDump writes every goroutine's stack to dir/<start>.txt, prunes to
// factoryStuckDumpKeep, and returns the path.
func writeStuckDump(dir string, start time.Time) (string, error)

// factoryRestartLedger is restarts.json: the times the watchdog asked for a
// restart, newest last.
type factoryRestartLedger struct{ At []time.Time `json:"at"` }
func loadRestartLedger(path string) factoryRestartLedger
func (l factoryRestartLedger) within(now time.Time, d time.Duration) int
func saveRestartLedger(path string, l factoryRestartLedger) error // write temp + rename

// web/bridge/contract/factory_status.go — appended to FactoryHealth:
// StuckDump is the newest stack dump a stuck pass left, or empty.
StuckDump string `json:"stuckDump,omitempty"`
// PassWork names the step or item the running pass is on, or empty.
PassWork string `json:"passWork,omitempty"`

// web/bridge/selfrestart.go
// forceSelfRestart asks for a restart of the running build now, walking over
// any busy holder, as `marshal daemon restart --now` does.
func (f *Fleet) forceSelfRestart(reason string)
```

`factorySchedulerHealth` gains three fields: `stuckDump string`,
`stuck bool` (the cap was reached for the running pass) and
`restartAsked bool`.

## Task 1: name and time every step

**Goal:** the stuck warning and health always name the step. Slow steps are
logged.

**Files:**
- `web/bridge/factory_watchdog.go` (new)
- `web/bridge/factory_controller.go`
- `web/bridge/factory_health.go`
- `web/bridge/contract/factory_status.go`
- `web/bridge/factory_watchdog_test.go` (new)

**Steps:**
1. `passStep(name, fn)`: call `c.notePassWork("step " + name)`, record
   `start := c.now()`, and run `fn`. If `c.now().Sub(start) > factoryPassSlowStep`,
   log
   `slog.Default().Info("webbridge: factory pass step was slow", "step", name, "for", d.Round(time.Second).String())`.
   Return `fn`'s error.
2. In `tick`, wrap each step listed in Assumptions:
   `if err := c.passStep("reconcileHosts", func() error { return c.reconcileHosts(ctx) }); err != nil { return err }`.
   - Steps that return nothing (`refreshPause`, `refreshHostReach`) and the
     ignored `refreshCapacities` are wrapped in a func that returns nil.
   - Wrap `c.store.List()` as "list" and the prefetch as "prefetch".
3. In the closure loop, call `c.notePassWork("closure item " + item.ID)` at the
   top of each iteration. Change the scheduler loop's call to
   `"schedule item " + item.ID`.
4. Time each scheduler-loop item the same way `passStep` does; a small helper
   is fine. Log slow ones with `"step", "schedule item "+id`.
5. Serve `PassWork` in `Health()` from `h.passWork` while a pass is running.

**Tests:**
- `TestPassStepNamesWork`: inside `fn`, a health read shows
  `passWork == "step x"`.
- `TestPassStepLogsSlow`: an injected clock advances 31s inside `fn`; a
  captured slog handler gets one record.
- `TestStuckWarningNamesStep`: a pass blocked inside a named step logs
  `doing="step deliverAuthorizedRevisions"`.

**Verify:** `go test ./web/bridge -run 'PassStep|StuckWarningNamesStep' -count=1`
passes.

## Task 2: a stack dump on a stuck pass

**Goal:** the first stuck warning writes a goroutine dump, and health names it.

**Files:**
- `web/bridge/factory_watchdog.go`
- `web/bridge/factory_health.go`
- `web/bridge/factory_watchdog_test.go`

**Steps:**
1. `writeStuckDump(dir, start)`:
   - `os.MkdirAll(dir, 0o700)`;
   - name the file `start.UTC().Format("20060102T150405Z") + ".txt"`;
   - write it with `pprof.Lookup("goroutine").WriteTo(f, 2)`, mode `0o600`;
   - list `*.txt` in `dir`, sort by name, and delete all but the newest
     `factoryStuckDumpKeep`.
2. The controller gets an unexported `stuckDir string`, set by
   `NewFactoryController` to `filepath.Join(store.dir, "..", "stuck-pass")`
   when the store is non-nil.
3. In `noteStuckPass`, right after the warning is logged, when this was the
   first warning for this pass (`passWarnedAt` was zero before the call):
   - call `writeStuckDump`;
   - on success, set `c.health.stuckDump` under `healthMu`, and add
     `"dump", path` to the log attributes;
   - on error, log `"webbridge: could not write the stuck-pass dump", "err", err`.
4. `Health()` serves `StuckDump`. `stuckDump` is kept across passes, as the
   newest dump, and is not cleared by `beginPass`.

**Tests:**
- `TestWriteStuckDumpPrunes`: write 12 dumps; 10 remain, and the newest are
  kept.
- `TestStuckPassWritesOneDump`: drive `passWatchAfter` twice; there is one file,
  and health's `stuckDump` names it.

**Verify:** `go test ./web/bridge -run 'StuckDump|StuckPassWritesOneDump' -count=1`
passes.

## Task 3: self-restart with a cap

**Goal:** at 15 minutes the bridge forces a restart, at most twice an hour.
Past the cap, health reports `stuck`.

**Files:**
- `web/bridge/factory_watchdog.go`
- `web/bridge/factory_health.go`
- `web/bridge/selfrestart.go`
- `web/bridge/fleet.go`
- `web/bridge/contract/factory_status.go`, for the vocabulary comment on
  `Scheduler`
- `app/lib/src/client/contract.g.dart` (regenerated)
- `web/bridge/factory_watchdog_test.go`

**Steps:**
1. Add `selfRestart func(string)` and `SetSelfRestart` to the controller.
2. In `watchPass`, after `noteStuckPass` and once
   `c.now().Sub(start) >= factoryPassRestartAfter`, with no restart asked yet
   for this pass, call `c.restartStuckPass(start)`:
   - load the ledger from `filepath.Join(c.stuckDir, "restarts.json")`;
   - if `ledger.within(now, time.Hour) >= factoryPassRestartCap`: set
     `health.stuck = true` and
     `lastError = fmt.Sprintf("the factory pass has been stuck for %s; it restarted itself %d times this hour, so a person must look: see %s", …)`.
     Log the same at Error and return;
   - else append `now`, and save the ledger, which must succeed before the
     request. If the save fails, log it and behave as if over the cap;
   - set `restartAsked`;
   - if `c.selfRestart != nil`, call
     `c.selfRestart(fmt.Sprintf("the factory pass was stuck for %s", ran.Round(time.Minute)))`.
3. `Health()`: when `h.stuck` is true and a pass is running, set
   `Scheduler = factorySchedulerStuck`, taking precedence over running and
   paused. `beginPass`'s reset clears `stuck` and `restartAsked`.
4. `Fleet.forceSelfRestart(reason)`: lock `f.sweepMu`, call
   `f.fireSelfRestart(context.Background(), reason, false, true)`, unlock, and
   log the returned progress line. In `SetFactoryController`, install
   `c.SetSelfRestart(func(r string) { go f.forceSelfRestart(r) })` when
   `f.hasOwnBinary()`.
5. Add `"stuck"` to the `Scheduler` field's documented vocabulary, then
   regenerate Dart:
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.

**Tests:**
- `TestStuckPassRequestsRestartAt15m`: with a fake `selfRestart`, it is called
  once at 15m and not at 10m.
- `TestRestartCapReportsStuck`: with two entries in the ledger within the hour,
  there is no call, health's scheduler is `"stuck"`, and `lastError` names the
  dump.
- `TestRestartLedgerSurvivesReload`: save, load, `within`.
- `TestLedgerWriteFailureDoesNotRestart`.
- `TestNoSelfRestartSeamOnlyReports`.

**Verify:** `go test ./web/bridge -run 'StuckPass|RestartCap|RestartLedger|LedgerWrite|NoSelfRestartSeam' -count=1`
passes, and `go test ./web/bridge/contract/dartgen -count=1` passes.

## Task 4: the Studio shows `stuck`

**Goal:** the Floor's health line and rows treat `stuck` as blocking.

**Files:**
- `app/lib/src/model/floor_list_model.dart`
- `app/lib/src/model/floor_model.dart`
- the model tests that cover `'stopped'`; extend them

**Steps:**
1. Add `'stuck'` to the accepted set in `floor_list_model.dart`.
2. In `floor_model.dart`, next to the `'stopped'` row, add: when
   `health.scheduler == 'stuck'`, add
   `HealthRow('Scheduler', 'The factory is stuck on $host and stopped restarting itself. ${health.lastError}')`.
3. Wherever the health line chooses a colour or word for `'stopped'`, map
   `'stuck'` the same way. Search `app/lib/src/ui` for `'stopped'` uses tied
   to the scheduler.

**Tests:**
- `floor health reports a stuck scheduler`;
- `health line accepts stuck`.

**Verify:** in `app/`, the model tests and `test/states_test.dart` pass.

## Final verification

```bash
gofmt -l web/ | (! grep .)
go vet ./web/...
go test ./web/bridge/... -count=1
```

In `app/`, the analyzer is clean and the test suite passes.
