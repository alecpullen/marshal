# Work is one list

**Factory key** `work-one-list` · **Status** mockups approved 2026-12-26 · **Needs** `studio-tips-everywhere`

## The problem

Work has three rows of navigation: how the list is grouped (Waiting on, Programme, Stage), which view is shown (Items,
Timeline, Queue) and the open item's own tabs. Queue has five more tabs inside it. The same items are drawn in up to
eight places, and a person has to learn which one answers their question.

## What changes

Work becomes one list. The only tabs left on the page are the open item's own.

- **N1. No grouping control.** The list is always grouped by who has the next move: Needs you, Stopped, Running, Ready
  to merge, Queued, Held, Paused, Merged today. *Stage* and *Programme* are gone as groupings. A saved grouping choice
  is ignored.
- **N2. The head of the list.** It says how many items are open ("5 open") with one filter button beside it. The filter
  offers sets, projects and hosts. While a filter is on, a line under the head names it and has a control to clear it.
- **N3. Sets.** Items submitted together share a small tag with the submission's title on their row. Pressing the tag
  filters the list to that set, and the line under the head then also says "1 of 2 still open". An item submitted alone
  has no tag. A phone's rows have no tag; its filter offers the sets.
- **N4. Queued is the queue.** Items that can start are first, numbered in the order they will run, as the daemon
  reports it. Item 1 says "Starts next", or "Starts next, when a lane frees" when no lane is free. The items that wait
  for something else follow, unnumbered, each naming what it waits for.
- **N5. Reordering stays.** Resting on a numbered row shows a drag handle. Every queued row's menu has the four
  priorities, *Move to top* and *Move to bottom*; a numbered row's also has *Move up* and *Move down*, so nothing needs
  a pointer. A row that waits for other items can open each of them from the menu. On a phone the same choices are in
  the sheet that holding a row opens. A refused move is said under the *Queued* heading.
- **N6. Workers show the lanes.** The Workers panel at the foot of the list has one row for each lane: its number, the
  item in it, who is working and for how long. A lane held by an item with nobody working says why. A free lane says
  *Free*. Workers with no lane, then the parked ones, follow. With several hosts there is one section for each host,
  with its lanes, whether it can be reached and its capacity. Everything a worker's card offered stays: opening its
  transcript, its progress and its subagents.
- **N7. Factory view.** One button in the bar opens a page with the timeline and, under it, what waits for what. It has
  no tabs. Pressing an item there opens it in the list. On a phone it is in the `⋯` menu.
- **N8. The phone.** Work is the title, "5 open · 1 needs you", the list and the Workers line. The two dropdowns and the
  row of tabs are gone. `⋯` holds *Filter*, *Factory view* and *Factory controls*.
- **N9. Status only when it matters.** The line that says "Running" goes. The factory's state is said there only when it
  is stopped or stuck, waits for something or has lost work. How many lanes are busy is on the Workers line.
- **N10. Checks are not green until they pass.** An item's Checks fact is green only when all have passed, red when one
  failed, and otherwise plain: "3 of 7 passed, 4 running".
- **N11. Old links work.** `?view=timeline` opens Factory view, and `?view=queue` opens the list.

## What stays the same

The bar's search and *New*, *Factory controls* and its choices, the groups' colours and folding, selecting several items
to hold, the item page and its tabs, swiping and holding a phone row, and every request the Studio sends. The daemon does
not change. The terminal's fleet screen does not change.

## Lost on purpose

Grouping by stage. An item's stage is still on its page and in its outline.

## States

The list keeps its loading, empty, stale, error and unavailable states. When only the run order cannot be read, the
queued items are drawn without numbers or handles, and a line under the heading says so with *Try again*. In Factory
view the timeline and the graph each have their own states, so one failing does not hide the other. An older daemon that
does not report a run order gives unnumbered rows in rank order.

## Pictures

`work-desktop.png`, `work-queue-workers.png` (a queued row under the pointer, set tags, Workers open),
`work-factory-view.png`, `work-phone.png`. Their contents are examples.
