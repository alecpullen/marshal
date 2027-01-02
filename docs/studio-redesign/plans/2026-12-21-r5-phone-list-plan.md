# R5 — The phone: tab bar, lists and the item page

**Goal.** Below `Layout.narrow`, the Studio is a phone app. It has:
- a bottom tab bar;
- large titles;
- Now and Work as narrow `WorkRow` lists, with swipe;
- a work-item page with its actions pinned at the bottom (D15–D18).

**Non-goals.**
- Triage (R6). The *Go through N* entry is drawn here but hidden until R6
  sets its target.
- Desktop changes.
- Tablet-specific layouts: between narrow and medium is R2's rail and sheet.

**Assumptions.** R2, R3 and R4 are merged:
- `/now` and `/work` with selections;
- `NowEntry` and `nowGroups`;
- the R3 work-item page with `WorkItemHeader` and `WorkItemProperties`;
- `WorkRow` in narrow form, `SwipeRow`, `ActionBar`, `TabBarBottom`.

The drawer today is the sidebar below `Layout.narrow` (`ui/shell/sidebar.dart`
and the shell's narrow branch).

**Spec:** `../design.md` §8.1–§8.2 (D15–D18). **Visual rules:** `README.md`.
Every check in this plan renders at 390.

## Reference

Phone PNGs are 2× captures of 390×844.

| Mockup | What it decides |
|---|---|
| `mockups/phone-now-list.png` | Now on a phone: large title with search and +, the filter button, grouped narrow rows, pill answers under an ask, a row mid-swipe, the tab bar with a badge |
| `mockups/phone-now-list.html` | Strings and element order |
| `mockups/phone-work-item.png` | The item page: back, chip and project · host, title, stage marker with words, tabs, Why, plan, properties, the pinned action bar |
| `mockups/phone-work-item.html` | Strings and element order |

## Contracts

```dart
// kit/large_title.dart  (added through design-system §10 in task 2)
class LargeTitleScaffold extends StatefulWidget {
  const LargeTitleScaffold({super.key, required this.title,
      this.actions = const [], this.leading, required this.slivers,
      this.bottom});
  final String title;           // 28/600 large, 17/600 in the collapsed bar
  final List<Widget> actions;   // IconBtns in the title row
  final Widget? leading;        // back, on a pushed page
  final List<Widget> slivers;
  final Widget? bottom;         // an ActionBar, pinned
}

// tokens.dart: Ember gains `barTitle` (17/600).

// ui/routing/router.dart
// The tree becomes a StatefulShellRoute.indexedStack with five branches:
// now (/now, /now/:host/:id), work (/work, /work/:host/:id), pulls (/pulls),
// chats (/conversation…, /thread…), more (/more). The shell builder draws
// the sidebar at or above narrow and TabBarBottom below it.
```

## Task 1: Branches and the tab bar

**Goal.** One `StatefulShellRoute` holds five branches, and each keeps its
own stack. Below narrow, the shell draws `TabBarBottom` instead of the
drawer.

**Files.** `ui/routing/router.dart`, `ui/shell/frame.dart`,
`ui/places/more_place.dart` (new), `model/place.dart` (`PlaceKind.more`),
`test/ui/routing/router_test.dart`, `test/ui/shell/frame_test.dart`,
`test/support/screens.dart`.

**Reference.** `phone-now-list.png`: the bottom 76 px.

**Steps.**
1. Restructure `studioRouter` into
   `StatefulShellRoute.indexedStack(branches: [...])`, with the routes in
   Contracts. Routes outside the five branches (`/marshal…`, `/project…`,
   `/run…`, `/settings…`, `/library`, `/automations`) stay top-level, above
   the shell route on a phone, so they push over it.
2. The shell builder: at or above `Layout.narrow`, today's sidebar frame.
   Below it, the branch's navigator with `TabBarBottom` under it:
   - Now carries a `badge` of the needs-you count;
   - the icons are those the sidebar uses for the same places;
   - tapping the current tab pops its branch to the root
     (`goBranch(i, initialLocation: i == current)`).
3. Delete the drawer path from the narrow branch.
4. `MorePlace` is a list of rows: Marshal, Library, Automations, Settings,
   then a `label` *Hosts* with each host's reachability as the sidebar shows
   it.

**Tests.**
- *below narrow the tab bar is shown and the drawer is not*;
- *each tab keeps its stack*: open an item in Now, switch to Work, switch
  back, and the item is still open;
- *tapping the current tab returns to its root*;
- *more lists settings and hosts*;
- *a /settings link pushes over the tabs*.

**Verify.** `flutter test test/ui/routing/ test/ui/shell/`.

## Task 2: `LargeTitleScaffold`

**Goal.** A phone place has a 28/600 title that collapses to a 17/600 bar
title as it scrolls, with its buttons in the title row.

**Files.** `kit/large_title.dart` (new), `tokens.dart` (`barTitle`),
`kit/kit.dart`, `gallery/gallery.dart`, `docs/studio-flutter/design-system.md`
(§3 `barTitle`, §5 the component), `test/kit/large_title_test.dart`.

**Reference.** `phone-now-list.png`, the top: *Now*, with a search button
and a round accent + at the right.

**Measurements.**
- A `CustomScrollView`, whose first sliver is a header.
  - Expanded: `Space.s20` at the sides, the title in `largeTitle`, and the
    actions at the right of the same row. Each action is an `IconBtn` of
    `Sizes.touch`. The primary + is a filled `accent` circle.
  - Collapsed (scroll offset past the title's height): a bar of
    `Sizes.touch` with `barTitle` centred, on `surface`, with a `Hairline`
    below it.
  - Crossfade between the two at `Motion.fast`.
- Top inset: `MediaQuery.paddingOf(context).top`. `bottom` is pinned below
  the scroll view.

**Tests.** *shows the large title at rest*; *shows the bar title after
scrolling*; *actions stay reachable when collapsed*; *bottom is pinned*.

**Verify.** `flutter test test/kit/large_title_test.dart`. Regenerate the
gallery goldens.

## Task 3: Now on a phone (List mode)

**Goal.** Below narrow, `NowPlace` is a `LargeTitleScaffold` over the same
groups, drawn as narrow `WorkRow`s in `SwipeRow`s.

**Files.** `ui/now/now_place.dart`, `ui/now/now_list.dart`,
`ui/now/now_filters_sheet.dart` (new), `test/ui/now/now_phone_test.dart`
(new), `test/support/screens.dart` (the `now` cases render at 390 too).

**Reference.** `phone-now-list.png` from top to bottom. The row shown
mid-swipe is how `SwipeRow` reveals its actions.

**Measurements.**
- Title *Now*. Actions: search, which opens the palette in R7 and is hidden
  until then, and + for *New work item*.
- Under the title, one line holds the filter button (`Btn`, "All hosts ·
  All projects ▾"), which opens `now_filters_sheet.dart` as a `Sheet`.
- Groups as on desktop: a coloured `label`, then the rows, with no box.
  - The *Needs you* label row carries *Go through N →* at its right
    (`small` `accent`). Hide it until R6 sets `onTriage`.
- Rows: `WorkRow(form: WorkRowForm.narrow)`.
  - The `where` is shown only when more than one project is listed.
  - An ask with one or two choices puts them as `Btn`s 36 high
    (`Sizes.pill` = 36; add it) under the sentence.
  - Each row is wrapped in a `SwipeRow`:
    - `leading`: *Open*;
    - `trailing`: the row's actions, primary outermost.
  - A full trailing swipe runs the primary only when it is not
    destructive. Discard, merge and deny are destructive. Add
    `AskAction.destructive` (bool, default false) to the kit, and set it
    where those actions are built.
- Long-press on a row opens a `Sheet` of every action the item admits.
- Tapping a row pushes `/now/<host>/<id>`, which shows the item page on a
  phone (task 5).

**Tests.**
- *rows are narrow at 390*;
- *two choices show as pills under the sentence*;
- *a full trailing swipe answers a question*;
- *a full trailing swipe does not merge*;
- *long-press opens every action*;
- *tapping a row opens the item page*;
- *the project shows only with more than one project*.

**Check.** Render `now` at 390 (`UI_SHOTS_WIDTHS=390 scripts/ui-shots.sh now`)
and compare it with `phone-now-list.png`:
1. Is the title large at the top left, with + at the right?
2. Are the rows full-width with no boxes, and the groups' labels coloured?
3. Do the pill answers sit under the question's sentence?
4. Is the tab bar at the bottom with a badge on Now?
5. Is no text smaller than the mockup's smallest?

**Verify.** `flutter test test/ui/now/ test/overflow_test.dart
test/tooltips_test.dart`, then render and compare.

## Task 4: Work on a phone

**Goal.** Below narrow, Work is a `LargeTitleScaffold` with its list as
narrow `WorkRow`s. The grouping dropdown sits in the filter line, and
Timeline and Queue are under a view switch.

**Files.** `ui/floor/floor_screen.dart`, `ui/floor/floor_list.dart`,
`test/ui/floor/floor_phone_test.dart` (new).

**Steps.**
1. Title *Work*. The filter line holds the grouping `Btn`, and a `Segments`
   or `Tabs` switch of List · Timeline · Queue.
2. The rows are as in task 3, with the same swipe rules.
3. The rack (D14) folds to its one-line summary at the foot of the list,
   and expands in a `Sheet` when tapped. Phones have no room for it
   expanded.
4. The existing `factory floor queue · a chain on a phone` and
   `floor · timeline (narrow)` cases must still render without overflow.

**Tests.** *work on a phone shows narrow rows*; *the view switch opens the
timeline*; *the rack opens as a sheet*.

**Check.** Render `floor · attention list (narrow)` at 390. Does it read
like `phone-now-list.png`: the same rows, labels and title?

**Verify.** `flutter test test/ui/floor/ test/overflow_test.dart`.

## Task 5: The phone work-item page

**Goal.** Below narrow, the work-item page is D18's: a compact header,
scrollable tabs, Overview with Why, plan and properties, and an `ActionBar`.

**Files.** `ui/factory/work_item_screen.dart`, `ui/factory/work_item_header.dart`,
`test/ui/factory/work_item_phone_test.dart` (new).

**Reference.** `phone-work-item.png` and `phone-work-item.html`.

**Measurements.**
- Top row: a back `Btn` (‹ and the name of the place it came from, `accent`),
  and `⋯` at the right (tooltip "More actions").
- Then the status `Pill` with its age ("Stopped 5h"), and project · host in
  `small` `muted`.
- The title in `heading` (22/600 in the compact step).
- `StageMarker` with the stage words beside it.
- Scrollable `Tabs`: Overview, Transcript, Changes *n*, Checks *n*, Plan.
- Overview:
  - the Why region (R3 task 3), with its excerpt cut to 6 lines and *Show
    all*;
  - then the Plan checklist;
  - then a `PropertyList`: Priority, PR (with its checks), Model, Spend;
  - then Activity (three lines).
  - There is no property column.
- `ActionBar` pinned at the bottom with R3's `primary` and `secondary`.
  Everything in `more` goes under `⋯`.

**Tests.** *the action bar holds primary and secondary*; *the rest is under
more*; *back returns to Now with its scroll kept*; *the excerpt is cut at six
lines*.

**Check.** Render `work item · a recovery at a restack` at 390, and compare it
with `phone-work-item.png`:
1. Are both retry buttons pinned at the bottom, with the primary wider?
2. Does *Why it stopped* come before the plan?
3. Is there a single column?

**Verify.** `flutter test test/ui/factory/ test/overflow_test.dart`, then
render and compare.

## Task 6: Final verification

```bash
cd app && dart format --set-exit-if-changed lib test && flutter analyze && flutter test
UI_SHOTS_WIDTHS=390 UI_SHOTS_CASES=all scripts/ui-shots.sh now "work item" floor shell
```

Then build an Android debug APK (`cd app && flutter build apk --debug`) and
install it on a real phone. Check that swipe feels right and that the tab
bar clears the gesture area. A person does this step. The phone renders and
both phone mockups go to the lead for the visual lane.
