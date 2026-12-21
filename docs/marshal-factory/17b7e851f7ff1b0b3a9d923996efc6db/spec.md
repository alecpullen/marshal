# Factory collect ended turn: a restart-collected turn that ended without a report

**Factory key** `factory-collect-ended-turn`

## Problem

After a daemon hand-over, the recovery pass collects each worker turn that kept
running through the restart (`collectWorkerEffect`, `web/bridge/factory_recovery.go`).
`factoryWorkers.Collect` (`web/bridge/factory_workers.go`) waits for that turn to
end, then completes the step from the stack after it.

When the turn ended without writing a new final message, `resolveTurnReport`
(`web/bridge/factory_synthesize.go`) returns `ErrFactoryInvalidResult` with
"no new final report in turn". `factory-unsettled-recovery` (#601) made
`applyCollected` treat that error as *nothing proved yet*: the effect stays
`dispatched`, nothing is journalled, and a later pass collects again.

That is right while the turn is still running, but `Collect` only reaches the
report after the turn has ended (`state.Last.TurnID == effect.TurnID`, nothing
running). A turn that has ended will never report anything new, so every later
pass reads the same finished turn and gets the same answer. The item stays in
`turn_collecting` indefinitely.

#601's own spec said: "Only a collection that proves the turn has ended without
a report is settled as a failure." The code never made that distinction.

## Observed

On 2026-12-21, after a redeploy, seven items sat in `turn_collecting` ("the turn
kept running through a restart; collecting it") for 4–10 hours while their
workers reported no turn running. Effects: `implement` and `review`, all
`dispatched`.

Knock-on effects of the same hold:

- **Old builds keep running.** A factory worker moves to the daemon's current
  build only at its item's step boundary (`parkStaleWorker`, `web/bridge/roll.go`).
  An effect stuck in `dispatched` is never a boundary, so the worker keeps an
  old-build `marshal acp` process alive indefinitely. Three older builds were
  still running workers.
- **Capacity is held.** The item keeps its lane and agent slot.
- **The restart status misleads.** `GET /api/daemon` lists these workers in
  `rolling` as "waiting for its step", which reads as normal progress.

## Requirements

1. **R1 — Ended without a report is settled.** When a collection proves that the
   journalled turn has ended (it is the session's last turn and nothing is
   running) and that turn holds no new final report, the step is settled through
   the same bounded, journalled re-dispatch a stalled stream uses
   (`settleStreamStalled`, `factoryStallRetryLimit`):
   - The effect goes back to `prepared` at the same round and head. No repair
     round is charged and no decision is raised.
   - Once the budget is spent, the turn is a confirmed worker failure whose
     reason says it ended without a report.
2. **R2 — Not ended stays in flight.** A collection that did not prove the turn
   ended keeps #601's behaviour: the effect stays `dispatched` and nothing is
   journalled. This covers a cancelled context, a read error, or a turn still
   running.
3. **R3 — The worker rolls.** Once R1 settles the effect, the item reaches a step
   boundary, so a worker on an older build is parked by `parkStaleWorker` and
   resumed on the current build.
4. **R4 — Visible when held.** While an item is collecting a turn whose worker
   reports no turn running, the stale agent's entry in `rolling` says so instead
   of "waiting for its step". Example: "collecting a turn that has ended".
5. **R5 — Existing items heal.** Items already stuck in this state settle on the
   first recovery pass of a build carrying the fix, with no operator action.

## Constraints

- Old journals stay byte-stable: no new stored field, no reordering of history.
  R1 reuses the fields `settleStreamStalled` already writes (`StallRetries`,
  `StallCause`, `Checkpoint`).
- `web/` stays standard library only; no wire change beyond a new waiting-reason
  string in the existing `rolling` entry.
- Already-journalled texts are unchanged.
- Tests use `testenv.Run`, injected clocks and fake hosts; no real daemon, forge
  or provider.

## Out of scope

- A wall-clock limit on a running worker turn.
- Rolling factory workers anywhere other than a step boundary.
