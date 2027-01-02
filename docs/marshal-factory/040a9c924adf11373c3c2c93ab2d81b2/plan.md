# A merged pull request ends its item

**Goal:** an item whose pull request merged never stays open over an unconfirmed draft or ready step.
**Spec:** `docs/factory-merged-step/feature-spec.md` (E1–E4)
**Factory key:** `factory-merged-step`
**Needs:** `factory-refused-token`
**Base commit:** `3025179f255fb6ce59c35a7f0ba1f20fa61c8917`
**Non-goals:** open pull requests whose step was refused (the refused-token item settles those); publish, restack, seed and merge steps; any screen.

**Assumptions, verified at the base:**

- `recoveryOutcome` (`web/bridge/factory_recovery.go`) confirms `set_ready` and `set_draft` only when the observed pull request's `Draft` flag, head and base match the step. A merged pull request never shows `Draft` true.
- `reconcile` handles a dispatched or uncertain last effect. For a `stopping` item it settles `implement`, `describe` and `review` once `recoveryStopConfirmed` holds (history `stop_observed_idle`). `factoryStopUnsettled` names the same three kinds, and `settleCancelledStops` calls `reconcile` for them on each pass.
- `factoryEffectInFlight` keeps an item with an uncertain effect out of the scheduler, so nothing else ends the stop.
- `factoryMergedWhenReady` (`web/bridge/factory_controller.go`) closes without a question only when the item's last effect is a `set_ready` completed for the merged head, in the revision in force, with no decision open.

## Contracts

```go
// web/bridge/factory_recovery.go

// factoryDraftStep reports whether kind only changes a pull request's draft
// flag: set_ready or set_draft.
func factoryDraftStep(kind string) bool

// factoryDraftStepMerged reports that the observation read the item's own
// delivery pull request, by number, and it merged.
func factoryDraftStepMerged(item FactoryItem, obs FactoryObservation) bool

// web/bridge/factory_controller.go

// factoryReadyStep is the set_ready that last made the item ready: the last
// effect that is not a set_draft without a successful outcome. It is nil when
// that effect is not a set_ready.
func factoryReadyStep(i FactoryItem) *FactoryEffect
```

New history kind, written with the effect's id: `draft_step_merged`, message `the pull request merged, so whether the <kind> step ran no longer matters`.

## Task 1: A merge settles the step

**Goal:** E1 and E4.
**Files:** `web/bridge/factory_recovery.go`, `web/bridge/factory_recovery_test.go`

**Steps:**

1. Add the two functions. `factoryDraftStepMerged` is false when `obs.Error` is not empty, `obs.PR` is nil, the item has no pull request, the numbers differ, or `obs.PR.State` is not `merged`.
2. In `reconcile`, directly after the block that applies `recoveryOutcome`, settle a last effect that is a draft step when `!c.executing(e.ID)` and `factoryDraftStepMerged`. Mark it `completed`, with an outcome that has the message above as `Error` and `Confirmed: true`. Write the history event, and clear a `recovery` decision.
3. A `recovering` item takes `factoryStateAfterRecovery(e)`. A `stopping` item stays `stopping`.

**Tests:**

- `TestAMergeSettlesAnUncertainSetDraft`: the effect completes, the decision is cleared and one `draft_step_merged` event is written.
- `TestAMergeSettlesAnUncertainSetReady`.
- `TestAnotherPullRequestsMergeSettlesNothing`: a different number leaves the item as it was.
- `TestAnUnreadPullRequestSettlesNothing`: an observation with an error leaves the step uncertain.

**Verify:** `go test ./web/bridge -run 'Settles|Recover'`

## Task 2: Ready work that merged closes

**Goal:** E2.
**Files:** `web/bridge/factory_controller.go`, `web/bridge/factory_prompt_merge_test.go`

**Steps:**

1. Add `factoryReadyStep`, walking the effects from the newest. It passes over a `set_draft` only while its outcome is missing, unconfirmed or has an error.
2. `factoryMergedWhenReady` reads that effect instead of `factoryLastEffect`. Its other conditions stay as they are, so an effect still in flight or an open decision keeps today's rule.

**Tests:**

- `TestAMergeAfterAFailedReturnToDraftClosesTheItem`: a completed `set_ready`, then an uncertain `set_draft`, then the merge. Within two ticks the item is `closed`, with no `delivery_decision` event.
- `TestAMergeAfterASuccessfulReturnToDraftStillAsks`: the `set_draft` completed, so the item asks what the run does next.
- `TestAMergeOfAnotherHeadStillAsks`: the merged head differs from the one the `set_ready` confirmed.

**Verify:** `go test ./web/bridge -run 'Merge'`

## Task 3: A pause does not wait for the step

**Goal:** E3.
**Files:** `web/bridge/factory_recovery.go`, `web/bridge/factory_stop_collection_test.go`

**Steps:**

1. `factoryStopUnsettled` also accepts draft steps.
2. In `reconcile`, the branch for a `stopping` item that settles worker turns also settles a draft step under the same proof, `recoveryStopConfirmed`, and only when `!c.executing(e.ID)`. For a draft step the outcome's `Error` is `stopped before the <kind> step was confirmed` and the event's message is `every worker is idle; whether the <kind> step ran is unknown`. Worker turns keep their present words.

**Tests:**

- `TestAPauseEndsOverAnUncertainSetDraft`: with parked workers the item reaches `stopped` within two ticks.
- `TestAPauseWaitsForABusyWorkerOverASetDraft`: a worker with a turn running leaves the item `stopping` at the same version.
- `TestAPausedItemMayBeClosedAfterAnUncertainSetDraft`: `close` is admitted once it is `stopped`.

**Verify:** `go test ./web/bridge -run 'Pause|Stop'`

## Final verification

- `gofmt -l web` prints nothing; `go vet ./...` is clean.
- `go test ./web/...`

## Integration note

The refused-token item changes the same part of `reconcile`, so this one is built on it. No wire type or screen changes.
