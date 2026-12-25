# A check that waits for a person's approval is not a failure

**Goal.** A commit status whose description says a person has to decide keeps the item waiting on that person instead of
opening repair rounds, and an optional check that never finishes stops holding the item.

**Spec.** [docs/checks-waiting-for-a-person/feature-spec.md](../feature-spec.md) (W1 to W6).

**Base commit.** `782e94e39` on `main`.

**Non-goals.** No project setting. No change to check runs, to `web/bridge/cifixer.go`, or to the queue entry's `waiting`
word. No link opener in the app. Items already stopped are not restarted.

**Assumptions.**
- Both forge readers build commit-status rows themselves: `ObserveFactoryCI` and `ReadFactoryCheck` in
  `web/bridge/forge_gitea_factory.go` (Gitea and Forgejo) and in `web/bridge/forge_github_factory.go`.
- `EvaluateFactoryCI` answers `waiting` for a row that is not `completed`, `factoryRoundFailedChecks` skips one, and
  `ReadFactoryCheck` answers an empty conclusion for one. So a row kept as pending needs no change in the controller's
  derivation, and an item's `TargetWait` clears on its next pass.
- `web/` is standard library only, and `app/lib/src/ui/` is built only from the kit and tokens.

## Contracts

### `web/bridge/contract/factory.go`

```go
// FactoryCheck gains, after RunBase:

	// StartedAt is when the forge created the report, when it says. Only commit statuses
	// carry it. It is omitted when unknown, so an older record replays unchanged.
	StartedAt *time.Time `json:"startedAt,omitempty"`
	// Awaits is the check's own words when it waits for a person's decision, such as
	// "328 added — waiting for your decision". Such a check has Status "pending" and an
	// empty Conclusion. It is empty for every other check.
	Awaits string `json:"awaits,omitempty"`
```

### `web/bridge/contract/factory_status.go`

```go
// FactoryItemStatus gains, after WaitingReason:

	// AwaitedCheck is the check a person has to decide on, when that is all the item
	// waits for. It is nil otherwise.
	AwaitedCheck *FactoryAwaitedCheck `json:"awaitedCheck,omitempty"`

// FactoryAwaitedCheck is a check that waits for a person's decision outside Marshal.
type FactoryAwaitedCheck struct {
	Name string `json:"name"`
	// Detail is the check's own words.
	Detail string `json:"detail"`
	// URL is where the person decides, or empty when the check carries no link.
	URL string `json:"url,omitempty"`
}
```

### `web/bridge/factory_awaited_check.go` (new)

```go
// factoryAwaitsPhrases are the words, in lower case, that say a commit status waits for a
// person (spec W2).
var factoryAwaitsPhrases = []string{
	"waiting for your decision",
	"waiting for your approval",
	"waiting for approval",
	"awaiting approval",
}

// factoryStatusAwaits answers the trimmed description of a commit status that waits for a
// person, cut to 512 bytes on a rune boundary, and "" for one that does not. state is the
// forge's own word; "success" and "warning" never wait.
func factoryStatusAwaits(state, description string) string

// factoryAwaitedCheck answers the first check, by name, that waits for a person on the
// newest round's head when every other check would let the item go on. It answers false when
// another check is running, missing, failed or blocked, when the evidence is for another
// head, or when the item has no round or approval. Pass the last observation's CI when it is
// for that head, else the round's own.
func factoryAwaitedCheck(i FactoryItem, ci *FactoryCI) (FactoryCheck, bool)
```

### `web/bridge/factory_forge.go`

```go
// factoryOptionalPendingLimit is how long a check that is not expected may stay pending
// before it stops holding an item (spec W6).
const factoryOptionalPendingLimit = time.Hour

// factoryOptionalPendingSpent reports whether c is pending, is not in required, waits for
// nobody, and was created more than factoryOptionalPendingLimit before observed. It answers
// false when required is empty or c has no StartedAt.
func factoryOptionalPendingSpent(c FactoryCheck, required map[FactoryCheckKey]bool, observed time.Time) bool
```

### `web/bridge/factory_queue_context.go`

```go
// awaitedCheck is factoryAwaitedCheck over the controller's last observation of i, or the
// round's own evidence when there is none for its head. It answers false for an item that is
// not in checking.
func (q *factoryQueueContext) awaitedCheck(i FactoryItem) (FactoryCheck, bool)
```

### `app/lib/src/model/floor_model.dart`

