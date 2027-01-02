# Marshal Studio — design system

Status: **draft for approval**, 2026-11-17. Normative once approved.

This is the rulebook for everything under `app/lib/src/ui/`. It exists
because the Svelte Studio drifted: contributors without the original context
each made reasonable local choices, and the result was not one product.

**How to read it.** "Must" and "never" are rules. Most are enforced by a
test named in §11; the rest are checked in review. If a screen needs
something this document does not provide, the work stops and the system is
extended first (§10). Nobody invents a one-off.

The clickable reference is [`mock/`](mock/). Where the mock and this
document disagree, this document wins; F0 brings the code into line.

## 1. Principles

1. **One way to do each thing.** One button, one card, one list row, one
   way to show status. A second way needs a reason written here.
2. **Borders group, fill marks state.** Panels and chrome are separated by a
   one-pixel border. A background fill appears only for selection, hover,
   code, a changed diff line, or `surface` and `card` elevation fills **only**
   through the kit's `Surface` component (`SurfaceLevel.surface` for structural
   chrome; `SurfaceLevel.card` for selectable objects and DAG nodes).
   Never draw ad-hoc tinted headers or arbitrary fills in screens.
3. **Colour means status.** Amber needs you, green passed, red failed, coral
   is the action. Nothing is coloured to decorate or to tell categories
   apart. Roles and kinds are named in words and icons.
4. **Quiet until it matters.** The only loud things on a screen are what
   needs the user and the one primary action.
5. **The same thing looks the same everywhere.** An ask, a pull request, a
   thread row are one component each, reused on every screen that shows one.
6. **Nothing is unexplained.** Every control that is not labelled in words
   has a tooltip.

## 2. Colour

All colour comes from the Ember tokens in `app/lib/src/ui/tokens.dart`. No
other file contains a colour value.

| Token | Dark | Light | Use |
|---|---|---|---|
| `bg` | `#0C0D10` | `#F7F4EE` | Ground canvas (DAG floor, app root) |
| `surface` | `#12141A` | `#EFEBE3` | Structural chrome: navigation panel, top bar, worker rack, item panel |
| `card` | `#181B23` | `#FFFFFF` | Selectable objects: list rows, DAG nodes, rack slots |
| `border` | `#262B36` | `#DDD6CA` | Every 1px border and hairline |
| `fg` | `#ECE9E4` | `#1E1B18` | Primary text and neutral data marks |
| `muted` | `#9EA4B0` | `#5C544C` | Secondary text, labels, metadata |
| `faint` | `#757C8C` | `#756C63` | Decoration only: chevrons, placeholders, pending marks, idle dots |
| `accent` | `#F0865E` | `#AD3D17` | Primary action, selection border/ring, active navigation item, TUI handoff affordance |
| `onAccent` | `#1B0F0A` | `#FFFFFF` | Text and icons on `accent` |
| `active` | `#4CC3F7` | `#036399` | Running conduits, active worker pulse, live progress bar |
| `ok` | `#63C794` | `#1E6B45` | Verified, passed, ready to ship |
| `warn` | `#E8B64F` | `#805200` | Needs decision, egress gate, paused on human |
| `err` | `#EB6B7A` | `#AD2840` | Failed check, stalled repair, unreachable host |

Derived, defined once in `tokens.dart` and nowhere else:

| Token | Definition | Use |
|---|---|---|
| `selected` | `accent` at 18% dark, 11% light | The selected row |
| `hover` | `fg` at 5% | A hovered row or button |
| `codeBg` | `fg` at 5% dark, 3.5% light | Code and log blocks |
| `diffRemoved` | `err` at 12% | A removed line |
| `diffAdded` | `ok` at 12% | An added line |
| `attention` | `warn` at 55% | The border of something that needs you |
| `failing` | `err` at 55% | The border of something that failed |
| `activeBorder` | `active` at 45% | Border of a running DAG node or active conduit |
| `okBorder` | `ok` at 45% | Border of a verified DAG node or ready-to-ship banner |
| `canvasDot` | `fg` at 7% dark, 10% light | Subtle dot-grid background inside `DagCanvas` only |
| `scrim` | black at 45% dark, 30% light | What a sheet dims behind it |
| `none` | fully transparent | An absent underline. Not a colour, the lack of one (added in F0) |

### Terminal colours

Used **only inside the terminal widget** (`terminal_view.dart`), never
elsewhere in the UI. The eight ANSI colours map onto Ember where it has the
hue, and three tokens cover the hues it lacks. Bright variants reuse the same
eight.

| ANSI | Token | Dark | Light |
|---|---|---|---|
| black | `faint` | `#757C8C` | `#756C63` |
| red | `err` | `#EB6B7A` | `#AD2840` |
| green | `ok` | `#63C794` | `#1E6B45` |
| yellow | `warn` | `#E8B64F` | `#805200` |
| white | `fg` | `#ECE9E4` | `#1E1B18` |
| blue | `termBlue` | `#7AA6DA` | `#2A5A8A` |
| magenta | `termMagenta` | `#C49ADB` | `#764496` |
| cyan | `termCyan` | `#6FBFC4` | `#1C666B` |

Each of the three new tokens meets 4.5:1 on `bg`, `surface`, and `card` in its theme. They must not
be used for anything else: no status, no accent, no chart. A rule in
`design_rules_test.dart` fails on a reference outside `tokens.dart` and
`terminal_view.dart`.

Rules:

- `fg`, `muted`, `accent`, `active`, `ok`, `warn`, `err`, `termBlue`,
  `termMagenta`, and `termCyan` meet `>= 4.5:1` on `bg`, `surface`, and `card`
  in both themes. `faint` meets `>= 3:1` on all three surfaces and so **never
  carries information by itself**: anything a user must read is `muted` or `fg`.
- Running is `active` with the pulse and the word `Running`.
- There are no role colours, no category colours and no gradients.
- Light and dark follow the system unless the user chooses one. Every
  screen works in both; neither is the afterthought.
- Status is never colour alone. It always has an icon shape or a word too.

## 3. Type

Two families, bundled with the app: **Geist** for the interface and **Geist
Mono** for code, paths, identifiers, counts and durations. No other family,
and no font fetched at run time.

Bundled beside them, and never a role's first family, is **Noto Sans Symbols
2** as a fallback (`Ember.symbols`). Geist has no glyph for ⌘ ⌥ ⏎ ✓ ✗ ▸ ▾ ⋯,
and the transcript and the key map need them; every role falls back to it
rather than drawing tofu. It is from notofonts/symbols
`NotoSansSymbols2-v2.008`, under the OFL, shipped with its licence like the
other two. A role's `fontFamilyFallback` names it; nothing sets it as a
`fontFamily`.

The mono roles fall back next to **Noto Sans Mono** (`Ember.boxDrawing`), cut
down from `NotoSansMono` 2.014 to the box-drawing range U+2500–U+259F and
instantiated at weight 400, every glyph advancing 600/1000 — Geist Mono's cell
width. A table, tree or block in a terminal or code block reads as it did. It
is under the OFL, shipped with its licence beside it, and only the mono roles
name it; no sans role and no role's `fontFamily` does.

Text is set with a named role from `tokens.dart`. No widget sets a size, a
weight or a family directly.

| Role | Size / weight | Use |
|---|---|---|
| `largeTitle` | 28 / 600 | A phone place's title |
| `barTitle` | 17 / 600 | A phone place's title once it has collapsed into the bar |
| `heading` | 20 / 600 | The title of a page |
| `cardTitle` | 20 / 600 | The title of a triage deck card |
| `title` | 16 / 600 | An item's title in the detail pane |
| `strong` | 14 / 600 | The title of a card or an ask |
| `reading` | 15 / 400, line height 1.5 | Conversation prose, an ask or a cause |
| `body` | 14 / 400 | Default |
| `bodyStrong` | 14 / 500 | A row's title, an emphasised value |
| `small` | 13 / 400 | Secondary lines: state sentences, properties |
| `caption` | 12 / 500 | Chips, timestamps, ages |
| `label` | 12 / 600, sentence case | Section labels only |
| `mono` | 12 / 400, line height 1.45 | Code, commands, paths, diffs |
| `monoSmall` | 11 / 400 | Counts, durations, short hashes |

Below `Layout.narrow`, `Ember` serves the same roles one step up: `body` and
`bodyStrong` are 15 and every other role keeps its size. The step is chosen by
window width in one place (`Ember.of`), so screens keep naming roles and never
sizes.

Rules:

- Sizes are whole numbers from this table. There are no half sizes.
- Nothing below 12 px appears on a phone.
- Labels are sentence case; nothing is uppercase.
- Numbers that change or line up (counts, durations, sizes, money) are mono.
- Truncate with an ellipsis; never shrink text to fit and never let it
  overflow its container.
- `mono` text is drawn, never typed, with one exception: `Field.mono` (§5),
  the input that holds a document — a workspace's source — rather than prose.

## 4. Space, shape and size

| Scale | Values |
|---|---|
| Spacing | 2, 4, 6, 8, 12, 16, 20, 24, 32 |
| Radius | 12 panel, 8 control, 2 bar, 18 sheet for triage deck cards, full for chips and dots |
| Border | 1 |
| Icon | 11 inline, 13 in a button or row, 15 in navigation, 22 in the bottom tab bar |
| Control height | 28 button and icon button, 30 navigation row and input |
| Touch target | At least 44 on the narrow layout |
| Pill button | 36 tall, under a phone row's sentence |
| Track height | 12 for a `TimeTrack` row; a span in it is at least 4 wide |
| Stage marker | A `StageMarker` segment is 14 × 4, with a gap of 4 |
| Property label | 120 wide, the label column of a `PropertyList`; 84 on a phone's work-item page |
| Row set tag | 96 wide at most, a `WorkRow`'s set tag before it is cut |
| Swipe action | 76 wide, the full height of a `SwipeRow` row |
| Triage deck answers | Primary 52 tall, every other choice 50, the quiet footer row 44 |

| Layout | Value |
|---|---|
| Navigation panel, expanded | 252 wide |
| Navigation panel, slim | 52 wide |
| Top bar | 48 tall, full width right of the `Rail` and the sidebar, above the page content |
| DAG node | 200 × 96 |
| DAG column, least width | 176 wide (200 less one spacing step); narrower, the canvas pans inside its own frame (§10) |
| Worker rack | 96 tall |
| Worker rack slot | 240 wide maximum |
| Inspector | 400 wide docked |
| Floor inspector | 360 wide docked |
| Peek bubble | 360 wide, or the window less one spacing step each side |
| Reading column | 760 maximum |
| Chat bubble | 600 maximum |
| Page | 1180 maximum; 860 for a single list |
| Page padding | 24 sides, 20 top |
| Command palette | 560 wide maximum, at most 60% of the window height |
| Narrow | below 760: the phone layout, with the tab bar in place of the navigation panel |
| Medium | below 1080: inspector becomes a sheet |

Rules:

- Every padding, gap and margin is a value from the spacing scale.
- Every screen is built for all three widths and never scrolls sideways, and no
  screen carries a horizontal scrollable. A `DagCanvas` whose columns do not
  fit at their least width pans inside its own frame itself — by a drag, a
  horizontal wheel or an edge chevron — and is clipped there (§10). A table in
  `Narration` whose words do not fit pans inside its own frame in the same way.
  Neither is a scrollable, and nothing else pans.
- Content does not stretch to fill a wide window; it stops at its maximum.
- **Groups are separated by space and a section label**, not by a bordered
  box. A list group is not wrapped in a border.
