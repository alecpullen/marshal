# Factory auto-settle — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md)
**Factory key** `factory-auto-settle`
**Needs** `factory-self-resolving-stops`, `factory-restack-merged-branch`.
**Not alongside** `factory-worker-tmp`.
**Authored against** `main` at `816af761b`. Re-find the anchors on your base.
**Skill:** `marshal-writing-plans`

## Goal

Before a `recovery` decision waits on a person, the controller runs "Check
again" (`reconcile` without attestation) itself, once per effect. Every action
the factory takes on a person's behalf is marked `auto` in the history.

## Non-goals

- Attesting that a worker stopped (`attest=true`, or `stop_worker`): that stays
  a person's act.
- Changing reconcile's proofs, or any per-cause settlement the other fix plans
  add.
- A Studio settings form: the switch is set through the project settings API.

## Assumptions

- `recovery` decisions are raised with `factoryDecision(dst, "recovery", …)`
  in several places in `factory_controller.go`: the run-error,
  continuation-rejected and complete-failed paths in `finishEffect`, and the
  shutdown path that uses `factoryShutdownUnconfirmed`
  (`factory_recovery.go`). This plan leaves those sites alone and acts later,
  from the tick.
- `FactoryController.tick(ctx)` (`factory_controller.go`) runs a fixed sequence
  of passes, including `c.answerRecommendedQuestions(ctx)`, which is the model
  for a pass that acts on parked items. That pass loops over `c.store.List()`,
  skips items with no decision or `!factoryOwnsState`, treats
  `ErrFactoryConflict` as "moved on", and logs other errors with
  `c.logItemError`.
- `c.reconcile(ctx, item, attest bool, reason string) (FactoryItem, error)`
  (`factory_recovery.go`) is what the `reconcile` command calls
  (`factory_controller.go`, `c.reconcile(ctx, saved, cmd.ConfirmPreviousWorkerStopped, cmd.Reason)`).
- `contract.FactoryEvent` (`web/bridge/contract/factory.go`) appends optional
  fields with `omitempty` so old records keep their bytes.
- Project settings reach the controller through `SetProjectSettings`
  (`factory_controller.go`) as `ProjectSettings` (`contract/projectsettings.go`),
  whose `FactoryDefaults` is validated by `factoryValidateDefaults`
  (`projects.go`).

## Contracts

```go
// web/bridge/contract/factory.go — appended to FactoryEvent.

// Auto marks an event the factory journalled on a person's behalf: a check,
// retry or settlement a person would otherwise have had to send. Omitted when
// false, so every earlier record keeps its bytes.
Auto bool `json:"auto,omitempty"`

// web/bridge/contract/projectsettings.go — appended to FactoryDefaults.

// AutoSettle turns off the automatic "Check again" before a recovery waits on
// a person when it is false. nil means on.
AutoSettle *bool `json:"autoSettle,omitempty"`

// web/bridge/factory_auto_settle.go (new)
const factoryAutoSettleDelay = 30 * time.Second
const factoryAutoReconcileKind = "auto_reconcile"

func (c *FactoryController) autoSettleRecoveries(ctx context.Context) error

// factoryAutoSettleDue reports whether item's recovery decision is due its one
// automatic check at now.
func factoryAutoSettleDue(i FactoryItem, now time.Time) bool
```

## Task 1: one automatic reconcile per recovery

**Goal:** a recovery that is older than 30s and hasn't been checked
automatically is reconciled once by the controller.

**Files:**
- `web/bridge/factory_auto_settle.go` (new)
- `web/bridge/factory_controller.go`
- `web/bridge/contract/factory.go`
- `web/bridge/contract/projectsettings.go`
- `web/bridge/factory_auto_settle_test.go` (new)

**Steps:**
1. Add the `FactoryEvent.Auto` and `FactoryDefaults.AutoSettle` fields from
   Contracts.
