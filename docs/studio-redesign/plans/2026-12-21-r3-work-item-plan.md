# R3 — The work-item page

**Goal.** The work-item page leads with why the item needs a person, and
then the plan and the agents. It moves the facts into one meta line and a
property column, and gathers the rest of the actions under `⋯` (D11–D13).
Every decision the page offers today is still offered.

**Non-goals.**
- The phone item page and its pinned action bar (R5).
- The Work list beside the page (R4).
- Any new bridge route or model behaviour.

**Assumptions.** R0 and R1 are merged (`WhyBlock`, `PropertyList`,
`StageMarker`; `ui/places/work_item_place.dart`).

Anchors checked on `main` `f7444ecb0`, in `app/lib/src/ui/factory/work_item_screen.dart`
(916 lines):
- `WorkItemScreen` is at 131, `_WorkItemScreenState` at 371, and
  `_tabs = ['Plan', 'Agents', 'Checks', 'Changes', 'Pull requests']` at 385.
- In the main `PageBody`, in this order:
  - the header actions (soft start, discard, *Set needs*, audit, the stop
    `Menu`);
  - `StageStrip`;
  - `WorkerAskCard`s, `PlanChangeCard`, `ItemAsks`;
  - the `item.now` `Rows`;
  - `_rounds`, `_usageSection`, `_priority`;
  - *left for a person*;
  - *latest activity*;
  - `PrCard`;
  - `Tabs` and `_tabContent`.
- The discarded branch (about 418) and the `center` branch (about 395) are
  separate.

The registry holds about 60 `work item · …` cases. They are this plan's
regression net: each one must still show its decision.

**Spec:** `../design.md` §6 (D11–D13). **Visual rules:** `README.md` ›
*The visual loop*.

## Reference

| Mockup | What it decides |
|---|---|
| `mockups/desktop-work-item.png` | The whole page at 1440: breadcrumb, title row, meta line, tabs, Why block, Plan checklist, Agents table, property column |
| `mockups/desktop-work-item.html` | The exact strings and the order of the elements; the property column is the last `<aside>` |

The Work list on the mockup's left is R4's. In this plan the page fills the
content area.

## Contracts

```dart
// ui/factory/work_item_header.dart
class WorkItemHeader extends StatelessWidget {
  const WorkItemHeader({super.key, required this.project, required this.id,
      required this.title, required this.status, required this.chip,
      this.primary, this.secondary, this.more = const [],
      required this.meta});
  final String project;
  final String id;               // mono; copies on tap
  final String title;
  final Status status;
  final String chip;             // "Stopped", "Needs you", "Running", "Ready"
  final AskAction? primary;
  final AskAction? secondary;
  final List<MenuChoice> more;   // everything else, under ⋯
  final WorkItemMeta meta;
}

@immutable
class WorkItemMeta {
  const WorkItemMeta({required this.stage, required this.stageWords,
      this.host, this.model, this.pr, this.onOpenPr, this.spend});
  final StageMarker stage;
  final String stageWords;       // "Implement · round 1 of 3"
  final String? host;
  final String? model;           // mono
  final String? pr;              // "PR #108 draft"
  final VoidCallback? onOpenPr;
  final String? spend;           // mono, "$0.84"
}

// ui/factory/work_item_properties.dart
class WorkItemProperties extends StatelessWidget {
  const WorkItemProperties({super.key, required this.properties,
      this.neededBy = const [], this.needs = const [],
      required this.activity, this.onAllActivity});
  final List<Property> properties;
  final List<(String title, VoidCallback onOpen)> neededBy;
  final List<(String title, VoidCallback onOpen)> needs;
  final List<ActivityEntry> activity; // the five newest
  final VoidCallback? onAllActivity;
}
```

## Task 1: The header

**Goal.** A breadcrumb, a title row with at most two buttons and `⋯`, and
one meta line replace the `PageBody` title, subtitle, action row and
`StageStrip`.

**Files.** `ui/factory/work_item_header.dart` (new), `ui/factory/work_item_screen.dart`,
`test/ui/factory/work_item_header_test.dart` (new).

**Reference.** `desktop-work-item.png`, the top 160 px (at 1×).

**Measurements.**
- The breadcrumb is `small` `muted`, with `/` separators `Space.s8` apart.
  The id is `mono`, and tapping it copies it (`Clipboard`), with the
  tooltip "Copy id".
