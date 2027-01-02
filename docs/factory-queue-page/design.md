# The Floor's queue page: what starts next, what is blocked, and a readable graph

Status: draft, 2026-12-15. Builds on [Factory queue priority](../marshal-factory/47ecb4471942ef529f06b78bf5fbec7b/spec.md), the four factory items "Factory queue priority 1–4" (priority for short). Its spec travels on that item's branch until it merges.

## Why

The queue page shows two things today. The first is the order graph, a layered diagram of queued and running items with their dependency lines. The second is the *Waiting* list in rank order, which can be reordered by dragging or with the arrows. Priority adds tiers (urgent, high, normal, low), inheritance through `needs`, tier headers in that list, and a priority menu on each row.

What the page still cannot answer:

- **What starts next.** When a lane frees, the scheduler gives it to the first waiter by its own comparison. With priority, that is effective tier first, then started work before fresh, then rank (`factoryLaneBefore`). Neither the list nor the graph shows that order. A person cannot see that a resume for review beats a fresh start, or that the top-ranked item is passed over.
- **Why something is skipped.** A blocked item's reason is there as a word, but not as what would unblock it.
- **Who holds the lanes now**, and doing what.
- **The dependency structure, once the queue is large.** With 45 items and about 25 of them roots, the first gap between columns is a tangle of lines. Most of those roots have no edge at all, yet they take the first column's height and push every line into one crowded channel. Status reads by colour only, and on a phone the graph becomes a vertical list that loses its structure.

Priority also leaves backlog entries unprioritised (its non-goal). The person now wants a backlog entry's priority carried into the work it becomes.

## Decisions

**D1. The bridge says the claim order.** The queue route gains an ordered *next* list: the items that would take the next freed lanes, in the order they would take them, each with the step it would run. It is computed with the scheduler's own comparator, over the same items the lane gate considers. The Studio shows the order and never derives it, so the two cannot drift (factory-queue design: the bridge decides, the Studio words it).

**D2. The queue page reads top to bottom as now, next, then everything.**

1. **Lanes**: one row per lane. Each shows the item holding it, its step in words, and how long it has held the lane. Free lanes say so.
2. **Up next**: the claim order, numbered. The first *free lanes* rows are marked as starting on the next pass, and the rest as "when a lane frees". Each row names its step ("starts fresh", "resumes for review", "repairs after checks") and its effective tier.
3. **Blocked**: owned items that wait on something other than a lane. Each is worded as what unblocks it: "starts when *Native apps 1* is ready", "not alongside *X*, which holds a lane", "provider paused until 14:05", "waits for disk".
4. **All queued**: priority's ranked list with tier headers, unchanged, plus *Move to top* and *Move to bottom* within its tier on each row's menu. Those take two taps on a phone where a drag does not.
5. **Order graph**: collapsible, closed by default when it has more than about twenty nodes. The choice is remembered.

**D3. The graph is drawn for reading, not just correctness.**

- **Isolated items leave the graph.** Items with no `needs` and no dependents in the queue are drawn as a compact strip of chips above the graph, not as nodes. Only items with an edge are nodes.
- **Fewer crossings.** Items within a column are ordered to reduce edge crossings: a few sweeps of the usual barycentre ordering, deterministic for a given input.
- **Gaps sized by their lines.** The space between two columns grows with the number of edges that cross it. Each edge gets its own vertical track in the gap, so lines run beside each other instead of on top of each other.
- **Focus.** Tapping or hovering a node highlights its chain (what it needs and what needs it, transitively) and fades the rest. Tapping again, or tapping elsewhere, clears it. Opening the item stays on the node's own open control.
- **Status in words.** A node carries its status as an icon and a word (running, waiting for a lane, blocked, ready) as well as colour (Ember §1.3).
- **The graph pans when it must.** When the columns do not fit at their minimum width, the graph scrolls horizontally inside its own frame rather than squeezing. This is a design-system change (§10), because the kit's `DagCanvas` promises no horizontal scrollable today.
- **On a phone, a chain, not a column.** Below `Layout.narrow` the graph shows one item's chain: its needs above, the item, and its dependents below. The item is picked from Up next, Blocked or the list. The whole queue is not stacked into one column.

**D4. Backlog entries carry priority.** This reverses priority's non-goal. A backlog entry has the same optional priority, with the same closed vocabulary and normalisation (empty means normal). The Backlog tab shows it with priority's `PriorityPill` and sets it with its `PriorityPickerMenu`. Backlog order within a project stays the entry's manual rank, with priority shown but not re-sorting the list, so a person's backlog order is never rearranged under them. Starting an entry into a planning draft records the entry's priority on the draft. The hand-off's priority picker defaults to it, so the work item is created at that priority unless the person changes it.

**D5. Nothing here preempts a lane.** As in priority, a worker holding a lane finishes its step. Up next is about freed lanes only.

## Out of scope

- The TUI (`marshal fleet`). The [TUI Floor](../tui-floor/design.md) leaves queue ranking out, and so does this.
- Automatic re-prioritisation or ageing, which is priority's non-goal and stays so.

## Plans

1. [The claim order on the queue route](plans/2026-12-15-01-claim-order-plan.md), after priority 1
2. [Lanes, Up next and Blocked on the queue page](plans/2026-12-15-02-queue-sections-plan.md), after plan 1 and priority 4
3. [A readable order graph](plans/2026-12-15-03-readable-graph-plan.md), after plan 2
4. [Priority on backlog entries](plans/2026-12-15-04-backlog-priority-plan.md), after priority 2 and 4