- **A border marks a whole object**: the detail pane's edge, a deck card, the
  `WhyBlock` (which takes the tone's border: `attention` or `failing`), a code
  block. Never a card inside a bordered section.
- **Fills:** the detail pane and the deck card are `card`; lists sit on `bg`.
  The selected row is `selected`, and a hovered row is `hover`.
- **One-fact cards are not allowed.** A fact is a `PropertyList` row or part
  of the meta line.

## 5. The kit

Screens are assembled from the kit in `app/lib/src/ui/kit/`. A screen file
imports the kit and Flutter's widgets layer and **nothing from Material or
Cupertino**. If the kit lacks a piece, see §10.

| Component | It is | Rules |
|---|---|---|
| `Box` | A bordered group | The only container with a border. Border colour is `border`, `attention` or `failing`. No fill, no shadow |
| `Hairline` | A one-pixel divider | Between rows in a `Box`, between regions of the shell |
| `Btn` | A text button | Primary or plain. **At most one primary in any group of actions**; it is first. Destructive actions are plain and confirm. `opens` draws a chevron after the label, for a button that shows a value and opens a `Menu` of the others. `expand` together with `opens` is a field that shows a value: the label at the left, the chevron at the right end, as wide as the space it is given, `Sizes.control` high on a wide window and `Sizes.touch` below `Layout.narrow`. A button with no `onTap` is disabled, and says why in `reason` (a tooltip and its semantics hint) unless `reasonShown` says the words are already beside it; a button that names what is under way ("Sending…") needs no reason |
| `LinkActions`, `LinkOpener` | An outside address and what a person does with it (`kit/link_actions.dart`) | The address in `mono` on its own line, then *Open link* and *Copy link* (`LinkActions`). Only a full `http` or `https` address with a host is opened (open-link D5). A build with no opener, or a `LinkOpener` with a null `open`, draws only *Copy link* (open-link D7). `LinkOpener` sits above the navigator so sheets have it too |
| `IconBtn` | An icon-only button | Tooltip is required by its constructor |
| `SplitBtn` | A button and its menu in one outline | The main part does what its label says, or what was asked last; the chevron opens a `Menu` of the other choices, with the current one marked. The two parts are one control high inside one border, split by a line; on a phone each still takes the 44 target. An empty `label` draws the icon alone, named by `semanticLabel`. It is a wide window's *New* control (see "The top bar above every page" in §10) |
| `NewButton`, `NewScope`, `NewDirect` | A phone's *New* | One button with a plus, tooltip "New", that opens a `wide` `Menu` at its right edge: the page's own default first. It is a `TitleButton` (never primary) in a large title's row and an `IconBtn` in a compact `TopBar`, at the far end of the title's row. A `LargeTitleScaffold` under a `NewScope` ends its row with it. Where one thing is by far the likeliest, a `NewScope` carries a `NewDirect` in its place: `words` draws its label beside a plus (`Btn`), and a `TopBar` draws the plus alone when the title would have less than `Space.s32 * 4` left |
| `TalkRow` | A thread with Marshal in the Marshal page's list | A status dot, the title, the age in `monoSm` and one line saying where it stands. The selected row is filled. Its menu (rename, close, delete) offers only what the daemon allows. A thread not started reads "New thread" and "Not started", with no age; the same row stands for an agent not started in the Agents list. `onIntent` is told once when the pointer has rested on it for `Motion.fast` or when it is pressed, whichever is first, and again only after the pointer leaves; it changes nothing on screen. A row that needs the person takes `open` and `onToggle`: an arrow after the age, a control of its own, 44 high on a phone, tooltip "Answer here" or "Close" and told to assistive technology, which opens it without opening the thread; pressing the row still opens the thread, and pressing inside `detail` does neither. `asks` draws the line in `attention`, up to two lines, for a question that waits. Open, `detail` is drawn under the line at the title's left edge. A row without `open` draws exactly as before |
| `WatchBox` | The Factory watch box above the Marshal page's list (`kit/watch_box.dart`) | A mark, the title, up to two lines and an arrow. The border is `attention` while there is a question and `border` otherwise, and the question shows under the line while closed. The title and the arrow are two controls, each 44 high on a phone: the title's tap opens the conversation, and the arrow opens and closes `child`, its tooltip "Show updates" or "Hide updates" and told to assistive technology. It opens with the motion of `row_motion.dart` and at once under Reduce Motion |
| `Pill` | A small outlined chip | A fact or a setting, never an action that leaves the screen |
| `ChoiceRow` | A setting that inherits, is on or is off | Its name, what it does, the value in force and where that value comes from, then Inherit / On / Off as plain buttons. The current choice is the one the value names; choosing it again changes nothing. Never a two-state toggle for a value that can inherit |
| `Dot` | A status dot | The five statuses only; tooltip names the status |
| `RunningBar` | A 2px (`Space.s2`) sweeping activity bar (`kit/running_bar.dart`) | Drawn in `active` exclusively on `Status.running` cards/nodes/rows; stops on reduced motion |
| `RowMotion` | A list row joining, leaving or moving between groups (`kit/row_motion.dart`) | Leaving, it fades and closes up; arriving, it opens and fades in the same way; at `Motion.emphasized` for a merge and `Motion.base` otherwise. At rest it draws its child unchanged and holds no controller. Under Reduce Motion nothing moves |
| `RowChanges`, `MotionColumn` | What moves in a list (`kit/row_motion.dart`) | The list's rows and groups go through it, each with a stable key, and it wraps them in `RowMotion`; `MotionColumn` is the same for a column with no state to keep it in. See "Motion in lists and panes" in §10 |
| `Disclose` | What a group or a disclosure holds (`kit/motion.dart`) | Opens and closes by size and opacity at `Motion.base`. Closed and at rest it builds nothing |
| `FadeOnChange`, `Appear` | A change, or a popover, fading in (`kit/motion.dart`) | `FadeOnChange` fades its child in when what it stands for changes, never on first draw or to or from nothing. `Appear` fades a popover in as it opens. Neither delays a press |
| `Announcer` | Words for assistive technology alone (`kit/announcer.dart`) | One above every screen, fed by the model; each message is said once, politely |
| `Label` | A section label, sentence case | Optional count and one trailing link |
| `Tabs` | Underlined text tabs | Views of one object. Never used for navigation between objects. `spread` spaces them across the width, `Space.s8` apart at least, so a phone's five stay on one row. `oneLine` is for tabs at the head of a column: they sit `Space.s12` apart and, where that is still too wide, are drawn smaller and whole rather than wrapped or cut. A tab may have a tooltip, and with one focused the left and right arrows go to the one beside it. A label wider than the whole line wraps within it |
| `Segments` | Progress as steps | Done is `ok`, current is the status colour, pending is `border` |
| `StageMarker` | A work item's stages as short segments | Five 14 × 4 segments, `Space.s4` apart, radius `Radii.bar`. No labels: a tooltip names the stage and round ("Implement · round 1 of 3"). A segment before `current` is `ok`, the one at `current` takes `status`'s colour, the rest are `border` |
| `StageStrip` | A work item's five stages, the one it is at marked | The stages as a `Segments` bar and as words (Plan, Implement, Checks, Review, Ready: Checks is the wait on CI, between the push and the reviewer); a stage the item left is `muted` and one ahead is `faint`. Never a sixth stage: an item that is ending says so in one word beside it |
| `Lanes` | A run's tasks by role | One row per task, one column per lane — Implement, Verify, Review, Commit. Every cell is a status dot and its word, never colour alone; a cell with an action opens that role's conversation and one without is a fact |
| `TaskGraph` | A plan's tasks as a dependency graph | Tasks laid out in dependency layers, left to right, with straight `border` edges and no free dragging. A plan that declares no dependency is drawn as one chain, in order, because that is the work it describes |
| `ActivityRow` | One entry of a thread's activity | Who acted, in words, and what they did, with the event's own kind small beneath it and its age at the right. A timeline, not a transcript. Its age may carry the exact time in a `Tip` (§8) |
| `AccountRow` | One sign-in in a list of accounts (`kit/account_row.dart`) | An initial, whose it is, a line about it, a week's usage as a `Meter` when it is known, where it stands in words, one button and a menu. Below `AccountRow.narrowAt` the usage and status move under the name and the button takes the menu's place. See "Accounts" in §10 |
| `ActionRow` | The last row of a list in a `Box`: one thing to do with it | A verb phrase in `accent`, the whole row pressed. Never the primary button of a page |
| `Meter` | A labelled bar | Capacity and quota. Bar is `muted` unless it reports a fault. `onTap` opens what it summarises |
| `Spark` | A small line | One series, `fg`, no axes |
| `TimeTrack` | One item's time by kind on a shared axis | A fill per kind, a now line, and a label on every span. `person` and `lost` are hatched as well as coloured, `queued` is a dashed line and `merged` a diamond, so the kinds differ by more than hue. The range is the caller's: no scrolling, pinching or zooming inside it. Never a progress bar (`Segments`, `Meter`) or a chart of counts (`Chart`) — see §10 |
| `CheckStrip` | One block per CI check | Order is the forge's order; tooltip names each check |
| `DiffView` | A unified diff | One row per line, in `mono`; a removed line is filled `diffRemoved` and an added one `diffAdded`; the gutter shows the line's number and, on a removed or added line, takes a comment. Unified only: there is no split view |
| `GateList` | The gate's checks | One row per check: the state's icon in the state's colour, the check's name, its detail in mono at the right. The order is the gate's own |
| `Tip` | The one tooltip | `Tip` names a control or states its consequence in one short bubble. It appears after 500 ms over its target and lets pointer events pass through; a `Peek` opens the same way with several facts about a row and never on a control |
| `CutText` | Text that may be shortened with "…" | The only way the app cuts text (`overflow: TextOverflow.ellipsis` appears nowhere else). While it is cut it carries a `Tip` with all of it; while it fits it carries none, so a tooltip around it still shows. A `tipMessage` says more than the text does (the exact time behind an age, the route behind a title) and is shown whether or not it is cut. `tip: false` only where the whole text is one press away in the same place or a `Peek` already says it |
| `Peek` | A bubble with more than a line to say about the row beneath the pointer | Opens beside a narrow row or below a wide one after the same 500 ms as a `Tip`, stays inside the window and takes no pointer events. A `Tip` inside its target shows alone. It is for several facts about a row, never for a control's name or consequence, which is a `Tip` |
| `PropertyList` | A two-column list of facts | The label in `small` `muted` at `labelWidth` (120), the value in `small` `fg` or `mono`. Rows are `Space.s8` apart. A value with `onTap` is `accent` and underlined and starts at the value column; on the narrow layout its label is centred on the 44 target. A `tone` colours the value and a `note` says why under it in `muted`. `spread` drops the label column and sets each value at the right edge, for a narrow column of short values |
| `PlanChecklist` | A work item's plan, step by step | A `label` "Plan" with "N of M done", then one row per step between `Hairline`s: a circled glyph in the state's colour, the title (two lines at most, `muted` when not started) and, at the right, its time in mono. Five states a plan reports - done (`ok`), being done (`active`), left for later and not confirmed (both `warn`, and both say so in words), not started (`faint`) - and `stopped` (`err`) for a page drawn without the daemon's overview. With `fold`, a plan whose steps are all done is one row, "All N steps done" with its `total`, that opens and closes them |
| `PhaseBar` | One round's time, split by phase | `Space.s6` tall, clipped at `Radii.bar`; a segment per phase, as wide as its share and at least `Sizes.span`, `Space.s2` apart. Finished phases are `phaseBuild`, `phaseChecks` and `phaseReview`; the running one is `active`; `open` keeps two fifths in `border` for what is to come. Its `tooltip` says the phases in words, and the screen writes the same words under it |
| `WorkerLine` | One worker of a work item in a list | A status `Dot`, the name in `strong`, one `small` `muted` line on what it did or waits for, its time in mono and, when it opens the worker's transcript, a chevron. At least `Sizes.touch` tall, no border; the list puts a `Hairline` between lines |
| `WorkRow` | One row drawing a work item, an ask or a stopped item | D6. A row about a work item is always titled with the item's name, and what is asked is its sentence; an ask about no item keeps its own title. A paused item and one ready to merge are never counted or listed as needing the person. The status dot leads in a `Space.s16` lead; the title is `bodyStrong` on one line, ellipsised; the state sentence is `small` — `err` for `Status.failed`, `fg` for `Status.needsYou`, `muted` otherwise — one line wide and up to two on a phone. At the right, one column: the `StageMarker` (if any), the where column (`small` `muted`) and the age (`monoSmall` `muted`) on the title's line, and the `tail` under them on the sentence's. At most two actions, as `Btn`s `Space.s8` apart; the first is primary when `AskAction.primary` is set. On desktop they sit inline at the row's right, before that column, so the tails of all rows stand in one place; in the narrow form they sit under the sentence, in thumb reach (D16). Padding `Space.s8` vertical and `Space.s12` horizontal, no border, `selected` or `hover` fill, radius `Radii.control`. Narrow: no stage marker, no where column, sentence may wrap to two lines, padding `Space.s12` vertical, touch target at least 44. `statusTip` replaces the dot's word for a row whose mark stands for something the five words do not name — something watched, something already done. `number` draws the row's place in the queue in the dot's place, in `monoSmall` `faint` with `statusTip` as its tooltip, and its semantics say "number 1 in the queue" instead of a dot. `grip` is the drag handle of a queued row, drawn before the age in the `list` form only, while the row is hovered or focused, and it takes no width while hidden. `flush` is the phone's list row: a `card` fill from edge to edge with a `Hairline` under it, padding `Space.s16` at the sides, the actions as pill `Btn`s (`Sizes.pill` tall, fully round) across the row's whole width and `where` on a `caption` line of its own. The `list` form is Work's column row: the dot, the title, the age and one `muted` sentence, no actions, and `menu` through a `HoverMenu`. `menu` is what may be done to the row's item whatever it waits on (*Hold…*): a `⋯` `IconBtn` at the row's end that opens a `Menu`. An empty list keeps the column, so rows line up. A flush row draws none; holding the row offers the same. Nothing in a row is a pill: a row is the title with its age, then the sentence with a small `tail` at its right. In the `list` and narrow forms the tail ends the sentence's line. `tail` is a `RowTail`: a set tag first — `RowSet(title, tooltip:, onTap:)`, an outlined `caption` `muted`, at most `Sizes.rowSet` wide and cut with `CutText`, with its own `Press` and focus so pressing it never opens the row — then a priority as a word in `caption` — *Urgent* in `err`, *High* in `fg`, *Low* in `muted`, and nothing for normal — with a tooltip saying why, then a `Space.s6` dot in `accent` for an item that moved, last so that the dots of all rows line up, with a tooltip saying when and what changed. The tail is never cut and never shrinks. `warning` is a `RowWarning`, one only, said in the sentence: after it ("same finding in 3 reviews", "last repair round"), or for a turn running long before the rest of it, with the usual time in `Status.needsYou`'s ink ("Reviewing for 21m, usually 9m"). Where that does not fit the width it has, the row says "21m, usually 9m", and failing that "usually 9m" alone, with the whole phrase in the tooltip and the label. The sentence gives way first, and says itself in a tooltip when it is cut, except on a `flush` row, where holding is for the row's actions. A phone's sentence of two lines keeps the tail on the first; a `flush` row with no sentence has it beside the title. The row's `Semantics` says the title, status and sentence, then the priority, what moved and the warning |
| `LargeTitleScaffold`, `TitleButton`, `BackLink` | A phone place, its title-row buttons and a pushed page's way back | D15. A scroll view under a title row: the title in `largeTitle`, `TitleButton`s at the right (circles of `Sizes.touch`, `card` with a border; the primary filled `accent`), padding `Space.s16`. Once the title has scrolled away a `surface` bar fades in at `Motion.fast` with the title in `barTitle` at the left, cut before it would meet the buttons, the same buttons and a `Hairline`. Under a `NewScope` the buttons end with its `NewButton` |
| `Rows` | A list of name, description, value, and optionally a day's `Spark` or a row-local `trailing` control | Every settings-style list. A `control` sits at the right end, in the value's place, for a switch that sets what the row names |
| `RankGrip`, `RankTarget` | The two pieces a ranked row is dragged and dropped with | `RankGrip<T>(data, title, tooltip)` is the handle: a `Draggable<T>` whose feedback is the item's title in a `Surface` and whose child is the row's grip glyph with its tooltip. `RankTarget<T>(accepts, onDrop, child)` is a row that takes another's place: it accepts a drag only when `accepts` says so, reports the dropped data to `onDrop`, and is drawn with `selected` while an accepted row is over it |
| `RankedList` | A ranked list of work, with a drag handle and Move up/Move down on each row | The only list whose order a person sets. A row is its rank, its title and why it sits there in words; the list never re-sorts itself, and a move is reported to its caller as `from`/`to`. Dragging is never the only way: every row's arrows move it one place, so ranking works without a pointer. Its handle is a `RankGrip<int>` and each row is a `RankTarget<int>`, so another list can rank its own rows with the same two pieces. A row may name a `group` — a quiet `Label` separates it from a different neighbour's group, while one index space still spans every row — and may carry a `trailing` control, which sits beside the arrows on a wide row and under the title below `Layout.narrow`. Not for a list whose order someone else owns — that is `Rows` |
| `NavRow` | A row of the sidebar | An icon, a label, an optional count; a project's row has a disclosure chevron instead of an icon. Only threads carry a status, in a `ThreadRow` |
| `PageBody` | Title, subtitle, actions, content | Every page that is not a thread. `large` draws it as a phone tab's own page, under a `LargeTitleScaffold` |
| `AskCard` | Something waiting on the user | The only way an ask is shown. Primary is the action the caller marks, at most one and first; a question's options are equals, so none of them is. Its optional `detail` sits between the context and the actions: what the answer is read against, when a paragraph cannot carry it (a stopped item's open findings). Its optional `cause` is drawn as a `Pill` beside the wait: what kind of cause a stop is (`environment`, `model`, `conflict`, factory decision cards R3). `AskPlacement.detail` draws with no outer border (the pane is the border), its title in `title` and body in `reading`; `showHeader: false` leaves out the kind, source and wait line and the title, for a pane that names the ask in its own header (Now's). `AskPlacement.deck` puts the actions full width and stacked, the primary first and `Sizes.touch` tall; two secondaries may share a row. `quiet` draws it without the needs-you tone, `muted` kind and a plain border: an ask on a held item, which is not waiting on the person |
| `WhyBlock` | A stopped or failed item explaining itself | D12. A `card` fill with a one-pixel border: `failing` for `Status.failed`, `attention` for `Status.needsYou`, `border` otherwise; radius `Radii.panel`, padding `Space.s20`. The heading is `bodyStrong` in `err` or `warn`; the sentence is `reading`, with `**bold**` spans for emphasis; the excerpt is `mono` in a `codeBg` block; the actions are `Btn`s. Below `Layout.narrow` an excerpt longer than six lines is cut, with *Show all*. When the item also waits on a person the block is the one box for the reason and the decision: an optional `detail` (findings, the merges that come first, the answer field, a form) sits between the evidence and the actions, `waiting` (`monoSmall`, `muted`) ends the heading line, and a `footer` (a refusal, a confirmation, a pending note) follows the actions. None of the three is drawn when absent |
| `DetailPane` | The pane the shell shows beside a list on desktop | D8, D10. A `card` fill with a one-pixel `border` on its leading edge only. The header is padded `Space.s20`, with a close `IconBtn` (tooltip "Close") at its top right when `onClose` is set, then a `Hairline`. The body scrolls in a `SingleChildScrollView` padded `Space.s20`, keyed by a `PageStorageKey` of the header's key |
| `SwipeRow` | A row revealed by a left swipe | D17. At most two trailing actions, each 76 wide and the full row height, filled with its status colour and labelled `onAccent` `caption`; the primary is on the outside. A left swipe snaps open at 40% of the revealed width and closed below it, and one past 60% of the row's width runs the primary action unless it needs a tap (`AskAction.needsTap`: it cannot be undone and opens no confirmation or form first). A primary action is filled `accent`, and one with no status `muted`. A right swipe past 60% of the row's width runs `leading`. Each action is also in the row's `Semantics` `customSemanticsActions` |
| `ActionBar` | The phone's pinned actions | D18. `surface` fill, a `Hairline` on top, padding `Space.s16` plus the bottom safe-area inset. One or two `Btn`s `Sizes.touch` tall; with two, the primary is second and fills what the other, sized to its label (at most three fifths of the width), leaves. When a button is disabled and says why, the reason is drawn above the buttons in `small` `muted` |
| `TabBarBottom` | The phone's bottom navigation | D15. `surface` fill and a `Hairline` on top; one equal slot per tab: an icon (`Sizes.iconTab`, 22) over a `caption` label. The current slot is `accent`, the rest `muted`. A badge is a small `warn` pill with the count at the icon's top right. Height is `Sizes.touch` plus `Space.s8`, plus the bottom inset. Each slot's `Semantics` is `selected:` and `button:` |
| `TriageCard` | One ask in the triage deck | D20. A `card` fill with a one-pixel border — `attention` for a needs-you ask, `failing` for a failed one — radius `Radii.sheet` (18), padding `Space.s20`. The eyebrow is `caption` in its status colour, with the age in `monoSmall` `muted` at the right; the context is `small` `muted`; the title is `cardTitle`; the body is `reading`; then an optional `detail`. The actions are full width and stacked: the primary `Sizes.primaryTouch` (52) tall, every other choice `Sizes.choiceTouch` (50). With a `footer` the other choices take a row each and the footer's at most two quiet actions share one row at `Sizes.touch` (44) under them; with no footer, two secondaries may share a row. A `minHeight` keeps the actions at the bottom with the room to spare above them |
| `TriageDeck` | One ask at a time with its progress | D19, D20. A header row with "Needs you · $position of $total" in `label` `warn` and one dot per card up to five on the right, the current one a 16 × 4 bar. Then the card, then an optional `next` as a 12-high lip peeking below in `card` with a border. Advancing slides and fades at `Motion.emphasized`, collapsed under Reduce Motion. A horizontal fling slower than `TriageDeck.flingVelocity` (300 logical pixels a second) does nothing; a faster one left calls `onNext` and right `onPrevious` |
| `CommandPalette` | The searchable list of places, items and actions | R7. A `card`-filled `Surface` (`Layout.palette` = 560 wide) at most 60% of the window tall, with the scrim behind it. A `Field.search` takes the keyboard; results are grouped under their `label`, each row showing the title (`body`), subtitle (`small` `muted`) and shortcut (`mono`). Every word of the query is a case-insensitive substring of the title and subtitle; ↑/↓ move the selection, Enter runs the entry and closes, Escape closes, and no match says "Nothing matches". Below `Layout.narrow` it fills the screen and names no shortcuts; More's Search opens it, and its "Search agents for …" entry opens the search sheet |
| `PrCard` | A pull request with its CI | The only way a pull request is shown in a list |
| `ThreadRow` | A thread in a list | Dot, title, kind icon. `onIntent` is told once when the pointer has rested on it for `Motion.fast` or when it is pressed, whichever is first, and again only after the pointer leaves; it changes nothing on screen |
| `TurnPrompt` | What the person typed | In a chat (Bubbles), their bubble on the right: `selected` fill, `Radii.sheet` corners with a `Radii.bar` one at its bottom right, at most `Layout.bubble` wide; `note` puts a few words over it ("You steered"). With a `speaker` (Flat) a left-aligned row under a hairline, with the speaker and time; the agent's `TranscriptSpeaker` heads its part of the turn once. Both use the reading role |
| `AgentBubble` | What the agent said, in a chat | The bubble on the left: `card` fill, one-pixel `border`, the person's corners mirrored, at most `Layout.bubble` wide. It holds the agent's messages and the step it is working on. Never in Flat, and never for anything but the agent |
| `StepHeader` | A step as one row: its title and what came of it | No number. The title is the agent's headline, else the wire's label. The result is mono at the right, `err` when something failed. Transcript steps keep their type size and indentation as they finish. The running dot marks the current step; its disclosure folds the step's calls |
| `WorkLine` | One line for what is folded beneath it | `quiet` is the chat's: no rules and no Show or Hide, only the chevron and the words. A finished turn's work ("Worked for 13 min · 4 steps"), earlier steps, repeated warnings, a written report. Failures inside are counted on it, in words and `err`. It says Show or Hide. With `lead`, pressing the line goes to what it names ("Updated the spec and plan 2 · 40 s" opens the documents) and Show or Hide is its own control at the end |
| `TurnEnd` | The words a turn ends with | A quiet line under a finished turn: "Stopped by you", "Interrupted", "Failed: …", "Ended without an answer", or "Stopped by a restart", in `muted` (or `err` for a failure). On the last turn, when a restart stopped it and its prompt is the person's own words, a `Btn` labelled *Run again* sits `Space.s8` under the words. Pressing it sends that prompt again through the composer, leaving any draft in the field as it is; it is off reading "Sending…" until the transcript moves to a newer turn or an outgoing message fails. Its tooltip says "Sends the same request again. Anything already done stays done." A turn the bridge started (an update, or an interrupted turn) offers no button |
| `ProgressLines` | The daemon's lines about work items, between the turns of a thread | Oldest first, `small` in `muted`, each with its time, and the item's title where there is more than one. No icon, rule or fill: quieter than anything said. Past four, the older ones are folded behind "Show 3 earlier updates" (one line is never folded by itself). Nothing animates |
| `PendingMessage` | A message sent from here that the transcript does not hold yet, or one that was not sent; also one another page sent or one kept through a restart that the agent has not read yet | The message as it will be drawn (`TurnPrompt`, or a `TaskCard` for a long one in Flat), so nothing moves when the real one arrives. Under it, on the same side, `small` words: "Waiting for the current step" for a steer or a message waiting while the session runs, "Read with your next message" for a waiting message in an idle session, "Sending" from the first frame, "Sent" with a tick once it was taken, "Marshal will read this after the current step" for one added to running work, or, `failed`, why it was not sent in `err` with what can be done (Dismiss, and Send again once the field no longer holds the words). The words sit `s4` under their bubble, and a bubble with a note stands `s8` further from what is above it. `details` are quieter lines. The words under it are not copied. The one look for an unsent message, a Marshal thread's included |
| `TaskCard` | A long or machine-written prompt, short | On `surface`, full width, left, so it never reads as the person's words. A job's title and one sentence, or three lines of the first paragraph; links; "Show it all". Typed text stays a `TurnPrompt` |
| `FindingRow` | One recorded review finding | Title, one sentence, file in mono. The title and sentence draw `` `code` `` in the mono role and `**bold**` at weight 600, without their markers. A finding a repair must answer says "Blocking" or "Should fix"; a nit says nothing. Taken from the record, never from prose |
| `ToolRow` | One tool call | Verb and target in mono, the result at the right. Indented to the step's text. Transcript calls show a compact outcome mark and a chevron when the output can open inline. `err` colours a failed outcome |
| `DocumentPanel` | The documents beside a talk: the spec and the plans (§10) | A tab for each (no tab row while there is no document to name), then the current one's words block by block. What changed since the last look is filled `diffAdded` and says "Changed", so it is never colour alone. A commented block is filled `selected`, each comment under it behind an `accent` bar with who and when and a control that resolves it. A block is a control: pressing it, or Enter on it, opens a comment field under it (Escape closes it, `⌘↵`/`Ctrl+↵` adds). `docked` draws it on `surface` behind a hairline with a close control, `Layout.documents` wide and never under `Layout.documentsMin`; on its own page it has neither, and a line says a paragraph can be pressed |
| `PlansCard` | The card that approves plans (§10) | The plans in build order, what the factory's check found, and at most one primary. A `quiet` action has no outline; it is the way out in every state that still waits on the person. Under the notes it may hold `details`, such as who builds and reviews each plan. It guards a press: buttons ignore presses for 600 ms after the card appears or changes, a held key presses once, nothing takes the keyboard by itself, and `busy` replaces the buttons while a request is out |
| `Narration` | The agent's prose | Markdown, parsed and drawn with the text roles. No third-party widget sets a size, weight or colour. A table's columns are each at least as wide as their longest word, and share the rest of the width by what they hold. When the words alone are wider than the space, the table pans inside its own frame, by a finger, a trackpad, a horizontal wheel or the two chevrons under it, as a `DagCanvas` does (§4). A link is its words alone unless `linkFor` answers what following it does: then it is `accent` and underlined, as a `PropertyList` value that opens something is. `document` sizes headings by their level (`heading`, `title`, `strong`), for a part of a document. In a document a single line break inside a paragraph is a space; a reply keeps its breaks |
| `Notice` | Something in a conversation that is not the agent talking to the person: a harness notice, a run event or a finished job | Its first line in `small` `muted`; the rest folded behind *Details*. No icon, fill or border. Never the agent's prose, which is `Narration` |
| `ThinkingWords` | The word of a `StatusLine` while the agent thinks (`kit/thinking.dart`) | The words in `small` `muted` with a soft light moving through them once every 2.2 seconds (`Motion.thinking`). Still under Reduce Motion |
| `ThinkingPeek` | The latest lines of thinking going on (`kit/thinking.dart`) | Closed: a box exactly three lines of `small` tall, the text laid at the bottom and clipped, a `ShaderMask` fading the top line, and only the last 600 characters laid out. Open: the whole text at its own height, selectable. Either way a one-pixel `border` line on the left, `Space.s12` from the text, and the whole box a `Press` labelled "Show all of the thinking" or "Fold the thinking". Its text is excluded from the live region, so it is not read out as it grows |
| `ThoughtLine` | Finished thinking, as one line that opens (`kit/thinking.dart`) | Closed: a chevron, the words ("Thought for 12s"), then the first line of the first thought in `faint`, cut to the room; several thoughts show no first line. A `Press` at least `Sizes.touch` tall on a phone. Open, through `Disclose`: each thought in `small` `muted` behind the same left line, under its own time when there is more than one |
| `CodeDisplay` | A short code to type on another device | Mono, in `codeBg`, with a *Copy* button that copies it (§5). The code is never cut: it wraps rather than ellipsizing, and the button wraps under it on a narrow width. Assistive technology hears it letter by letter |
| `OutputBlock` | Output the agent produced | The only filled block: `codeBg`, mono at every density. A capped block says so in words |
| `LiveRow` | The row work is happening on | A running dot, headline, and latest line. Inline transcript calls use a quiet dot and elapsed time when the start is known. The factory run view can show a progress bar |
| `StatusLine` | The last line of a conversation while its agent works (`kit/status_line.dart`) | A dot, a few words, and the time that has passed. The dot is running while work goes on, idle when nothing has been heard for a while, and still when not connected. The words crossfade as they change and wrap; the time never wraps or shrinks and is not read out. The latest line of output, when there is one, is mono and cut to one line. `child` draws under the words, in their column. It is never used for a row of a list: a conversation says what its agent is doing here and nowhere else |
| `SentMark` | The words under a message sent from here (`kit/status_line.dart`) | `small` and `muted`, with the tick before the words once the daemon has taken the message |
| `StateMessage` | Empty, loading, stale, error, planned | The only way these states are shown (§7). `loading` takes a `shape`: ragged lines by default, or `rows` for a list, `changes` for a diff, `fields` for settings, `conversation` for a talk and `task` for a worker's transcript; `lines` then counts what the shape repeats |
| `Field` | A text input | Border only; the label is above it. `Field.multiline` is the same input for prose, taller and growing with what it holds; its `mono` flag sets the text in `mono` for a document a person edits line by line. `Field.search` is the one without a label above it, led by a magnifying glass. A field may be handed a `focusNode`, used instead of its own, so the shell can put the keyboard in the sidebar's search from anywhere (`⌘K`) and a card can put it in the field it has just opened. `autofocus` puts the keyboard in the field when it opens. `Field.secret` draws what is typed as dots, for a key or a token; it is never for text a person reads, and the keyboard's suggestions never learn its value |
| `Menu` | A popover of choices | Each item is a name and one line of explanation. A choice with no `onSelect` is disabled: its name is `muted` and its line says why. The value in use carries a check, and an optional `footer` line sits under the choices ("Applies from your next message"). A `wide` menu takes `Layout.menuWide`, so a longer line stays on one, and `alignEnd` puts its right edge on its anchor's: both *New* controls' menus do both. A choice that opens another page is `MenuChoice.place`, last, under a line and in `accent`; a menu keeps `Space.s8` from the window's edges |
| `GaugeButton`, `GaugeScope` | The bar's one way into *Inference* | A bordered gauge button that says nothing until there is something to say: a provider past 75% of a window (`warn`) or at its limit (`err`, with when it is back), and today's spend in mono. `iconOnly` keeps the colour where there is no room for words; the tooltip always says them. `GaugeScope` carries it to a phone page's large title row and compact `TopBar`, as `NewScope` carries *New* |
| `InferencePanel` | Every provider, under the gauge button | "Inference", when it was updated, a `ProviderBlock` for each provider in use split by hairlines, "Not in use" with one fact each, then *All usage* and *Change the order*. A card `Layout.inference` wide; in a `Sheet` it is unframed. Loading, empty, stale and error are `StateMessage`s |
| `ProviderBlock` | One provider's plan | Its name, what it is doing at the right, a line for each window (bar `muted`, `warn` near the limit, `err` at it) with the value in place of the percentage ("15/30%") and an upright mark where today's share ends, or its full-speed lanes; its plan's days as a `ShareWeek` when given room (`showDays`); quiet lines for when it resets (the first in `warn` with `warnNote`); and the actions for today's share under them, the first a plain `Btn` and the rest quiet |
| `Segmented` | One of a few views, in one outline | The chart's window, what a list is grouped by. The chosen one is filled with `selected`. Each segment is `Sizes.touch` high on a narrow window. Views of a page are `Tabs`; a setting is `ChoiceRow` |
| `Toggle` | An on or off rule | For a rule with exactly two values. It takes a tooltip, and with no `onChanged` the row beside it says why |
| `GroupCard` | One model at several providers (`kit/group_card.dart`) | Its name, then a row for each provider: the provider and model in mono, what is left there as a bar in `muted` with its words (or its full-speed lanes as short blocks, `active` when busy), and the note or *Next turn* in strong plain text. One switch, *Share the work*, with its tooltip. A build that moved draws a `warn` line under its row with *Keep it* and a quiet *Remove it*. Below `Layout.narrow` the bar and words go under the names. Not for a provider's plan (`ProviderBlock`) nor for an order (`OrderList`) |
| `OrderList` | A short list a person puts in order | A row is three lines: its provider, its model and effort, and its state in `small` (muted, or the warning colour when it is tight, at most two lines). *Next* is a `Pill` in the ready colour at the title's right on the row the next turn would take. A grip drags a row; its menu first changes the model and effort, then moves it, then removes it, so no move needs a pointer. The last row cannot be removed. *Add to this list* at the foot opens the add sheet |
| `ShareList` | Where a total went | A name, a bar against the largest and the amount in mono; the bar sits under the name on a narrow list |
| `DayChart` | An amount a day | A bar for each day with its amount over it and the day under it; today is `accent`. Where days have no room for words only every few are named and the amounts are in the tooltips |
| `ShareWeek` | How a plan's window is spread over its days | One slot for each day, with its amount over the bar (`~` for a day to come), the bar itself (`muted`, today `accent`, later a dashed outline) and the day's name under it. Today's share is a line across the bar. Where a slot has no room for its words the amounts are left to the tooltips. Only for a plan's own days: a day series of tokens stays a `DayChart` |
| `AttentionLine` | One line above a list | Something holding work up, in `warn`, with one link to it |
| `AlertCard` | Trouble above a list | What happened (`strong`) and what it means (`small`, `muted`), in full: it wraps and never cuts a word. `failing` when work has stopped, `attention` when it is slower, plain for something on its way. A command is `mono`. A button only for something that can be done there. One line with one link is an `AttentionLine` |
| `SuggestionMenu` | A list of suggestions at the caret, in a field the person is typing in | Each item is a mono title and one muted line; the keyboard drives it (arrows, Enter, Escape) and a pointer may choose the same row. Its selection stays visible when the list scrolls (eight rows). Empty says `No matches`; still loading says `Loading…`. Not a menu of commands to run from a page — that is `Menu` |
| `Sheet` | A dialog or bottom sheet; it dims what is behind it with `scrim` | One per screen at most. Below `Layout.narrow` it sits along the bottom edge and takes its own height; with `fullHeightNarrow` it takes the height under the safe area less `Space.s32`, draws a 40 × 5 handle in `faint` above its title, and a swipe down on that handle past a quarter of its height closes it. A swipe anywhere else scrolls the body and never closes it, and its Close button is always drawn (§9). At and above `Layout.narrow` with `fullHeightWide` it fills the height the window leaves, less its margins, whatever its content's own height; below `Layout.narrow` that changes nothing. A confirmation may open over a `fullHeightWide` sheet (a discard over the draft's review), and closing the confirmation returns to the sheet, which keeps its height |
| `Composer` | The field a thread is driven from | The draft, the mode, model and effort chips, Stop while running, Send or Steer. Enter does what that button does, and nothing where it is off or the field is empty; Shift+Enter is a new line; Ctrl+Enter and ⌘↵ send too; while an input method is composing, or a `SuggestionMenu` is open, Enter is theirs; on a phone's on-screen keyboard Return is a new line and the button sends. On a wide window the button's tooltip says "Enter to send, Shift+Enter for a new line"; the mode chip is left out while the mode is not known. A model or effort chip the agent offers is always drawn; when the value in use is not known it names the option alone ("Model", "Effort") and its menu marks nothing. A model or effort chip with choices opens a `Menu`; on a conversation on an external agent they are the agent's own model and effort, named in their tooltips ("Claude Agent's model"). A read-only session is one line saying why. A thread with Marshal, and the box of one not started (`talk`), is a card: who runs it, where, and with what model and effort are `picks`, pill-shaped chips each with a tooltip and a menu (the model and effort of a started thread are drawn the same way; a phone's blank box joins them into one, "Opus · High", the effort never cut), and Send is an icon button named Send or Steer (`sendBlocked` is the words for a Send that is off, in every composer and not only a talk's; it is the button's tooltip as well as its semantic label). The paperclip attaches a text file and opens the host's own dialog; there is no dictation control, because the system's own dictation works in the field and a button that does nothing is worse than none. Below `Layout.narrow` a talk's paperclip and picks sit in one `Row` beside Send: each label is measured at the window's text scale, the longest shortens first to a shared cap and is cut with an ellipsis, and no label goes below `Sizes.pickLabel` — a few letters — before the row gives up and falls back to the same `Wrap` a wide window draws (a doubled text size, say). A shortened pick's tooltip and menu carry its full name. What a send will carry besides its text — a mentioned file, an attached one — is a `ComposerChip` above the field, removable. An open `SuggestionMenu` is drawn above the field, and the field keeps the keyboard and forwards arrows, Enter and Escape to it. `quotes` are the comments the next message carries, drawn over the field as the words each is on and what was written, each removable; many of them scroll (`Sizes.quotes`) rather than push the field away |
| `Surface` | An elevated surface container (`SurfaceLevel.bg`, `surface`, `card`) | Only container permitted to carry surface fill; optional border and tone (`plain`, `selected`, `active`, `ok`, `attention`, `failing`) |
| `NavPanel` | The one navigation panel, slim (52) or expanded (252) | The same `NavPanelItem`s in both states: a labelled `NavRow` expanded, an icon with a required tooltip and a count badge slim. It has no head of its own: the mark that folds it, the workspace name and the search are the `StudioBar`'s, above it. With `onToggle` it draws the toggle first (the phone and the gallery). Expanded adds a `header` and a `body` below the items and a pinned `footer`; slim draws the items alone. The app's places and Settings' sections are both drawn by it, so they share width, padding, row height, type and selection. Never draws a second column beside itself |
| `SplitFrame` | A list column beside the page of its open row | The list is `Layout.workList` wide with a `Hairline` to the page. The page is told the room it has, and never less than `Layout.narrow`, so it does not draw itself as a phone. `SplitFrame.fits` says when there is room |
| `ListHeader` | The head of a list column | The name in `title` with its count in `monoSmall` `muted`, or a `leading` control in their place where the bar already names the place; then `IconBtn`s and menus `Space.s4` apart |
| `HoverMenu` | A row's menu where no button fits | `⋯` takes the trailing fact's place on hover or keyboard focus; a secondary click or long press opens the same `Menu`. With no choices the row is drawn as it is |
| `SearchButton` | The bar's search | Looks like a field: the label and the platform's shortcut. It opens the command palette, where the typing happens |
| `BrandMark` | Marshal's mark | The split M with three stepped cutouts, drawn in `fg` on a transparent `Space.s20` canvas |
| `MarshalIcon` | The same M as an icon (`kit/brand_mark.dart`) | The Marshal page's mark: its row and rail button, its phone tab and Factory watch. The two interlocking halves as strokes, without the cutouts, which are under a pixel at 15 and leave the solid shape far heavier than the line icons beside it. Painted at the icon size and colour it replaces (`Sizes.iconNav`, `Sizes.iconTab`), its edges on whole device pixels. `NavRow`, `NavPanelItem`, `BottomTab.drawn` and `TalkRow` take it as `draw` in place of an icon. Not for anything but the Marshal page: it is not a second brand mark |
| `StudioBar` | The one bar across a wide window, above the sidebar | 48 tall. Left to right: `BrandToggle` with the name while the sidebar is unfolded, over the sidebar's width; the title path (the page heading), the page's view switch (`PageViews`: `Tabs` while the title keeps some room beside them, otherwise a `Btn` naming the view on screen that opens them as a menu) and its facts; the search, centred in the window; the page's actions; the shell's fixed group (the `GaugeButton` with its warning and today's spend, the needs-you tray with its count, the *New* `SplitBtn`). Search and the fixed group sit where the window's width puts them on every page (see "The top bar above every page" in §10) |
| `PageBarEntry` | A page's contribution to the `StudioBar` | Draws nothing: it hands the shell's `PageBarController` the page's `PageBarData` (title, parent, views, facts, actions), keyed by the page (`PageBarScope`), and the bar is told after the frame |
| `FitRow` | A row that draws only what fits | Children in order up to the first that would not fit, so nothing overflows or is cut in half; a `lead` is always drawn, narrowed; `more` takes the place of what is hidden |
| `BarFilter` | A page's filter in the bar | A `Pill` naming the filter and an `IconBtn` that clears it. With `choices` the name is a button that offers them, and the clear is drawn only while something is filtered. `onShown` tells the page whether the bar drew it, so a page whose filter is only in the `⋯` says it itself |
| `BrandToggle` | The mark that folds and unfolds the sidebar | Tooltips "Collapse the navigation" and "Expand the navigation" |
| `TopBar` | A page's own header, on a phone and where no shell stands above | The page's title, optional subtitle, flexible extras (running pill, host chips), fixed facts (filter menu), the `GaugeButton` under a `GaugeScope`, at most one primary action first among its actions, and the leading, search and status chrome. Compact draws two rows. Beside `New` on the title row, to its left, go a page's icon-only actions when icons are all it has, whatever its second row says. `TopBarScope` carries the shell's bar into every `PageBody` |
| `DagCanvas` | An interactive layered DAG on the `canvasDot` grid | Status conduits run on their own vertical track in each gap, with gaps sized by the lines crossing them, and each node card carries its status dot, its status in words, and its own open control. A card's tap (or keyboard activation) highlights its chain and fades the rest; tapping it again or tapping the background clears it. Columns are at least `Layout.dagNodeMinWidth` wide and the canvas pans horizontally inside its own frame when they do not fit — by a drag, a horizontal wheel or a chevron at the frame's edge, and clipped there, so it is no `Scrollable` — a chevron at the frame's edge saying there is more. Below `Layout.narrow` it draws one item's chain — its needs above, the item, and its dependents below — and says to pick an item with nothing selected (see "A readable `DagCanvas`" in §10) |
| `WorkerRack` | The Factory Floor's lanes and workers, folded to one line | Closed it is a `Press` line: a chevron, the label ("Workers") and one summary of facts the caller wrote — "8 of 8 lanes busy · 1 needs you · 5 running · 31 parked" — with a dot beside the label only while a worker needs the person or has failed. Opened, it lists `groups` of `RackGroupData`: a group with a `name` draws a heading — the host, its `facts` ("4 lanes · 3 held") and its `notes` (reachability and capacity), the first in `err` when `lost` — and a group with no name draws no heading. In each group the lanes come first in `laneNumber` order, then workers with no lane, then the parked group (see "The worker rack folds" in §10). A lane row is its number (`L$laneNumber`, `monoSmall` `faint`), the title in `bodyStrong`, the words in `small` `muted` and its age; a worker in a lane is that same row with its progress rows and children line under it, never a second card, and a free lane says "Free". A worker with no lane is a card: the status dot, the role, a word for any state but running, its age, then the item, what it is doing, one progress row for each thing counted (`RackProgressData`: the label and "3 of 7" in words with a `Segments` bar, or the label and a word when the count cannot be read, and never a row for a total of zero), the children line (`RackSlotData.childrenLine`, see §10), and one faint mono line for its host and model route. Wide, the cards are tiles up to `Layout.rackSlotMax`; below `Layout.narrow` the rack is a list, one full-width row for each lane or worker, whose lines wrap, and every line that opens something meets the 44 target. The rack is controlled: `open`/`onToggle` and `parkedOpen`/`onToggleParked`, which the Floor keeps with its attention list's folding choices (`rack`, `rack:parked`; closed unless a person opens them). With no `onToggle` it is always open. `pinHeader` is for a rack held to a height at the foot of a column: the heading line stays and the workers scroll under it |
| `TuiAttachBtn` | A standardized `Open in TUI` handoff button | Required tooltip naming the exact `marshal attach …` command |

Added in F2: `NavRow`, the sidebar's row (an icon or a disclosure chevron, a
label, an optional count; the selected row is filled and its icon is
`accent`; the icon is drawn in a cell a button wide, so `NavPanel`'s slim state
puts its icons on the same line). The selected row is the open place alone: a project whose thread is
open is not filled, because the thread's row is where the person is. A thread
is never a `NavRow`: it is a `ThreadRow`, which carries its status. A `NavRow` may carry a square `mark` for a status, a `note` in place of a count, and a `menu` (a `HoverMenu`). A project's
`Earlier` row is a `NavRow` with a disclosure chevron and the count of the
threads it holds, and the threads it opens are `ThreadRow`s. In Settings the
panel's items are its sections, in the design's order under a `Back` row
(F7 decision 7): a section is a place, so its row is filled while that section
is open, and the page beside the sidebar draws the open section alone.

