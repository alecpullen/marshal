# Factory queue priority 3: `RankedList` §10 kit extension and Studio models

Factory: `key: factory-queue-priority-3`, `needs: [key:factory-queue-priority-1, da39e01b074e3f979f6d0d7718859198, 4ec0cd3cce48ebb104c0d1d4b8da70cc]`, `notAlongside: []`.

Extend the Ember kit's `RankedList` under `design-system.md` §10 (optional
section `group` headers and optional `trailing` row control, with updated
gallery and Linux goldens), add the client route for `POST /api/factory/priority`,
and wire priority state, mutations, projections, and `activitySentence` into
the Studio's Dart models.

- **Design:** [factory-queue-priority-design.md](../factory-queue-priority-design.md),
  decisions D6 and D8 (kit and model layers).
- **Read first:** `docs/studio-flutter/design-system.md` (normative for
  everything under `app/lib/src/ui/`).
- **Authored against:** `main` at `3b01a687c`, plus:
  - `factory-queue-priority-1` (which regenerated
    `app/lib/src/client/contract.g.dart` with priority fields and
    `FactorySetPriority*` types);
  - Floor attention 3 (`da39e01b074e3f979f6d0d7718859198`, which brings
    `app/lib/src/model/floor_list_model.dart`, plus Legibility 3's
    `activitySentence` and Legibility 5's work-item naming);
  - B15 (`4ec0cd3cce48ebb104c0d1d4b8da70cc`, Flutter Studio & Tray hardening).
- **Executed as:** one commit per task,
  `factory-queue-priority-3: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move as
dependencies land.

---

## Findings

1. **Architecture lane boundaries (`app/test/boundary_test.dart`).**
   - `client/` is the only code that talks HTTP / opens sockets.
   - `model/` imports only `package:flutter/foundation.dart` from Flutter (no
     `dart:io`, no widgets, no Material/Cupertino).
   - `ui/` never imports `client/`.
   - Material and Cupertino appear only in `ui/kit/`, `ui/tokens.dart`, and
     tray files.
2. **`RankedList` (`app/lib/src/ui/kit/ranked_list.dart`).**
   - Used by `BacklogTab` (`app/lib/src/ui/project/backlog_tab.dart:211`),
     `FloorQueue` (`app/lib/src/ui/floor/floor_queue.dart:172`), and
     `Gallery` (`app/lib/src/ui/gallery/gallery.dart:686`).
   - `RankedItem` currently carries `id`, `rank`, `title`, `reason`, `onTap`.
   - Extending a kit component requires updating `design-system.md`, the kit
     widget, `gallery.dart`, `test/kit/ranked_list_test.dart`, and regenerating
     Linux goldens (`flutter test --update-goldens test/gallery_test.dart`) in
     the same change (design-system §10).
3. **Bridge client (`app/lib/src/client/bridge_client.dart`).**
   - `factoryCommand(id, command)` (line 1732) posts to
     `/api/factory/items/$id/commands`.
   - `factoryQueue()` (line 1776) reads `/api/factory/queue`.
   - `factoryDiscard(request)` (from authoring 7 / client layer) shows the
     exact POST pattern for `/api/factory/priority`.
4. **Models (`app/lib/src/model/`).**
   - `QueueRow` and `QueueModel` (`queue_model.dart`): reads
     `FactoryQueueStatus`, sends `rank` and `set_edges` commands, keeps
     per-item `_answered` receipts and `_writeFailures`, refreshes queue after
     writes.
   - `FactoryStore` (`factory_store.dart`): holds `items` and `statuses`
     (`FactoryItemStatus`), sends item commands through `command(...)`.
   - `FloorQueueRow`, `FloorOrderSummary`, and `buildFloorModel`
     (`floor_model.dart`) project queue rows and work items for the Floor.
   - `FloorListRow` (`floor_list_model.dart`, from floor-attention 3) projects
     rows for the Floor's attention list groupings.
   - `WorkItemView` and `activitySentence` (`work_item_model.dart`, from
     legibility 3) project one work item and word its history events.
   - `HandoffModel` (`handoff_model.dart`) builds `FactoryCreate` for
     `HandoffSheet`.

---

## Decisions

1. **Extend `RankedList` under design-system §10.**
   - Add two optional fields to `RankedItem` (both default to `null`, so
     `BacklogTab` and all existing callers are untouched):
     - `final String? group;` — when non-null and different from the previous
       item's `group`, `RankedList` inserts a quiet tier header (`Padding` +
       `Label(item.group!)`) above the row (with a `Hairline` separating it
       from the preceding section). Dragging and `↑`/`↓` arrows continue to
       operate across one unified index space `0..items.length-1`.
     - `final Widget? trailing;` — rendered between the title/reason column
       and the `↑`/`↓` arrows (with `Space.s8` spacing) when width is at least
       `Layout.narrow`, and wrapped cleanly underneath the title/reason inside
       the `Expanded` column below `Layout.narrow` so 390px screens at text
       scale 2 never overflow horizontally or steal the row's tap area.
   - Document both fields in `docs/studio-flutter/design-system.md` §5
     (`RankedList`), add a grouped+trailing example to `gallery.dart`, add
     tests to `app/test/kit/ranked_list_test.dart`, and regenerate the Linux
     gallery goldens.
2. **Pure Dart priority helper (`app/lib/src/model/factory_priority.dart`, new).**
   - `enum FactoryPriority { urgent, high, normal, low }` with:
     - `wire`: `'urgent' | 'high' | 'normal' | 'low'`;
     - `label`: `'Urgent' | 'High' | 'Normal' | 'Low'`;
     - `explanation`: concise one-line description for `MenuChoice` (e.g.
       `'Takes the next free lane ahead of all lower tiers'`,
       `'Runs ahead of normal and low work'`, `'Standard queue order'`,
       `'Runs when no higher-priority work needs a lane'`);
     - `static FactoryPriority parse(String? raw)` defaulting unknown/null/empty
       to `FactoryPriority.normal`;
     - `bool get isNotable => this != FactoryPriority.normal`.
   - `@immutable class PriorityInfo { own, effective, inheritedFrom, inheritedFromTitle }`
     with `bool get inherited => inheritedFrom != null && effective != own;`
     and `String tooltip()` producing the exact explanation sentence.
   - Remember: pure Dart + `package:flutter/foundation.dart` only (`boundary_test.dart`).
3. **Client route (`app/lib/src/client/bridge_client.dart`).**
   - Add `Future<FactorySetPriorityResult> factorySetPriority(FactorySetPriorityRequest request)`
     posting JSON to `/api/factory/priority` and decoding `FactorySetPriorityResult`.
4. **Model mutations and projections.**
   - `QueueRow` (`queue_model.dart`) exposes `PriorityInfo priority` resolved
     from `entry.priority`, `entry.effectivePriority`, `entry.inheritedFrom`,
     and `titleOf(inheritedFrom)`.
   - `QueueModel` gains:
     - `Future<void> setPriority(String itemID, FactoryPriority priority, {String? reason})`
       sending single-item `set_priority` command (`FactoryQueueCommand(priority: priority.wire)`)
       through `_send`, refreshing queue, and surfacing any refusal in
       `failureOf(itemID)` / `moveFailure`.
     - `Future<String?> setPriorityBatch(List<String> itemIDs, FactoryPriority priority, {String? reason})`
       calling `owner.client.factorySetPriority(...)` with each item's current
       version, recording `_answered` receipts, refreshing queue, and returning
       the failure message on error (or `null` on success).
   - `FactoryStore` (`factory_store.dart`) gains `setPriority(host, itemID, priority, {reason})`
     and `setPriorityBatch(host, itemIDs, priority, {reason})` so screens
     without a `QueueModel` (Item modal, `WorkItemScreen`,
     `ApproveTogetherSheet`) can set priority cleanly and update cached items.
   - `FloorQueueRow` (`floor_model.dart`) gains `PriorityInfo priority = const PriorityInfo.normal()`
     and `bool showTierGroup = false` (true when any waiting row has
     `priority.effective != FactoryPriority.normal`).
   - `FloorOrderSummary` (`floor_model.dart`) and `FloorListRow`
     (`floor_list_model.dart`) carry `PriorityInfo priority = const PriorityInfo.normal()`
     derived from `FactoryItemStatus` (falling back to `item.priority` when
     status is not yet loaded — never re-deriving transitive `needs` in Dart!).
   - `WorkItemView` (`work_item_model.dart`) carries `PriorityInfo priority = const PriorityInfo.normal()`
     and `bool canSetPriority = false` (true when `state` is not in
     `stopping | stopped | closed | discarded`). Defaulting these optional
     parameters preserves all existing test constructors unchanged.
   - `activitySentence` (`work_item_model.dart`) handles
     `case 'priority_changed':` cleanly, wording `"<old> -> <new>"` (and
     optional `": <reason>"`) as `"Priority set to <new> (was <old>)"` (plus
     reason when present).
   - `HandoffModel` (`handoff_model.dart`) gains `FactoryPriority priority`
     (default `FactoryPriority.normal`), `setPriority(FactoryPriority)`, and
     writes `priority: priority == FactoryPriority.normal ? null : priority.wire`
     into the `FactoryCreate` it submits.

---

## Non-goals

- Screen widgets (`FloorQueue`, `FloorList`, Item modal, `WorkItemScreen`,
  `HandoffSheet`, `ApproveTogetherSheet`). Those are Plan 4.
- Any Go change.

---

## Contracts

In `app/lib/src/ui/kit/ranked_list.dart`:

```dart
class RankedItem {
  const RankedItem({
    required this.id,
    required this.rank,
    required this.title,
    this.reason,
    this.group,
    this.trailing,
    this.onTap,
  });
  final String? group;
  final Widget? trailing;
  ...
}
```

In `app/lib/src/client/bridge_client.dart`:

```dart
Future<FactorySetPriorityResult> factorySetPriority(
  FactorySetPriorityRequest request,
);
```

In `app/lib/src/model/factory_priority.dart` (new):

```dart
enum FactoryPriority { urgent, high, normal, low }

@immutable
class PriorityInfo {
  const PriorityInfo({
    required this.own,
    required this.effective,
    this.inheritedFrom,
    this.inheritedFromTitle,
  });
  const PriorityInfo.normal()
    : own = FactoryPriority.normal,
      effective = FactoryPriority.normal,
      inheritedFrom = null,
      inheritedFromTitle = null;
  final FactoryPriority own;
  final FactoryPriority effective;
  final String? inheritedFrom;
  final String? inheritedFromTitle;
  bool get inherited => inheritedFrom != null && effective != own;
  bool get isNotable => effective != FactoryPriority.normal;
  String tooltip();
}
```

---

## Tasks

### Task 1: Extend `RankedList` under design-system §10

**Files:**
- `docs/studio-flutter/design-system.md`
- `app/lib/src/ui/kit/ranked_list.dart`
- `app/lib/src/ui/gallery/gallery.dart`
- `app/test/kit/ranked_list_test.dart`
- `app/test/goldens/...` (updated on Linux via `--update-goldens`)

**Steps:**
1. Document `RankedItem.group` and `RankedItem.trailing` in
   `docs/studio-flutter/design-system.md` §5.
2. Implement `group` header rendering and `trailing` widget placement in
   `app/lib/src/ui/kit/ranked_list.dart`, preserving drag-and-drop and arrow
   indices across groups and respecting narrow overflow rules.
3. Add a grouped+trailing `RankedList` specimen to `gallery.dart`.
4. Add unit/widget tests in `app/test/kit/ranked_list_test.dart` covering
   grouped headers, omitted headers when `group` is null, cross-group drag and
   arrow moves, and trailing widget layout at 390 wide & text scale 2.
5. Regenerate Linux goldens with
   `cd app && flutter test --update-goldens test/gallery_test.dart`.

**Verify:**
`cd app && flutter test test/kit/ranked_list_test.dart test/gallery_test.dart test/design_rules_test.dart test/tooltips_test.dart` passes.

### Task 2: Bridge client route and `FactoryPriority` model helper

**Files:**
- `app/lib/src/client/bridge_client.dart`
- `app/lib/src/model/factory_priority.dart` (new)
- `app/test/model/factory_priority_test.dart` (new)

**Steps:**
1. Add `BridgeClient.factorySetPriority` for `POST /api/factory/priority` (and
   test serialization/error handling in `app/test/client/`).
2. Implement `FactoryPriority` and `PriorityInfo` in
   `app/lib/src/model/factory_priority.dart` with zero widget/IO imports.
3. Add unit tests for parsing, canonical labels, inheritance flags, and
   tooltip wording.

**Verify:**
`cd app && flutter test test/boundary_test.dart test/model/factory_priority_test.dart` passes.

### Task 3: Queue, Store, Floor, WorkItem, and Handoff model integration

**Files:**
- `app/lib/src/model/queue_model.dart`
- `app/lib/src/model/factory_store.dart`
- `app/lib/src/model/floor_model.dart`
- `app/lib/src/model/floor_list_model.dart`
- `app/lib/src/model/work_item_model.dart`
- `app/lib/src/model/handoff_model.dart`
- `app/test/model/queue_model_test.dart`
- `app/test/model/work_item_model_test.dart`
- `app/test/model/floor_list_model_test.dart` (or `floor_model_test.dart`)

**Steps:**
1. Add `PriorityInfo` projection and `setPriority` / `setPriorityBatch` to
   `QueueModel` and `FactoryStore`.
2. Project `PriorityInfo` onto `FloorQueueRow`, `FloorOrderSummary`,
   `FloorListRow`, and `WorkItemView` from bridge-served fields (never
   recomputing transitive `needs` in Dart).
3. Add `case 'priority_changed':` to `activitySentence` in
   `work_item_model.dart`.
4. Add `priority` state and `FactoryCreate.priority` emission to
   `HandoffModel`.
5. Add model tests for `setPriority`, `setPriorityBatch`, inherited donor
   title resolution, `activitySentence('priority_changed')`, and `HandoffModel`
   priority serialization (omitted when `normal`, present when non-`normal`).

**Verify:**
`cd app && flutter test test/model/ test/boundary_test.dart` passes.

---

## Final verification

```bash
cd app && dart format --output=none --set-exit-if-changed lib test
cd app && flutter analyze
cd app && flutter test
```

Expected: formatting, static analysis, `boundary_test`, `design_rules_test`,
`gallery_test`, `tooltips_test`, `overflow_test`, `contrast_test`, and all
model/kit tests pass.
