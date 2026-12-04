# Factory queue 5: the Studio

Show the queue, its lanes and its edges on the Factory Floor, let the person
rank items, set edges and approve several drafts together, show an item's stack,
and give each project a backlog. The [specification](../factory-queue-spec.md)
§5.3 and §8 are the contract; the [design](../factory-queue-design.md),
decision 25, gives the reasons.

- **Authored against**: `main` at `5d1c29ea`.
- **Executed as**: one commit per task, `factory-queue-5: task N — <title>`.
- **Depends on**: plans 1, 2 and 4. Task 4's stack display needs plan 3; if
  plan 3 has not merged, task 4 draws needs and leaves the stack line out.
  Task 3's Approve all reads plan 6's `FactoryItem.Submission`; if plan 6 has
  not merged, task 3 leaves submissions out.
- **Read first**: `docs/studio-flutter/design-system.md`. Every screen is built
  from the kit, with tokens only, and every new state is registered in
  `app/test/support/screens.dart`.

## Findings

All read from `main`; nothing was run.

1. **The Floor is built from `FloorModel`**
   (`app/lib/src/model/floor_model.dart`): orders by stage, the selected
   order and its DAG node, a worker `rack` of `RackSlot`s, host capacity, a
   project filter, and counts. `FloorScreen`
   (`app/lib/src/ui/floor/floor_screen.dart`) lays out the telemetry bar,
   pipeline bays, the selected order's `DagCanvas`, and the rack.
2. **`DagCanvas`** (`app/lib/src/ui/kit/dag_canvas.dart`) draws `DagNodeData`
   and `DagEdgeData` (from, to, status). The Floor uses it for one order's
   stages, not for edges between orders.
3. **Factory items reach the Studio through `FactoryStore`**
   (`app/lib/src/model/factory_store.dart`) and `BridgeClient`'s
   `factoryItem`, `factoryCommand` and `createFactoryItem`
   (`app/lib/src/client/bridge_client.dart:256`, 1301, 1315).
4. **The project page has four tabs**, Work, Automations, Defaults and Health
   (`app/lib/src/ui/project/project_page.dart`, `Tabs` near line 167).
5. **The work item page has five tabs**, Plan, Agents, Checks, Changes and
   Pull requests (`work_item_screen.dart:142`); an item's asks are drawn by
   `item_asks.dart`.
6. **Settings sections are an enum** (`SettingsSectionKind`,
   `settings_place.dart:6`); there is no Factory section.
7. **A client's factory grant is edited in the Library's MCP tab**
   (`app/lib/src/ui/library/mcp_tab.dart`, `clients_model.dart`).
8. **Working drafts are listed by plan 22's `DraftsModel`**, if plan 22 has
   merged; the composer's Drafts menu opens one.

## Decisions

1. **Lanes are the rack.** The Floor's rack already shows workers; it gains one
   slot per lane, filled by the item holding it, and a host's lane count beside
   its capacity.
2. **The queue is a new Floor view, not a new screen.** A `Queue` toggle beside
   the bays shows the ranked waiting list and, above it, a `DagCanvas` of the
   orders and their edges.
3. **Ranking is drag and drop with a keyboard path.** A row can be moved up and
   down with its menu, so ranking works without a pointer.
4. **"Approve together" is a sheet over drafts**, reached from the Floor's
   telemetry bar when two or more drafts exist. It sends one `approve` per item
   (spec §5.3) and reports each.
5. **The backlog is a fifth project tab**, Backlog, between Work and
   Automations.
6. **New kit pieces go through the design system first** (its §10): a
   `RankedList` (draggable, with move-up/down actions) if the kit has none.

## Non-goals

- A TUI surface.
- Editing edges by drawing on the canvas. Edges are set in forms; the canvas
  shows them.

## Contracts

```dart
// app/lib/src/client/bridge_client.dart
//   Future<FactoryHostSettingsState> factoryHostSettings();
//   Future<FactoryHostSettingsState> putFactoryHostSettings(FactoryHostSettings v, String etag);
//   Future<FactoryQueueStatus> factoryQueue();
//   Future<List<BacklogEntry>> backlog(String projectRoot);
//   Future<BacklogEntry> createBacklogEntry(BacklogEntryCreate c);
//   Future<BacklogEntry> updateBacklogEntry(String id, BacklogEntryUpdate u);
//   Future<void> deleteBacklogEntry(String id, String requestID, int expectedVersion);
//   Future<({BacklogEntry entry, WorkingDraft draft})> startBacklogEntry(String id, String requestID, int expectedVersion);

// app/lib/src/model/queue_model.dart (new)
//   class QueueModel extends ChangeNotifier — lanes, held, entries in rank
//   order with their items and waiting reasons; move(itemID, {before, after});
//   setEdges(itemID, needs, notAlongside); approveTogether(List<String> ids)
//   → Stream<ProgrammeStep>.
//   class ProgrammeStep { final String itemID; final ProgrammeStepState state; final String? failure; }
//   enum ProgrammeStepState { waiting, approved, refused }

// app/lib/src/model/backlog_model.dart (new)
//   class BacklogModel extends ChangeNotifier — entries for one project;
//   add, edit, move, drop, reopen, delete, start; each with a stale-version
//   reload and a failure line.
```

