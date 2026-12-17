# Floor attention 4: the item modal, pin to side, the narrow sheet and `/floor?item=`

Factory: `key: floor-attention-4`, `needs: [floor-attention-3]` and factory legibility 3 (`33639c135f5231c806a3f69c74bad5e8`) and 5 (`53a6e6df275c43831634435aea108a95`),
`notAlongside: []`.

**Spec:** [floor-attention.md](../floor-attention.md), decisions D5, D6 and
D10's sheet and link.
**Authored against:** `main` at `a734260d`.
**Runs after:** plan 3, which opens rows into the old inspector.

## Goal

An item opens in one place, whatever the width:

- **At medium width and above:** a centred modal. A **Pin to side** button
  turns it into a side panel that stays while the list behind it is used. The
  same button, now **Pop out**, turns it back.
- **Below `Layout.narrow`:** a full-height bottom sheet, with the ask first.
- **From a link:** `/floor?item=<id>` opens the Floor with that item open, so
  a notification lands on the question.

## Non-goals

- The item timeline section's data. It shows a `TimeTrack` only when plan 5's
  fetch has filled it; until then it shows nothing, not a placeholder.
- Changing what an ask says or how it is answered: `AskCard` is reused
  unchanged.
- Changing the full work item page (`/thread/...`). The modal links to it.

## Assumptions

- `Sheet.showLive(context, listenable:, build:)` (`app/lib/src/ui/kit/sheet.dart`)
  presents a `Sheet` that rebuilds when the listenable changes.
  - Below `Layout.narrow` it aligns the sheet to the bottom with no padding.
  - Otherwise it centres it with `Space.s24` padding.
  - `barrierDismissible` is true.
- `FloorInspector` (`app/lib/src/ui/floor/floor_inspector.dart`) takes an
  `order`, a `node` and `now`, and draws the inspector. The screen opens it
  through `_buildInspector`, or as a `Sheet` through `_openInspectorSheet`.
  The shell supplies `inspectorBuilder` as `_FloorInspectorHost`.
- The shell keeps the Floor's selection in `_floorItemId`
  (`app/lib/src/ui/shell/shell.dart`).
- `Place` (`app/lib/src/model/place.dart`) parses `/floor` as `Place.floor()`.
  `linkQuery` keeps only the link keys it knows (`linkWidthKey`,
  `linkTabKey`), so an unknown key is dropped.
- `route_parity_test.dart` checks that the routes the Go bridge serves and the
  places the app parses agree.

## Contracts

In `app/lib/src/model/place.dart`:

```dart
/// The query key a Floor link names its open item under.
const linkItemKey = 'item';
```

`linkQuery` keeps `linkItemKey` as well. `Place` gains:

```dart
/// The Floor with [hostItem] open: `/floor?item=<host>/<id>`, or
/// `/floor?item=<id>` for the local host.
static Place floorItem(String host, String id);

/// The item a Floor link opens, or null.
({String host, String id})? get floorItem;
```

In `app/lib/src/ui/kit/sheet.dart`, `Sheet` gains:

```dart
/// Below Layout.narrow: fill the height under the safe area, with a drag
/// handle at the top. A swipe down on the handle closes the sheet; the
/// Close button always does too.
final bool fullHeightNarrow;
```

In `app/lib/src/ui/floor/floor_item_view.dart` (new):

```dart
class FloorItemView extends StatelessWidget {
  const FloorItemView({
    super.key,
    required this.order,
    required this.status,
    required this.now,
    required this.pinned,
    required this.onTogglePin,
    required this.onClose,
    this.twoColumns = false,
    this.scrollToAsk = false,
    this.timeline,
  });
}

const pinToSideLabel = 'Pin to side';
const popOutLabel = 'Pop out';
const floorPinnedPreference = 'floor.pinned';
```

## Task 1: `Sheet` fills the height on a phone

**Goal:** a `Sheet` can ask for the full height below `Layout.narrow`, with a
handle a swipe down on closes it, beside a Close button that always stays.

