# The missed-problems warning counts each failure once — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Factory key** `review-escape-warning`
**Needs:** `work-one-list` (item `5999d04c`), which rewrites `floor_screen.dart`.
**Base commit:** `main` at `7599a1a86` (#864). Anchors were checked there.
**Skill:** `marshal-writing-plans`

## Goal

The `review_escape` warning is raised only on evidence about the reviewer, and its card says what the evidence is (E1–E5).

## Non-goals

The seven-day window and the 35% limit, the other host warnings, pausing or rerouting a model, and reading a check's log to
decide whether a reviewer could have caught it.

## Assumptions (verified at the base)

- `factoryReviewStatsOf` (`web/bridge/factory_signals.go`) adds one to `escapes` for every review with no sending-back finding
  whose round has a check in `factoryRoundFailedChecks`. It serves the warning, `GET /api/factory/review-stats` and its MCP tool.
- `factoryHostReviewEscapeSignals` needs five reviews and a share above 0.35. It looks at neither items nor recency.
- `factoryPictureCheck(key)` (`web/bridge/factory_picture_review.go`) names Marshal's own picture review.
- `FactoryCheckKey` is comparable: the re-run code compares keys with `==`.
- `contract.FactorySignal` is shared by item and host signals. Host signals reach the Studio in `FactoryHealth.signals`, decoded
  by the generated Dart class. Item signals are read by hand into `FactorySignalInfo` and need no change here.
- `factoryHealthRows` (`app/lib/src/model/floor_model.dart`) makes a `HealthRow` of each host signal, titled with its `text`.
  `FloorHealthCards` (`app/lib/src/ui/floor/floor_health.dart`) draws them as `AlertCard`s, whose `actions` are buttons.
- `FloorScreen` has `onOpenItem(host, id)`; `WorkPlace` gives it `navigation.go(itemLink(context, host, id))`.

## Contracts

`web/bridge/contract/factory.go`, on `FactorySignal`:

```go
	// Reviews is a finding_repeat's: how many reviews raised it. On a
	// review_escape it is how many reviews the model finished in the window.
	Reviews int `json:"reviews,omitempty"`
	// Model, Escapes and Items are a review_escape's: the reviewer model, how
	// many of its Reviews passed work that then failed a check, and the items
	// those were on, the newest first and three at most.
	Model   string              `json:"model,omitempty"`
	Escapes int                 `json:"escapes,omitempty"`
	Items   []FactorySignalItem `json:"items,omitempty"`
}

// FactorySignalItem is a work item a host signal is about.
type FactorySignalItem struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}
```

`web/bridge/factory_signals.go`:

```go
// factoryReviewEscapeMinItems is how many work items a model's reviews must
// cover before a warning is drawn from them: one item's reviews say as much
// about the item as about the reviewer.
const factoryReviewEscapeMinItems = 3

// factoryReviewEscapeRecent is how lately a model must have finished a review
// for a warning about its reviews to be of use.
const factoryReviewEscapeRecent = 48 * time.Hour

// factoryReviewRecord is one reviewer model's statistics with the evidence the
// host warning needs: the items its reviews were of, the items that escaped,
// newest first, and when its newest review ended.
type factoryReviewRecord struct {
	Stats   FactoryReviewStats
	Items   int
	Escaped []contract.FactorySignalItem
	Newest  time.Time
}

// factoryVisualCheck reports whether key is a comparison of pictures, which a
// reviewer who reads the code cannot foresee: Marshal's own picture review, or
// a check that names Argos or a visual regression.
func factoryVisualCheck(key FactoryCheckKey) bool

// factoryRoundEscapedChecks returns the failed checks on r that a clean review
// of it could have been expected to prevent: not a visual comparison, and not
// one an earlier round of item had already failed.
func factoryRoundEscapedChecks(item FactoryItem, r FactoryRound) []FactoryCheck
```

`app/lib/src/model/floor_model.dart`, on `HealthRow`:

```dart
/// The work items the row is about, each opened from the card, or empty.
final List<HealthItem> items;

/// A work item a health row links to, on the host that reported it.
typedef HealthItem = ({String host, String id, String title});
```

## Task 1: Count each failure once, and say what was counted

**Goal:** E1 to E4 on the daemon, with the facts for E5 in the contract.

**Files:**
- Modify: `web/bridge/factory_signals.go`, `web/bridge/contract/factory.go`, `app/lib/src/client/contract.g.dart` (regenerated)
- Test: `web/bridge/factory_signals_test.go`

**Steps:**
1. Add `factoryVisualCheck` (names compared in lower case) and `factoryRoundEscapedChecks`. "Earlier" is a lower round number
   on the same item; its failures are what `factoryRoundFailedChecks` answers for that round, whatever its review said.
2. Move the body of `factoryReviewStatsOf` into `factoryReviewRecordsOf(items, since) []factoryReviewRecord`, which counts an
   escape when `factoryRoundEscapedChecks` is not empty and keeps the evidence. `factoryReviewStatsOf` keeps its signature and
   returns each record's `Stats`.
3. `factoryHostReviewEscapeSignals` reads the records and skips a model with fewer than five reviews, fewer than
   `factoryReviewEscapeMinItems` items, a newest review older than `factoryReviewEscapeRecent`, or a share of 0.35 or less. The
   text is `fmt.Sprintf("%d of %d reviews by %s passed work that then failed its checks", …)`. Set `Model`, `Reviews`,
   `Escapes` and `Items`.
4. Regenerate the Dart contract with
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.

**Tests:** let `signalReviewFixture` give each round's failing check a name of its own, so the existing counts keep their
meaning, and spread `TestHostSignalReviewEscape`'s reviews over three items. Then:
- `TestReviewEscapeCountsAStandingFailureOnce`: a check that fails in rounds 2, 3 and 4 is one escape; a different check that
  fails in round 4 makes two.
- `TestReviewEscapeIgnoresAFailureTheReviewSentBack`: a check failed in round 1, which was sent back, and still failing in a
  clean round 2 is no escape.
- `TestReviewEscapeLeavesOutVisualChecks`: "Argos / Visual regression (1/4) (pull_request)" and the picture review are no
  escapes; the same round with "Go tests" failing too is one.
- `TestHostSignalReviewEscapeNeedsThreeItems`: five of five escaping on two items raises nothing; on three it does.
- `TestHostSignalReviewEscapeNeedsARecentReview`: a newest review 49 hours old raises nothing.
- `TestHostSignalReviewEscapeNamesItsEvidence`: the text, `Model`, `Reviews`, `Escapes`, and three of four escaped items, the
  newest first.

**Verify:** `gofmt -l web && go vet ./web/... && go test ./web/bridge/...`

**Commit:** `Review escape warning 1: each failure counts once`, with the trailer `Plan-step: 1`.

## Task 2: The card links to the items

**Goal:** E5.

**Files:**
- Modify: `app/lib/src/model/floor_model.dart`, `app/lib/src/ui/floor/floor_health.dart`,
  `app/lib/src/ui/floor/floor_screen.dart`, `app/test/support/screens.dart`
- Test: `app/test/model/floor_model_test.dart`, `app/test/ui/floor/floor_health_test.dart`

**Steps:**
1. `HealthRow` takes `items`, empty by default, and `onHost` keeps them. `factoryHealthRows` fills them from the signal with
   its own host. The title stays the signal's `text`, so an older daemon's words are drawn as they are.
2. A `review_escape` with items has the detail "Its reviews may be missing problems. The work it passed:". Without items the
   detail stays as it is.
3. `FloorHealthCards` takes `onOpenItem(String host, String id)?` and draws one `Btn` for each item, labelled with its title,
   when it is given. `FloorScreen` passes its own `onOpenItem`. A long title must be shortened inside the button by the kit's
   own cut text, with its tooltip, and must not overflow at 390 wide. If `Btn` cannot do that, extend it in the kit as
   design-system.md §10 says.
4. Add a floor fixture to `screens.dart` with a `review_escape` of three items, one with a title longer than a phone is wide.

**Tests:**
- `floor_model_test.dart`: `a review warning carries its items and their host`, and
  `a review warning from an older daemon has no items`.
- `floor_health_test.dart` (create it if it is not there): `a review warning opens the item that is pressed`, and
  `a long title does not overflow the card on a phone`.

**Verify:** `cd app && flutter analyze && flutter test test/model/floor_model_test.dart test/ui/floor test/tooltips_test.dart
test/design_rules_test.dart test/states_test.dart`

**Commit:** `Review escape warning 2: the card opens the items it is about`, with the trailer `Plan-step: 2`.

## Final verification

```bash
gofmt -l web && go vet ./... && go test ./web/...
cd app && flutter analyze && flutter test
```

## Integration note

Every new field is optional, so an older Studio shows the new sentence and an older daemon's warning is drawn as now. Counts in
settings fall for past reviews too, because they are worked out from the journal each time.
