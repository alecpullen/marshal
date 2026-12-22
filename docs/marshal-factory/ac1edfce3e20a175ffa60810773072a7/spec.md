# Factory scheduler: non-blocking dispatch for slow checkout and forge effects

**Factory key** `factory-sched-4-async-dispatch`
**Authored against** `origin/main` at `29ded43f3`.

## Problem

`FactoryController.dispatch` (`web/bridge/factory_controller.go:6854-6869`)
already executes `implement`, `describe`, `review`, `verify_criteria`, and
profile-based pre-publish pushes asynchronously. However, every other effect —
`spawn`, `resume`, `seed`, `restack`, `update`, `publish`, `park`, `create_pr`,
`set_ready`, and `set_draft` — still blocks the scheduler's `tick()` goroutine
on `<-done`.

In production:
- A `spawn` or `resume` may clone/fetch git state, start a container, and boot a
  `marshal acp` child (10–60+ seconds).
- A `restack`, `update`, or `publish` runs git rebase/merge/push and legacy
  hooks.
- A `park` tears down a live runtime or container.

While any one of these runs, `tick()` is completely stalled: no other item can
be observed, dispatched, retargeted, or freed, and the stuck-pass watchdog trips
on normal slow I/O.

Meanwhile, `dispatch()` already writes `Status = "dispatched"` durably before
starting the worker goroutine, registers cancellation in `c.execCancels`, tracks
completion in `c.active`, skips the item via `factoryEffectInFlight`, and wakes
the controller via `c.Wake()` inside `finishDispatch`.

## Decisions

### D1 — Account for in-flight `spawn`/`resume` dispatches in agent-slot admission

When `spawn` and `resume` dispatch asynchronously, two items in the same tick
could both observe `f.fleet.slots.available() == 1` before either goroutine
reaches `fleet.Spawn` / `fleet.Resume`.

Add an in-flight lane-effect reservation counter (or derive it from the journal's
`dispatched` `spawn`/`resume` effects on the local host) checked alongside
`factorySlots`:
- Extend `factorySlots` (or add an optional `slotsAvailable() int` method beside
  `slotFree() bool`, with `factoryEffects.slotsAvailable()` returning
  `f.fleet.slots.available()`).
- Count local `spawn`/`resume` effects currently tracked as in-flight in the
  controller (from before `dispatch` releases `c.mu` until `fleet.Spawn`/
  `fleet.Resume` completes or the effect settles; specifically, track
  `pendingSlotDispatches map[string]struct{}` keyed by `e.ID`, incremented under
  `c.mu` on `spawn`/`resume` admission and removed in `defer` when `finishDispatch`
  returns).
- Admit a `spawn`/`resume` only when `slotsAvailable() > len(pendingSlotDispatches)`.
  If an effects adapter only implements `slotFree() bool` (existing test doubles),
  keep checking `slotFree()` and require `len(pendingSlotDispatches) == 0` when
  `slotsAvailable()` is absent.

### D2 — Support async dispatch for all effects with clean test opt-in / migration

Make `dispatch()` non-blocking for `spawn`, `resume`, `seed`, `restack`,
`update`, `publish`, `park`, `create_pr`, `set_ready`, and `set_draft`:
- Every effect executes in its existing `c.active` goroutine and calls `c.Wake()`
  upon settlement in `finishDispatch`.
- Because `c.Quiesce()` already cancels `c.execCancels` and waits on `c.active.Wait()`,
  shutdown safety is preserved.
- Preserve existing unit-test determinism cleanly:
  - Check existing tests under `web/bridge/factory_*_test.go` that invoke
    `c.tick(ctx)` directly and immediately inspect post-tick state without
    waiting for background goroutines.
  - Add a controller test helper `c.WaitDispatched()` (which waits for `c.active`
    to drain, or an explicit `SetSyncDispatch(true)` / `waitIdle` helper for
    single-tick unit tests where appropriate) AND update `factory_*_test.go` so
    the production `NewFactoryController` defaults to **non-blocking async
    dispatch** while unit tests remain deterministic and race-free under
    `go test -race ./web/bridge`.
  - Add dedicated async concurrency tests proving that a slow `spawn`, `restack`,
    or `park` on item A does **not** block item B from advancing in the same
    tick, and proving that two concurrent `spawn` dispatches never oversubscribe
    a 1-slot pool.

## Constraints

- `web/` stays standard library only (`TestWebIsStdlibOnly`).
- No wire contract or journal schema changes; old journals stay byte-stable.
- `go test -race ./web/bridge` must pass with zero data races or flaky timing.
- Never allow two concurrent async `spawn`/`resume` dispatches to oversubscribe
  the host's agent slots or lanes.