# Factory watch wakes only when it matters

**Goal.** Routine moves of watched work are held for the next update, or an hour, instead of each starting one.

**Spec.** [docs/marshal-wakes-less/feature-spec.md](../feature-spec.md) (W1 to W5).

**Base commit.** `173367e09` on `main`.

**Non-goals.** No change to the update's prompt, the wire types, the Studio, threads, or what counts as notable at all.

**Assumptions.** All of these are in `web/bridge/marshal_watcher.go` unless named.
- `marshalNotableChanges` makes the notables, `coordinatorWatchAdvance` marks the person's own changes `Quiet` from `quietItems`,
  `mergeMarshalNotables` folds them into `state.Held`, and `marshalUpdateDue` decides.
- `marshalFinishesCommitment` says whether an item closes the last of an open commitment.
- `marshalLoud(held)` counts what is not `Quiet`. It drives `FirstHeldAt`, the quiet streak and the visible `Held`, here and in
  `web/bridge/marshal_watch_store.go`. `marshal_update.go` clears `Held` and `FirstHeldAt` when an update is sent.
- `watch.json` holds `marshalWatcherState`. A `Held` written by the old build has no `Routine`, so it reads as waking and is told once.

## Contracts

```go
// marshalRoutineWait is the longest a routine change waits for something worth
// waking the model for before it is told on its own.
const marshalRoutineWait = time.Hour

// marshalWakes is the states entering which starts an update.
var marshalWakes = map[string]bool{"needs_input": true, "recovering": true, "stopped": true, "ready": true}

// marshalNotable gains, last:
	// Routine marks a step of the work itself. It is held and told with the
	// next update, and starts one only after marshalRoutineWait.
	Routine bool

// marshalRoutine reports whether an item now in state to is routine news.
// finishes is whether its change closed the last item of an open commitment.
func marshalRoutine(to string, finishes bool) bool

// marshalLoud keeps its signature and counts the held changes that are
// neither Quiet nor Routine.

// marshalWatcherState gains, last:
	// RoutineHeldAt is when the oldest held routine change was held, zero when
	// none is.
	RoutineHeldAt time.Time `json:"routineHeldAt,omitempty"`

// marshalPace gains RoutineHeldAt time.Time.

// mergeMarshalNotables gains a last parameter, finishes map[string]bool: the
// items whose latest change closed the last item of an open commitment.
```

## Task 1 — The rule

**Goal.** Only what matters starts an update, and routine news waits an hour at most.

**Files.** `web/bridge/marshal_watcher.go`, `web/bridge/marshal_watch_store.go`, `web/bridge/marshal_update.go`,
`web/bridge/marshal_watcher_test.go`, `web/bridge/marshal_watch_pass_test.go`, `web/bridge/marshal_update_test.go`,
`docs/marshal-always-on/feature-spec.md`.

**Steps.**
1. Add the contracts. `marshalRoutine` is `!finishes && !marshalWakes[to]`.
2. In `coordinatorWatchAdvance`, fill `finishes` where `quietItems` is filled, from the same `marshalFinishesCommitment` call, for every
   item read, not only a person's. Set `Routine` on each notable that names an item, in the loop that sets `Quiet`. Do it before the
   hand-backs are appended, so a hand-back is never routine. The scheduler's notable names no item and is never routine.
3. In `mergeMarshalNotables`, set `Routine` wherever `To` is replaced: from the notable in the first place, and from
   `marshalRoutine(readState, finishes[h.ItemID])` in the second. So a held "needs input" that was answered and moved on becomes routine,
   and a routine hold that reaches `ready` wakes.
4. After the merge, keep `RoutineHeldAt`: zero when no held change is routine and not quiet, else set to `now` when it was zero.
   `FirstHeldAt` keeps its rule through `marshalLoud`. Clear `RoutineHeldAt` beside `FirstHeldAt` in `marshal_update.go`, and copy it in
   `copyWatcherState` if that function names fields.
5. In `marshalUpdateDue`, replace the check on `marshalLoud` with this, keeping every other line and its order:

   ```go
   routineDue := !st.RoutineHeldAt.IsZero() && now.Sub(st.RoutineHeldAt) >= marshalRoutineWait
   if marshalLoud(held) == 0 && !routineDue {
   	return false
   }
   ```

   and make the gather check skip only when the routine wait is out:

   ```go
   if !routineDue && (st.FirstHeldAt.IsZero() || now.Sub(st.FirstHeldAt) < marshalGather) {
   	return false
   }
   ```
6. In `coordinatorWatchAdvance`, the early return on `!wrote && state.FirstHeldAt.IsZero()` must also ask that `RoutineHeldAt` is zero,
   or an hour that ends on an otherwise empty pass is missed. Add `RoutineHeldAt` to the pace it builds.
7. Update D5 and D6 in the always-on spec with W1 to W3, naming this one.

**Tests.** In `marshal_watcher_test.go`: `TestMarshalRoutine` (each state, and closing with and without finishing a commitment),
`TestRoutineAloneWaitsAnHour` (59 minutes is not due, 60 is), `TestRoutineRidesWithAWakingChange`,
`TestRoutineHourStillWaitsForThePerson` (busy, paused, the person's quiet and the 5 minute gap each hold it).
In `marshal_watch_pass_test.go`: `TestWatcherOneUpdateForAWholeRun` (a committed item goes checking, reviewing, repairing, checking,
ready with 10 minutes between; one update is sent, and it says ready), `TestWatcherAnsweredQuestionBecomesRoutine`,
`TestWatcherFinishedCommitmentWakes`, `TestWatcherRoutineHoldSurvivesARestart`, `TestWatcherRoutineLeavesTheStreakQuiet` (visible `Held` is 0
and the quiet checks go on). `TestHandBackStillWakes`.
An existing test that expects an update for a routine move of a committed item is changed to expect the hold, and its comment names W2.
Change no other expectation.

**Verify.** `go test ./web/bridge -run 'TestWatcher|TestMarshal|TestRoutine|TestNotable|TestUpdateDue|TestUrgent|TestPersonChange|TestMergeAlone|TestHandBack|TestThread'`
passes, and passes with `-race`.

**Commit.** `marshal-wakes-less: task 1 — the rule` with `Plan-step: 1`.

## Final verification

`gofmt -l web` prints nothing, `go vet ./web/...` is clean, and `go test ./web/...` passes.
