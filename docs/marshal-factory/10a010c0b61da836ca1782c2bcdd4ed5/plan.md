# A cancelled check runs again before a person is asked: plan

**Goal:** a check the forge cancelled, timed out or could not start is re-run once before the item stops for a person.
**Spec:** `docs/factory-cancelled-check/feature-spec.md`
**Factory key:** `factory-cancelled-check`
**Needs:** none
**Base commit:** `aa7b774f028fa94ee58f5bac9971bfb38ddef918`
**Non-goals:** no fresh run (a merge of the target) for a cancelled check; no change to failed, skipped or `action_required` checks; no contract field, setting or screen.

**Assumptions, verified at the base:**

- `EvaluateFactoryCI` (`web/bridge/factory_forge.go`) answers `blocked` for the conclusions `cancelled`, `timed_out`, `action_required`, `stale` and `startup_failure`, required or not. `blocked` outranks `failed`.
- Four places in `deriveFactoryEffect` (`web/bridge/factory_controller.go`) turn that into `factoryDecision(&i, "ci_unavailable", factoryChecksBlockedReason, now)` for a round's published head: the `default:` after a publish's park, the `case "blocked", "unavailable":` after the reviewer's park, and the two `default:` branches after a restack and after a rewind repair. A fifth, inside `factoryRoundRepairsNothing`'s branch, re-reads evidence and is left alone.
- The `"rerun"` effect (`web/bridge/factory_effects.go`) asks only for `factoryRoundFailedChecks`, and is refused when there is none. Its outcome is recorded on `FactoryRound.Reruns`, and `factoryRoundRerun`, `factoryRerunPending`, `factoryRerunDeferredOut` and `factoryRoundChecksRunning` read it.
- GitHub's `ReRunFactoryCheck` uses the `rerun-failed-jobs` endpoint, which also starts a run's cancelled jobs. `observed.CheckReRunnable` is false for a forge that offers no re-run.
- `TestFactoryRerunInProgressDoesNotBlockOnTheFirstAttemptsSkip` (`web/bridge/factory_ci_rerun_race_test.go`) already covers a cancelled check seen while a re-run is pending.

Commit each task with the subject `factory-cancelled-check: task N — <title>` and the trailer `Plan-step: N`.

## Contracts

```go
// web/bridge/factory_controller.go

// factoryRoundUnfinishedChecks returns the checks on r's head that the forge
// ended before they gave a result: completed with cancelled, timed_out or
// startup_failure. A picture review is never one.
func factoryRoundUnfinishedChecks(r FactoryRound) []FactoryCheck

// factoryRoundRerunnableChecks is what one re-run request may ask for: the
// round's failed checks, then its unfinished ones.
func factoryRoundRerunnableChecks(r FactoryRound) []FactoryCheck

// factoryRoundConfirmBlockedCI decides what to do about a head whose checks are
// blocked before a person is asked. wait means the item waits, for the run's
// other jobs or for a re-run already requested; step "rerun" asks the forge to
// run the unfinished checks again. Neither means the block stands: something
// other than an unfinished check blocks the head, each unfinished check was
// already re-run on it, or the forge cannot re-run.
func factoryRoundConfirmBlockedCI(i *FactoryItem, r *FactoryRound, observed FactoryObservation, now time.Time) (wait bool, step string)
```

## Task 1: Re-run an unfinished check once

**Goal:** a head blocked only by unfinished checks gets one re-run, then today's stop.
**Files:** `web/bridge/factory_controller.go`, `web/bridge/factory_effects.go`, new `web/bridge/factory_cancelled_check_test.go`

**Steps:**

1. Add the three functions beside `factoryRoundFailedChecks` and `factoryRoundConfirmFailedCI`.
2. `factoryRoundConfirmBlockedCI` works in this order:
   1. Evaluate a copy of the round's checks in which every unfinished check's conclusion is `success`, with `EvaluateFactoryCI` and `factoryRequiredChecks`. When that is still `blocked` or `unavailable`, something else blocks the head: return neither.
   2. When an unfinished check has a re-run that `factoryRerunPending` says is pending, set the state to `checking` and wait.
   3. When every unfinished check already has a re-run on the round, return neither.
   4. When `observed.CheckReRunnable` is false or `factoryRerunDeferredOut` is true, return neither.
   5. When `factoryRoundChecksRunning` is true, set the state to `checking`, call `factoryNoteChecksWait`, and wait.
   6. Return `"rerun"`.
3. At each of the four places named above, when the round's state is `blocked`, call it before `factoryDecision`. On wait, return the item with no effect. On `"rerun"`, set `kind, role = "rerun", ""` and leave the switch by the path a failed check's `"rerun"` takes, so no later statement replaces `kind`. Otherwise raise the decision as today. A state of `unavailable` keeps today's behaviour.
4. In the `"rerun"` effect, iterate `factoryRoundRerunnableChecks` instead of `factoryRoundFailedChecks`, and change the refusal to `re-run without a failed or unfinished check`. Do not change the other callers of `factoryRoundFailedChecks`: an unfinished check is not a failure to repair.

**Tests** (in `factory_cancelled_check_test.go`, reusing `raceItem`, `raceObservation` and `raceCheck`; set `CheckReRunnable` on the observation where a re-run is expected):

- `TestACancelledCheckIsRunAgain`: a table over `cancelled`, `timed_out` and `startup_failure`; each derives one `rerun` effect and no decision.
- `TestACancelledCheckIsRunAgainAfterTheReview`: the same after the reviewer's park, with a clean review and with one that sends the item back.
- `TestACheckCancelledTwiceAsksAPerson`: with the re-run recorded and a newer cancelled result, the item stops with `ci_unavailable`.
- `TestACancelledCheckWaitsForItsRun`: while another check runs, the item waits in `checking` with no effect.
- `TestACheckWaitingForApprovalIsNotRunAgain`: `action_required` stops the item, also beside a cancelled check.
- `TestACancelledCheckOnAForgeWithNoRerun`: `CheckReRunnable` false stops the item.
- `TestTheRerunAsksForCancelledChecks`: the effect asks the forge once for a run with one failed and one cancelled job, and records both.

Tests that prove a cancelled check stops an item at once, such as those in `factory_ci_blocked_autoclear_test.go`, set `CheckReRunnable` false if they need it; change nothing else in them.

**Verify:** `go test ./web/bridge -run 'Cancelled|Rerun|Blocked|FreshRun|FactoryCI|TestACheck'`

## Final verification

- `gofmt -l web` prints nothing; `go vet ./web/...` is clean.
- `go test ./web/bridge/...`

## Integration note

An item already stopped on a cancelled check is not re-run by itself: *Check again* derives its next step, which is then the re-run.