- Title row: the title in `heading`, then a `Pill` chip in the status colour
  `Space.s12` after it. At the right: `secondary` (`Btn`), `primary`
  (`Btn.primary`), and an `IconBtn` `⋯` (tooltip "More actions") that opens
  a `Menu` of `more`.
- Meta line, `Space.s8` below the title row, all on one line, ellipsised:
  `StageMarker`, then each present part, separated by ` · ` in `muted`:
  - `stageWords` (`small`);
  - host (`small`);
  - model (`mono`);
  - PR (`small` `accent` link);
  - spend (`mono`).
- **Which actions go where.** Primary and secondary are the first two of the
  item's decision actions, in the order the page offers them today. A
  stopped item's retries come first. Every other header action today goes
  into `more`, in today's order: soft start, *Set needs*, *Open audit*,
  stop, discard, add to backlog. Nothing is dropped.

**Tests.**
- *the id copies*;
- *at most two buttons sit in the title row*;
- *every other action is under more*;
- *the meta line leaves out absent parts*;
- *a stopped item's primary is its retry*.

**Check.** Render `work item · a recovery at a restack` at 1440, and compare
it with the mockup's top. Is there one title row with two buttons and `⋯`? Is
the meta line one line?

**Verify.** `flutter test test/ui/factory/`, then render and compare.

## Task 2: Tabs and their content

**Goal.** The tabs are Overview · Transcript · Changes *n* · Checks *n* ·
Plan, with Overview first.

**Files.** `ui/factory/work_item_screen.dart`, `test/ui/factory/work_item_screen_test.dart`.

**Steps.**
1. Replace `_tabs` with
   `['Overview', 'Transcript', 'Changes', 'Checks', 'Plan']`. Changes and
   Checks carry their counts through `TabItem`'s count.
2. `_tabContent` gives each tab its content:
   - Overview: tasks 3 and 4.
   - Transcript: the newest worker's transcript, using the widget the Floor
     uses for a parked worker (`ui/floor/parked_transcript_body.dart`), or
     a `StateMessage` "No transcript yet".
   - Changes: today's Changes tab, then today's Pull requests tab content
     under a `label` *Pull requests*.
   - Checks: today's Checks tab.
   - Plan: today's Plan tab.
3. Today's Agents tab content becomes the Agents table in Overview (task 3).
4. The tabs sit right under the header, so they are seen without scrolling.

**Tests.** *Overview is the first tab*; *changes and checks show counts*;
*pull requests show under changes*; *transcript shows a state message without
a worker*.

**Verify.** `flutter test test/ui/factory/`.

## Task 3: Overview's main column

**Goal.** The Why region leads when the item needs a person, then the Plan
checklist, then the Agents table. The one-fact cards are gone.

**Files.** `ui/factory/work_item_screen.dart`, `ui/factory/plan_tab.dart`
(a compact checklist form), `ui/factory/agents_tab.dart` (a table form),
`test/ui/factory/work_item_screen_test.dart`.

**Reference.** `desktop-work-item.png`, the main column below the tabs.

**Steps and measurements.**
1. **The Why region** comes first, when the item waits on a person, has
   stopped or has failed.
   - For a stopped or failed item with a cause, it is a `WhyBlock`:
     - `status` failed;
     - heading "Why it stopped";
     - sentence: the bridge's cause sentence;
     - excerpt: the evidence lines the item carries;
     - actions: none, because they are in the header.
   - Then, unchanged and in today's order: the `WorkerAskCard`s,
     `PlanChangeCard`, `ItemAsks`, and *left for a person*. These are the
     decisions. Restyle only by placement.
   - Running or done: no Why region.
2. **Plan:** a `label` "Plan" with "N of M done" in `muted`.
   - Then one row per step:
     - a glyph (✓ `ok`, ✕ `err` where it stopped, ○ `faint` pending);
     - the step in `body` (`muted` when pending);
     - its duration in `caption` mono, right-aligned.
   - Hairlines between rows. Rows are `Sizes.row` + `Space.s8` tall.
   - Add `PlanChecklist` to the kit for this, through design-system §10,
     with a gallery specimen and a test. It is not a one-off.
