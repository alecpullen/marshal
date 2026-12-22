# R2 — Now, on the desktop

**Goal.** `/now` is the Studio's start page. It is one list of everything
that needs a person, has stopped, is running or is ready to merge, with the
selected item's detail beside it. Overview and the Inbox redirect to it. The
sidebar is labelled.

**Non-goals.**
- The phone layout (R5).
- Triage (R6).
- The work-item page's redesign (R3): *Open full page* opens today's page.
- The Floor (R4).

**Assumptions.** R0 and R1 are merged:
- the kit has `WorkRow`, `DetailPane`, `PropertyList` and `WhyBlock`;
- the Studio runs on `go_router`, with places under `ui/places/`;
- the work-item wiring is in `ui/places/work_item_place.dart`.

Re-check these names before you start.

The other anchors were checked on `main` `f7444ecb0`:
- `InboxModel.asks` (`model/inbox_model.dart` 623);
- `floorListGroups` and `floorWaitGroupOf` (`model/floor_list_model.dart`
  318, 447);
- `FactoryItemStatus.cause` (`client/contract.g.dart`);
- `WorkItemView.of` (`model/work_item_model.dart` 3767);
- `PlaceKind` (`model/place.dart` 8);
- `Sidebar` (`ui/shell/sidebar.dart`).

`work_item_model.dart` already declares a `NowRow`, so this plan's types are
named `NowEntry` and `NowGroup`.

**Spec:** `../design.md` §2, §3 (D3–D5), §4 (D6, D7), §5 (D8–D10).
**Visual rules:** `README.md` › *The visual loop*.

## Reference

Open these with `image.view` before any UI task. The desktop PNGs are 2×
captures of a 1440×900 window.

| Mockup | What it decides |
|---|---|
| `mockups/desktop-now-stopped.png` | Every region: sidebar, header sentence, groups, rows, the pane for a stopped item |
| `mockups/desktop-now-question.png` | The pane for a question: the full question, both choices, *answer in your own words* |
| `mockups/desktop-now-approval.png` | The pane for an approval: the command excerpt, *Approve once* / *Deny* / *Always allow* |
| `mockups/desktop-now.html` | The exact strings, and the order of the elements in each region |

## Contracts