### Navigation

There is one navigation panel (`NavPanel`), in one of two states, and never two
columns of navigation side by side.

**Sidebar places (studio-work-layout S1).** On a window at or above
`Layout.medium` the sidebar opens labelled (`Layout.sidebarLabelled`, 212) by
default, and a person's collapse to the rail is kept. On **Work** and
**Agents**, which have a list column of their own, it opens as the rail
unless expanded there, and that choice is remembered apart. Its places read
Now, **Work** (open items), **Marshal**, **Agents**, **Pull requests**
("1 ready") and **Library**; **Automations** and **Settings** sit at the foot
of the labelled sidebar, and follow Library in the rail.
The floor is named *Work* (R4): it opens at `/work`, and an old `/floor` link
redirects to it.

**The bar above it (studio-top-bar).** The mark that folds the sidebar, the
workspace name, the search and the one *New* are the `StudioBar`'s, across the
whole window. The sidebar holds places, projects and hosts alone.

- **Slim** (`Layout.rail`, 52): each destination as an icon
  with its label as a tooltip and its count as a badge. The selected place is
  filled with `selected` and its icon is `accent`.
- **Expanded**: the places as `NavRow`s, then
  one row per project with its open count — a press filters Now and Work to
  it, a second press clears the filter, and its menu opens the project page or
  its agent — then the hosts with their lanes (an unreachable one in
  `err`, saying for how long), the foot places and **Open Fleet in TUI**.