## Task 1: Client and models

**Goal.** The Studio can read and write host settings, the queue, edges, ranks
and the backlog.

**Files.** `app/lib/src/client/bridge_client.dart`,
`app/lib/src/model/queue_model.dart` (new),
`app/lib/src/model/backlog_model.dart` (new),
`app/test/client/bridge_client_test.dart`,
`app/test/model/queue_model_test.dart` (new),
`app/test/model/backlog_model_test.dart` (new)

**Steps.**
1. Add the client calls (Contracts), each against the routes of spec §7.1.
2. `QueueModel` joins `factoryQueue()` with the store's items; `move` sends the
   `rank` command; `setEdges` sends `set_edges`; `approveTogether` orders the
   ids needs-first (a topological order; ties by the list's order), sends one
   `approve` each with request id `<action id>:<item id>`, and emits a step per
   item. It stops at the first refusal and leaves the rest `waiting`; running
   it again replays the approved ones and continues.
3. `BacklogModel` loads one project's entries and reloads on a 409, keeping
   what the person typed.
4. Tests: `'move sends rank with its neighbour'`,
   `'approve together sends needs first'`, `'approve together resumes after a
   refusal'`, `'a stale backlog edit reloads and keeps the text'`, `'start
   answers the working draft'`.

**Verify.** `cd app && flutter analyze && flutter test test/client test/model`

## Task 2: Lanes and the queue on the Floor

**Goal.** The Floor shows lanes, the ranked waiting list with reasons, and the
edges between orders.

**Files.** `app/lib/src/model/floor_model.dart`,
`app/lib/src/ui/floor/floor_screen.dart`,
`app/lib/src/ui/floor/floor_queue.dart` (new),
`app/lib/src/ui/kit/` (a `RankedList` if needed, with its design-system entry,
gallery entry and test), `app/test/ui/floor/floor_queue_test.dart` (new),
`app/test/model/floor_model_test.dart`, `app/test/support/screens.dart`

**Steps.**
1. `FloorModel` gains `lanes`, `held`, and a `queue` list: each waiting order
   with its rank and reason in words — "Waiting for a lane", "Waiting for
   *title*" (a need), "Not alongside *title*", "Waiting for CI", "Waiting for
   you".
2. The rack shows one slot per lane, filled or empty, with the lane count in
   the host's capacity line.
3. A `Queue` toggle in the bays' header shows `floor_queue.dart`: a
   `DagCanvas` whose nodes are the queued and running orders and whose edges are
   needs (solid) and not-alongside (dashed, if the kit's conduit has a dashed
   status; otherwise drawn as `border` status), above a `RankedList` of the
   waiting orders. Dragging, or the row's Move up/Move down, calls
   `QueueModel.move`.
4. States: loading, empty ("Nothing is queued"), stale, error, unavailable
   (a host without the queue route), each registered in `screens.dart`.
5. Tests: `'lanes fill the rack'`, `'each waiting order says why'`, `'moving a
   row ranks it'`, `'the queue draws needs between orders'`, `'a host without
   the queue says so'`.

**Verify.** `cd app && flutter analyze && flutter test test/ui/floor test/model/floor_model_test.dart test/states_test.dart test/tooltips_test.dart test/overflow_test.dart test/design_rules_test.dart test/boundary_test.dart`

## Task 3: Edges and approving together

**Goal.** The person sets an item's needs and not-alongside, and approves
several drafts in one action.

**Files.** `app/lib/src/ui/factory/edges_sheet.dart` (new),
`app/lib/src/ui/factory/approve_together_sheet.dart` (new),
`app/lib/src/ui/floor/floor_screen.dart`,
`app/lib/src/ui/factory/work_item_screen.dart`,
`app/test/ui/factory/edges_sheet_test.dart` (new),
`app/test/ui/factory/approve_together_sheet_test.dart` (new),
`app/test/support/screens.dart`

**Steps.**
1. The edges sheet lists the other items of the same repository, each with two
   choices, "Needs" and "Not alongside". Needs are disabled once the item has
   started, with the reason. A refusal from the bridge (a cycle) is shown under
   the list in the bridge's words.
2. The approve-together sheet lists drafts with a checkbox each and their
   edges, opens the edges sheet per draft, and approves with
   `QueueModel.approveTogether`, showing each item's step. A partial result
   says how many were approved and offers "Approve the rest".
3. Drafts that share a `submission` are shown as one group under the
   submission's title, in `position` order, with their edges and **Approve
   all**, which is `approveTogether` over the group in that order. A group
   missing some of its drafts (one deleted) says how many of `size` remain.
4. The telemetry bar's `+ Work order` gains a menu entry, "Approve drafts
   together", shown when two or more drafts exist. A submission of drafts adds
   an ask on the Floor, "<title>: <n> plans to approve", that opens the sheet
   on its group.
5. Tests: `'needs are locked once started'`, `'a cycle is shown in the
   bridge's words'`, `'approving together shows each item'`, `'a partial
   approval offers the rest'`, `'a submission is grouped in its order'`,
   `'approve all approves in position order'`.

**Verify.** `cd app && flutter analyze && flutter test test/ui/factory test/states_test.dart test/tooltips_test.dart test/overflow_test.dart test/design_rules_test.dart`

## Task 4: The item's needs and stack

**Goal.** A work item says what it needs, what needs it, where its stack
stands, and in what order to merge.

**Files.** `app/lib/src/ui/factory/plan_tab.dart`,
`app/lib/src/ui/factory/pulls_tab.dart`, `app/lib/src/ui/factory/item_asks.dart`,
and their tests

**Steps.**
1. The Plan tab gains a "Builds on" block: each need with its state (ready,
   merged, waiting, failed) and a link, and a "Needed by" line.
2. With plan 3: a stack line under the block: "Based on *title*",
   "Restacking onto *title*", "Waiting for *title* to be ready".
3. The Pull requests tab: when the item's PR base is not the target branch, the
   merge action is replaced by "Merge *need* first", which opens that item.
4. `need_failed`, `need_conflict` and `retarget_unavailable` asks read in plain
   words and offer "Drop this need" (`drop_need`) and Stop.
5. Tests: `'builds on shows each need'`, `'merge waits for the need'`,
   `'a failed need offers drop or stop'`.

**Verify.** `cd app && flutter analyze && flutter test test/ui/factory`

## Task 5: Settings and the grant

**Goal.** Lanes are set in Settings, and a client's backlog capability in its
grant.

**Files.** `app/lib/src/ui/settings/settings_place.dart`,
`app/lib/src/ui/settings/factory_section.dart` (new),
`app/lib/src/ui/library/mcp_tab.dart`, `app/lib/src/model/clients_model.dart`,
and their tests, `app/test/support/screens.dart`

**Steps.**
1. `SettingsSectionKind.factory`, labelled "Factory": a lanes stepper from 1 to
   the slot limit, the slot limit beside it ("of 8 agent slots"), and one
   sentence on what a lane is. Saving sends the ETag; a 412 reloads and says
   so.
2. The MCP tab's grant editor gains "Backlog: add and edit entries" beside the
   existing capabilities.
3. Tests: `'lanes cannot exceed the slot limit'`, `'a stale lanes save
   reloads'`, `'the backlog capability round-trips'`.

**Verify.** `cd app && flutter analyze && flutter test test/ui/settings test/ui/library`

## Task 6: The project backlog

**Goal.** Each project has a Backlog tab, and a review finding can be sent to
it.

**Files.** `app/lib/src/ui/project/project_page.dart`,
`app/lib/src/ui/project/backlog_tab.dart` (new),
`app/lib/src/ui/factory/checks_tab.dart` or wherever review findings are
drawn, `app/lib/main.dart`, `app/test/ui/project/backlog_tab_test.dart` (new),
`app/test/support/screens.dart`

**Steps.**
1. A Backlog tab between Work and Automations, with its count. A quick-add field
   at the top (title, Enter to add), then the entries in rank order as a
   `RankedList`: title, tags, source ("Added by Claude Code" for a client), and
   state. Started entries link to their draft or item; done and dropped ones are
   under a collapsed "Finished" group.
2. An entry opens a sheet with notes (markdown editor from the kit), tags,
   links, Drop/Reopen, Delete (with a `ConfirmAction`), and Start. Start calls
   `startBacklogEntry` and opens the working draft's review, as the composer's
   Drafts menu does.
3. A review finding gains "Add to backlog", which creates an entry from it
   (spec §6.4) and says where it went.
4. States: loading, empty ("Nothing in the backlog. Add what you want done
   later."), stale, error, unavailable; registered in `screens.dart`.
5. Tests: `'quick add puts an entry at the bottom'`, `'start opens the working
   draft'`, `'a finding becomes an entry'`, `'finished entries are grouped'`,
   `'delete confirms first'`.

**Verify.** `cd app && flutter analyze && flutter test test/ui/project test/ui/factory test/states_test.dart test/tooltips_test.dart test/overflow_test.dart test/design_rules_test.dart test/boundary_test.dart`

## Final verification

1. `cd app && flutter analyze && flutter test`.
2. On Linux, `flutter test --update-goldens test/gallery_test.dart` if the kit
   changed, and commit the goldens.
3. `cd app && flutter build web --base-href / --no-web-resources-cdn --output ../share/marshal/studio`.
4. `scripts/ui-shots.sh` and look at the Floor with the queue open, the
   approve-together sheet, an item with a need, Settings › Factory and the
   Backlog tab, at desktop and 390px.
5. On a throwaway daemon with two lanes: add two backlog entries, start both,
   approve them together with one needing the other, and record what the Floor
   shows at each step in the PR description.

## Integration notes

- Plan 22 (working drafts in the Studio) owns the composer's Drafts menu; task
  6's Start reuses its path to open a draft. If plan 22 has not merged, Start
  opens the review sheet with the entry's title and notes and lets plan 22's
  autosave pick it up later.
- Plan 29 (project models) edits the review sheet and the item page; rebase
  onto whichever merges first.