2. `factoryAutoSettleDue(i, now)` returns true when all of these hold:
   - `i.State == "needs_input"`;
   - `i.Decision != nil` and `i.Decision.Kind == "recovery"`;
   - `!strings.Contains(i.Decision.Reason, factoryShutdownUnconfirmed)`;
   - `now.Sub(i.Decision.CreatedAt) >= factoryAutoSettleDelay`;
   - no history event with `Kind == factoryAutoReconcileKind` has an `EffectID`
     equal to the last effect's ID (`factoryLastEffect(i)`).
3. `autoSettleRecoveries(ctx)` follows the shape of `answerRecommendedQuestions`.
   For each due item:
   - skip it if the project's `AutoSettle` is explicitly false (read through
     the project settings function the controller already holds);
   - journal the attempt first, with
     `c.internalUpdate(item, factoryAutoReconcileKind, …)` appending
     `FactoryEvent{At: c.now(), Kind: factoryAutoReconcileKind, EffectID: last.ID, Message: "checked again automatically", Auto: true}`.
     Doing this first means a crash or restart never repeats it;
   - then call `c.reconcile(ctx, updated, false, "checked again automatically")`;
   - if the item still holds a recovery decision afterwards, prefix its reason
     with `"Checked again automatically at <RFC3339 time>: "` in one further
     `internalUpdate`;
   - treat `ErrFactoryConflict` as "moved on", as the model pass does.
4. In `tick`, call `c.autoSettleRecoveries(ctx)` right after
   `c.answerRecommendedQuestions(ctx)`, with the same error handling.

**Tests** (injected clock and fake effects, following the existing reconcile
tests in `factory_recovery_test.go`):
- `TestAutoSettleReconcilesOnceAfterDelay`: a reconcilable recovery is not
  touched at 10s. At 31s it is reconciled and the decision clears. One
  `auto_reconcile` event with `Auto` is journalled.
- `TestAutoSettleUnprovableKeepsDecisionWithNote`: the decision stays and its
  reason starts with "Checked again automatically".
- `TestAutoSettleNeverRepeatsForSameEffect`: across two more ticks, and across
  a controller restart over the same store, there is still one event.
- `TestAutoSettleSkipsShutdown`.
- `TestAutoSettleOffBySetting`.

**Verify:** `go test ./web/bridge -run 'AutoSettle' -count=1` passes.

## Task 2: mark the automatic actions

**Goal:** the factory's own settlements carry `Auto: true`, and the Studio
labels them.

**Files:**
- `web/bridge/factory_controller.go`
- `web/bridge/factory_recovery.go`
- `app/lib/src/client/contract.g.dart` (regenerated)
- the Studio timeline row that renders history events. Find it by searching
  `app/lib/src/ui` for `stall_retry`.
- `web/bridge/factory_auto_settle_test.go`

**Steps:**
1. Set `Auto: true` where these events are appended:
   - `stall_retry` (search `Kind: "stall_retry"`);
   - `need_conflict_resolved` and `need_conflict_answered`
     (`factory_controller.go`);
   - `restack_refused_cleared` (`factory_recovery.go`);
   - `pr_head_adopted` when the factory adopted the head itself (search
     `pr_head_adopted`);
   - every event the self-resolving-stops and restack fixes added, if they are
     on your base (search their factory keys in `docs/` for the event names).
2. Regenerate Dart:
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
3. In the timeline row widget, show the word "automatically" after the event's
   time when `event.auto` is true. Use the kit's secondary text role from
   `tokens.dart`, not a new style. Update its fixture in
   `app/test/support/screens.dart` with one automatic event.

**Tests:**
- `TestStallRetryEventIsAuto`;
- `TestNeedConflictResolvedEventIsAuto`;
- a widget test checking that an automatic event shows "automatically".

**Verify:**
- `go test ./web/bridge -count=1` passes;
- `go test ./web/bridge/contract/dartgen -count=1` passes;
- in `app/`, the timeline widget test and `test/design_rules_test.dart` pass.

## Final verification

- `gofmt -l web/` prints nothing.
- `go vet ./web/...` passes.
- `go test ./web/bridge/... -count=1` passes.
- In `app/`: the analyzer is clean and the widget test suite passes.