**Files:**
- `app/lib/src/ui/kit/sheet.dart`
- `docs/studio-flutter/design-system.md` (the `Sheet` row, and §9)
- `app/test/kit/sheet_test.dart`
- `app/lib/src/ui/gallery/gallery.dart` and the goldens (regenerated on
  Linux)

**Steps:**
1. Add `fullHeightNarrow`, default false.
   - When it is true and the width is below `Layout.narrow`, the sheet's box
     takes the height under the safe area, less a top gap of `Space.s32`.
   - Its top corners take the large radius token, and it draws a 40 × 5 handle
     in the faint colour above the title.
2. A vertical drag that starts on the handle and moves down past a quarter of
   the sheet's height closes it. A drag anywhere else scrolls the body and
   never closes the sheet. The Close button and the scrim close it as today.
   Record in §9 that a full-height sheet always keeps its Close button, and
   that only a swipe on the handle closes it, so scrolling a long ask cannot
   lose it.
3. Add a gallery entry for a full-height sheet at 390 wide.

**Tests:**
- `a full-height sheet fills a phone`.
- `a full-height sheet is centred and sized as before on a wide window`.
- `a swipe down on the handle closes the sheet`.
- `a swipe on the body scrolls and does not close the sheet`.
- `the close button is always present`.

**Verify:** `cd app && flutter test test/kit/sheet_test.dart
test/gallery_test.dart` passes (goldens on Linux).

## Task 2: The item view

**Goal:** `FloorItemView` draws an item in the order D5 sets, at any width.

**Files:**
- `app/lib/src/ui/floor/floor_item_view.dart` (new)
- `app/test/ui/floor/floor_item_view_test.dart` (new)

**Steps:**
1. **The header:**
   - the status word and its colour, from the row's `FloorWaitGroup`
     (plan 3);
   - the title as the sheet's title;
   - the programme line;
   - at medium width and above, the **Pin to side** / **Pop out** icon button
     with a `Tip`, beside Close.
