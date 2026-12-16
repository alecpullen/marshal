# Factory queue priority 4: Studio Floor, Modal, Work Item, Handoff and Approve-Together surfaces

Factory: `key: factory-queue-priority-4`, `needs: [key:factory-queue-priority-3, 69b48b13e4f9eec035c3f7a0c0601e46, be00501f4f717afc4d2c1d0dc5cf47c0]`, `notAlongside: []`.

Surface queue priority across every Studio screen that creates, reviews,
orders, or inspects factory work items: `FloorQueue`, `FloorList`, the Floor's
Item modal / Pinned side panel, `WorkItemScreen`, `HandoffSheet`, and
`ApproveTogetherSheet`. Obey Ember (`design-system.md`) strictly — quiet when
`normal`, words and icons without status colours, 44px touch targets below
`Layout.narrow`, and full enforcement-suite coverage.

- **Design:** [factory-queue-priority-design.md](../factory-queue-priority-design.md),
  decision D8.
- **Read first:** `docs/studio-flutter/design-system.md` (normative for every
  file under `app/lib/src/ui/`).
- **Authored against:** `main` at `3b01a687c`, plus:
  - `factory-queue-priority-3` (`RankedList` `group` + `trailing`,
    `FactoryPriority`, `PriorityInfo`, `QueueModel.setPriority` /
    `setPriorityBatch`, `FactoryStore.setPriority` / `setPriorityBatch`,
    `HandoffModel.priority`, `activitySentence`);
  - Floor attention 5 (`69b48b13e4f9eec035c3f7a0c0601e46`, which builds on
    Floor attention 3 & 4: `FloorList`, `FloorItemView` modal / pinned panel,
    and final `FloorScreen` **List · Timeline · Queue** layout);
  - Factory authoring 7 (`be00501f4f717afc4d2c1d0dc5cf47c0`: Studio discard,
    refusal reasons, and updated `ApproveTogetherSheet`).
