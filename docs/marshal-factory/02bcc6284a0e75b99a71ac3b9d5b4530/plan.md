# Unreliable tests: writers that outlive the fleet, and two sessions on one state — implementation plan

**Goal:** closing the fleet waits for the loops that write in its state directory, and the composer test uses one session.
**Spec:** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Factory key:** `flaky-shutdown-tests`
**Needs:** none.
**Authored against:** `main` at `6ba82eeaa`.

## Assumptions (verified at the base)

- `web/bridge/occurrences.go`: `occurrenceLedger.start` counts its loop in `l.wg`, and `wait()` joins it. A nil ledger
  returns at once. Only a test calls `wait`.
- `web/bridge/coordinator_supervise.go`: `coordinatorStartWorker` ends with `go worker.run(fleet.done)`, which nothing
  joins. The worker is kept in `s.coordinator.worker`, under `s.coordinator.mu`.
- `web/bridge/occurrences_test.go`: `occurrenceRig.stop` closes the fleet, then calls `occurrences.wait()` and
  `f.notify.wait()`, because a delivery saves its receipt in the same directory. The daemon does neither.
- `web/bridge/fleet.go`: `Fleet.Close` closes `f.done`, which ends both loops, and ends by joining the agents it stops.
  It may be called more than once. Both loops give their passes a context made from `context.Background()`.
- `cmd/webbridge/main.go`: every shutdown path ends with `fleet.Close()`, and so do the bridge's test fixtures.
- `internal/app/tui/model_test.go`: `newSendNowFixture(t, width, height, supported)` builds
  `service.Deps{State: state, Commands: reg, Auth: newMemAuth()}` for `testModelStubWith`. The composer test then calls
  `acptest.Open` on `g.state` and sets `g.m.sess`.

## Contracts

```go
// web/bridge/fleet_background.go

// fleetCloseWait bounds how long Close waits for the loops it stopped.
const fleetCloseWait = 5 * time.Second

// goBackground runs one loop that writes in the state directory. run gets a
// context that ends when the fleet closes, and Close waits for it to return.
// After Close it does nothing.
func (f *Fleet) goBackground(run func(ctx context.Context))

// waitBackground waits for every loop goBackground started and then for the
// notifier's deliveries in flight, for at most limit. It answers false when the
// time runs out.
func (f *Fleet) waitBackground(limit time.Duration) bool
```

## Task 1: Close waits for the writers

**Goal:** nothing writes in the state directory after `Fleet.Close` returns.

**Files:** `web/bridge/fleet_background.go` (new), `web/bridge/fleet_background_test.go` (new), `web/bridge/fleet.go`,
`web/bridge/occurrences.go`, `web/bridge/coordinator_supervise.go`.

**Steps:**

1. Write the two functions. Guard the start against a `Close` that runs at the same time, so that a `WaitGroup` is
   never added to while it is being waited on.
2. Start the occurrence loop and the coordinator's worker with `goBackground`, and make each pass's context from the
   one it gives. Keep the coordinator pass's own time limit. Keep `occurrenceLedger.wait`, which tests call.
3. At the end of `Fleet.Close`, holding no lock, call `waitBackground(fleetCloseWait)` and log a warning when it
   answers false. A second `Close` waits too.
4. Check that neither loop can call `Fleet.Close`. If one can, say so and stop: it would wait for itself.

**Tests:**

- `TestFleetCloseWaitsForAPass`: with a loop held open, `Close` has not returned; after its release it returns.
- `TestFleetCloseCancelsThePass`: the pass's context ends when the fleet closes.
- `TestFleetCloseWaitsForADelivery`: with a delivery held open by its receiver, the same.
- `TestWaitBackgroundGivesUp`: with a loop that never returns, it answers false after a short limit.
- `TestGoBackgroundAfterClose`: the function is not run.
- `TestFleetCloseLeavesNoWriter`: a server with a state directory is made and closed 200 times, and each directory is
  removed without an error straight after.

**Verify:** each of these passes:

- `go test ./web/bridge -run 'FleetClose|Background' -race -count=1`
- `GOMAXPROCS=1 go test ./web/bridge -run 'TestFactoryHTTPCompletion' -count=500`
- `GOMAXPROCS=2 go test ./cmd/webbridge -run 'TestStartupServesWhileFactoryRecoveryIsBlocked$' -count=500`

## Task 2: one session for the composer test

**Goal:** no second session can settle the test's access request.

**Files:** `internal/app/tui/model_test.go`.

**Steps:**

1. Let `newSendNowFixture` take optional functions that change its `service.Deps` before the session is opened, as a
   last variadic parameter, so its other callers do not change.
2. In `TestSendNowComposerRoutesSuspendedAsyncResultsOnce`, build `g` with the test's `AccessRequest` and
   `ResolveAccess` that way. The state is made inside the fixture, so the function reads it from the `Deps` it is
   given. Remove the second `acptest.Open` and the assignment to `g.m.sess`.
3. If `testModelStubWith`'s stub does not pass the access calls to its session, open one `acptest` session in the
   fixture instead of the stub's when the option is given. There must be only one session on the state.

**Tests:** the existing test, with its assertions unchanged.

**Verify:** `GOMAXPROCS=1 go test ./internal/app/tui -run 'TestSendNowComposerRoutesSuspendedAsyncResultsOnce$'
-count=500` passes.

## Final verification

```bash
gofmt -l cmd internal web | (! grep .)
go vet ./cmd/webbridge ./web/... ./internal/app/tui
go test ./cmd/webbridge ./web/bridge ./internal/app/tui -count=1
```
