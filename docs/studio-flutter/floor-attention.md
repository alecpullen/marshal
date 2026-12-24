# The Floor as an attention list

Status: design, 2026-12-12. Plans 28–32 (see Order).
Authored against `main` at `a734260d`.
Builds on the [factory legibility design](factory-legibility.md) (draft PR
#250; the link resolves once it merges) and amends the [Factory Floor redesign](factory-floor.md) §3.

Prototype: the canvas "Factory floor — alternative layouts", its artboards
*Prototype* (desktop) and *Phone* (390 wide). The four layouts it was chosen from are on the same canvas.

## Why

On the morning of 2026-12-12 four work items on strix stopped between 03:35
and 04:55 and stayed stopped until someone looked, about eight hours later:

- Two waited on a restack that could not run, and one of them could not be
  moved by any command (fixed in PR #295).
- One waited on a question from its reviewer.
- One had a reviewer report rejected with a message that hid why.

In total about 26 hours of item time were lost overnight. The Floor showed all
four, but as cards in their pipeline stations: Implement and Review. A card
that has been stuck for eight hours looks the same as one that started a minute
ago, two stations away from a card that is moving. Answering "what needs me,
what is moving, what is stuck, and for how long" meant reading every card.

The legibility design makes each item explain itself once it is open. This
design is about the step before: seeing, across every item at once, which ones
to open.

## Principles

- **Sort by who has the next move, not by stage.**
  - Stage is a fact about the item, so every row still shows it.
  - Who is waiting on whom is what a person acts on, so it orders the page.
- **Time in state is first-class.**
  - Every row says how long the item has been where it is.
  - The timeline shows where an item's hours went.
- **The bridge decides, the Studio words it.**
  - Who an item waits on, since when, and the spans of its timeline are
    derived in Go from the journal and the scheduler's own rules, and served
    as structured fields (legibility principle 2).
  - The Studio never infers them from history prose or from gaps between
    timestamps.
- **Phone first for asks.**
  - A stopped item is most often met on a phone, through a notification.
  - Answering it must take no more than opening it and pressing its action,
    at any width and by touch alone (D10).
- **One item surface.**
  - The same item content opens as a modal over the list, or pinned to the
    side.
  - It reuses the work item page's parts (stop cards, Now, activity) rather
    than drawing a second version of them.

## Decisions

### D1. The attention list is the Floor's default

- The Floor opens on a list of every open work item and today's merged ones,
  grouped by who has the next move (D3).
- It replaces the assembly line (five `PipelineBay` stations of `OrderCard`s)
  as the default. The assembly line's grouping survives as the *Stage* grouping
  (D4); the bays and cards leave the Floor.
- The Floor's views become **List · Timeline · Queue**:
  - *List* is this list.
  - *Timeline* is D8.
  - *Queue* is today's queue view (ranking, the order graph and the lanes),
    unchanged.
- The worker rack, the approval asks and the Factory health block keep their
  places above or below the list.

### D2. Who an item waits on, served

`contract.FactoryItemStatus` (legibility D1) gains two fields:

| Field | Meaning |
|---|---|
| `waitingOn` | Who has the next move, from a closed vocabulary: `person`, `worker`, `checks`, `forge`, `need`, `lane`, `none`. |
| `waitingSince` | When the item started waiting on that party. |

- `person`: the item holds a decision a person must clear (a question, an
  approval, a stop card).
- `worker`: an effect is running.
- `checks`: the delivery pull request is published and the item waits on CI.
- `forge`: observations are paused or failing (legibility D8's failing items).
- `need` and `lane`: the scheduler's own waiting reasons for a queued item,
  the same ones the queue route already serves.
- `none`: merged, closed or draft.

The rule lives beside the scheduler's queue reasons, so the list and the queue
can never disagree about why an item waits.

### D3. The rows

One table per group, under the group's heading and count. A row is:

- **Item**: the title, and under it the programme, the item's position in it
  and its pull request number.
- **Stage**: a compact `StageStrip`.
- **Now**: one sentence.
  - With a decision, it is the stop card's title (legibility D3), or the
    question itself for a question.
  - Otherwise it is the current step in words, as Now's *Step* row words it
    (legibility D6).
- **For**: time since `waitingSince`. It is in `warn` when the item waits on a
  person.
- **Action**:
  - An item waiting on a person shows its stop card's primary action as the
    row's one button ("Answer", "Retry", "Review plans").
  - The button opens the item (D5) at its `AskCard`. It never acts from the
    row: the `AskCard` stays the only way an ask is shown.
  - Other rows show an open control with a tooltip.

Groups, in this order, each left out when empty:

1. **Waiting on you**, with the oldest wait first.
2. **Agents working**.
3. **Waiting on checks**, including `forge`, which reads "GitHub unreachable"
   in its Now cell.
4. **Queued**: `need` and `lane`, in rank order. The Now cell says what each
   waits for, by name.
5. **Merged today**, folded.

### D4. Groupings

The list has a *Group by* control with three options. The choice is remembered
per browser.

- **Waiting on** (default): D3.
- **Programme**: one group per submission (`FactorySubmissionRef`), in the
  order the queue ranks their first open item. Items without a submission
  fall into *Other work items*. A programme's heading carries:
  - a `Segments` bar of every item in the submission, in position order,
    merged ones included, each coloured by its waiting party;
  - "{merged} of {size} merged";
  - a blocker line when an item waiting on a person has dependents in the same
    submission: "Blocked on you: {title} holds {n} more".
- **Stage**: Plan, Implement, Checks, Review, Ready, then *Queued* and
  *Merged today*. This is the old assembly line as groups.

The rows are the same in every grouping.

### D5. The item opens as a modal

- Clicking a row opens the item in a `Sheet`.
  - It is shown with `Sheet.showLive` because it holds live state
    (design-system §7).
  - Below `Layout.narrow` it is a bottom sheet.
- Its header is the item's status word in its colour, the title, the
  programme line, a **Pin to side** control (D6) and Close.
- The body has two columns on wide layouts and one on narrow ones:
  - **Left**:
    - the `StageStrip` with words;
    - the stop cards;
    - Now (legibility D6);
    - the actions: Open transcript, `TuiAttachBtn` and the pull request;
    - the item's timeline (D7);
    - *Needs and needed by*: each a row that swaps the modal to that item.
  - **Right**: the latest activity in sentences (legibility D7), newest first.
- An *Open full page* link goes to the work item screen, which keeps the tabs:
  plan, specification, settings and diff.
- The modal replaces `FloorInspector`, the right-hand Station Inspector
  drawer.

### D6. Pin to side

- **Pin to side** docks the same content as a panel on the right of the Floor,
  where the inspector was, in one column.
- **Pop out** returns it to a modal.
- While pinned:
  - clicking another row swaps the panel to that item, and the list stays
    usable beside it;
  - switching to the Timeline view keeps the panel.
- The pinned state is remembered per browser. It is not offered below
  `Layout.medium`: a narrower Floor has no side to pin to.

### D7. An item's timeline, served

A new route, `GET /api/factory/items/{id}/timeline?since=`, answers the item's
spans since a time (default twelve hours). Each span has:

- a `kind` from a closed vocabulary;
- a start and an end (the end is empty while the span is open);
- the effect or decision it came from.

| `kind` | Span |
|---|---|
| `working` | An implement, resume, restack, seed, publish or create_pr effect, from its `createdAt` to its `effect_completed` event. |
| `reviewing` | A review effect, the same way. |
| `checks` | From a publish to the next effect, while the item waits on CI. |
| `person` | From a decision a person must clear, to the answer, approval or retry that cleared it. |
| `lost` | An effect whose outcome is uncertain, or a `recovery` decision: the factory could not tell what happened. |
| `queued` | Before the first spawn, while the item waits on a need or a lane. |

Rules:

- Spans come only from what the journal records.
  - A gap the journal cannot account for is served as no span, never guessed.
  - If the journal does not record when an item started waiting on checks,
    the plan adds that event first.
- The route also serves totals per kind over the range. The modal shows them
  as chips: "1h 06m working · 20m waiting on you · 8h 25m lost".
- The Floor's health line (D9) sums `lost` across items.

### D8. The Timeline view

- *Timeline* draws every open item, and those merged in the range, as rows on
  one time axis, grouped by programme.
- It has a now line, a 2 h / 12 h / 3 d range control and a legend.
- Clicking a row opens the item (D5), or swaps the pinned panel (D6).
- Its data is D7's route, one request per visible item.
  - It is refreshed on the Floor's existing poll.
  - Closed spans are cached by end time, so a refresh fetches only open spans.

The kit gains one component under design-system §10: **`TimeTrack`**.

- It is one row's spans on a time axis: a fill per kind and a now line.
- `person` and `lost` are hatched as well as coloured, so the kinds differ by
  more than hue.
- Every span has a tooltip with its kind in words, its times and its effect.
- It is used for an item's time on the Floor's timeline and in the item modal.
- It is not a chart of quantities (that is `Chart`), and not a plan's tasks
  (that is `TaskGraph`).

### D9. The health line

- Under the Floor's header, one line that is always present:
  - the scheduler's state;
  - lanes busy out of lanes;
  - how many items are `lost` now;
  - lost time over the last twelve hours, linked to the Timeline view.
- Legibility D10's attention counts ("{n} need you · …") stay in the
  `TelemetryBar` subtitle.
- The Factory health block (legibility D8) is unchanged. It still appears only
  when something is wrong, and the line adds no second copy of its rows.

### D10. Narrow screens and touch

The Floor must work on a phone held in one hand. That is how a person most
often meets a stopped item away from the desk: through legibility D10's
notification. The design system's rules apply throughout:

- the 44 target below `Layout.narrow`;
- `Press` for anything clickable;
- no sideways scroll at 390, 800 or 1440 wide, or at text scale 2
  (`overflow_test.dart`).

This decision says what each part becomes.

**Widths.** Wide is `Layout.medium` and up; medium is from `Layout.narrow` to
`Layout.medium`; narrow is below `Layout.narrow`.

**The list.**

- *Wide*: the table of D3.
- *Medium*: the Stage column folds into the Item cell, as a compact
  `StageStrip` under the title. The other columns stay.
- *Narrow*: no table. Each item is one full-width row, a `Surface` with a tap,
  that reads top to bottom:
  1. the status dot and word, with *For* at the right;
  2. the title, up to two lines;
  3. the programme line;
  4. the Now sentence, up to two lines, ending in an ellipsis;
  5. the compact `StageStrip`.
- An item waiting on a person also carries its action as a full-width button
  at the foot of the row.
- The whole row opens the item, and every target is at least 44 tall.

**The groups.**

- On narrow, *Waiting on you* and *Agents working* start open. The other
  groups start folded, with their counts in the heading, so the first screen
  is about what needs the person.
- A folded group opens with one tap on its heading.
- The *Group by* control stays three segments, each 44 tall.
- A programme's `Segments` bar sits full width under its heading, and the
  blocker line wraps.

**The views.**

- List, Timeline and Queue stay `Tabs`. Below `Layout.narrow` they sit under
  the compact top bar that replaces the rail (design-system, Navigation).
- The health line (D9) wraps. On narrow it shows the scheduler as a dot with
  its word, lost-now, lost-in-twelve-hours and the Timeline link, in that
  order.

**The item sheet.**

- Below `Layout.narrow` the item opens as a full-height bottom `Sheet`, in one
  column, in this order:
  1. the status, the title and the programme line;
  2. the stop cards (the ask comes first, so the reason the person opened it
     is on the first screen);
  3. Now;
  4. the actions, wrapped, each at least 44 tall;
  5. the timeline;
  6. *Needs and needed by*;
  7. the latest five activity rows, with *Show all*.
- It closes by its Close button. A swipe down on its handle also closes it,
  but never only by swiping.
- *Open in TUI* copies the `marshal attach` command, as `TuiAttachBtn` already
  does where no terminal can open.
- *Pin to side* is not offered below `Layout.medium` (D6).

**The timeline.**

- On narrow each Timeline row stacks: the item's short title on its own line,
  then a full-width `TimeTrack`. The label column of the wide layout is
  dropped.
- The range control (2 h / 12 h / 3 d) is the only way to change the time
  scale. There is no horizontal scroll and no pinch zoom, so the overflow
  rule holds.
- A span keeps at least 4 pixels of width, so a short step stays visible.
- Tapping the title opens the item.

**Touch, not hover.**

- Nothing is reachable by hover alone.
- A `TimeTrack` span's details (kind, times and effect) open in a `Tip` on tap
  as well as on hover. The same goes for a `Dot`'s status word and for the
  exact time behind a *For* age.
- `Tip` today appears only after a hover. Opening it on tap is a kit change
  under design-system §10, made in the `TimeTrack` plan:
  - a tap on its target opens it;
  - a tap anywhere else closes it;
  - on a target that already acts on a tap, a long press opens it instead.
- Nothing needs a drag. The Queue view's ranking already moves by its arrows
  (`RankedList`).

**Arriving from a notification.**

- `/floor?item=<id>` opens the Floor with that item's sheet open, on any
  width.
- Legibility D10's notification should point here instead of
  `/thread/<host>/<itemId>`. Then a tap on a phone notification lands on the
  ask, one tap from answering it.

**Tests.**

- The list (each grouping), the item sheet and the Timeline view are
  registered in `app/test/support/screens.dart`, with fixture data for every
  state.
- They pass `overflow_test.dart` at 390, 800 and 1440 wide and at text
  scale 2.
- The gallery gains narrow goldens of the row and of the sheet.

## Not in this design

- Acting from a row without opening the item. Batch actions stay out, as in
  legibility.
- Changing the Queue view, its ranking or the order graph.
- A cross-host merged list. The list reads the Floor's host as the Floor does
  today; federation is the Studio's existing host merge.
- Timelines older than three days, or exporting them.
- Cost per item. The usage route reports by project, role and day, not by
  item.

## Order

Plans in [`plans/`](plans/README.md), rows 28–32. The app plans run after
legibility plans 3 and 5, which are queued now:

- D5's modal reuses legibility 3's Now panel and D7 activity sentences.
- D3's Now cell reuses legibility 2's stop-card titles.
- Legibility 5 renames "work order" to "work item".

| Plan | Runs after |
|---|---|
| [1. Who an item waits on, and its timeline (Go)](plans/2026-12-12-floor-attention-1-waiting-and-timeline-plan.md) | Legibility 1 (merged) |
| [2. `TimeTrack`, and tips that open on tap](plans/2026-12-12-floor-attention-2-timetrack-and-tap-tips-plan.md) | Nothing; may run beside 1 |
| [3. The attention list, its groupings and the health line](plans/2026-12-12-floor-attention-3-attention-list-plan.md) | 1, 2, legibility 3 and 5 |
| [4. The item modal, pin to side, the narrow sheet and `/floor?item=`](plans/2026-12-12-floor-attention-4-item-modal-and-pin-plan.md) | 3 |
| [5. The Timeline view, and the assembly line's retirement](plans/2026-12-12-floor-attention-5-timeline-view-plan.md) | 4 |

Every app plan carries D10: its narrow layout, its 44 targets, and the
overflow tests at 390, 800 and 1440 wide and at text scale 2.
