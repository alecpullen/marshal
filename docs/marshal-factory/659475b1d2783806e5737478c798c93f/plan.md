# Checks that never run

**Goal:** a check the plan doesn't expect, and which never reports in this repository, stops costing every push an hour; until the factory has learned that, a person can say so with one press.

**Spec:** `docs/checks-that-never-run/feature-spec.md`, rules N1 to N7. It builds on W1 to W6 of "Checks that wait for a person", which are merged.

**Base commit:** `07779269c` (`main`). Anchors were read there.

**Non-goals:** reading workflow files; check runs; changing which checks a plan expects; restarting stopped items.

**Assumptions:**

- `EvaluateFactoryCI` stays a pure function of the evidence. What the factory has learned, and what the person chose, is stamped on the evidence when it is read, so all its callers agree.
- Only commit statuses carry `StartedAt`, so only they can be learned.
- A commit status's URL ends in `/actions/runs/<run>/jobs/<n>` on Forgejo and Gitea.
- Project settings are read live, as `autoSettles` reads them, and are not frozen into an approval.

## Contracts

`web/bridge/contract/factory.go`, in `FactoryCheck` after `Awaits`:

```go
	// Idle is true for a pending check that said nothing for ten minutes while
	// every other check of its workflow run finished. It is evidence for
	// "this check does not report here", never a result.
	Idle bool `json:"idle,omitempty"`
	// NotWaited says why the factory does not wait for this pending check:
	// FactoryNotWaitedLearned or FactoryNotWaitedChosen. "" means it waits. A
	// check the plan expects is waited for whatever this says.
	NotWaited string `json:"notWaited,omitempty"`
```

```go
// Why a pending check is not waited for.
const (
	FactoryNotWaitedLearned = "learned" // it never reports in this repository
	FactoryNotWaitedChosen  = "chosen"  // the project's settings say so
)
```

`web/bridge/contract/projectsettings.go`, last in `FactoryDefaults`:

```go
	// ChecksNotWaited are checks the factory does not wait for in this project
	// while they are pending. It is read when the checks are, and is not a field
	// a work item inherits. A check a plan expects is waited for all the same.
	ChecksNotWaited []FactoryCheckKey `json:"checksNotWaited,omitempty"`
```

`web/bridge/contract/factory_status.go`, in `FactoryItemStatus` after `AwaitedCheck`:

```go
	// OptionalCheck is the pending check this item's plan does not expect, when
	// that is all the item waits for. It is nil otherwise.
	OptionalCheck *FactoryOptionalCheck `json:"optionalCheck,omitempty"`
```

```go
// FactoryOptionalCheck is a pending check the item's plan does not expect.
type FactoryOptionalCheck struct {
	Key FactoryCheckKey `json:"key"`
	// URL is the check's own page, or empty.
	URL string `json:"url,omitempty"`
	// Until is when the factory stops waiting for it by itself, or absent when
	// it will not.
	Until *time.Time `json:"until,omitempty"`
}
```

`web/bridge/factory_check_wait.go` (new):

```go
// factoryCheckIdleAfter is how long a check stays pending before it counts as
// idle, and factoryCheckIdleHeads how many different commits it must have been
// idle on before the factory stops waiting for it (spec N1).
const (
	factoryCheckIdleAfter = 10 * time.Minute
	factoryCheckIdleHeads = 3
	factoryCheckIdleReset = 30 * 24 * time.Hour
)

// factoryCheckRun answers the workflow run a check's URL names, the part before
// "/jobs/", and "" when the URL names none.
func factoryCheckRun(c FactoryCheck) string

// factoryCheckIdle reports whether c said nothing for factoryCheckIdleAfter
// while every other check of its run finished. It answers false for a check that
// is not pending, waits for a person, has no StartedAt, names no run, or is the
// only check of its run.
func factoryCheckIdle(ci FactoryCI, c FactoryCheck) bool

// factoryMarkChecks stamps Idle and NotWaited on ci's pending checks. chosen is
// the project's own list; never says whether a check is known not to report and
// is asked only for a pending check outside expected, and only when expected is
// not empty. A chosen check is stamped chosen even when it is also learned. A
// stamp the evidence already carried is replaced, never kept.
func factoryMarkChecks(ci *FactoryCI, expected, chosen []FactoryCheckKey, never func(FactoryCheckKey) bool)

// factoryOptionalCheck answers the first check, by name, that is pending, not
// expected and waits for nobody, when every other check would let the item go
// on. It answers false when anything else is running, missing, failed or
// blocked, or when the evidence is for another head.
func factoryOptionalCheck(i FactoryItem, ci *FactoryCI) (FactoryCheck, bool)

// NeverReports reports whether key is known not to report in repoID (spec N1),
// from the rounds of every item the store holds, archived ones included. It reads
// them under the store's lock and copies nothing.
func (s *FactoryStore) NeverReports(repoID string, key FactoryCheckKey, now time.Time) bool

// markChecks is factoryMarkChecks with item's own plan, project settings and
// repository. Settings that cannot be read choose nothing. A nil ci, or an item
// with no approval, is left as it is.
func (c *FactoryController) markChecks(item FactoryItem, ci *FactoryCI)
```