3. **Agents:** a `label` "Agents", then a table with the columns Role
   (a `Dot` and the role), Model (`mono`), Last (`small`) and Time
   (`caption` mono, right).
   - A row opens that agent's transcript (the Transcript tab, scrolled to
     it).
   - Use `Rows`, or a kit table if one exists. Otherwise add `KitTable`
     through §10.
4. **Removed:**
   - the `item.now` `Rows` (D13): its facts are in the meta line;
   - the `_priority` cards: priority moves to properties;
   - `_usageSection`: spend moves to the meta line, and the full usage to
     the property column as *Spend*.
   - `_rounds` remains only when a round has a recorded cause, and goes
     under the Plan.
   - The *latest activity* block moves to the property column.
   - The `PrCard` moves to the Changes tab (task 2), and the meta line links
     to the PR.
5. The `center` branch and the discarded branch keep their behaviour. The
   discarded page uses the new header, with chip "Discarded" and no
   actions.

**Tests.** *a stopped item leads with why*; *a running item leads with the
plan*; *every worker ask is still shown*; *a plan change waiting is shown
before the plan*; *the plan checklist marks the stopped step*; *an agent row
opens its transcript*; *no one-fact cards remain*. The last test looks for
`item.now`'s labels in the tree and finds none.

**Check.** Render `work item · a recovery at a restack`, `work item · a
plan change waiting`, `work item · two workers wait` and `work item` at 1440.
Compare the first with the mockup:
1. Is *Why it stopped* the first thing under the tabs, with a tinted border?
2. Is the Plan a checklist and not cards?
3. Is there no box holding one fact?

For the other three: is each decision still visible without opening a tab?

**Verify.** `flutter test test/ui/factory/ test/kit/`, then render and
compare.

## Task 4: The property column

**Goal.** A 250-wide column to the right of the main column holds the
properties, the dependencies and the latest activity.

**Files.** `ui/factory/work_item_properties.dart` (new),
`ui/factory/work_item_screen.dart`, `tokens.dart`
(`Layout.propertyColumn` = 250),
`test/ui/factory/work_item_properties_test.dart` (new).

**Reference.** `desktop-work-item.png`, the right column.

**Measurements.**
- At or above `Layout.medium`, the main column (flex) and the property
  column (250) sit side by side, `Space.s32` apart. Below that, the
  property column follows the main column.
- *Properties* (`label`), then a `PropertyList`:
  - Priority, with "· inherited from <link>" when it is inherited;
  - Rounds, as "N of M used";
  - Branch (mono);
  - Checks, toned `ok` or `err`;
  - Started, as "<age> ago by <who>".
  - Spend, when the bridge reports usage.
- *Needed by* and *Needs* (`label`), each a list of links (`small`,
  underlined). A heading is left out when its list is empty.
- *Activity* (`label`): the five newest `ActivityEntry`s, each with the age
  in `caption` mono and the words in `small`, then *All activity →*. That
  opens today's full activity.
- The priority control moves here: today's `_priority` picker opens from the
  Priority value.

**Tests.** *properties list priority, rounds, branch, checks and started*;
*inherited priority links its source*; *empty dependency lists are left
out*; *five activity lines at most*; *below medium the column follows the
main one*.

**Check.** Render `work item` at 1440 and 900. At 1440, is the property
column on the right, at about a sixth of the page, with labels aligned? At
900, does it follow the main column?

**Verify.** `flutter test test/ui/factory/ test/overflow_test.dart`, then
render and compare.

## Task 5: The whole registry still decides

**Goal.** Every `work item · …` case renders without overflow, and shows its
decision.

**Files.** Only what the checks below turn up.

**Steps.**
1. Run `flutter test test/overflow_test.dart test/states_test.dart
   test/tooltips_test.dart`.
2. Render every work-item case:
   `UI_SHOTS_WIDTHS=1440 scripts/ui-shots.sh "work item"`.
   Open each PNG. For each one, write one line in the task report: the case
   name, and the decision or state it shows (for example "delivery choice:
   Merge / Draft buttons visible"). If a case's decision is no longer on the
   Overview, move it into the Why region and render again.

**Verify.** The three tests pass, and the report lists every case.

## Task 6: Final verification

```bash
cd app && dart format --set-exit-if-changed lib test && flutter analyze && flutter test
```

Regenerate the gallery goldens if `PlanChecklist` or `KitTable` was added.
Hand the `work item` renders and `desktop-work-item.png` to the lead for the
visual lane.
