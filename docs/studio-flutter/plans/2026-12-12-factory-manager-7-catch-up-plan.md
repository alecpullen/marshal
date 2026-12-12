# Factory manager 7: Catch up — changes since a cursor, and Ask Marshal

Factory: `key: factory-manager-7`, `needs: [factory-manager-1, factory-manager-3, floor-attention-4]`, `notAlongside: []`.
The floor-attention 4 item on strix is `6bf0812747ca8fa32feb39db323fdaa4`.

Add `factory_changes`, which answers what changed since a cursor, and keep the
cursor with a Marshal task, so "what happened while I was away?" needs no
re-reading. Point Marshal's factory links and attention entries at
`/floor?item=`. Add *Ask Marshal* to the Floor's item view.

- **Design:** [factory-manager.md](../factory-manager.md), D9 and D10.
- **Authored against:** `main` at `60ed74a3`, plus:
  - manager plans 1 and 3;
  - floor-attention plan 4 (draft PR #298: `FloorItemView`, `Place.floorItem`
    and `linkItemKey`).
- **Executed as:** one commit per task, `factory-manager-7: task N — <title>`.

## Findings

1. **The journal is sequenced.**
   - Every record carries `Sequence` (`web/bridge/factory_store.go:39`).
   - The store keeps `seq` (line 57), checks continuity on replay (line 408),
     and sets it on append (lines 1274 and 1300).
   - Nothing records which item each sequence touched.
2. **Marshal tasks.**
   - A coordinator task is `contract.CoordinatorTask`
     (`contract/coordinator.go:70`).
   - It is kept by `coordinatorStore` and found by session with `BySession`
     (`coordinator_store.go:607`).
3. **Links.**
   - Manager plan 1's `decision` entries link to `/thread/<host>/<id>`.
   - `factoryToolLink` (`mcp_factory_tools.go`) builds the item links the MCP
     answers carry.
4. **The Floor's item view.** Floor-attention plan 4 adds `FloorItemView` with
   an actions row (Transcript, Copy TUI attach, PR, Open full page), and
   `Place.floorItem(host, id)`.

## Decisions

1. **Per-item sequence.**
   - The store keeps `itemSeq map[itemID]uint64`, set on replay and on every
     append. It is the last sequence that touched the item.
   - Nothing new is journalled.
2. **The cursor** is opaque base64 of `{seq, at}`, where `at` is the bridge
   time of the record at `seq`.
3. **`factory_changes`.** It takes `projectId` and an optional `cursor`, and
   answers the project's items whose `itemSeq` is greater than the cursor's
   `seq`, in sequence order. Each change carries:
   - the item's id, title and link;
   - its state and `waitingOn` now;
   - its history entries with `At` after the cursor's `at`, shaped as manager
     plan 1's activity entries.

   It also answers the new cursor, which is the store's current `seq` and time.
   - With no cursor, it answers no changes and a cursor, so a first call
     establishes the point to read from.
   - It needs `read`.
4. **The task keeps the cursor.**
   - `CoordinatorTask` gains `FactoryCursor`.
   - When a built-in session bound to a task calls `factory_changes` without
     a cursor, the task's cursor is used, and the answer's cursor is stored on
     the task.
   - An explicit cursor is used as given, and stored on nothing.
5. **Links to the Floor.**
   - `factoryToolLink` and the `decision` entries' destinations become the
     Floor link, `/floor?item=<id>` (`<host>/<id>` for a remote host), the
     string `Place.floorItem` builds.
   - A Go test pins the format, so the app's parser and the bridge agree. The
     route-parity test, if it lists links, gains the form.
6. **Ask Marshal.**
   - `FloorItemView`'s actions row gains *Ask Marshal*, shown only when the
     host serves Marshal's destination and the session reading the Floor can
     read the item's project.
   - In the Studio, "can read" is the project's Marshal access `read`, which
     `GET /api/marshal/access` answers.
   - It opens Marshal's place on that host. When a task is open, it uses that
     task; otherwise it starts a new draft. The composer is prefilled with
     "About *{title}* ({link}): ", with the cursor at the end.
   - It sends nothing by itself.