```dart
/// "Waiting for you: Approval within Argos", or null when [status] names no check a person
/// has to decide on.
String? awaitedCheckWords(FactoryItemStatus? status)
```

### `app/lib/src/ui/factory/awaited_check_block.dart` (new)

```dart
/// The check outside Marshal that waits for the person: its name, its own words, and its
/// link with *Copy link* (spec W5).
class AwaitedCheckBlock extends StatelessWidget {
  const AwaitedCheckBlock({super.key, required this.check});
  final FactoryAwaitedCheck check;
}
```

## Task 1 — Read a waiting status as waiting

**Goal.** Both forge readers keep a status that waits for a person as pending, with its words and its time.

**Files.** `web/bridge/contract/factory.go`, `web/bridge/contract/factory_tags_test.go`,
`web/bridge/factory_awaited_check.go`, `web/bridge/factory_awaited_check_test.go`, `web/bridge/forge_gitea_factory.go`,
`web/bridge/forge_gitea_factory_test.go`, `web/bridge/forge_github_factory.go`, `web/bridge/forge_github_factory_test.go`,
`app/lib/src/client/contract.g.dart` (generated).

**Steps.**
1. Add the two `FactoryCheck` fields. Extend its row in `factory_tags_test.go`. Regenerate the Dart contract with
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
2. Add `factoryAwaitsPhrases` and `factoryStatusAwaits` in the new file. `factoryAwaitedCheck` comes in task 3.
3. In the Gitea `ObserveFactoryCI`, set `StartedAt` from `s.CreatedAt` when it is not zero. After the `switch s.Status` and
   before `if check.Conclusion == "failure"`, call `factoryStatusAwaits(s.Status, s.Description)`. When it answers words, set
   `Status` to `pending`, `Conclusion` to empty and `Awaits` to the words. Placed there, no job log is looked for.
4. In the Gitea `ReadFactoryCheck`, before `switch newest.Status`, answer `"", true, nil` when `factoryStatusAwaits` answers
   words for `newest`.
5. Do the same in the GitHub reader. Add `Description string` with the tag `json:"description"` to the local `status` struct
   in both `ObserveFactoryCI` and `ReadFactoryCheck`, set `StartedAt` from `s.Created` and `Awaits`, and answer as in step 4.
   GitHub check runs do not change.

**Tests.** In `factory_awaited_check_test.go`:
- `TestStatusAwaitsAPerson`: a table. "328 added — waiting for your decision" with `failure`, the same in upper case, and
  "Awaiting approval" with `pending` answer the description. The first with `success`, "3 changes rejected" with `failure`,
  and an empty description answer "".
- `TestStatusAwaitsIsCut`: a description over 512 bytes with a multi-byte rune across the cut stays valid UTF-8.

In `forge_gitea_factory_test.go`. `giteaFakeStatus` already has a `description`, but `Checks` never sets it: add a
`describe(head, context, text string)` method on `giteaFakeServer` that sets it on that context's newest status.
- `TestGiteaStatusWaitingForAPersonIsPending`: a failed status so described is `pending`, has no conclusion, carries
  `Awaits`, its URL and `StartedAt`, and has an empty `LogTail`.
- `TestGiteaTargetStatusWaitingForAPersonIsNotAFailure`: `ReadFactoryCheck` answers "" and found.

In `forge_github_factory_test.go`: `TestGitHubStatusWaitingForAPersonIsPending`, covering both readers.

**Verify.** `go test ./web/bridge/contract/... ./web/bridge -run 'TestDartContract|TestContract|TestFactory.*Tags|TestStatusAwaits|TestGitea|TestGitHub'` passes.

**Commit.** `checks-waiting-for-a-person: task 1 — read a waiting status as waiting` with `Plan-step: 1`.

## Task 2 — An optional check that never finishes stops holding an item

**Goal.** `EvaluateFactoryCI` ignores an unexpected check that has been pending for over an hour.

**Files.** `web/bridge/factory_forge.go`, `web/bridge/factory_optional_pending_test.go` (new).

**Steps.**
1. Add the constant and `factoryOptionalPendingSpent`.
2. In `EvaluateFactoryCI`, inside `if c.Status != "completed"`, and after `seen[c.Key] = true`, `continue` without marking
   when `factoryOptionalPendingSpent(c, required, ci.ObservedAt)`. The head check above it stays first.
3. Extend the function's doc comment with the rule and why: a job that runs only when a pull request closes can report
   pending for as long as it is open.