- **Executed as:** one commit per task,
  `factory-queue-priority-4: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move as
dependencies land.

---

## Findings

1. **Ember design rules (`docs/studio-flutter/design-system.md`).**
   - Screens import **only** `../kit/kit.dart` (never Material or Cupertino).
   - No raw colours or sizes outside `tokens.dart` (`design_rules_test.dart`).
   - Principle 3: **Colour means status.** Never colour priority with `err`,
     `warn`, `ok`, or `active`. Use words + icons via `Pill.icon` in neutral
     styling (`border` / `muted` / `fg`).
   - Principle 4: **Quiet until it matters.** `normal` (when not inherited)
     draws no pill on list rows or queue rows.
   - Principle 6: Every unlabelled icon control carries a `Tip` / `tooltip`
     (`tooltips_test.dart`).
   - Touch targets below `Layout.narrow` are at least `Sizes.touch` (44) tall,
     and nothing relies on hover alone (`Tip` opens on tap from Floor
     attention 2).
   - No horizontal overflow at 390, 800, or 1440 wide or at text scale 2
     (`overflow_test.dart`).
2. **Floor views and shell wiring.**
   - `app/lib/src/ui/floor/floor_queue.dart` renders `RankedList` with
     `onMove` and `moveFailure`.
   - `app/lib/src/ui/floor/floor_screen.dart` hosts List, Timeline, and Queue
     tabs plus the Item modal / Pinned side panel (`floor_item_view.dart` from
     Floor attention 4).
   - `app/lib/src/ui/shell/shell.dart` wires `QueueModel` and `FactoryStore`
     callbacks into `FloorScreen`, `WorkItemScreen`, `HandoffSheet`, and
     `ApproveTogetherSheet`.
3. **Work item and authoring sheets.**
   - `app/lib/src/ui/factory/work_item_screen.dart` renders the full work item
     page.
   - `app/lib/src/ui/factory/handoff_sheet.dart` renders `HandoffForm` for
     creating a factory draft.
   - `app/lib/src/ui/factory/approve_together_sheet.dart` groups drafts by
     submission (`ApproveSubmission` / `ApproveDraft`) and offers per-submission
     actions (Approve all, Discard).
4. **Screen registry and enforcement tests.**
   - `app/test/support/screens.dart` registers every screen with fixtures for
     all states and is driven by `overflow_test.dart`, `states_test.dart`,
     `tooltips_test.dart`, `contrast_test.dart`, and `design_rules_test.dart`.

---

## Decisions

1. **Shared priority UI helpers (`app/lib/src/ui/factory/priority_control.dart`, new).**
   - Built strictly from `../kit/kit.dart` (`Pill.icon`, `Menu`, `MenuChoice`,
     `Btn`, `Tip`, `Glyphs`, `Space`, `Sizes`, `Layout`).
   - Icon mapping (neutral, status-free, all verified in `Glyphs`):
     - `urgent`: `Glyphs.arrow_up`
     - `high`: `Glyphs.chevron_up`
     - `normal`: `Glyphs.minus`
     - `low`: `Glyphs.chevron_down`
   - `PriorityPill(PriorityInfo info)`:
     - Returns `const SizedBox.shrink()` when `!info.isNotable` (`normal` and
       not inherited).
     - Otherwise renders `Pill.icon(label, icon: iconFor(info.effective), tooltip: info.tooltip())`
       where `label` is `'${info.effective.label} · inherited'` when
       `info.inherited` and `info.effective.label` otherwise.
   - `PriorityPickerMenu({required PriorityInfo info, required ValueChanged<FactoryPriority>? onSelect, bool compact = false})`:
     - Uses kit `Menu` with all four `FactoryPriority.values` choices
       (`choice.label`, `choice.explanation`).
     - Anchor uses kit `Btn` / `Press` (never bare `Container`/`BoxDecoration`,
       which `kit.dart` hides) with a minimum height of `Sizes.touch` (44)
       below `Layout.narrow`, showing current own/effective priority and a
       tooltip (`info.tooltip()`).
     - When `onSelect == null` (terminal/read-only item), renders a read-only
       `Pill.icon` / text fact instead of an interactive menu.
2. **Floor Queue (`app/lib/src/ui/floor/floor_queue.dart`).**
   - Adds optional `onSetPriority: void Function(String itemID, FactoryPriority priority)?`
     callback (threaded from `FloorScreen` and `shell.dart` → `QueueModel.setPriority`).
   - Passes `group: row.showTierGroup ? row.priority.effective.label : null`
     to each `RankedItem`, so tier headers (`Urgent`, `High`, `Normal`, `Low`,
     omitting empty tiers) appear automatically whenever any row is non-`normal`
     and stay hidden when every row is `normal`.
   - Passes `trailing: onSetPriority != null ? PriorityPickerMenu(info: row.priority, compact: true, onSelect: (p) => onSetPriority!(row.itemID, p)) : (row.priority.isNotable ? PriorityPill(row.priority) : null)`.
   - Cross-tier drag and `↑`/`↓` arrow moves use the existing `onMove` path;
     any bridge refusal (such as dragging below an inherited floor) renders in
     the existing `moveFailure` `Box(tone: BoxTone.failing)` banner.
3. **Floor List (`app/lib/src/ui/floor/`).**
   - On every non-terminal row across *Waiting on*, *Programme*, and *Stage*
     groupings (both wide table and narrow card layouts), render
     `PriorityPill(row.order.priority)` beside the title/programme metadata
     whenever `row.order.priority.isNotable`.
   - Keep list rows read-only (floor-attention D3: no mutation menus directly
     on attention-list rows; clicking opens the item modal).
4. **Item Modal / Pinned Panel (`floor_item_view.dart`) and `WorkItemScreen`.**
   - Add a **Priority** metadata row showing `PriorityPickerMenu` (interactive
     when `canSetPriority`, read-only fact when terminal).
   - When `priority.inherited` and `inheritedFrom != null`, display a secondary
     line `"Inherited from "` + tappable donor link (swapping the modal or
     opening the donor item via the existing `onOpenItem` callback).
   - Wire `onSetPriority` from `shell.dart` through `FactoryStore.setPriority`
     (and refresh `QueueModel` when present).
5. **Authoring and approval sheets (`HandoffSheet` and `ApproveTogetherSheet`).**
   - `HandoffForm` (`handoff_sheet.dart`): add an optional **Priority** row
     using `PriorityPickerMenu` bound to `model.priority` /
     `model.setPriority`, defaulting to `Normal`.
   - `ApproveDraft` (`approve_together_sheet.dart`): add optional
     `PriorityInfo? priority` and display `PriorityPill` on draft rows when
     notable.
   - `ApproveTogetherSheet`: add optional
     `onSetSubmissionPriority: Future<String?> Function(List<String> itemIDs, FactoryPriority priority)?`
     wired from `shell.dart` to `QueueModel.setPriorityBatch` /
     `FactoryStore.setPriorityBatch`, rendered as a quiet **Set priority**
     `Menu` beside each submission's **Approve all** action (showing any
     refusal inline in a `Box(tone: BoxTone.failing)`).
6. **Fixtures and enforcement tests.**
   - Update `app/test/support/screens.dart` fixtures for Floor (List & Queue),
     Item modal, Work item screen, Handoff sheet, and Approve-Together sheet
     to include `urgent`, `low`, and `inherited` priority examples so
     `overflow_test`, `tooltips_test`, `states_test`, and `contrast_test`
     exercise all of them across 390, 800, and 1440 widths and text scale 2.

---

## Non-goals

- Any Go change or contract change (Plans 1 and 2).
- Any kit widget changes beyond Plan 3's `RankedList` extension.
- TUI (`marshal fleet`) surfaces.

---

## Tasks

### Task 1: Shared `PriorityPill` and `PriorityPickerMenu`

**Files:**
- `app/lib/src/ui/factory/priority_control.dart` (new)
- `app/test/ui/factory/priority_control_test.dart` (new)

**Steps:**
1. Implement `PriorityPill` and `PriorityPickerMenu` strictly on top of
   `../kit/kit.dart` (no Material/Cupertino, no status colours, 44px narrow
   touch targets, tap-accessible `Tip` on inherited pill).
2. Add widget tests covering all four tiers, quiet omission of non-inherited
   `normal`, inherited label + tooltip, menu selection callback, read-only
   fallback, and narrow 390px layout at text scale 2.

**Verify:**
`cd app && flutter test test/ui/factory/priority_control_test.dart test/design_rules_test.dart test/tooltips_test.dart` passes.

### Task 2: Floor Queue and Floor List integration

**Files:**
- `app/lib/src/ui/floor/floor_queue.dart`
- `app/lib/src/ui/floor/floor_screen.dart`
- `app/lib/src/ui/floor/floor_list.dart` (or the Floor list widget from Floor attention 3)
- `app/lib/src/ui/shell/shell.dart`
- `app/test/ui/floor/floor_queue_test.dart` (new or existing)

**Steps:**
1. Wire `group` and `trailing` (`PriorityPickerMenu`) in `FloorQueue`, plus
   `onSetPriority` through `FloorScreen` and `shell.dart`.
2. Render quiet `PriorityPill` on non-terminal rows of `FloorList` (wide,
   medium, and narrow card layouts).
3. Add widget tests verifying:
   - unprioritized queue shows no tier headers;
   - mixed-priority queue shows `Urgent` / `High` / `Normal` / `Low` headers
     (omitting empty tiers);
   - selecting a tier in the row `Menu` invokes `onSetPriority`;
   - refused cross-tier drag displays `moveFailure`;
   - `FloorList` shows `PriorityPill` for urgent/high/low/inherited rows and
     stays silent for `normal`.

**Verify:**
`cd app && flutter test test/ui/floor/` passes.

### Task 3: Item Modal / Pinned Panel and `WorkItemScreen`

**Files:**
- `app/lib/src/ui/floor/floor_item_view.dart`
- `app/lib/src/ui/factory/work_item_screen.dart`
- `app/lib/src/ui/shell/shell.dart`
- `app/test/ui/factory/work_item_screen_test.dart` (new or existing)

**Steps:**
1. Add the Priority row (`PriorityPickerMenu` + clickable inherited donor
   link) to `FloorItemView` (wide modal, pinned panel, and narrow bottom
   sheet) and `WorkItemScreen`.
2. Wire `onSetPriority` from `shell.dart` through `FactoryStore.setPriority`
   and refresh the host's `QueueModel`.
3. Add widget tests verifying interactive priority changes on queued/active
   items, read-only display on closed/stopped/discarded items, and tapping the
   inherited donor link opens the donor item.

**Verify:**
`cd app && flutter test test/ui/factory/ test/ui/floor/` passes.

### Task 4: `HandoffSheet`, `ApproveTogetherSheet`, fixtures, and full enforcement suite

**Files:**
- `app/lib/src/ui/factory/handoff_sheet.dart`
- `app/lib/src/ui/factory/approve_together_sheet.dart`
- `app/lib/src/ui/shell/shell.dart`
- `app/test/support/screens.dart`
- `app/test/ui/factory/approve_together_sheet_test.dart` (new or existing)

**Steps:**
1. Add the optional Priority picker row to `HandoffForm`.
2. Add `PriorityPill` on non-`normal` drafts and a per-submission **Set
   priority** `Menu` (bulk `POST /api/factory/priority`) to
   `ApproveTogetherSheet`, wired from `shell.dart`.
3. Update `app/test/support/screens.dart` fixtures with urgent, low, and
   inherited priority items across Floor, Item modal, Work item, Handoff, and
   Approve-Together screens.
4. Run the full Flutter enforcement suite and Studio web build (`--no-web-resources-cdn`).

**Verify:**
`cd app && dart format --output=none --set-exit-if-changed lib test && flutter analyze && flutter test` passes.

---

## Final verification

```bash
cd app && dart format --output=none --set-exit-if-changed lib test
cd app && flutter analyze
cd app && flutter test
cd app && flutter build web --base-href / --no-web-resources-cdn --output ../share/marshal/studio
```

Expected: zero formatting/analyzer issues, full Flutter test suite (including
`design_rules_test`, `tooltips_test`, `states_test`, `overflow_test` at 390 /
800 / 1440 & text scale 2, `contrast_test`, `fonts_test`, `boundary_test`, and
`gallery_test`) green, and `--no-web-resources-cdn` Studio build succeeds.