Every icon keeps its place across the two states, because a `NavRow`'s icon is
drawn in a cell as wide as the slim panel's items. The panel is the app's
chrome on desktop (`width >= Layout.narrow`) and its state is the shell's.

Threads are not listed in the sidebar: they are **Agents**, a list
column with its page beside it (`SplitFrame`), the same shape as Work. **⌘K**
opens the command palette.

### A list beside its page (studio-work-layout)

At or above `Layout.medium` Work is the rail, a list column
(`Layout.workList`, 304) and the open item's page, drawn by `SplitFrame`. The
list column starts with its own head: `ListHeader(title: '5 open')` counting
every open item the list holds, with one filter `IconBtn` beside it. The
filter's menu offers the sets first, then projects and hosts; while one is
on, a line under the head names it and holds the control that clears it. There
is no grouping control and no view switch in the list: the list is always
grouped by who has the next move — Needs you, Stopped, Running, Ready to merge,
Queued, Held, Paused and Merged today — and *Queued* is the queue. The rows of
*Queued* that can start are numbered in the daemon's claim order and each is a
`RankGrip` handle and a `RankTarget` over the others of its tier; the rows that
wait on something else follow, unnumbered, and a row's menu opens what it
waits for. The row menu also carries the tiers, *Move up*, *Move down*, *Move to
top* and *Move to bottom*. A refused move, or a queue read that failed, is said
on a line under the *Queued* heading (`FloorList.queueNotice`). Ready items
that build on each other, and the items of a running stack, stand together in
one `Box` at the place of the first listed row, their rows in merge order: the
first says `Merges first · #16`, the next `Built on the one above · #17`. The
box's foot says `Built on each other` and carries one `Merge stack (N)`
button, which opens the same confirmation sheet as the item's page; a running
stack's foot carries the progress line instead and no button, and its rows say
what the stack is doing. A folded group folds its boxes too. A filtered list
keeps the rows the filter holds, draws a stack as its box with only the rows
kept, and shows no button when one of its rows is missing. Rows inside a box
keep their keys, selection, menu and keyboard order. The bar carries
the name, the count, *New*, a `Btn('Factory view', selected:)` that opens the
factory as one page, and *Factory controls*; the factory view writes
`/work?view=factory` and its path is *Work / Factory view*, where *Work* or the
button leads back. The workers are a `WorkerRack` fixed under the list, at the
column's foot whatever the list holds, folded by default and at most half the
column when open; its `groups` are one per host when several run lanes, each
with its reach and capacity, and the lanes of each come first as rows. Its rows
are `WorkRow`'s list form: dot or number, title, age and one sentence, no
buttons — the actions are on the page, and the row's menu is a `HoverMenu`. The
list keeps its scroll while items are opened. A draft is reviewed in a sheet
over the page ([studio-review-sheet](../studio-review-sheet/feature-spec.md)):
*Review* opens it over Work, which stays behind it with its filter and scroll
offset, and closing the sheet decides nothing about the draft. With nothing chosen the first
item is drawn, without a history entry. Between `Layout.narrow` and
`Layout.medium` the column is alone, and an opened item takes its place, with
the breadcrumb's *Work* leading back. Below `Layout.narrow` nothing changes:
the phone keeps its own pages.