```dart
// model/now_model.dart  (model/: foundation only; no Flutter widgets)

enum NowGroupKind { needsYou, stopped, running, ready, doneToday }

@immutable
class NowEntry {
  const NowEntry({required this.host, required this.id, required this.kind,
      required this.title, required this.sentence, this.where, this.since,
      this.ask, this.order, this.stage, this.stages = 5, this.round,
      this.blocking = false});
  final String host;
  final String id;          // the item's id, or the ask's when it has no item
  final NowGroupKind kind;
  final String title;
  final String sentence;    // the bridge's words (D2), never composed here
  final String? where;      // "project · host"
  final DateTime? since;
  final Ask? ask;           // the ask this row answers, if any
  final FloorOrderSummary? order;
  final int? stage;         // 0-based current stage, null when not an item
  final int stages;
  final String? round;      // "Implement · round 1 of 3", the stage tooltip
  final bool blocking;      // blocks other work: sorts first in needsYou
}

@immutable
class NowGroup {
  const NowGroup(this.kind, this.entries);
  final NowGroupKind kind;
  final List<NowEntry> entries;
}

/// The groups in D9's order, empty groups left out.
List<NowGroup> nowGroups({required List<Ask> asks,
    required List<FloorOrderSummary> orders,
    required Map<(String, String), FactoryItemStatus> statuses,
    required DateTime now});

/// "3 need you · 1 stopped · 4 running · 1 ready to merge"; a zero is left out.
String nowSummary(List<NowGroup> groups);

// model/place.dart
// PlaceKind gains `now`. Place gains `Place.now({String? host, String? id,
// String? show})`. parsePlace reads /now, /now/<host>/<id>, /now?show=needs;
// formatPlace writes them.
```

## Task 1: The Now model

**Goal.** One pure function turns today's asks and orders into Now's groups.

**Files.** `app/lib/src/model/now_model.dart` (new),
`app/test/model/now_model_test.dart` (new).

**Steps.**
1. Implement `nowGroups` with these rules, in order:
   - **Stopped:** an order whose `FactoryItemStatus.cause` is non-empty.
     - Its sentence is the item's status line, as the Floor's `nowLine`
       gives it (reuse the private helper behind `FloorListRow.nowLine` by
       making it package-visible as `floorNowLine(order, status, now)`).
     - If an ask's subject is this item, the entry carries that ask, and the
       ask is **not** also listed in Needs you.
   - **Needs you:** every other ask in `InboxModel.asks`.
     - Its title is the ask's title and its sentence is the ask's body's
       first sentence.
     - `blocking` is `ask.kind.blocking`.
     - Sort blocking asks first, then by `since`, oldest first.
   - **Running:** an order whose `floorWaitGroupOf` is `working` or `checks`,
     sorted by latest activity, newest first.
   - **Ready to merge:** `ready`.
   - **Done today:** `merged` and merged today.
   - `queued` is not shown on Now. It belongs to Work.
2. Get `stage` and `round` from the order's current stage, and `where` from
   project · host.
3. Implement `nowSummary`. It uses "need you" for one ask or many, and "1
   stopped". Done today is not counted.

**Tests.**
- *groups come in D9 order*;
- *an empty group is left out*;
- *a stopped item takes its ask out of needs you*;
- *blocking asks sort first*;
- *queued work is not on Now*;
- *done today holds only today's merges*;
- *the summary leaves out zeros*;
- *the sentence is the bridge's line, unchanged*.

**Verify.** `cd app && flutter test test/model/now_model_test.dart`.

## Task 2: Now's places and the redirects

**Goal.** `/now`, `/now/<host>/<id>` and `/now?show=needs` parse and print.
`/`, `/overview` and `/inbox` lead to Now.

**Files.** `model/place.dart`, `test/model/place_test.dart`,
`ui/routing/redirects.dart`, `ui/routing/router.dart`,
`test/ui/routing/router_test.dart`.

**Steps.**
1. Add `PlaceKind.now` and `Place.now`. Update `parsePlace`, `formatPlace`
   and `sectionsOf`. Now has no sections.
2. In `legacyRedirect`:
   - `/overview` goes to `/now`;
   - `/inbox` goes to `/now?show=needs`;
   - `/inbox/<rest>` goes to `/now?show=needs`.

   `/floor` stays as it is until R4.
3. The start page (`/`) is `/now`.
4. In `router.dart`, add `GoRoute('/now')` with a child `':host/:id'`. Both
   build `NowPlace` (task 4).

**Tests.** In `place_test`: *parses /now*, *parses a selection*, *round-trips
show=needs*. In `router_test`: *overview redirects to now*, *inbox redirects
to now with needs shown*, *the start page is now*, *an old inbox link still
opens*.

**Verify.** `flutter test test/model/place_test.dart test/ui/routing/`.

## Task 3: The labelled sidebar (D5)

**Goal.** At or above `Layout.medium` the sidebar is 212 wide and labelled,
with the hosts at its foot. Between narrow and medium it is the rail.

**Files.** `ui/shell/sidebar.dart`, `tokens.dart`
(`Layout.sidebarLabelled` = 212), `test/ui/shell/sidebar_test.dart`.

**Reference.** `desktop-now-stopped.png`, the left column. Read its region in
`desktop-now.html`, the first `<aside>`.

**Measurements.**
- Width 212, `surface` fill, a 1px `border` on the right.
- From top to bottom:
  - the workspace name (`bodyStrong`) and a search field that opens ⌘K (R7
    wires it; until then it opens nothing and is hidden);
  - the places: Now (with a `warn` count of needs-you), Work, Pull requests,
    Conversations, Marshal;
  - then a `label` *Projects* and the projects;
  - at the foot, a `label` *Hosts*, then one row per host with a `Dot`
    (`ok` reachable, `err` unreachable) and its name. A stale host shows its
    age in `caption` `muted`.
- Each row is `Sizes.row` tall. The current place is `selected`.
- Settings, Automations and Library sit at the foot, above the hosts, in
  `small` `muted`.

**Tests.** *the current place is selected*; *Now shows its needs-you count*;
*hosts are listed at the foot with reachability*; *below medium it is the
rail*.

**Check.** Render `shell` at 1440. Compare it with the mockup's left column.
Do the places read as words, and not as icons only? Are the hosts at the
bottom?

**Verify.** `flutter test test/ui/shell/`, then render and compare.

## Task 4: The Now list

**Goal.** `NowPlace` shows the header sentence and the groups as `WorkRow`s,
and selecting a row puts it in the URL.

**Files.** `ui/now/now_place.dart` (new), `ui/now/now_list.dart` (new),
`test/ui/now/now_list_test.dart` (new), `test/support/screens.dart`.

**Reference.** `desktop-now-stopped.png`, the middle column.

**Measurements.**
- Header: padding `Space.s20` at the sides and `Space.s16` at the top.
  - The title *Now* in `heading`.
  - Below it, `nowSummary` in `small`. The needs-you and stopped counts are
    `bodyStrong` and links. Each link scrolls to its group with
    `Scrollable.ensureVisible`, taking `Motion.base`.
  - At the right: spend today (`mono` `muted`) and a primary `Btn` *New work
    item*, which opens today's composer.
- Groups: each has a `label` in its status colour (*Needs you* `warn`,
  *Stopped* `err`, *Running* `active`, *Ready to merge* `ok`, *Done today*
  `muted`), then its rows.
  - Groups are `Space.s20` apart.
  - **No border or box around a group.**
- *Done today* is collapsed by default to "Done today · N". It expands with a
  size transition at `Motion.base`.
- Rows: one `WorkRow` (wide) per entry.
  - A Needs-you row with an ask of two choices shows both as its actions.
    One with more choices shows *Answer*, which selects the row.
  - A Stopped row shows the item's retry actions as the work-item screen
    offers them (primary first).
  - Running and Done rows show none.
- Selecting a row goes to `/now/<host>/<id>`. The selected row is
  `selected`. Use a `PageStorageKey('now-list')`, so the scroll position
  survives.
- `?show=needs` scrolls to *Needs you* on open and collapses the other
  groups.

**States.** Register `now` with `loading`, `empty`, `stale`, `error` and
`unavailable` fixtures. Empty shows a `StateMessage` "Nothing needs you",
with running and ready work below it when there is any (design §5.4).

**Tests.** *draws the groups in order*; *selecting a row changes the URL*;
*Done today starts collapsed*; *show=needs collapses the others*; *a two-choice
ask answers inline*; *an empty Now says nothing needs you*.

**Check.** Render `now` at 1440 (`UI_SHOTS_WIDTHS=1440 scripts/ui-shots.sh now`)
and compare it with `desktop-now-stopped.png`'s middle column:
1. Is the header one title plus one sentence, and not cards?
2. Are the group labels coloured words, with no boxes?
3. Is each row one line of title and one of sentence, with the age at the
   right?
4. Do the stopped row's buttons sit under its sentence?
5. Is there more space between groups than between rows?

**Verify.** `flutter test test/ui/now/ test/states_test.dart
test/overflow_test.dart test/tooltips_test.dart`, then render and compare.

## Task 5: The detail pane

**Goal.** The selected entry's detail sits beside the list (D10), or in a
sheet between narrow and medium.

**Files.** `ui/now/now_detail.dart` (new), `ui/now/now_place.dart`,
`test/ui/now/now_detail_test.dart` (new), `test/support/screens.dart`.

**Reference.** All three desktop Now PNGs, the right column. Read
`desktop-now.html`'s right-hand `<aside>` for the order.

**Measurements.**
- `DetailPane`, 400 wide.
- Header:
  - a tone label in `label`: "Question from the implementer", "Approval",
    or "Stopped" in its status colour;
  - *Open full page ↗* (a link, `small` `accent`) at the right, which goes
    to the work-item page;
  - the title in `title`;
  - project · host · age in `small` `muted`.
- Body, in order, `Space.s16` apart:
  - the ask or cause. For an ask, the `AskCard` in `AskPlacement.detail`.
    For a stopped item, a `WhyBlock`.
  - An excerpt of at most 8 lines, with *Show all* below it when there are
    more.
  - Every choice, as `Btn`s with the primary first. Then *Or answer in your
    own words*, a link that reveals a `Field`, when the ask takes text.
  - `label` *Properties*, then a `PropertyList`: stage and round, priority,
    model, branch, PR, spend.
  - `label` *Latest*, then the three newest activity lines (`small`, with
    the age as `caption` mono), and *All activity →*.
- The item's data comes from `WorkItemView.of`, as `work_item_place.dart`
  builds it. Reuse that wiring; don't write a second loader.
- After an answer is sent, select the next entry in the same group, or the
  next group's first entry when that group is empty. Swap the content with
  an `AnimatedSwitcher` at `Motion.fast`.
- Below `Layout.medium`, the pane opens as a `Sheet` from the right edge
  over the list.

**Tests.** *a question shows every choice*; *an approval shows its command*;
*a stopped item shows its WhyBlock*; *answering selects the next entry*;
*below medium it opens as a sheet*; *Open full page goes to the item*.

**Check.** Render `now · question`, `now · approval` and `now · stopped`
(register these three cases) at 1440. Compare each with its mockup:
1. Is the question's full text readable without a click?
2. Are the choices buttons, primary first?
3. Is the approval's command in a code block?
4. Are the properties a two-column list, and not cards?
5. Does the pane have one border, on its left edge, and no cards inside it?

**Verify.** `flutter test test/ui/now/ test/states_test.dart
test/overflow_test.dart`, then render and compare.

## Task 6: Retire Overview and the Inbox as places

**Goal.** Nothing links to Overview or the Inbox, and their screens are gone.
Every route still lands.

**Files.** `ui/overview/overview.dart`, `ui/inbox/inbox.dart`,
`ui/places/place_content.dart`, `ui/shell/sidebar.dart`, `ui/shell/keys.dart`,
`test/support/screens.dart`, and the tests of those screens.

**Steps.**
1. `grep -rn 'PlaceKind.overview\|PlaceKind.inbox\|Overview(\|Inbox(' app/lib`.
   Point each place link at `Place.now()`, or at
   `Place.now(show: 'needs')`.
2. In `keys.dart`, ⌘1 opens Now.
3. Keep `answerable_ask.dart`, which the pane may reuse. Delete
   `overview.dart` and `inbox.dart` only when nothing imports them. Delete
   their registry cases and tests with them. Move any `OverviewModel` piece
   Now still needs (spend today, host health) into `now_model.dart` or the
   sidebar.
4. Keep `PlaceKind.overview` and `PlaceKind.inbox` in `place.dart`, so old
   links still parse and redirect.

**Tests.** *⌘1 opens now*, in `test/ui/shell/keys_test.dart`. The router
tests from task 2 still pass.

**Verify.** `flutter analyze && flutter test`.

## Task 7: Final verification

```bash
cd app && dart format --set-exit-if-changed lib test && flutter analyze && flutter test
UI_SHOTS_WIDTHS=1440 UI_SHOTS_CASES=all scripts/ui-shots.sh now shell
```

Hand the renders and the three desktop Now mockups to the lead for the
visual lane. Then build and serve the Studio
(`scripts/dev-daemon.sh --studio`), and on a real daemon check that:
- a real ask can be answered from the pane;
- the selection survives a reload.


---

# Appendix A — the visual loop (from `docs/studio-redesign/plans/README.md`)

Paths in this plan such as `mockups/desktop-now-stopped.png` and `../design.md`
are relative to `docs/studio-redesign/`. The spec and mockups are committed on
branch `studio-redesign-spec` (PR #661). If your checkout lacks them, follow step 0 below.

## The visual loop: building towards a picture

The design was settled with mockups, and an executor must not redesign it.
Any task that changes what a screen looks like carries a **Reference**
section. Its executor works through the loop below.

### 0. Make sure the mockups are in your checkout

The mockups are committed in `docs/studio-redesign/mockups/`. If your
checkout predates that, because its base is a `main` from before the spec PR
merged, extract them into the gitignored `.marshal/` folder rather than into
`docs/`. That way they never end up in your commit:

```bash
test -f docs/studio-redesign/mockups/README.md || {
  git fetch origin studio-redesign-spec
  mkdir -p .marshal/mockups
  git archive origin/studio-redesign-spec docs/studio-redesign/mockups \
    | tar -x -C .marshal/mockups --strip-components=3
}
```

Then read every `mockups/<file>` in a plan as `.marshal/mockups/<file>`. The
spec itself (`design.md`, `architecture.md`) can be read the same way, with
`git show origin/studio-redesign-spec:docs/studio-redesign/design.md`.

### 1. Look at the target

Open each PNG the task names with `image.view`, for example
`image.view {"path": "docs/studio-redesign/mockups/desktop-now-stopped.png"}`.

The task also names the matching `.html` file. Read it for exact strings and
for which elements are grouped together. Measurements come from the task's
**Measurements** list, never from the HTML. The mockups were drawn at
today's type sizes, and Ember v3 is one step larger (see
`../mockups/README.md`).

If the model has no vision, `image.view` tells you so, or the image is
dropped. Then build from the **Measurements** list and the HTML alone, and
say so in the task's report.

### 2. Build

Use only the kit and tokens. The design-rule tests reject anything else.

### 3. Render your result

```bash
UI_SHOTS_WIDTHS=1440,390 scripts/ui-shots.sh "<screen name>"
```

The script prints the absolute path of each PNG it writes, named
`<screen>--ready--<width>px.png`. Open the ones for the widths the task names
with `image.view`.

### 4. Compare and fix

Put your render beside the mockup and go through the task's **Check** list
one item at a time. Each item is a yes/no question about the picture, for
example "Is the selected row's fill `selected`, with no border?". Fix every
*no*, then render again. Two rounds is normal. If you reach a fourth round,
stop and report the items that still fail.

### 5. Report

The task's report lists:
- the paths of the final PNGs;
- the mockup each one was compared with;
- each Check item, answered;
- anything that differs from the mockup on purpose, with the spec decision
  that requires it. The usual reasons are the v3 type step and D2's real
  wording.

### 6. A person looks

After the phase's last task, the lead (or the user) opens the final renders
beside the mockups. The subagent reviewers in
`.marshal/skills/marshal-reviewing-work.md` cannot see images, so this step
is the visual lane. A plan is not finished until it is done.

## What the pictures do not decide

- **Values**: type sizes, spacing, colours and radii come from `design.md`
  §9 and `tokens.dart`.
- **Words**: what each row and pane says comes from the bridge (D2). The
  mockups' text is sample data.
- **States the mockups do not show** (loading, empty, error, stale,
  unavailable): `StateMessage`, placed where the mockup puts content.

# Appendix B — the mockups (from `docs/studio-redesign/mockups/README.md`)

| File | Shows | Spec |
|---|---|---|
| `desktop-now-stopped.png` / `desktop-now.html` | Now at 1440: labelled sidebar with hosts, grouped list, the detail pane with a **stopped** item selected | D5, D6, D8–D10 |
| `desktop-now-question.png` | The same, with a **question** selected: the full question, both choices, *answer in your own words* | D10 |
| `desktop-now-approval.png` | The same, with an **approval** selected: the command excerpt and *Approve once* / *Deny* / *Always allow* | D10 |
| `desktop-work-item.png` / `desktop-work-item.html` | The work-item page at 1440, with the Work list on its left, the Why block, plan, agents and the property column | D11–D13 |
| `phone-now-list.png` / `phone-now-list.html` | Now on a phone in List mode: large title, grouped rows, inline answers, a row mid-swipe, the tab bar | D15–D17 |
| `phone-work-item.png` / `phone-work-item.html` | The phone item page: Why, plan, properties, the pinned action bar | D18 |
| `phone-now-triage.png` / `phone-now-triage.html` | Now in Triage mode: one card with answers in thumb reach, *Up next*, the one-line strip | D19, D20 |
| `phone-triage-stopped.png` / `phone-triage-stopped.html` | A stopped item as a deck card, with its actions | D20 |

## How a task uses them

**The mockup decides the layout. The spec and the tokens decide the values.**

The mockup decides where things are: what is shown, in what order and
grouping, which text is loud and which is quiet, and where the actions sit.

The spec's numbers win wherever the two differ: type sizes (`design.md` §9.1),
spacing (`Space`), colours (`Ember`), radii, and the touch-target minimum. The
mockups were drawn at today's type sizes, one step smaller than Ember v3.

Never copy a number out of the HTML into Dart. Find the token it corresponds
to. When none does, the kit lacks something: extend the design system
(design-system §10), don't hard-code it.

Data in the mockups is made up. The real screen shows the bridge's words
(`design.md` D2).

Some states have no mockup: an empty Now, a loading pane, Triage's "All
clear". For those, follow the spec and the visual language of the nearest
mockup. Do not invent a new pattern.