2. **The body**, in order:
   1. The ask, when there is one, as the existing `ItemAsks` / `AskCard`.
      Answering through it works as it does on the work item page.
   2. `StageStrip`.
   3. **Now**: legibility 3's `nowOf` rows, through `Rows`.
   4. **Actions**:
      - Transcript, which opens the existing transcript modal;
      - Copy TUI attach (`TuiAttachBtn`);
      - the PR as a `Btn` linking out;
      - Open full page, to `/thread/<host>/<id>`.

      They wrap; each is 44 tall below `Layout.narrow`.
   5. **Last 12 hours**: a `TimeTrack` when `timeline` is non-null, with the
      totals as plain text chips ("2h 10m working", "8h 23m waiting on
      you"…). When it is null, leave the section out.
   6. **Needs and needed by**: one row per edge, each opening that item in
      the same view.
   7. **Latest activity**: legibility 3's five newest sentences, with Show
      all.
3. **Columns.** When the view is shown as a modal at `Layout.medium` and
   up, it has two columns: items 1–6 on the left, and the latest activity
   (item 7) on the right, newest first. Pinned as a panel, and below
   `Layout.medium`, it is one column in the order above. The host tells the
   view which, with a `twoColumns` flag; the view takes no other width
   decision, and the host chooses modal, panel or sheet.
4. When opened from a row's action button, the view scrolls to the
   `AskCard`.

**Tests:**
- `the ask comes first`.
- `a wide modal puts the activity in a right-hand column`.
- `answering the ask from the view sends the answer`: a fake client.
- `the timeline section is absent until a timeline is read`.
- `a need opens that item`.

**Verify:** `cd app && flutter test test/ui/floor/floor_item_view_test.dart`
passes.

## Task 3: Modal, pin and sheet on the Floor

**Goal:** opening a row shows the item view as a modal, a pinned panel or a
phone sheet. `FloorInspector` is retired.

**Files:**
- `app/lib/src/ui/floor/floor_screen.dart`
- `app/lib/src/ui/shell/shell.dart`
- `app/lib/src/ui/floor/floor_inspector.dart` (deleted)
- `app/test/ui/floor/floor_screen_test.dart` (and any test that used the
  inspector)
- `app/test/support/screens.dart`

**Steps:**
1. When `_floorItemId` is set and pinning is off, or the width is below
   `Layout.medium`:
   - open the item with `Sheet.showLive`, listening to the factory store;
   - give the sheet `fullHeightNarrow: true` and the item view as its child;
   - closing the sheet clears `_floorItemId`.
2. When pinning is on and the width is at least `Layout.medium`:
   - draw the item view in a side panel beside the list, at the inspector's
     current width;
   - keep the `linkWidthKey` handling, so the width is in the link;
   - opening another row replaces the item in the panel.
3. Below `Layout.medium` the pin button is not drawn. A pinned preference
   opens as a modal there, and becomes a panel again when the window widens.
4. The pinned state is kept under `floorPinnedPreference` with
   `PreferenceStore`.
5. Remove `FloorInspector`, `_buildInspector`, `_openInspectorSheet` and the
   shell's `_FloorInspectorHost`, with their tests. Before deleting, move
   anything the inspector showed that the item view does not into the item
   view: the subagent children, the parked transcript and the held step.
6. Update the Floor fixtures in `screens.dart`:
   - a modal open at 1440;
   - a pinned panel at 1440;
   - a sheet at 390.

**Tests:**
- `a row opens the item as a modal`.
- `pin to side keeps the item open while another row is opened`.
- `the pin is not offered below medium width`.
- `on a phone the item opens as a full-height sheet with the ask first`.
- The enforcement suite passes with the new fixtures.

**Verify:** `cd app && flutter test test/ui/floor test/design_rules_test.dart
test/tooltips_test.dart test/states_test.dart test/overflow_test.dart`
passes.

## Task 4: `/floor?item=<id>`

**Goal:** a link opens the Floor with an item open, and the open item is in
the address bar.

**Files:**
- `app/lib/src/model/place.dart`
- `app/lib/src/ui/shell/shell.dart`
- `app/test/model/place_test.dart`
- `app/test/route_parity_test.dart`, if it lists query keys

**Steps:**
1. Add `linkItemKey`, keep it in `linkQuery`, and add `Place.floorItem` and
   the `floorItem` getter.
   - The value is `<host>/<id>` for a remote host and `<id>` for the local
     one, percent-encoded.
2. The shell sets `_floorItemId` (and its host) from the place when it
   navigates to one with `floorItem`. It writes the place back when an item
   is opened or closed, with a replace rather than a push, so Back leaves the
   Floor rather than closing the item.
3. An item that does not exist opens the Floor with nothing selected and a
   one-line `Notice`: "That work item is no longer on this host".
4. Where the Studio builds a notification's link to a factory item, if it
   does so in this build, point it at `Place.floorItem`. Factory legibility
   D10 owns notifications; if nothing builds such a link yet, leave a
   one-line note in the commit message saying so.

**Tests:**
- `a floor item link parses`.
- `a remote host's item link keeps the host`.
- `an unknown query key is still dropped`.
- `opening an item writes the link without pushing history`: a shell test.
- `a link to a missing item says so`.

**Verify:** `cd app && flutter test test/model/place_test.dart
test/route_parity_test.dart test/ui/shell` passes.

## Final verification

- `cd app && dart format --output=none --set-exit-if-changed lib test`
  prints nothing.
- `cd app && flutter analyze` is clean.
- `cd app && flutter test` passes on Linux.
- `scripts/ui-shots.sh` renders three shots: the modal and the pinned panel
  at 1440, and the sheet at 390. A lead checks that the ask is first on the
  phone and that the pin button is absent there.

**Needs a Mac:** nothing.