`web/bridge/factory_effects.go`:

```go
	// markChecks stamps what is known about pending checks on evidence just
	// read from the forge. Nil stamps nothing.
	markChecks func(item FactoryItem, ci *FactoryCI)

func (f *factoryEffects) setMarkChecks(fn func(FactoryItem, *FactoryCI))
```

`app/lib/src/model/factory_store.dart`:

```dart
  /// Adds [check] to the checks [projectRoot] does not wait for. It changes
  /// nothing when the check is already there. A settings document somebody else
  /// changed meanwhile is read again and tried once more; any other failure is
  /// thrown.
  Future<void> doNotWaitFor(String host, String projectRoot, FactoryCheckKey check);
```

`app/lib/src/ui/factory/optional_check_block.dart` (new):

```dart
/// A check the project doesn't require that is all an item waits for, with the
/// button that stops the project waiting for it (spec N3).
class OptionalCheckBlock extends StatefulWidget {
  const OptionalCheckBlock({super.key, required this.check, required this.now, this.onDoNotWait});

  final FactoryOptionalCheck check;
  final DateTime now;

  /// Null when this person cannot change the project's settings here.
  final Future<void> Function()? onDoNotWait;
}
```

## Task 1: the evidence says what is not waited for

**Goal:** the contract carries the new fields, and `EvaluateFactoryCI` honours them.

**Files:** `web/bridge/contract/factory.go`, `web/bridge/contract/factory_status.go`, `web/bridge/contract/projectsettings.go`, `web/bridge/contract/factory_tags_test.go`, `web/bridge/contract/fixture_test.go`, `web/bridge/factory_types.go`, `web/bridge/factory_defaults.go`, `web/bridge/factory_defaults_test.go`, `web/bridge/factory_check_wait.go`, `web/bridge/factory_check_wait_test.go`, `web/bridge/factory_forge.go`, `app/lib/src/client/contract.g.dart`.

**Steps:**

1. Add the fields and types, alias the new type in `factory_types.go`, and update the tag and fixture tests where they list fields. `TestFactoryDefaults…` in `factory_defaults_test.go` lists the names of `FactoryDefaults`' fields (its `want` slice): add `ChecksNotWaited`. Regenerate the Dart contract with `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
2. In `factoryValidateDefaults`, check `ChecksNotWaited` by the same rule as `ExpectedChecks`, with "checksNotWaited" in the message, and refuse more than 50. `factoryMergeDefaults` and `factory_defaults_view.go` leave the field out: an item does not inherit it.
3. Write `factoryCheckRun`, `factoryCheckIdle` and `factoryMarkChecks`.
4. In `EvaluateFactoryCI`, in the branch for a check that is not completed, skip the check beside the `factoryOptionalPendingSpent` test when its `NotWaited` is not "", it is not required, its status is "pending" and its `Awaits` is "". The one-hour rule stays. Extend the function's comment by a sentence.

**Tests** (new file): `TestCheckIdleNeedsItsRunFinished` (table: a sibling still running, nine minutes, no `StartedAt`, no run in the URL, no sibling, a person awaited, and the one that is idle); `TestMarkChecksPrefersThePersonsChoice`; `TestMarkChecksLearnsNothingWithoutExpectedChecks`; `TestNotWaitedCheckDoesNotHold`; `TestExpectedCheckHoldsEvenWhenNotWaited`; `TestNotWaitedCheckThatFailedIsAFailure`; `TestNotWaitedCheckThatAwaitsAPersonHolds`; `TestDefaultsRefuseABadCheckNotWaited`.

