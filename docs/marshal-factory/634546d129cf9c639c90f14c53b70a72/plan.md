# An item that cannot start says the repository can't be read — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md)
**Base commit:** `12a0b3c0f`. Line numbers are from that commit; find each anchor by name.

## Goal

A queued item whose base commit cannot be read raises a `ci_unavailable` decision
with the new cause `repository_unreadable`, clears it when a read succeeds, and
always starts from `queued`.

## Non-goals

No new decision kind, no `web/bridge/contract` change, no Dart regeneration, no
token check at approval. No change to an item that has any effect, round or base.

## Assumptions

Go work is all in `web/bridge/`, which is standard library only.

- `deriveFactoryEffect` (`factory_controller.go`, ~1937) returns with nothing when
  the item is queued, has no `BaseSHA`, and the observation has none.
- `factoryEffects.Observe` (`factory_effects.go`, ~523) records a failed read with
  `o.setError` and usually returns a nil error. The target head is read under
  `if item.BaseSHA == "" && item.Stack == nil && len(item.Approvals) > 0 && f.fleet.git != nil`.
- `Fleet.targetHead` returns `"", nil` when the remote has no such branch.
- `FindFactoryPR` runs after it for an item with a branch and no pull request, so a
  forge refusal replaces git's bare exit status in `ErrorCause`.
- In `scheduleItem`'s switch on `r.class` (~8238), `case observePermanent:` acts only
  when `err != nil`. In `case observeOK:` the `factoryTransientDecision` branch sets
  `dst.State = "checking"`.
- The `retry` command's apply (~10708) sets `i.State = "repairing"`.
- `observeFor` (~7255) records failures in `c.obs.failing` for `observeTransient` and
  deletes them for `observePermanent`.
- The wire has no list of causes. `FactoryItemStatus.Cause` is a string, and the app
  switches on it in `stopCopyOf` (`app/lib/src/model/work_item_model.dart`, ~1356).

## Contracts

In `factory_types.go`, on `FactoryObservation`, after `CheckFreshRunnable`:

```go
	// BaseMissing says the repository was read and has no branch with the item's
	// target name, which an empty BaseSHA alone does not say. It is
	// bridge-internal and never serialized.
	BaseMissing bool `json:"-"`
```

In `factory_forge_errors.go`:

```go
// factoryRepositoryUnreadablePrefix starts the reason of a `ci_unavailable`
// decision raised for an item that has not started because its base commit cannot
// be read. A later read that finds the base clears it.
const factoryRepositoryUnreadablePrefix = "the repository can't be read: "

// factoryRepositoryUnreadable reports whether the decision is that one.
func factoryRepositoryUnreadable(d *FactoryDecision) bool

// factoryNotStarted reports whether the item has done nothing yet: it has an
// approval, and no base, stack, effect, round or pull request. Its next step
// starts by reading the target branch's head, so it belongs in `queued`.
func factoryNotStarted(i FactoryItem) bool

// factoryForgeRefused reports whether the failure is the forge's own refusal of
// the repository: a forgeAPIError with status 401, 403 or 404.
func factoryForgeRefused(err error) bool
```

In `factory_controller.go`:

```go
// startUnreadable raises the question an item that has not started asks when its
// base commit cannot be read. detail is the forge's answer or the missing branch.
// It writes nothing for an item that is held or already asks something.
func (c *FactoryController) startUnreadable(i FactoryItem, detail string) error
```

In `factory_status.go`, with the other causes:

```go
	factoryCauseRepositoryUnreadable = "repository_unreadable"
```

## Task 1: Raise the question

**Goal:** a refused read or a missing branch on an item that has not started becomes a decision.

**Files:** `web/bridge/factory_types.go`, `factory_forge_errors.go`, `factory_effects.go`,
`factory_controller.go`, `factory_forge_resilience_test.go`

**Steps:**

1. Add the field, the constant and the three helpers from Contracts.
   `factoryNotStarted` needs `len(i.Approvals) > 0`, `i.BaseSHA == ""`, `i.Stack == nil`
   and empty `Effects`, `Rounds` and `PRs`.
2. In `factoryEffects.Observe`, where the target head is read: when `targetHead`
   returns no error and an empty sha, set `o.BaseMissing = true`.
3. In `observeFor`, right after `classifyObservationFailure`: when the class is
   `observePermanent`, `r.err == nil`, `factoryNotStarted(i)` and
   `!factoryForgeRefused(failure)`, set `r.class = observeTransient`. The existing
   transient path then logs it, backs off, and raises after `factoryTransientWindow`.
4. Add `startUnreadable`. Return nil when `i.Decision != nil` or `factoryHeld(i)`.
   Otherwise use `c.internalUpdate(i, "observe_error", …)` with the same
   `ErrFactoryConflict` guard its neighbours use, and call `factoryDecision` with kind
   `ci_unavailable` and reason `factoryRepositoryUnreadablePrefix + detail`.
5. In `scheduleItem`, at the top of `case observePermanent:`, when
   `factoryNotStarted(i)` and `factoryForgeRefused` holds for
   `factoryObservationFailure(r.obs, r.err)`, return `c.startUnreadable(i, failure.Error())`.
   This covers a nil and a non-nil `err`. Leave the rest of the case as it is.
6. In `case observeOK:`, before the existing blocks: when `factoryNotStarted(i)`,
   `i.Decision == nil`, `i.State == "queued"` and `obs.BaseMissing`, return
   `c.startUnreadable(i, …)` with detail `it has no branch named "<target>"`, from the
   newest approval's `Config.TargetBranch`.