**Tests.** With one expected check that passed and one optional pending check:
- `TestOptionalPendingStopsHoldingAfterAnHour`: created 61 minutes before the observation, the state is `passed`; 59 minutes,
  `waiting`; with no `StartedAt`, `waiting`.
- `TestExpectedPendingAlwaysHolds`: the expected check pending for a day is `waiting`.
- `TestOptionalFailureStillCounts`: an old optional check that failed is `failed`.
- `TestOptionalPendingHoldsWithNoExpectedChecks`: with no expected checks and `acknowledged` true, it is `waiting`.
- `TestOptionalAwaitedCheckKeepsHolding`: an optional check with `Awaits` set, a day old, is `waiting`.

**Verify.** `go test ./web/bridge -run 'TestOptional|TestExpectedPending|TestFactoryCI|TestCIBlocked'` passes.

**Commit.** `checks-waiting-for-a-person: task 2 — an optional check that never finishes` with `Plan-step: 2`.

## Task 3 — The item waits on the person

**Goal.** The status says the item waits on a person and names the check, and the item goes on when it passes.

**Files.** `web/bridge/contract/factory_status.go`, `web/bridge/contract/factory_tags_test.go`,
`web/bridge/contract/fixture_test.go`, `web/bridge/factory_awaited_check.go`, `web/bridge/factory_awaited_check_test.go`,
`web/bridge/factory_queue_context.go`, `web/bridge/factory_status.go`, `app/lib/src/client/contract.g.dart` (generated).

**Steps.**
1. Add `FactoryAwaitedCheck` and the status field. Extend the `FactoryItemStatus` row and add a `FactoryAwaitedCheck` row in
   `factory_tags_test.go`, add the type to the registry in `fixture_test.go` beside `FactoryItemStatus`, and regenerate the
   Dart contract as in task 1.
2. Write `factoryAwaitedCheck`: copy the evidence, set every check whose `Awaits` is not empty to `completed` and `success`,
   and answer the first of them by name only when `EvaluateFactoryCI` on the copy, with the newest approval's
   `ExpectedChecks` and `NoRequiredCIAcknowledged`, is `passed`. Never change the evidence passed in.
3. Add `awaitedCheck` on the queue context. It chooses the evidence as `checksAnswered` does.
4. In `waitingOn`, in the last branch `if waiting == "ci" || i.State == "checking"`, ask `awaitedCheck` before
   `checksAnswered`. When it answers, return `contract.FactoryWaitingPerson` with the check's `StartedAt`, or `since` when it
   has none. Being last, it never hides a running worker, a lane wait or a need.
5. In `factory_status.go`, beside `if st.WaitingOn == contract.FactoryWaitingPerson && item.Decision == nil`, set
   `AwaitedCheck` when the item is in `checking` and `queue.awaitedCheck(item)` answers.

**Tests.** In `factory_awaited_check_test.go`, using `newWaitingFixture`, `statusItem`, `parkedDeliveryItem`, `reviewParked`
and `ciObservation`:
- `TestAwaitedCheckOpensNoRound`: a clean parked review and an expected check that awaits a person. `AdvanceFactory` answers
  no effect and no decision, the state stays `checking`, and there is still one round.
- `TestAwaitedCheckPassingMakesTheItemReady`: the same item, then the check passes: the next effect is `set_ready`.
- `TestRejectedCheckOpensARepair`: then the check fails with no `Awaits`: the next effect sends the implementer back.
- `TestAwaitedCheckClearsATargetWait`: a round with a `TargetWait` loses it on the next pass.
- `TestWaitingOnPersonForAnAwaitedCheck`: `waitingOn` is `person`, dated to the check's `StartedAt`.
- `TestRunningCheckComesBeforeAnAwaitedOne`: with another check in progress it is `checks`, and `AwaitedCheck` is nil.
- `TestStatusCarriesTheAwaitedCheck`: `GET /api/factory/statuses` carries the name, the words and the URL.

**Verify.** `go test ./web/bridge/... -run 'TestAwaited|TestRejected|TestWaitingOn|TestRunningCheck|TestStatus|TestFactoryTarget|TestDartContract|TestContract'` passes.

**Commit.** `checks-waiting-for-a-person: task 3 — the item waits on the person` with `Plan-step: 3`.

## Task 4 — Work and Now list it under Needs you

**Goal.** The lists show the item as waiting for the person, in one wording.

