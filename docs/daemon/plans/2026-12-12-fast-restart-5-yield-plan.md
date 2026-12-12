# Fast restart 5: yield at a safe point

Factory: `key: fast-restart-5`, `needs: [fast-restart-2]`, `notAlongside: []`.

When an operator asks, a drain pauses each running factory worker turn before
its next tool or model call, ends it, and parks the worker. On the new build
the worker resumes and carries on with the same step in the same round. It is
never the default.

- **Design:** [fast-restart.md](../fast-restart.md), R5.
- **Authored against:** `main` at `f26ea6d2c`, plus fast-restart plan 2.
- **Executed as:** one commit per task, `fast-restart-5: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move.

## Findings

1. **Hold.** `session/hold` (`internal/acp/hold.go`, `TurnManager.Hold`)
   pauses a session's agent "before its next tool or model call", and
   reports `EventHoldChanged`. Plan 2's `session/turn` reports whether the
   running turn is held.
2. **Cancel.** `Registry.Cancel` (`web/bridge/registry.go:673`) sends
   `session/cancel`. A worker turn that ends with any stop reason other than
   `end_turn` fails its step with `ErrFactoryWorkerFailed`
   (`factory_workers.go`, `Continue`; `Execute` does the same).
3. **The first version's rule.** `durable-restart-drain.md` (*Work that gets
   to finish*): "A drain itself never sends a cancel, ends a conversation,
   stops a watch or parks a worker."
4. **The drain API.** `drainCoordinator.Start` and `Withdraw`
   (`web/bridge/drain.go:766`, `:826`). The CLI is `marshal daemon restart
   --drain` and `--cancel-drain` (`cmd/marshal/daemon.go`). The Studio's
   actions are the host-level opt-in routes described in
   `durable-restart-drain.md` (*Marshal Studio*).
5. **Plan 2.** A dispatched effect records its `TurnID`.

## Decisions

1. **Asking for a yield.**
   - `marshal daemon restart --drain --yield` sets the yield when the drain
     starts.
   - `marshal daemon restart --yield-drain ID` sets it on a drain already
     waiting.
   - The Studio's host-level drain control gains the same action, on the same
     opt-in, taking only the drain ID.
   - A yield is recorded on the drain record and cannot be unset. Withdrawing
     the drain ends it.
2. **What yields.** Only factory worker turns: a dispatched `implement`,
   `review` or continuation effect with a `TurnID`. Interactive turns are
   never yielded.
3. **At a boundary.**
   1. The bridge sends `session/hold` for the worker's session.
   2. When `session/turn` reports the turn held, it ends the turn.
   3. A held turn is between calls, so no tool call is cut short.

   First test that a cancel of a held turn leaves the transcript ending at a
   completed call. If it does not, add `session/yield` to `TurnManager`,
   which ends a held turn at its boundary, and use that.
4. **The factory records a yield, not a failure.**
   - The journal marks the effect `yieldRequested` before the hold is sent.
   - A turn that then ends with `cancelled` completes the effect as `yielded`.
   - A yielded step keeps its round: the work in the checkout stays.
   - The worker is parked with `ResumeTo` set to the same kind of step.
   - On resume, that step is sent with a short continuation prompt: the turn
     was paused for a daemon update, the checkout holds the work so far, and
     it should carry on from where it stopped.
   - No decision is raised.
   - A `cancelled` ending without `yieldRequested` still fails, as today.
5. **The drain.** A yielded effect's reservation is released when its
   outcome is recorded, so activation proceeds once every worker turn has
   reached a boundary.
6. **The rule.** `durable-restart-drain.md` gains one exception: a drain
   yields factory worker turns only when the operator asked for a yield.

## Non-goals

- Yielding interactive turns, watches or commands.
- Choosing to yield automatically.

## Contracts

- Drain record and `contract.DrainStatus`: `Yield` (bool). The socket
  request and the Studio route for setting a yield on drain ID `D`.
- `contract.FactoryEffect`: `YieldRequested` (bool, omitempty); outcome
  status `yielded`. Regenerate the Dart contract.
- CLI flags `--yield` and `--yield-drain ID`.
- Possibly `session/yield` (Decision 3).

## Tasks

1. **Asking for a yield.** Implement Decision 1: record, status, socket route,
   CLI flags and the Studio route on the existing opt-in.
   - Tests: `TestDrainRecordsAYieldAtStart`,
     `TestYieldCanBeSetOnAWaitingDrain`, `TestYieldCannotBeUnset`,
     `TestStudioYieldNeedsTheHostOptIn`.
2. **Ending a held turn cleanly.** Implement Decision 3's test, and
   `session/yield` if it is needed.
   - Tests: `TestCancelOfAHeldTurnEndsAtACompletedCall` (or
     `TestYieldEndsAHeldTurnAtItsBoundary`).
3. **The factory's yield.** Implement Decisions 2 and 4.
   - Tests: `TestYieldedImplementContinuesInTheSameRound`,
     `TestYieldedReviewContinuesInTheSameRound`,
     `TestYieldWaitsForTheRunningToolCall`,
     `TestCancelWithoutYieldStillFails`,
     `TestInteractiveTurnIsNotYielded`.
4. **The drain proceeds.** Implement Decision 5.
   - Test: `TestFullDrainWithYieldActivatesAfterEveryWorkerReachesABoundary`.
5. **Documentation.** Implement Decision 6, document the flags in
   `marshal daemon restart --help` and `docs/daemon/durable-restart-drain.md`,
   and mark R5 done in `fast-restart.md`.

## Verification

`CGO_ENABLED=1 go test ./internal/acp/... ./web/bridge/... ./cmd/...`,
`go vet ./...`, `gofmt -l .`, and the Dart contract currency test.