## Non-goals

- Proactive messages.
- Notifications. Legibility D10 owns them.

## Contracts

```go
// web/bridge/contract/coordinator.go
// CoordinatorTask gains: FactoryCursor string `json:"factoryCursor,omitempty"`

// web/bridge
const factoryToolChanges = "factory_changes"
func (s *FactoryStore) ChangedSince(seq uint64) ([]FactoryItem, uint64, time.Time)
func factoryCursorEncode(seq uint64, at time.Time) string
func factoryCursorDecode(cursor string) (uint64, time.Time, error)
func factoryFloorLink(host, id string) string
```

```dart
// app/lib/src/ui/floor/floor_item_view.dart
const askMarshalLabel = 'Ask Marshal';
// FloorItemView gains: final VoidCallback? onAskMarshal; // null hides the action
```

## Task 1: Per-item sequence and `factory_changes`

**Files:**
- `web/bridge/factory_store.go`
- `web/bridge/mcp_factory_tools.go`
- tests

**Steps:** apply decisions 1–3.

**Tests:**
- `TestItemSeqSurvivesReplay`.
- `TestChangesSinceACursor`.
- `TestChangesFirstCallEstablishesACursor`.
- `TestChangesCarryOnlyNewerHistory`.
- `TestChangesOtherProjectIsLeftOut`.
- `TestCursorIsOpaqueAndRoundTrips`.

**Verify:** `go test ./web/bridge -run 'ItemSeq|Changes|Cursor'` passes.

## Task 2: The task keeps the cursor

**Files:**
- `web/bridge/contract/coordinator.go`
- `web/bridge/coordinator_store.go`
- `web/bridge/mcp_factory_tools.go`
- tests

**Steps:** apply decision 4.

**Tests:**
- `TestTaskCursorAdvances`.
- `TestExplicitCursorIsNotStored`.
- `TestTaskCursorSurvivesRestart`.

**Verify:** `go test ./web/bridge -run 'TaskCursor|ExplicitCursor'` passes.

## Task 3: Floor links

**Files:**
- `web/bridge/mcp_factory_tools.go`
- `web/bridge/marshal_studio_tools.go`
- tests
- `app/test/route_parity_test.dart`, if it lists links

**Steps:** apply decision 5.

**Tests:**
- `TestFactoryLinksOpenTheFloor`.
- `TestDecisionEntriesOpenTheFloor`.
- In the app, `a floor link from the bridge parses`, using the string a Go
  test fixture writes, read from a shared testdata file.

**Verify:**
- `go test ./web/bridge -run 'Links|Decision'` passes.
- `cd app && flutter test test/model test/route_parity_test.dart` passes.

## Task 4: Ask Marshal

**Files:**
- `app/lib/src/ui/floor/floor_item_view.dart`
- `app/lib/src/ui/shell/shell.dart`
- `app/lib/src/model/marshal_model.dart`, for the prefill
- tests
- `app/test/support/screens.dart`

**Steps:** apply decision 6.

**Tests:**
- `ask marshal opens Marshal with the item in the composer`.
- `ask marshal is hidden without read`.
- `ask marshal sends nothing`.
- The enforcement suite passes with the fixture.

**Verify:** `cd app && flutter test test/ui/floor test/design_rules_test.dart
test/tooltips_test.dart test/states_test.dart test/overflow_test.dart` passes.

## Final verification

- `gofmt -l web/` prints nothing.
- `go vet ./web/...` is clean.
- `go test ./web/...` passes.
- `cd app && dart format --output=none --set-exit-if-changed lib test` and
  `flutter analyze` are clean.
- `flutter test` passes on Linux.
- The Dart contract is regenerated.

**Needs a Mac:** nothing.