**Files.** `app/lib/src/model/floor_model.dart`, `app/lib/src/model/floor_list_model.dart`,
`app/lib/src/model/now_model.dart`, `app/test/model/floor_list_model_test.dart`, `app/test/model/now_model_test.dart`.

**Steps.**
1. Add `awaitedCheckWords` beside `workerAskReason`. Its words are `Waiting for you: ` and the check's trimmed name, or
   `Waiting for you` when the name is empty.
2. Where the order's summary is built (the function with `final waiting = wait?.waiting ?? itemStatus?.waitingOn;`), use
   `person` for `waiting` when `awaitedCheckWords(itemStatus)` is not null, and pass those words to `_summaryLabel` in place
   of `_queueReason`. The queue still says `ci` for such an item, so the status wins.
3. In `_nowLine`, in the `FloorWaitGroup.you` case, answer `awaitedCheckWords(status)` when it is not null, after the
   decision's question and reason and the worker's ask, and before `'Waits for you'`.
4. In `now_model.dart`, in the `switch (group)` that sorts orders into groups, give `FloorWaitGroup.you` its own case: when
   `awaitedCheckWords(status)` is not null, add `entry._in(NowGroupKind.needsYou)` to `needsYou`. Any other item in that
   group is still shown through its ask only.

**Tests.** In `floor_list_model_test.dart`: `an item whose check waits for a person is in Needs you and names the check`, and
`a decision is worded before the awaited check`. In `now_model_test.dart`: `an awaited check lists its item under Needs you
once`, with no ask, and `a person wait with no awaited check and no ask is not listed`.

**Verify.** From `app/`: `flutter test test/model/floor_list_model_test.dart test/model/now_model_test.dart` passes.

**Commit.** `checks-waiting-for-a-person: task 4 — the lists` with `Plan-step: 4`.

## Task 5 — The item's page names the check

**Goal.** The page says which check waits, in its own words, with its link.

**Files.** `app/lib/src/model/work_item_model.dart`, `app/lib/src/ui/factory/awaited_check_block.dart` (new),
`app/lib/src/ui/factory/work_item_screen.dart`, `app/test/ui/factory/awaited_check_block_test.dart` (new),
`app/test/support/screens.dart`.

**Steps.**
1. Give `WorkItemView` a `final FactoryAwaitedCheck? awaitedCheck`, null by default, filled from `status?.awaitedCheck`
   beside `workerAsks`.
2. Build the block from the kit and tokens: `Waiting for you` in `Ember`'s `bodyStrong`, then the check's name, then its
   detail in `small` tinted `muted`. When the URL is not empty, a row with the URL in `mono` and
   `Btn('Copy link', icon: Glyphs.doc_on_doc, …)`, drawn as `ship_sheet.dart` draws its own link row. End with
   `Approve it there. The factory carries on by itself.` in `small` tinted `muted`.
3. In `work_item_screen.dart`, draw it for a live item after the `why` region and before the `blockingQueuedLabel` line, with
   `Space.s16` below. Add `item.awaitedCheck != null` to `asked`, so the Now box does not repeat it.
4. Register a `ScreenCase` named `work item · a check waits for you` in `screens.dart` beside `work item`, giving the item an
   awaited check with a long URL and every `requiredStates` entry.

**Tests.** In `awaited_check_block_test.dart`: `it names the check, its words and its link`, `Copy link copies the address`,
`a check with no link offers no copy`, and `it fits a 390 px phone`.

**Verify.** From `app/`: `flutter analyze` is clean, and `flutter test test/ui/factory test/design_rules_test.dart
test/tooltips_test.dart test/states_test.dart test/overflow_test.dart test/contrast_test.dart test/words_test.dart
test/boundary_test.dart` passes.

**Commit.** `checks-waiting-for-a-person: task 5 — the item's page` with `Plan-step: 5`.

## Final verification

From the root: `gofmt -l web` prints nothing, `go vet ./web/...` is clean, and `go test ./web/... ./cmd/webbridge/...` passes.
From `app/`: `dart format --output=none --set-exit-if-changed lib test`, `flutter analyze` and `flutter test` pass.

**Integration note.** `contract.g.dart` is generated: if `main` changed it meanwhile, take `main`'s and regenerate. An older
Studio ignores `awaitedCheck` and lists the item under Needs you as "Waits for you". Journalled evidence that recorded such a
check as failed is replaced by the next observation. An item already stopped for its rounds needs one *Retry*.