**Settings** is drawn by the same panel. While it is open its items are the
sections, in the design's order, each with an icon, under a **Back** row and a
`Settings` label; the width, padding, row height, type and selection are the
places' own, and slim they become icons with the section's name as the tooltip.
Back leaves Settings for the place it was opened from.

Below `Layout.narrow` there is no panel: the Studio is a phone app (D15–D18).

- A `TabBarBottom` holds **Now** (with the needs-you count), **Work**,
  **Marshal**, **Agents** and **More**. Each tab keeps its own stack of pages and their
  scroll positions; tapping the current tab returns to its root. **More** holds
  search, Pull requests, Library, Automations, Settings, the hosts and *Open
  Fleet in TUI*; **Agents** holds the projects and their agents.
- A tab's own page has a large title (`LargeTitleScaffold`). Filters sit in a
  sheet behind one button. Work on a phone is the title **Work**, "5 open · 1
  needs you" with today's spend at its right, the filter line when one is on,
  the list and the Workers line at its foot. `⋯` holds *Filter* (the sheet,
  with the sets first), *Factory view* (pushed, with the same *Work* back link
  an item's page has) and *Factory controls* (a sheet of the present choices),
  and is left
  out when there are none. Holding a queued row offers its moves.
- **Marshal** opens on the last page open on this device when it is less than 30
  minutes old, and a new thread otherwise (marshal-page P1 to P5). The list of
  threads stands beside it where there is room, and at `/marshal/threads` on a
  phone; the Marshal tab pressed again and Back from a thread open the list. A
  thread, Factory watch, an earlier talk and a thread's documents are pushed,
  usually with the tab bar; its bar has *New thread* and, on Factory watch,
  *Threads* (with a count while threads wait).
- A work item, an agent, Settings, Library and Automations are pushed
  over the tabs, with a way back and no tab bar. A project's composer keeps the
  bar. Settings' sections are one menu beside the host switcher.
- The work-item page is one column under a compact header and spread `Tabs`,
  with its two decisions pinned in an `ActionBar` and the rest under `⋯`.
- A row is swiped right to open and left for its actions, and held for every
  action it admits.

Existing deep links (`/overview`, `/inbox`, `/pulls`,
`/project/...`, `/thread/...`, `/marshal/...`) continue to
resolve. The Agents place is `/agents`, a project's new agent is
`/agents/<host>/<root>` (`/agents/new` before a project is chosen), and the old
`/chats` and `/conversation/...` links redirect to them.

Marshal is the host's one supervising conversation
([`docs/marshal-always-on`](../marshal-always-on/feature-spec.md)). `/marshal`
opens it, `/marshal/<host>/home` opens a named host's, and `/marshal/<host>/<task>` opens an earlier conversation read only;
an old draft link (`/marshal/new/<draft>`) opens the one conversation. It is the
thread's own transcript and composer, dressed as a briefing: a turn Marshal
started itself opens with its time where a prompt would be, a decision is an
`AskCard` on a `card` surface after the turn that raised it, and a settled one is
one quiet line. A request the conversation is parked on — a factory confirmation,
or a question — is an `AnswerableAsk` in the transcript, as in a thread. Beside
it, on `surface`, are the things it watches — never the
factory totals, lanes or hosts, which are Work's and Now's. From `Layout.medium`
the panel is docked; below it, one bar under the title opens it as a sheet. A
decision's buttons are disabled whenever what it rests on could not be read
again.

Renaming a place is a change to this document and to the label the model
gives it (`nav_model.dart`), never a second spelling in a screen: every row,
search result, tooltip and accessibility label reads the model's label.

Added in F4: `DiffView` and `GateList`, the inspector's two read-only views of
a change. Both are reused by the work item's inspector (F6), so neither knows
what an agent or a session is: they take lines and checks.

Variants as built in F0, beyond the table: `Box.flush` (no inner padding,
for rows separated by `Hairline`s, as `Rows` uses); `Btn` and `Btn.primary`;
`Pill`, `Pill.icon` (whose tooltip is required) and a mono label for
identifiers; `Meter` and `Meter.fault`; `PageBody`'s width, `full` (1180) or
`list` (860), from §4; `AskCard`'s placement — Needs you (everything), Overview
(the body only for a decision) or its own thread (no source line);
`PrCard`'s five states — ready, failing, in progress, being fixed and checks
unavailable. Added in
F4: `RowItem.mono` and `NavRow.mono`, a row whose name is an identifier such
as a path, and `RowItem.selected`, the row a list is showing, filled with
`selected` as a `NavRow` is. Added in F7: `Field.mono`, the field set in
`mono` for the environment designer's source — a document a person edits line
by line, never prose. Added for provider setup: `Field.secret`, the field whose
text is drawn as dots, for a key or a token and never for text a person reads.
Added for the visual fixes: `Field.search`, the one field
without a label above it — the sidebar's search, which a leading magnifying
glass names. Added for the backlog's priority: `RowItem.trailing`, a row-local
control drawn under the description, such as a backlog entry's `PriorityPill`;
null draws nothing, so a row without one is unchanged.

Added in F5: `PrCard`'s **checks unavailable** state — the checks cannot be
read, and the card says why in its own line. It is never drawn as passing and
never as failing: its border is `border`, its mark `muted`. A failing card
whose dispatch is in flight reads `Sending…` with the primary disabled (§7: an
action taken is acknowledged at once), and the bridge's refusal, when there is
one, sits above its buttons in `err`. A ready card whose merge this build
cannot make draws Merge disabled under a `Tip` that names what brings it
(`PrActions.mergeNote`), never as a button that would fail. `AskKind.pull` is
the ask a fix that could not finish leaves: the pull request and the check,
what was tried, and Open, Try again and Dismiss.

Added in agent control: `AskKind.budgetPaused`, the ask an agent stopped at its
own cap leaves. It is non-blocking — the work is already stopped, and nothing
waits on the answer but the agent's next turn — so it carries no attention
border, and its one action is `Continue past the budget`. The same ask is drawn
as the card in the Inbox and as a banner above that agent's composer, so the
words and the action cannot disagree (decision 4).

Added for personal working preferences (ML-03): `AskKind.preference`, a settled
preference's or a pending proposal's card in the Library's Preferences section.
It is non-blocking — a preference never waits on an answer the way an ask does —
so it carries no attention border, and its eyebrow names what the card is rather
than reading as a review draft.

Added in F6: `StageStrip` and `ActivityRow`, the work item's thread. The strip
is a fact, not a control, and it has five stages and no sixth (Checks was
added between Implement and Review so waiting on CI is not drawn as review): an item that is
stopping, stopped or closed says so in one word beside it. The activity row is
the item's history, one entry per thing that happened, attributed to the
planner, the implementer, the reviewer or the user in words. A work item's
four asks — a draft awaiting approval, a decision, a recovery and a completion
assessment — are drawn with the kit's existing `AskCard` kinds: the card's
title and body say what is being decided, and a new kind for each would be a
kind name that says nothing the title does not.

A ready item whose merge waits on another item's is the same `AskCard`: its
title says the work merges after that need, its body says the pull request
moves onto the target branch by itself once that merge lands, and Merge and
complete is drawn disabled with that sentence as its note (§9). The needs that
come first sit in the card's `detail` as `Rows`, so each opens its own item,
and the card's one primary opens the first of them rather than completing work
that would not be landed. The need's own finish says the other way round, which
work its merge unblocks.

Added in F6 for the plan run (§10): `Lanes` draws a run's tasks by role, one
row per task and one column per lane, each cell a status dot and its word. It is
a grid of facts, not a control: a cell that opens a role's conversation is
clickable, and one that does not is read only. `TaskGraph` draws the same tasks
as a dependency graph — dependency layers left to right, straight edges in
`border`, no dragging — and draws a plan that declares no dependency as a single
chain, because that is the work the plan describes. The run's third view, the
timeline, is not a component of its own: it is `Segments`' bar per role over the
run's own span, so its colours are the ones `Segments` already states.

Added for external agents (plan 2): a thread's header names the agent it runs
on, after the kind word and before the branch —
`marshal  ›  Agent  ·  Claude Agent  ·  feat/x  ·  local`. Marshal's own adds
no word there, so a thread on it reads as it always has. `ThreadRow` is
unchanged: a row has no room for the agent, and its tooltip is the title.

Added for external agents (plan 5): a planning thread's kind word is `Plan`,
and its header carries `Hand to the factory` before Share — a `Btn` on the wide
layout, and an item of the overflow menu below `Layout.narrow`. It is faint,
with the reason as its tooltip, while a turn is in flight, while the agent
waits on an answer, while it has written no plan, or when the host has no
factory; no other thread draws one. Its sheet collects the plan, the
specification and the files the person selects, freezes them, names every path
the capture refused with its reason, and opens the review that already exists
bound to what was frozen. Closing it loses nothing: the plan, the specification
and the selection belong to the thread while the app is open.

Transcript layout is independent of reading density. The transcript's
`Tabs` switch between *Bubbles*, a chat (default for discussions, Marshal's
threads and Factory watch), and *Flat*, a log (default for coding sessions).
A factory worker's transcript is always Flat and draws no tabs. In Bubbles the
person's bubble is on the right and the agent's on the left, the work is one
quiet `WorkLine` under the answer, and the running step stays in view in the
agent's bubble. In Flat there are no bubbles: a `TranscriptSpeaker` names
and times each thing the person said and heads the agent's part of each turn,
and steps are in line. The choice is
kept on the device (`GeneralPreferences`), one for chats and one for coding
sessions, and applies to every open transcript of that kind. Switching keeps the
draft, open details and reading position. Historical task cards and pinned
requests retain their actions. There is no vertical rail.
The worker transcript sheet also uses a quiet dot and a status label.
Transcript status changes can fade with the kit motion. Disclosures open
immediately and scrolling follows only while the reader is at the live end.

Selection and following follow the person's hand. A finger's drag scrolls the
transcript and never selects or starts edge scrolling; the mouse's drag still
selects across rows and scrolls at an edge. Holding a finger still on a message
selects the word there and opens the menu with *Copy* and *Copy the message*
(all of that row's text); a tap elsewhere clears it, and holding a link or a
control does what that control does. Nothing moves the list while a finger is
on it or it is still gliding — new lines wait — and scrolling towards earlier
messages (finger, wheel or trackpad) stops following at once, however short the
way. Following resumes when the person scrolls back down to the live end, or
presses *Jump to live*; find, a revealed row and *Jump to live* still move the
list. *Jump to live* floats over the rows at the bottom, so it moves nothing when
it comes and goes. A notch of a mouse's wheel glides (`Motion.base`, at once
under reduced motion); a trackpad and a finger are followed exactly.

Added for the visual fixes: `Notice`. A warning the harness writes into a
conversation — a snapshot not recorded, a rollback, a compaction — was drawn
as `Narration`, so it read as the agent speaking: six lines of paths in the
reading role, all of them open, breaking mid-word. A `Notice` is the harness's
own voice instead: one quiet line in `small` `muted`, and the rest of what it
said folded behind *Details* until a person asks for it, because a notice is a
fact to acknowledge and not prose to read. What else is not the agent talking
to the person is a `Notice` too: a run event, whose kind leads its line as
`Review · …`, and a finished job, whose line leads with its label and outcome.
The agent's thinking has its own line instead (`ThinkingWords`, `ThinkingPeek`
and `ThoughtLine`), drawn in both views. `Narration` stays the agent's prose
alone.