**Verify:** `go test ./web/bridge -run 'TestCheckIdle|TestMarkChecks|NotWaited|TestOptionalPending|Defaults' -count=1` and `go test ./web/bridge/contract/... -count=1` pass; `cd app && flutter analyze` is clean.

**Commit:** `checks-that-never-run: task 1 — the evidence says what is not waited for`, trailer `Plan-step: 1`.

## Task 2: the factory learns, and stamps every reading

**Goal:** each reading of a head's checks is stamped with what this repository's record and settings say.

**Files:** `web/bridge/factory_check_wait.go`, `web/bridge/factory_check_wait_test.go`, `web/bridge/factory_effects.go`, `web/bridge/factory_completion_batch.go`, `web/bridge/factory_controller.go`.

**Steps:**

1. `NeverReports`: go through the rounds of `s.items` with that `RepoID` whose `CI` holds the key. A completed check whose `CI.ObservedAt` is within `factoryCheckIdleReset` of now answers false at once. Otherwise count the different `HeadSHA`s where the check is `Idle`, or where `factoryCheckIdle` says so of that evidence, which covers rounds recorded before the field existed. Three or more answers true.
2. `markChecks`: the expected checks come from the item's last approval, the chosen ones from `c.projectSettings(item.ProjectRoot)` as `autoSettles` reads it, and `never` is `NeverReports` for the item's `RepoID`.
3. Beside the existing `fx.setPictureStore(&store.pictures)` in `factory_controller.go`, install `c.markChecks` with `setMarkChecks`. If the controller is not built yet at that line, install it as soon as it is, before the controller runs.
4. Call it on evidence read without error at the three places that read it: in `Observe`, before `o.CI = &ci`; in the ready step, before `EvaluateFactoryCI(ci, …)`, so a pull request is not sent back to draft over a check the item did not wait for; and in the completion batch, before its `EvaluateFactoryCI`.

**Tests:** `TestNeverReportsAfterThreeHeads` (two are not enough, and the same head twice is one); `TestNeverReportsForgetsOnceItReports`; `TestNeverReportsIgnoresAnotherRepository`; `TestNeverReportsReadsOldRounds` (evidence without `Idle`); `TestObserveStampsWhatIsNotWaited`; `TestItemGoesReadyPastACheckThatNeverReports` (through the scheduler, with the check created a minute ago); `TestReadyStepKeepsThePullRequestReady`; `TestMergeGoesPastACheckThatNeverReports`.

**Verify:** `go test ./web/bridge -run 'TestNeverReports|TestObserveStamps|NeverReports|TestReadyStepKeeps' -count=1` passes.

**Commit:** `checks-that-never-run: task 2 — the factory learns, and stamps every reading`, `Plan-step: 2`.

## Task 3: a wait is called a wait, and is saved once

**Goal:** the status names the check, and an unchanged reading writes nothing.

**Files:** `web/bridge/factory_queue_context.go`, `web/bridge/factory_status.go`, `web/bridge/factory_controller.go`, `web/bridge/factory_check_wait.go`, `web/bridge/factory_check_wait_test.go`.

**Steps:**

1. In `checksAnswered`, after the evidence is chosen, answer false when `EvaluateFactoryCI` on it, with the last approval's configuration, says "waiting". The item then waits on checks. An item with no approval answers false.
2. Add `optionalCheck` to `factoryQueueContext` beside `awaitedCheck`, over the same evidence, calling `factoryOptionalCheck`. In `factory_status.go`, set `OptionalCheck` when `WaitingOn` is `FactoryWaitingChecks` and the item is in checking. `Until` is the check's `StartedAt` plus `factoryOptionalPendingLimit` when the plan expects some check and `StartedAt` is known, else nil.
3. In the controller's step that follows `advanceFactory`, the early return reads `if e == nil && reflect.DeepEqual(next, i)`. Make it `if e == nil && factorySameInSubstance(next, i)`: the times of a reading are not a change. `factorySameInSubstance` keeps comparing `Idle` and `NotWaited`, so each is saved once, when it first becomes true; that is what the learning in task 2 rests on.

