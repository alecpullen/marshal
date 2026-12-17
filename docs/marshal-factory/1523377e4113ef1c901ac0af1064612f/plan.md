# A restart never waits forever on a turn collector

Factory: `key: collector-shutdown-hang`, `needs: []`, `notAlongside: []`.

A daemon's shutdown always finishes: every turn collector the factory starts
can be cancelled, and the shutdown's wait on them is bounded.

- **Design:** [fast-restart.md](../fast-restart.md) (R2 decision 6: a step
  whose turn survived a restart is collected from that turn) and
  [durable-restart-drain.md](../durable-restart-drain.md).
- **Authored against:** `main` at `e3d92d55d`.
- **Executed as:** one commit per task, `collector-shutdown-hang: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move.

## Findings

1. **Seen on strix, 17 December 2026.** A drain restart at 02:22 local
   reached "webbridge: shutting down", closed its listeners, and then hung
   for 17 minutes with the socket down, until the operator sent SIGQUIT.
2. **Where it hung.** The goroutine dump shows the shutdown in
   `FactoryController.Quiesce` (`web/bridge/factory_controller.go`, at
   `c.active.Wait()`), waiting on two goroutines started by
   `collectWorkerEffect` (`web/bridge/factory_recovery.go`), each parked in
   `factoryWorkers.waitForTurnEnd` (`web/bridge/factory_workers.go`) on a
   turn that never ended. `waitForTurnEnd` does return when its context is
   cancelled, so those two collectors' contexts were never cancelled.
3. **The likely cause.** `collectWorkerEffect` starts a collector without
   checking whether one already runs for the same effect, and stores its
   cancel in `c.collectCancels[e.ID]`, overwriting the earlier one. The
   collector's deferred clean-up deletes the entry by effect ID, so it can
   also remove a newer collector's cancel. Each recovery pass over an item
   (start-up, and each `reconcile` command — the operator had sent one to
   each of twelve items) can start another collector for the same effect.
   `Quiesce` cancels only what the map still holds, and waits for every
   collector `c.active` counts.
4. **After the kill,** the service restart failed once: the killed image left
   `owner.lock` in the factory store, and the new image refused to open it
   ("factory store already owned"), consuming the launch's single attempt.
   The operator moved the lock aside and ran `marshal daemon recover`.

## Decisions

1. **One collector per effect.** `collectWorkerEffect` does not start a
   collector for an effect that already has one, and reports it taken over,
   so the recovery pass leaves it alone. Each collector's clean-up removes
   only its own cancel.
2. **The shutdown's wait is bounded.** `Quiesce` cancels every collector and
   waits for them for a bounded time; a collector still running after that
   is logged by item and effect, and the shutdown continues. The effect stays
   dispatched for the next image to collect, as it does now.
3. **A stale store lock after a crash is not a dead end.** Today
   `owner.lock` is claimed by creating the file exclusively
   (`OpenFactoryStore`, `web/bridge/factory_store.go`), so a killed owner
   leaves it behind for good. Ownership becomes an advisory lock held on the
   open file (`flock`, released by the kernel when the owner dies): a lock
   file nobody holds is taken over, with one log line, and a lock a live
   process holds still refuses with `ErrFactoryLocked`.

## Non-goals

- The frozen worker status that left those turns running (the stale-worker
  plan).
- The launcher's single-attempt rule.

## Tasks

1. **Reproduce.** A test that runs two recovery passes over one item whose
   worker's turn stays running, then calls `Quiesce`, and asserts it returns
   within the bound; it hangs on `main`.
2. **One collector per effect,** decision 1, with that test passing and a
   test that the clean-up of an older collector leaves a newer one's cancel.
3. **Bound the wait,** decision 2, with a test of a collector that ignores
   its context.
4. **Take over a dead owner's lock,** decision 3, with tests for a lock file
   left by a process that exited and for one a live store still holds.

## Verification

- `go test ./web/bridge/... ./cmd/webbridge/...` and `TestWebIsStdlibOnly`.
- On a running daemon with an item whose turn is long: send `reconcile` to
  it twice, run `marshal daemon restart --drain`, and see the restart
  activate.