Supporting pieces, shared by the components and exported with them by
`kit.dart`. None is drawn on its own, and none has variants:

- `EmberApp` — the root every window, the gallery and every widget test put
  the kit under: tokens for light or dark, the one background, the default
  text role, an overlay, the default shortcuts.
- `Tip` — the one tooltip. The components put it on themselves; a screen uses
  it for anything else it must explain, such as the exact time behind a
  relative one (§8).
- `Status`, `ThreadKind`, `CheckState` and `Check` — the vocabulary of §6, so
  the kit takes data without importing `model/`.
- `Glyphs` — the one icon set (Cupertino's, bundled by `cupertino_icons`).
- `Press`, not exported — the one way anything is clickable (§9): pointer
  cursor, hover, keyboard focus with the `accent` ring, Enter and Space, and
  the 44 target on the narrow layout.

Rules:

- A component has the variants listed here and no others. A boolean flag
  that restyles a component for one caller is not a variant; it is a one-off.
- Components take data and callbacks. They never fetch and never read a
  store.

## 6. Status and kind

Five statuses, used for threads, agents, checks and pull requests alike:

| Status | Colour | Shape | Word |
|---|---|---|---|
| Needs you | `warn` | filled dot | Needs you |
| Running | `active`, pulsing | filled dot | Running |
| Ready | `ok` | filled dot or check | Ready |
| Failed | `err` | filled dot or cross | Failed |
| Idle | `faint` | hollow dot | Idle |

Four kinds of thread, told apart by icon and tooltip, never by colour:
agent, work item, plan run, other agent. *Other agent* names a transcript a
daemon's project holds that no fleet agent owns, usually one a terminal
started, and its
icon is the desktop computer.

A new status or kind is a change to this document first.

## 7. States every screen has

Each screen that shows data handles all of these with `StateMessage`, and a
test covers each:

- **Loading** — the layout with quiet placeholders; no spinner page. A page
  keeps its own title, tabs and controls while it loads; the placeholder takes
  the shape of what is coming (rows, changes, fields, a conversation, a task),
  and it never replaces content already shown.
- **Empty** — one sentence saying what would appear here, and one action
  when the screen has one.
- **Stale** — the last data, plainly marked with its age. Never present old
  data as current, and never infer failure from a lost connection. The mark
  comes and goes above the page; the page under it is never built again, so
  what is typed, open or scrolled in it stays. A
  conversation that is being reopened says so in a line above its message box
  (*Reconnecting… You can start typing.*, with how old the messages are), and
  not over its messages; when it cannot be reopened the same line says why,
  with *Try again* or *Reopen*, and the saved messages stay.
- **Error** — what failed, in plain words, and one action to retry.
- **Unavailable** — the host is unreachable; say when it was last seen. When
  the host answered and a thing on it has nothing to show — a parked worker's
  transcript that cannot be read — `StateMessage.unreadable` names the thing
  and gives the bridge's reason, and never says the host is down.
- **Unauthorized** — the operator's proxy refused the request, which no retry
  clears. Name the host, and say to reload the page to sign in again. Never
  drawn as unreachability — that sends the reader to look at the network when
  the fix is a sign-in.
- **Planned** — a capability that does not exist yet is a disabled row where
  it will live, with one line saying so. It is never drawn as working.

An action the user took is acknowledged at once and shows as pending until
the daemon confirms it. A sent message is not shown as done work. A refusal is
said where the person took the action, in the bridge's own words, and the
control is offered again: an action that fails with nothing on screen reads as
one that was never made. A refused factory command also reads its item again
at once, so no surface keeps the card the person pressed on: a conflict says
what changed on the item (it was merged and closed, it moved to checks) when its
version moved, and the bridge's own reason when it did not, never "this
changed" for an item that did not.

A route is not part of the screen that opened it. A `Sheet` or dialog is
shown by `showGeneralDialog`, outside the opener's subtree, so what the opener
rebuilds never reaches it:

- A sheet that shows something a store changes — a thread's status, the
  drafts waiting, a worker's run — opens with `Sheet.show` only if it holds no
  such thing. Otherwise it opens with `Sheet.showLive(listenable:, build:)`,
  which builds the sheet again whenever the store notifies, and `build` reads
  the store by id, never a value captured at the call.
- A thing that left the store while its route was open is a `StateMessage`
  that says so, with a way out, not its last values.
- A read-only detail whose rows the model refreshes sets `followsRows` on its
  `SectionModel`, so a copy kept for the detail follows the row until the
  person edits it.

## 8. Words

- Sentence case everywhere. No title case, no full stops on labels and
  buttons.
- Buttons are a verb, or a verb and an object: "Review", "Fix with a
  worker". Never "OK", "Yes" or "Submit".
- Say what will happen, not what the system is. "A worker is on it", not
  "Dispatch accepted".
- No exclamation marks, no emoji, no apology, no "please".
- Use the product's nouns exactly: thread, agent, work item, plan run,
  project, host, environment, pull request, check, ask. Do not introduce a
  synonym.
- Times are relative and short: "8m", "1h 12m", "2d". Exact times are in the
  tooltip. Every date and time is in the device's own zone and names no zone;
  `exactTimeLabel` (model/local_time.dart) makes them, and a schedule's cron
  line is the one place that names a zone. An age — a row's "since when" —
  carries its exact time in a `Tip`;
  a duration ("41s" on a finished step) is not an age and has none, and when no
  time is known there is none.
- A tooltip names the control or states the consequence. It does not repeat
  visible text.

## 9. Behaviour

- **Tooltips.** Every icon-only control, status dot, chip with an icon, bar
  and strip has one. Text cut with "…" has one while it is cut, saying all of
  it, and none while it fits; a tooltip that says more than the text itself
  does (an exact time, a route) is shown whether or not it is cut
  (`CutText.tipMessage`). A disabled button says why in a
  `Tip` and its semantics hint, unless the words are already drawn beside it;
  a button that names what is under way needs none. With a mouse, a tip opens after 500 ms over its target
  and closes as soon as the pointer leaves. The bubble sits below the target
  with an 8 px gap and flips above when only that side has room. It stays
  within the viewport and lets clicks and scrolling go
  through to the content underneath. On a touch screen, a tip opens on
  a tap when its target does not itself act on a tap — plain text, a dot, a bar
  — and on a long press when it does: a button, a link, a row, so the tip never
  takes the press that answers an ask. The kit's default is the second case,
  `Tip(…, onTapOwned: true)`, because a pressable child wins the tap against a
  tap-mode tooltip — the press reaches the button and the bubble never draws —
  and a tip inside a pressable row would take the row's tap. A caller whose
  target does not act opts into the tap with `onTapOwned: false`. A tap
  anywhere else closes it and the tip never draws a second bubble. A control's
  name or a consequence is a `Tip`; several facts about a row are a `Peek`,
  which opens after the same 500 ms, stays inside the window and takes no
  pointer events, and never wraps a control.
- **A full-height sheet keeps its Close button.** A `Sheet` with
  `fullHeightNarrow` below `Layout.narrow` is a whole screen's worth of
  content — an item opened from a list on a phone — so it is the height of the
  screen rather than a card that grows. Only a swipe down on its handle closes
  it as well: a swipe on the body scrolls, so scrolling a long ask cannot lose
  the sheet, and the Close button is drawn however far the body has scrolled.
  A narrow sheet is lifted above the on-screen keyboard, because the keyboard
  is not part of the safe area: an answer typed at the bottom of the sheet and
  the actions under it stay reachable.
- **Keyboard.** Everything reachable by mouse is reachable by keyboard, with
  one visible focus ring in `accent`. Shortcuts are listed in one place and
  shown in tooltips.
- **Motion.** Running work animates through four subtle, functional cues: the pulsing `Dot`, flowing active `DagCanvas` conduits, `RunningBar`'s sweeping track, and the light that passes through *Thinking*. Motion tokens `Motion.fast` (120 ms), `Motion.base` (200 ms), `Motion.emphasized` (300 ms), `Motion.thinking` (2.2 s) and the one standard curve (`Curves.easeOutCubic`) cover the rest:

  | Moment | Motion | Drawn by |
  |---|---|---|
  | A group or a disclosure opens or closes (Now, Work, the Agents tree, Marshal's *Earlier*) | Size and fade, `base` | `Disclose` |
  | A thought opens or closes | Size and fade, `base` | `Disclose` |
  | A row is added or removed (a new ask, an answered one leaving, a new thread, a pull request) | Size and fade, `base` | `RowChanges` |
  | A row changes group (Running to Needs you, In progress to Ready) | It closes up where it was and opens where it went, `base` | `RowChanges` |
  | A merge lands | The row says *Merged* where it is for two seconds, then leaves and arrives under *Merged today*, `emphasized` | `RowMotion` |
  | The page beside a list changes (Work, Marshal, Agents), and a new thread's box becomes its thread | The new page fades in, `fast` | `FadeOnChange` |
  | Now's detail pane changes item | Crossfade, `fast` | `NowPlace` |
  | A status dot or chip changes state | The new mark fades in, `base` | `Dot`, `Pill` |
  | A row arrives at the end of a conversation | Fades in and rises a little, `base`; it takes its height at once | `Arrive` |
  | The status line's words change | Crossfade, `fast` | `StatusLine` |
  | A navigation count or badge changes number | The new number fades in, `fast` (badge: `base`) | `NavRow`, `NavPanel`, `TabBarBottom` |
  | The selection moves in the rail, the sidebar, the tab bar or tabs | Fill, ink or underline, `fast` | `NavRow`, `NavPanel`, `TabBarBottom`, `Tabs` |
  | A menu, popover or the command palette opens | Fade, `fast` | `Appear` |
  | A sheet or dialog opens | Fade with its scrim, `base`; a phone's also rises a little. It closes at once | `Sheet` |
  | The place changes | The page slides, `base` | `PlaceSlide` |
  | The deck advances | The card slides out and the next rises from the lip, `emphasized` | `TriageDeck` |
  | An answer is sent | The button shows *sending*, then the row leaves | |

  Under Reduce Motion (`MediaQuery.disableAnimationsOf`), `Motion.of` returns `Duration.zero`, so every one of these becomes an immediate change with the same end state; the four running-work cues stop immediately too. A `SwipeRow`'s revealed action snaps with `Motion.base` and `Motion.curve`; under Reduce Motion a drag of any length opens it with no slide.
- **When nothing moves.** A first load, a reconnect, stale data, a changed
  filter, search or grouping, and a list replaced at once are drawn as they
  are. Nothing loops but the running-work cues, nothing overshoots, and no
  motion makes a person wait to read or press: what is arriving takes presses,
  what is closing takes none, and whatever is dismissed goes at once.
- **A merge never moves a row by itself.** From the press until the merge is
  confirmed the item stays in *Ready to merge*, in its place, and no *needs
  you* count includes it. The row says *Merging…*, or *Waiting its turn to
  merge* behind another, and its merge buttons are gone. A merge that fails or
  raises a decision moves to *Needs you* with its reason. The rule is
  `model/merge_phase.dart`, and every list, count and page reads it.
  *Merging* and *Merged* are announced once each.
- **Selection.** Conversation text can be selected and copied, including
  while it streams.
- **Pointer.** Anything clickable shows the pointer cursor and a hover fill.
- **Confirmation.** Only destructive and irreversible actions confirm, and
  the confirmation names what will be lost.
- **Leaving unsaved input** asks first.

## 10. Changing the system

When a screen needs something the system lacks:

1. Stop the screen work.
2. Propose the addition as a change to this document: what it is, when to
   use it, what it must not be used for.
3. Add it to the kit, to the gallery (`ui/gallery/`), and to the goldens.
   Each gallery section has its own light and dark picture under
   `app/test/goldens/gallery/`, so a change regenerates only the sections it
   touched.
4. Resume the screen.

These land in one pull request that touches this document. A pull request
that adds to the kit without changing this document, or that works around
the kit inside a screen, is not merged.

Token values change only here and in `tokens.dart`, together.

The Floor's attention list replaced the assembly line (floor-attention D1), so
`PipelineBay` and `OrderCard` left the kit: an item is now a row in a list, not
a card in a station, and nothing draws either any more.

### A readable `DagCanvas` (added for the factory queue page)

What it is: the same layered DAG, drawn to be read when the queue is large
(factory queue page D3).

- **Nodes.** A card carries its status dot, its status in **words** (the
  caller's own — "Waiting for a lane", "Blocked") and its own open control;
  its tap, or its keyboard activation, highlights the item's chain (its
  transitive needs and dependents) and fades the rest, and tapping it again
  or tapping the background clears it. Its tooltip says so.
- **Gaps.** The gap to the right of a column is the base gap (`Space.s24`)
  plus `Space.s8` for every edge crossing it, capped at 128, and each edge
  runs on its own track in every gap it crosses, so lines run beside each
  other instead of on top of one another. An edge that spans more than two
  columns also takes its own level across each intermediate column it passes
  through, so two long edges never share a line there either. A route is
  orthogonal with rounded corners: out of the source, along its track, into
  the target. The layout that gives the canvas its order, gaps and tracks is
  `app/lib/src/model/queue_graph_layout.dart`.
- **Panning.** A column never narrows below `Layout.dagNodeMinWidth`. When
  the columns do not fit at that width the canvas pans horizontally inside
  its own frame rather than squeezing, and a chevron at the frame's edge says
  there is more. It pans itself — a drag, a horizontal wheel or a chevron — and
  is clipped at its frame's edges, so it is not a scrollable and the screen
  never scrolls sideways (§4).
- **Narrow.** Below `Layout.narrow` (the window's own width, the same measure
  the Floor's queue rows use to pick a chain) the canvas draws one item's
  chain — its needs above, the item, and its dependents below — and says to
  pick an item when nothing is selected. The whole queue is not stacked into a
  column.

When to use it: Factory view's *What waits for what*, and any graph whose
columns are worth reading one line at a time.

What it must not be used for:

- A graph the caller has not laid out: pass the layout's gaps and tracks, or
  the canvas gives each gap one track per edge in the order the edges come.
- A table or list that should scroll sideways as a whole. Only the canvas's
  own frame pans.

### `RankedList` (added for the factory queue)

What it is: a list of work whose order a person sets — one row per item, with
its rank, its title, one line of why it sits there in words, a drag handle to
its left and Move up / Move down to its right.

A row may name a `group` (factory queue priority D8): when it is non-null and
differs from the preceding row's group, the list inserts a quiet `Label` above
the row, with a `Hairline` separating it from the section before. Groups are
labels on one continuous list, never separate lists: dragging and the arrows
still move a row across a group boundary, and the move is reported in the one
index space `0..items.length-1`. A list with no groups draws exactly as it did
before.

A row may carry a `trailing` control. On a row at least `Layout.narrow` wide it
sits between the title and
the arrows; below `Layout.narrow` it wraps beneath the title and reason inside
the same column, so a 390-pixel phone at twice the text size never overflows
and the control never takes the row's tap area.

When to use it: a list an operator ranks themselves, so far only the Factory
Floor's waiting queue. The order is the caller's: the list hands back the row
that moved and the place it went, and never re-sorts itself.

What it must not be used for:

- A list whose order something else owns — a server's order, a forge's order —
  which is `Rows` or `GateList`.
- A general reorderable container. Dragging is never the only path: every row
  carries Move up and Move down, and a row at an end has the arrow it cannot
  take disabled.

### `ChoiceRow` (added for the Library's Agent access tab)

What it is: one row for a setting with three states — inherit, on and off —
with its name, what it does, the value in force and where that value comes
from, and the three choices as plain buttons.

When to use it: a setting a layer can leave unset, so that it inherits the
value beneath it. So far only a session's Studio access, where a project
default and a session's own override each replace only the fields they set.

What it must not be used for:

- A setting with two states, which is a `RowItem` whose value is On or Off.
- A choice among more than three, or a choice that is navigation, which is
  `Tabs`.

### `OptionList` (added for a thread's first use)

What it is: a list of answers a person chooses from — one row each, with the
answer's label and its description in full, wrapping rather than truncating. A
chosen row takes the `selected` fill and an `accent` border and its mark fills;
one choice's mark is round and several choices' square, so colour is never the
only sign. Each row is a button for assistive technology, naming its label,
its description and whether it is chosen, and rows of a single choice are
marked exclusive. Nothing is sent by choosing: the caller decides what a press
does.

When to use it: an agent's question with offered answers, in Needs you, its
detail pane and a thread.

What it must not be used for:

- Settings, where the value in force and its source are part of the row: that
  is a `ChoiceRow` or a `RowItem`.
- Navigation, which is a `NavRow` or `Rows`.
- An action that happens at once, which is a `Btn` — the caller may send on a
  press, but a list of actions is still a row of buttons.

### `PickRow`, `ChoiceMark` and `GroupRow` (added for the backlog picker)

What they are: `PickRow` is a row a person can both choose and open: a square
mark (`ChoiceMark`), a title, one line of facts with an optional word ahead of
it in `warn`, a chevron, and, once open, its details under it. The mark
chooses and the rest of the row opens. The details are disclosed with
`Disclose`, so they appear at once under Reduce Motion. `GroupRow` is a row
that opens a group: its name, how much it holds, a count in `warn` where there
is something to mind, and a chevron. Both are drawn without a `Box`, with a
`Hairline` between rows, and both wrap rather than cut their words.

When to use it: a long list from which several things are chosen for one
action, where each may need reading first — today the backlog picker.
`ChoiceMark` is also the mark of any other choose-several list; a
choose-one list wants a round mark, which is a change to this section first.

What they must not be used for:

- A setting, which is `ChoiceRow` or a `RowItem`.
- Navigation that chooses nothing, which is `Rows`.
- An action that happens at once, which is a `Btn`.

A mark at its limit is drawn disabled and its tooltip says why; the screen
also says the limit in words.

### *Inference* (added for priority routing)

The plans and the order of providers are read in one panel (`InferencePanel`,
from the bar on every page) and changed on one page (Settings › *Inference*,
tabs *Usage* and *Order*). No other screen draws a plan meter or a usage panel
of its own. The word for a source of models is "provider", never "AI".

### `Chart` (added for F7's Usage section)

What it is: a row of vertical bars, each labelled directly underneath with its
own name and value, and tipped with the same.

When to use it: the one place a series of numbers is easier to read as a shape
than as a list, where the parts are not days (a day series is a `DayChart`).

What it must not be used for:

- A trend over time inside a row: that is `Spark`.
- Progress towards a total: that is `Meter` or `Segments`.
- Two series in one chart: two charts, each with its own labels. There is no
  legend, so a second series could not be told apart without colour, and
  colour here means status.

Its length: a chart never draws more bars than leave room for their labels.
A series whose length the caller does not bound (one bar per project or work
item) passes a `limit`: the first `limit - 1` bars are drawn and the rest fold
into one last bar, "N more", carrying their total. The list beside the chart
still has every entry. A series bounded by its own nature (the days of a
window) may draw every bar. A bar's slot is never wider than `Chart.maxSlot`:
a chart with few bars keeps them that wide from the start of the row, so one
bar is never a block across the page.

Its colour: a single series is `fg`. A bar whose value *is* a status takes that
status's colour, and never more than `ok`, `warn` and `err` — never `accent`,
never a fourth hue. A bar with no status is `fg` in both themes.

Its numbers: every bar carries its own label and value as text, so the shape is
never the only way to read the chart, and text scaled up wraps under the bar
rather than being clipped.

### `ShareWeek` (added for the provider daily share)

What it is: how a plan's window is spread over its days — one slot for each
day, the amount above, the bar and its label under it, with today's share as a
line across today's bar.

When to use it: only for a plan's own days, where today has a share and later
days are still to come. A day series of tokens is a `DayChart`: it carries no
limit line and no days to come, and its bars are sized for a whole page.

Its marks: a bar is `muted`, today's is `accent`, and a day to come is a dashed
outline in `muted`, with its amount beginning with `~`. The tallest of the
values and the limit fills `Sizes.shareWeek`, half of `Chart.height`. All the
amounts stand on one line, so the limit line never crosses a number. Where a
slot has no room for its words, the amounts are dropped and the day's tooltip
says them in full.

### A `PrCard`'s merge replacement (added for the factory queue)

What it is: `PrActions.mergeFirst`, one labelled replacement for a `PrCard`'s
Merge — the need whose merge lands first, named, and the control that opens
that item.

When to use it: a pull request whose recorded base is another item's branch,
so merging it here would land the work under a branch that has not merged
itself. The card then draws the replacement *instead of* Merge: "Merge *need*
first", opening the need's thread.

What it must not be used for:

- A merge this build simply cannot perform yet, which is a disabled Merge with
  `mergeNote` saying what supplies it (§7), or a merge that needs confirming,
  which is `merge`.
- Anything other than a merge. A second action beside Merge is another field on
  `PrActions`, never a relabelled merge.

Its one primary: Review stays the card's single primary. The replacement is a
plain `Btn`, and Merge is not drawn beside it.

### The worker rack folds (added for the Floor's rack collapse)

What it is: the Floor's workers as one summary line that opens into the rack,
with the parked workers in a group of their own that is closed until it is
opened.

Anatomy: the line is a chevron, the label in `bodyStrong` and the summary in
`small` `muted`, on a `Press` with a tooltip that says what it does ("Show the
workers", "Hide the workers"). Opened, the order is the lanes in number
order — each one row of its number, its title, the words and its age, with a
worker's progress and children under it — then the workers with no lane as
cards, then the parked group: a `Press` line, a chevron and
"31 parked" in `small` `muted`, and under it one line for each parked worker,
the role in `fg` and the item in `muted`, most relevant first — the ones whose
item needs the person, then the most recently active. Only a parked worker
whose item needs the person has a dot and a word beside its line.

Its tokens: `Sizes.iconRow` for the rack's chevron and `Sizes.iconInline` for
the parked group's, `Space.s4`–`s12` between the parts, `Radii.control` and
`Ember.hover` for a pressed line, `Sizes.row` for the height of a line and
`Sizes.touch` below `Layout.narrow`. Nothing in it moves: a running worker is
its dot, its tint and the summary's count, not a running bar for each card.

Its states: **closed** (the line alone, no taller than a row), **open**,
**parked group open**, and **focused** (the `Press` ring on each line). A rack
with no workers, lanes or parked says so in words when open. The Floor does not
draw the rack at all in its loading, error and unavailable states.

What it must not be used for:

- Hiding the only route to an action. A parked worker's line opens its
  transcript, as a running worker's card does, and its children line is
  reachable under it.
- A count that the model does not hold. The summary's facts come from the
  rack's own model (`RackSummary`); the kit draws the line and decides nothing.

### A worker card's children disclosure (added for factory subagents)

What it is: one line under a worker slot's progress rows that says what the
worker's children are — "3 subagents: 2 running · 1 done", or the bridge's own
reason its report is held back, "Waiting for 2 subagents to finish" — and, on
opening, one compact row per child.

Anatomy: a chevron and the line, in `monoSmall` `muted`, on a `Press` that
toggles it; then, while open, a `RackChildData` row per child — its label in
`small` `fg` and its status word in its tint on the first line, its model in
`monoSmall` `faint` and its headline in `monoSmall` `muted` on the second. A
child row that opens its transcript is a `Press`; one that cannot is the same
row with no `onTap`.

Its tokens: `Space.s4`/`s6` between the parts, `Sizes.iconInline` for the
chevron, `Radii.control` for the hover fill, and `Ember.hover` for it. The
status word takes `active` while running, `ok` when done, `err` when failed,
and `muted` for cancelled or a status this build does not know. Nothing else
on the row is coloured.

Its states: **closed** (the line alone, the card the height it always was),
**open** (the rows below it), and **focused** (the `Press` ring on the line,
and on each row in turn). The line is drawn as plain text when the caller
passes no toggle, so a card that cannot open them still says how many there
are.

What it must not be used for:

- Hiding the only route to an action. A disclosure may hide the rows, never the
  worker's own transcript, the copy-TUI command, or anything else the card is
  the only way to reach. Opening a child is an extra, and its rows are always
  reachable from the worker's own card.
- Anything that is not a short list of one worker's children. A list whose
  order the caller does not own is `Rows`; a tree of nested things is the
  sidebar's (`NavRow`).
- Children as workers. A child never becomes a `RackSlotData` of its own and
  never changes a lane's fill.

### `OrderList`'s state, *Next* and the add sheet (added for provider lists)

A row's state line says how full its provider is now, in words from the
daemon's pool choice (`Full until …`, `No lane free`, `82% used, kept for high
priority`). It wraps to two lines at most, and the title and model stay on one
line each with an ellipsis. *Next* is the kit's `Pill` and is also in the row's
semantics label. *Add to this list* is one press that opens `showOrderSheet`
(`app/lib/src/ui/settings/order_add_sheet.dart`): a `Sheet` titled "Add to High"
or the row's provider when editing, the providers as `Rows` (one chosen, one
listed or with a problem taking no press), then a model `Menu` and an effort
`Menu`. Its confirm is disabled until a provider and a model are chosen.

### `TimeTrack` (added for the Floor's attention list)

What it is: one row of an item's time by kind on a shared axis — a span for
each stretch of the item's time, coloured by what it was spent on, with a now
line. Every span carries one label in words, which is its tip and its name for
assistive technology.

When to use it: an item's timeline, in the item's own panel and in the Floor's
Timeline view (floor-attention D8). The spans come from the bridge's timeline
route, so the Studio draws what the journal records and never infers a span
from the gaps between timestamps.

Its kinds and their tokens: `working` is `active`, `reviewing` `fg`,
`checks` `muted`, `person` `warn` hatched, `lost` `err` hatched, `queued` a
dashed `faint` line at mid-height, and `merged` a diamond in `ok` at its start.
No kind is filled in `accent`, which is the now line's own colour: a span that
shared it would erase the line drawn across it. `fg` is the palette's neutral
data mark, as `Chart`'s emphasised bar uses it.
The hatching is a painted stripe, in the track's own ground, so it needs no
image and no second colour. The track's ground is `surface`, with a `border`
hairline and `Radii.bar`. Its height is `Sizes.track` and a span is never
narrower than `Sizes.span`, so a short step stays visible on a range of hours.

What it must not be used for:

- A progress bar, which is `Segments` (steps done) or `Meter` (capacity).
  A track says where time went, not how much of something is finished.
- A chart of counts, which is `Chart`. A track's axis is time, and its spans
  never overlap.
- A range the person can pan or zoom. The range belongs to the caller — a
  range control, not a gesture — so a track never scrolls a page sideways and
  never needs a pinch (§4, D10).

### `SuggestionMenu` (added for the composer)

What it is: the list a text field opens at the caret while the person is
typing — a command after `/`, a file after `@` — with the selected row filled
in `selected`, a mono title and one muted line under it.

When to use it: a field that offers completions as it is typed, so far only a
thread's `Composer`. The caller owns the text and the selection, and the
component reports a move, a choice and a dismissal. It holds one piece of state
of its own: the scroll that keeps the selected row visible.

Its behaviour: the list holds no keyboard state. It draws the `selected` row it
is given and reports a move, a choice and a dismissal through `onMove`,
`onChoose` and `onCancel`, so the field that owns the text owns the selection.

The field keeps the keyboard, and what it forwards is the whole of the
component's keyboard behaviour: the composer draws the list above the field and
forwards arrow down, arrow up, Enter and Escape to those three callbacks, so the
keystroke that opened the list and every one after it still reaches the field.
The list is wrapped where it cannot take focus (`Focus(canRequestFocus: false,
descendantsAreFocusable: false)`), which is what makes that forwarding the
arrangement that runs — and it is the only one that works, because a list that
took focus would stop the person typing the word it is completing mid-word.

Arrow down and arrow up move the selection and wrap at the ends; when the list
is taller than eight rows it scrolls the least it can so the selected row stays
visible, so Enter never chooses a row the person cannot see. Enter chooses the
selected row; Escape closes it. A pointer may choose any row, so the list is
never keyboard-only. An empty list is the words `No matches` in `small`
`muted`, never an empty bordered box; a list still being read says `Loading…`
instead, because "no matches" is a fact about a list that was read.

The component also listens for those three keys itself, for a caller with no
field to forward from; the kit's own tests drive it that way. In the `Composer`
row above — its only use — that path is never taken.

What it must not be used for:

- A menu of actions from a page control, which is `Menu`: that is a button's
  popover, not something the keyboard opens mid-sentence.
- A list whose rows are not text completions. A chosen row inserts or runs
  something in the field it belongs to; anything else is `Rows`.
- A picker of a value the field already holds. A suggestion list never
  re-selects what is already written.

### The top bar above every page (added for the unified Studio bar)

At and above `Layout.narrow` the shell draws one `StudioBar` across the whole
window, above the sidebar (`docs/studio-top-bar/feature-spec.md`). It is built
once: going from place to place changes its title, facts and actions and
leaves the search and the fixed group where they are.

A page supplies only its title path, facts and actions. It calls the
`TopBarScope`'s bar, as `PageBody` does, which on a wide window is a
`PageBarEntry`: it draws nothing and registers a `PageBarData` under the
page's own key, and the bar hears of it after the frame, so nothing is set
during a build and one page's title is never drawn over another. A page drawn
inside another whose bar shows is wrapped in `PageBarScope.muted`.

A place's facts show only while nothing is open in it; with something open, the
path names it ("Work / Restack after the rebase") and only its facts show. A
list's own controls stay at the head of the list. A page's content header (a
work item's title, chip, stage line and buttons) stays in the page. The work
item's ID and branch are not drawn on the page: the `⋯` menu offers *Copy ID*
and *Copy branch name* instead.

Room is measured in the text's own units, and the bar's parts give way in this
order: facts, the name beside the mark, today's spend beside a provider warning
(below `Layout.barWarningAndSpend`), the warning's words (below `Layout.page`), today's spend (below `Layout.medium`), the word *New* (below `Layout.barNewLabel`), the search field
(an icon below `Layout.barSearchIcon`), and the title's last part, shortened
with its full text as a tooltip. Actions that do not fit, and any past the
first two below `Layout.medium`, move into a `⋯`. The bar is one navigation
landmark, the title is the page's heading, and focus goes through it left to
right before the sidebar and the page.

Below `Layout.narrow` nothing changes: each page draws its own `TopBar` or
large title, with the shell's `GaugeButton` beside its *New*. On a
conversation's page — a thread, or a talk with Marshal — the first row has
Back, its title and the gauge's icon alone, with no search and no *New*, and a
page has one way back.

The bar's *New* is one `SplitBtn` with two choices: **New thread** ("Talk a
feature through with Marshal") and **New agent** ("A coding agent working in a
project"). The main part starts an agent on the Agents pages and a thread
everywhere else; `⌘N` does the same, and the palette lists both.

Below `Layout.narrow` every page's *New* is a `NewButton`: one plus, drawn as
the buttons beside it are, that opens *New thread*, *New agent* and **New work
item** ("Hand a plan to the factory"), the page's own default first. It is the
last control on the title's row, never on a row of its own, so a page draws no
second New and no separate work item button. On Marshal's pages New starts a
thread at once through a `NewDirect`: *New thread* with its words on Factory
watch and the list of threads, and a plus on a thread, an earlier talk and a
thread's documents; a thread not started yet has none. Its words give way to
the plus before the title loses `Space.s32 * 4` of room. Neither form sends
anything until the first message. *New work item*, wherever it is asked for,
opens the work item form in a sheet until the form is retired. A `Menu` whose
anchor is an icon button says so (`icon: true`), and `TopBar` keeps it on the
title's row as it does an `IconBtn`. A phone's bar holds no other kind of
button beside its title: a project page's *Search past work* and *Review
harness friction* are there one `⋯` menu, *Project actions*. On Marshal's
phone pages the shell's gauge button is `iconOnly`: its warning is a dot in
its colour and the tooltip, not a pill of words beside the title.

What it must not be used for:

- A second heading inside a page's scrolling content when a `TopBarScope` is
  above it. The page title is the bar's title.
- A page's own bar drawn beside the shell's. There is one bar per screen, and
  the page contributes to it.

### Documents and the card that approves plans (added for Marshal threads)

A thread with Marshal writes a spec and plans, and a person reads them beside
the talk, comments on them and approves them (`docs/marshal-threads/`, T21 to
T29).

- **`DocumentPanel`** takes blocks, not a document: the screen's model cuts the
  Markdown, finds what changed and keeps the comments. It draws each block with
  `Narration`, so no second Markdown renderer exists. The documents stand beside
  a talk while the page has room for both at `Layout.documentsMin` or more;
  narrower, a row at the top of the thread ("Spec and 3 plans") opens them as a
  page.
- **`PlansCard`** is not an `AskCard`: it is read and pressed in one place, the
  thread, and its press starts work. Elsewhere (Now) the thread is listed with
  one *Review* that opens it. The card draws what it is given and guards the
  press itself; it must not be used for anything a second press could undo.
  Its `details` are the screen's own kit widgets, drawn under the notes and
  above the buttons: what a person looks at or sets before pressing. A change
  made there changes the card, so the buttons ignore presses again for a
  moment.

What they must not be used for: `DocumentPanel` for a file or a diff, which are
`OutputBlock`'s and `DiffView`'s; `PlansCard` for an agent's question or
approval, which is an `AskCard`.

### `PicturePair` (added for the work item's pictures)

What it is: two captioned pictures, the before and after of a screen a round
rendered, or one approved picture on its own (pictures P5).

- **Layout.** Side by side from `Layout.narrow` up, one above the other below
  it. A side with no picture at all is passed as null and left out, which is
  how a new screen with no before is drawn.
- **States.** Each side takes a `PictureTile` holding its bytes, or its loading,
  missing or failed state; a failed side offers *Try again* and a missing side
  says so rather than drawing an empty frame.
- **Full size.** A press on a picture opens it alone in a `Sheet`.
- **Label.** The pair carries one semantic label naming what was rendered: the
  screen, the state, the width and the theme — "work item, ready, 390, dark".

When to use it: the work item's Pictures part, or any surface showing a
before-and-after pair of rendered screens.

What it must not be used for:

- Comparing pictures automatically, or annotating differences: the pair only
  shows them.
- Two unrelated pictures: a pair says what changed between its two sides.

### A work item's rounds and workers (added for the work item's Overview)

The Overview says where an item's time went and who did what
(`docs/work-item-overview/`, O5 and O6).

- **`PhaseBar`** is one round's own shares. It is not a `TimeTrack` (one item's
  time on an axis shared with others) nor `Segments` or `Meter` (progress
  towards a total): a round has no total to reach. Waiting on a person is not a
  phase of work, so the bar leaves it out and the screen names it apart.
- **`WorkerLine`** is not a `WorkRow`, which is about a work item, nor a row of
  `Rows`, which has no status mark.

### A row that moves (added for merging)

A merged item leaves *Ready to merge* for *Merged today*. `RowMotion` is the one
piece that draws it, so the list closes up smoothly instead of jumping, and
`Announcer` says it once however many places draw the item. Neither chooses
when: the factory store times the steps.

### Motion in lists and panes (added for the shell's polish)

What it is: the pieces that move when a list, a group or a pane changes, so
that a screen says what changed and draws nothing of its own.

- **`RowChanges`** is kept by the state that draws a list. Each draw it is
  given every row, in groups (`MotionGroup`) or alone (`MotionRow`), each with
  a key that stays the same while it is the same thing, and it answers with the
  widgets to draw. A row that is new opens, a row that has gone closes up
  where it was, and a row whose group changed does both. A folded group still
  lists its rows, so folding adds and removes none.
- **Its limits.** Nothing moves on the first draw, out of a list with no rows,
  when the `scope` the caller passes differs (filters, grouping, which hosts
  answer), while the caller says the data is `still` (stale, or not read), or
  when more than four rows come and go at once. Rows that only change order do
  not move.
- **Cost.** A row holds a controller only while it moves. In a lazy list a
  group of more than 30 rows opens at once rather than as one block, so its
  rows are still built as they are seen.
- **Keys.** A key only one copy of a row may carry (a `GlobalKey` to scroll
  to) goes on through `MotionRow.wrap`, which the copy that is leaving does
  not have.

When to use it: a list of things that come and go by themselves, such as work,
asks, threads and pull requests.

What it must not be used for:

- A transcript or a log, which grows at its end and keeps its scroll there.
  A conversation uses `Arrive`, which moves no other row.
- A list a person is editing or searching, where each keystroke replaces it.
- Arrivals that must be noticed: motion is never the only sign of a change.
  The words, the count or the `Announcer` say it.

`FadeOnChange` is for a change in place (a mark, a number, the page a
selection shows). It fades in only, so there are never two of anything. It is
not for loading giving way to content, which is a first load, nor for text that
changes while it is being read, such as streaming output.

### `FactList` and `TickRow` (added for removing a project)

`FactList` is a handful of short facts about what an action will do: each is a
muted word in a fixed column (`Sizes.propertyLabel`, 120 wide) and what it
stands for in `fg` beside it, wrapping as far as it needs. It is for a
confirmation or a summary that says what will happen, not for the properties of
an object, which are `PropertyList`. Neither has a variant: a fact has no
value, tone, link or note, and a list that needs one is a `PropertyList`.

`TickRow` is a single tick box with its label and, under it, what ticking it
does. It is an on-or-off choice in a confirmation or a form that confirms, where
`Toggle` is a setting's rule and `ChoiceRow` is a value that can inherit. Its
mark is `ChoiceMark` and its whole row takes the press, so the label is part of
the target; with no `onChanged` it is drawn disabled.

### `Peek` (added for a quick outline of a work item)

What it is: a bubble with more than a line to say about the row beneath the
pointer, built on `RawTooltip` beside `Tip`. It opens after the same 500 ms
hover, takes no pointer events, stays inside the window and gives way to a
`Tip` inside its target. The bubble is `Layout.peek` wide, or the window less
`Space.s8` each side, and is clipped to the window.

When to use it: several facts about a row, not a control — today the work
item's outline on Work and Now. It opens beside a row in Work's narrow column
and under a wide row, or above it when only that side has room.

What it must not be used for:

- A control's name or consequence. That is a `Tip`.
- Anything a click inside the bubble should reach: it lets pointer events pass
  through, and what it shows is a fact the row's page already holds.

### Accounts (added for team accounts)

The accounts of an external agent (`docs/team-accounts/`) are people's
sign-ins, and a list of them is not `Rows`: each has a face, a week's usage and
sometimes a button.

- **`AccountRow`** and **`ActionRow`** stand in a `Box.flush` with a `Hairline`
  between rows. A sign-in that is missing says so in words and in `warn`, never
  by colour alone, and its usage is left out rather than drawn as empty.
- **`Menu(sheetTitle:)`** (and `ComposerPick.sheetTitle`) opens the choices in
  a titled `Sheet` below `Layout.narrow`, for a pick whose explanations a
  person compares, such as who runs a piece of work.
- **`PageBody(parentLabel:, onParent:)`** is a page opened from another in the
  same place: a wide window names the way back in the bar's path, and a phone
  draws Back.

### `GroupCard` (added for model groups)

One model sold by several providers (model groups G1). Each provider is a row
with its provider name, the model reference in mono, what is left of today's
share as a bar in `muted` with its words, and the note or *Next turn* at the
right. The bar carries no warning colour: little left at one provider is not a
fault while another has room. Full-speed lanes are short blocks, `active` when
busy. A build that moved says so in `warn` under its row, with *Keep it* as a
button and *Remove it* quiet. One switch shares the work and takes its tooltip.

Below `Layout.narrow` the bar and its words go under the names; the note stays
at the top right. It is not for a provider's plan (`ProviderBlock`) nor for an
order (`OrderList`).
### The Factory watch box (added for the Marshal page)

- **`WatchBox`** is the one box above the Marshal page's list that opens in
  place. The border is `attention` while there is a question and `border`
  otherwise. The title and the arrow are two controls, each 44 high on a phone:
  the title's tap opens the conversation, and the arrow's tooltip is "Show
  updates" or "Hide updates" and says the same to assistive technology. It
  opens with the motion of `row_motion.dart`, and at once under Reduce Motion.
- While closed it shows the question under its line, in `warn`. While open its
  `child` is drawn under the header: the question, its answers, the updates and
  the message field. A part with nothing to show is left out.

## 11. Enforcement

These tests live in `app/test/` and run in CI. Each reads the source or the
widget tree; none needs a daemon.

| Test | Fails when |
|---|---|
| `design_rules_test.dart` · `colours come from tokens` | A file under `ui/` other than `tokens.dart` contains a colour literal or a named Material colour |
| · `text styles come from tokens` | A file under `ui/` other than `tokens.dart` constructs a text style or names a font size, weight or family |
| · `spacing is on the scale` | A padding, gap or box size under `ui/` uses a number that is not on the spacing, size or layout scales |
| · `radii are on the scale` | A radius is not one of the four |
| · `screens use the kit` | A file under `ui/` outside `kit/` and `tokens.dart` imports Material or Cupertino |
| · `kit components do not fetch` | A file under `ui/kit/` imports `model/` or `client/` |
| · `terminal colours stay in the terminal widget` | `termBlue`, `termMagenta` or `termCyan` is used under `ui/` outside `tokens.dart` and `terminal_view.dart` |
| · `text is cut only by CutText` | `TextOverflow.ellipsis` or `TextOverflow.fade` appears under `ui/` outside `kit/cut_text.dart` |
| `tooltips_test.dart` | Any screen, pumped with fixture data at each width, contains an icon-only control, dot, chip icon or strip without a tooltip, cut text with no tooltip above it, a disabled button with no reason, or an age without its exact time |
| `states_test.dart` | A registered screen lacks a case for loading, empty, stale, error, unavailable or unauthorized |
| `contrast_test.dart` | A token pair in §2 falls below its ratio in either theme |
| `gallery_test.dart` | A kit component is missing from the gallery, a section's picture differs in light or dark, or a picture belongs to no section |
| `overflow_test.dart` | Any screen overflows or scrolls sideways at 390, 800 or 1440 wide, or at text scale 2 |

The tests are deliberately blunt. A blunt rule a contributor cannot argue
with is the point: the answer to "the test is in my way" is §10.

## 12. For an agent working in `app/`

Read this document before changing anything under `app/lib/src/ui/`. Then:

- Build screens only from the kit. Do not import Material or Cupertino in a
  screen.
- Do not write a colour, a size, a weight, a radius or a spacing number that
  is not in §2–§4.
- Reuse `AskCard`, `PrCard`, `ThreadRow` and `StateMessage` wherever their
  subject appears. Do not draw a second version.
- Give every unlabelled control a tooltip.
- Handle every state in §7 and add the test.
- If the kit lacks what you need, do §10. Do not improvise.
- Run the tests in §11 before saying the work is done.