**Tests:** `TestRunningCheckIsAWaitOnChecks` (never "the scheduler is about to"); `TestStatusNamesTheOptionalCheck`; `TestStatusNamesNoOptionalCheckWhileAnotherRuns`; `TestUnchangedReadingIsNotSaved` (the version stays the same over three passes); `TestIdleIsSavedOnce`.

**Verify:** `go test ./web/bridge -run 'RunningCheck|OptionalCheck|UnchangedReading|TestIdle|Awaited|ChecksAnswered' -count=1` passes, then `scripts/test.sh quick ./web/bridge`, because step 3 touches every waiting item.

**Commit:** `checks-that-never-run: task 3 — a wait is called a wait, and is saved once`, `Plan-step: 3`.

## Task 4: the Studio offers the choice, and its undo

**Goal:** the item's page names the check with a button, and the Defaults tab lists what was chosen.

**Files:** `app/lib/src/model/factory_store.dart`, `app/lib/src/model/floor_model.dart`, `app/lib/src/model/floor_list_model.dart`, `app/lib/src/model/work_item_model.dart`, `app/lib/src/model/project_model.dart`, `app/lib/src/ui/factory/optional_check_block.dart`, `app/lib/src/ui/factory/work_item_screen.dart`, `app/lib/src/ui/places/work_item_place.dart`, `app/lib/src/ui/project/defaults_tab.dart`, `app/test/support/screens.dart`, and tests beside each.

**Steps:**

1. Read `docs/studio-flutter/design-system.md` first; the block and the list use the kit only.
2. `doNotWaitFor`: read with `projectSettings`, add the key to `factoryDefaults.checksNotWaited`, and write with `putProjectSettings` and the ETag that was read. On a 412, read and write once more.
3. `optionalCheckWords(status)` beside `awaitedCheckWords` answers "Waiting for <name>, which this project doesn't require", or null. The list's line for `FloorWaitGroup.checks` shows it when there is one, after the forge line and before the summary.
4. `WorkItemView` carries `optionalCheck` as it carries `awaitedCheck`. The page draws `OptionalCheckBlock` where it draws `AwaitedCheckBlock`; the two never appear together. The block has: the sentence as its title; "If it never reports, the factory carries on by itself in 24 minutes." from `Until`, left out when there is none or it has passed; the button **Don't wait for this check**; and, in small text, "This is for every item in this project. You can undo it in the project's defaults." While the write runs the button is disabled. After it succeeds the button gives way to "The factory carries on the next time it reads the checks." A failure is shown under the button in the host's words, and the button comes back.
5. In the Defaults tab, a row "Checks it doesn't wait for" follows "Expected checks" and says how many, or "None". It opens a sheet that lists them by name, each with *Remove*, and with none says "The factory adds nothing here by itself. You can add a check from an item that is waiting for it." `ProjectDraft` carries the list, with its own `ProjectField`, through the same draft, save and reset as the expected checks. An empty list removes the key from the document.
6. Register the case `work item · a check that isn't required` in `screens.dart`, beside `work item · a check waits for you`, with the same states.

**Tests:** `adds the check and keeps the rest of the settings`; `a stale write is read again and tried once`; `the list names the check it waits for`; `the block offers the button and says when it carries on`; `a refused write is said and can be tried again`; `with no way to write there is no button`; `the defaults tab removes one and saves`.

**Verify:** those test files, `states_test.dart`, `overflow_test.dart`, `design_rules_test.dart` and `tooltips_test.dart` pass; `scripts/ui-shots.sh --review "a check that isn't required"` renders, and nothing is cut at 390 or 1440, light or dark.

**Commit:** `checks-that-never-run: task 4 — the Studio offers the choice, and its undo`, `Plan-step: 4`.

## Final verification

```bash
gofmt -l web internal cmd       # prints nothing
go vet ./web/...
scripts/test.sh                 # what the diff can affect, the app's tests included
cd app && dart format --output=none --set-exit-if-changed lib test && flutter analyze
```

## Integration note

Every new field is optional, so older records replay unchanged and an older app ignores them. After the daemon restarts, NearArc's recorded rounds should already be enough for the factory to have learned "Delete preview Worker"; nobody has to press anything. The pull request shows the item's page and the Defaults tab before and after.