**Tests** (in `factory_forge_resilience_test.go`, using `newResilienceFixture` and
`resilienceItem` with a mutate that makes the item queued, with no base, workers, PRs,
rounds or effects):

- `TestFactoryQueuedItemAsksWhenTheForgeRefusesTheRepository`: for 401, 403 and 404 in
  `Error`/`ErrorCause` with a nil error, one tick gives `needs_input`, `ci_unavailable`
  and a reason with the prefix and the forge's text.
- `TestFactoryQueuedItemAsksOnceForARefusedRepository`: more ticks leave the version alone.
- `TestFactoryQueuedItemAsksWhenTheTargetBranchIsMissing`: `BaseMissing` with no error
  asks, and the reason names the branch.
- `TestFactoryQueuedItemWaitsOutAnUnclearReadFailure`:
  `errors.New("git ls-remote: exit status 128")` asks nothing before
  `factoryTransientWindow` and asks after it.
- `TestFactoryHeldQueuedItemAsksNothing`: a held item's version does not move.
- `TestFactoryQueuedItemWithNoBaseAndNoFailureStaysQueued`: an empty observation changes
  nothing, which existing fakes rely on.

**Verify:** `go test ./web/bridge/ -run 'TestFactoryQueuedItem|TestFactoryHeldQueued|TestFactoryTransient|TestFactoryAuthError|TestClassifyObservationFailure'`

**Commit:** `Factory: an item that cannot read its repository asks`, with the trailer `Plan-step: 1`

## Task 2: Clear it, and always start from the queue

**Goal:** a good read closes the question, and neither that nor a Retry skips the base read.

**Files:** `web/bridge/factory_controller.go`, `factory_forge_resilience_test.go`

**Steps:**

1. In `case observeOK:`, before the `factoryTransientDecision` block, add one for
   `factoryRepositoryUnreadable(i.Decision) && factoryNotStarted(i) && obs.BaseSHA != ""`.
   Follow the transient block's shape: clear the decision with
   `internalUpdate(i, "observe_recovered", …)`, set `dst.State = "queued"`, and append one
   `ci_unavailable_cleared` event: "the repository can be read again, so the item is queued".
   Do not append `factoryEventChecksStarted`. Set `i = cleared`.
2. In the transient block, when `factoryNotStarted(*dst)`, set `dst.State = "queued"` and
   append only the cleared event. Any other item keeps `checking` and both events.
3. In the `retry` apply, set `i.State = "queued"` in place of `"repairing"` when
   `factoryNotStarted(*i)`.

**Tests:**

- `TestFactoryUnreadableRepositoryClearsWhenTheBaseIsRead`: after the question, a read with
  a `BaseSHA` clears it, and the item goes on to its first spawn with that base. Advance the
  clock past `factoryWaitingObserveEvery`.
- `TestFactoryUnreadableRepositoryStaysWhileTheReadFails`: a second refused read keeps the
  same decision ID.
- `TestFactoryTransientStartFailureReturnsToTheQueue`: a queued item stopped by a long
  outage clears to `queued`, and its first spawn has a base.
- `TestFactoryRetryBeforeStartReturnsToTheQueue`: a retry command gives `queued`, not
  `repairing`, and no spawn is prepared until a base is read.
- `TestFactoryRetryAfterStartStillRepairs`: an item with a round and an effect gives `repairing`.

**Verify:** `go test ./web/bridge/ -run 'TestFactoryUnreadable|TestFactoryTransient|TestFactorySustained|TestFactoryPermanent|TestFactoryRetry'`

**Commit:** `Factory: an unreadable repository's question closes by itself`, with the trailer `Plan-step: 2`

## Task 3: Say it in plain words

**Goal:** the status, the explanation and the Studio name the repository, not a pull request.

**Files:** `web/bridge/factory_status.go`, `factory_status_test.go`, `factory_explain.go` and
its test, `app/lib/src/model/work_item_model.dart`, `app/test/model/work_item_model_test.dart`

**Steps:**

1. Add the cause constant. In `factoryStopCause`'s `ci_unavailable` switch, add a case for
   `factoryRepositoryUnreadable(i.Decision)` before the default.
2. Where `factoryExplainWhat(kind)` is called for an item's decision, use
   "The item's repository couldn't be read." when `factoryRepositoryUnreadable` holds. Keep
   the function's signature.
3. In `stopCopyOf`'s switch on `cause`, add `repository_unreadable` with title
   "The repository can't be read" and body "The project's access token may not cover it, or
   the target branch may not exist. Check the token in Settings › Connections. The item
   starts by itself once the repository can be read."

**Tests:**

- Extend `TestFactoryStopCauseSplitsCIUnavailable` with "an unreadable repository".
- `TestFactoryExplainNamesAnUnreadableRepository`: the sentence for this decision does not
  contain "pull request".
- In `work_item_model_test.dart`, beside the `forge_unreachable` case: the new cause gives
  that title, and its body names Settings › Connections.

**Verify:** `go test ./web/bridge/ -run 'TestFactoryStopCause|Explain'` and
`cd app && flutter test test/model/work_item_model_test.dart`

**Commit:** `Studio: say when an item's repository can't be read`, with the trailer `Plan-step: 3`

## Final verification

```bash
gofmt -l web/bridge
go vet ./web/...
go test ./web/...
cd app && flutter analyze && flutter test test/model
```

## Integration note

PR #837 also edits `factory_controller.go` and adds a field beside `CheckFreshRunnable`.
The changes do not overlap in meaning; keep both sides if they conflict.
