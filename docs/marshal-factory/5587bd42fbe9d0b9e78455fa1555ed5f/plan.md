# A failed cancel never wedges the factory

Factory: `key: cancel-error-wedge`, `needs: []`, `notAlongside: []`.

A stop whose cancellation fails is journalled against its item and logged,
and the factory's pass carries on. No error path can panic while holding a
factory lock, and a panic in a pass ends that pass instead of freezing it.

- **Design:** the factory's pass rules in `web/bridge/factory_controller.go`
  (`tick`: "a cancellation the item's destination did not acknowledge is this
  item's trouble ... the rest of the factory is still visited").
- **Authored against:** `main` at `324f19ce9`.
- **Executed as:** one commit per task, `cancel-error-wedge: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move.

## Findings

1. **Seen on strix, 17 December 2026.** At 07:38:15Z Rounds that count 3's
   pull request merged and the pass went on to cancel its workers. The cancel
   failed ("runtime unavailable: bridge: unknown agent"). From then on the
   daemon logged "factory pass is still running after a pass should have
   returned" every five minutes for five and a half hours: no merge, start
   or step happened, three authorized merges sat `unattempted`, and
   `GET /api/factory/health` and item status routes never answered. The
   operator sent SIGQUIT to recover.
2. **The panic.** In `tick`'s closure loop, when `canceler.Cancel` fails:
   `_, err = c.internalUpdate(saved, "cancel_error", ...)` journals the
   `cancel_uncertain` event and overwrites `err` with the update's result,
   nil. The next line, `c.logItemError(saved.ID, err)`, calls `err.Error()`
   on nil and panics.
3. **The wedge.** `logItemError` takes `c.obsMu` and calls `err.Error()`
   before releasing it, without `defer`, so the panic leaves `obsMu` held.
   As the panic unwinds, `tick`'s deferred clean-up takes `c.obsMu` to clear
   `tickObs`, and blocks forever. The process never crashes, so the service
   manager never restarts it; every reader of `obsMu` (`observeFor`, the
   ready monitor, health, item status) waits behind it. The goroutine dump
   shows `tick.func1` and `observeFor` both in `sync.Mutex.Lock` on the same
   lock for 340 minutes.

## Decisions

1. **The cancel error is the one logged.** The cancel path keeps the
   cancel's error and the journal write's error apart, logs the cancel's,
   and handles a failed journal write as the closure path above it does.
2. **Logging an error is safe with nil.** `logItemError` ignores a nil
   error, and it releases `obsMu` before formatting anything, or with
   `defer`.
3. **A panic ends the pass.** `runOnePass` recovers a panic from `tick`,
   logs it with its stack, counts it as the pass's failure in health, and
   returns, so the next pass starts on schedule. Every lock `tick` takes is
   released with `defer`.
4. **A pass stuck past its bound is visible.** The existing "pass is still
   running" warning also sets health's `failures` and `lastErrorAt`, so the
   Studio shows the scheduler is stuck rather than "running".

## Non-goals

- Why the cancel failed (an agent the fleet no longer knows); the
  stale-worker work covers worker records.

## Tasks

1. **Reproduce.** A test with a canceler that fails for an item stopping
   after its PR merged: on `main` the pass never returns; it must return
   with the item's `cancel_uncertain` journalled and the next item visited.
2. **Fix the cancel path and `logItemError`** (decisions 1–2), with a test
   that `logItemError` with nil neither panics nor holds `obsMu`.
3. **Recover a panicking pass** (decision 3), with a test that injects a
   panic into a pass and sees the next pass run.
4. **Show a stuck pass in health** (decision 4), with a test.

## Verification

- `go test ./web/bridge/... ./cmd/webbridge/...` and `TestWebIsStdlibOnly`.
- On a running factory: merge an item whose worker the fleet no longer
  knows, and see the item stop and the next pass run.
