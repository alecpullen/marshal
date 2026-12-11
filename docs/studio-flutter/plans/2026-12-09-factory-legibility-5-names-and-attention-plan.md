# Factory legibility 5: one name, and attention across items

**Spec:** [factory-legibility.md](../factory-legibility.md), decisions D9 and
D10.
**Authored against:** `main` at `59140ebd`.
**Runs after:** plan 3, for the app tasks: it edits the same screens. Task 4 (Go)
needs nothing else and may run beside plans 2–4. It needs plan 2's copy only
for its wording, and repeats that wording itself.

## Goal

Once more than one item is running:
- a person reads one name for the thing ("work item");
- the Floor's header says how many items need them, are waiting on checks, are
  running and are queued;
- a factory stop reaches a phone the way an approval does.

## Non-goals

- Renaming code identifiers (`onNewWorkOrder`, `FloorOrderSummary`,
  `_orderCode` and the like). Only words a person reads change.
- Batch actions, or a new Floor layout.
- Notifying on anything other than a factory decision. Questions, approvals,
  intake and pulls are already occurrences.

## Assumptions

- The words a person reads, from `rg -n -i "work order|orders'" app/lib/src`
  on `59140ebd`:
  - `ui/new_work/project_composer.dart:147` "Work order brief", and `:221`;
  - `ui/new_work/new_work_dialog.dart:29`;
  - `ui/shell/shell.dart:2821`;
  - `ui/kit/dag_canvas.dart:62`;
  - `ui/floor/floor_screen.dart:410`, `412`, `469`, `507`, `520`, `610`, `639`;
  - `ui/floor/floor_queue.dart:174` "Drag to rank this order";
  - `ui/floor/floor_inspector.dart:179`, `197`;
  - `model/floor_model.dart:316` "an order", and `:443`
    "Not alongside another order".

  Line numbers will have moved by the time this runs. Re-run the search.
- `FloorOrderSummary` (`model/floor_model.dart`) has `item` and
  `status: ThreadStatus`, where
  `ThreadStatus { needsYou, running, ready, failed, idle }`.
- `occurrenceLedger.localRead` (`web/bridge/occurrences.go`):
  - builds `read.Asks` from the fleet's pending requests, intake submissions
    and pull asks;
  - sets `read.Kinds` to the kinds it covers.

  `occurrenceRead.Covers(kind)` is how the ledger decides that an ask it no
  longer sees is resolved. `l.s.factory` is the server's `FactoryAPI`, and its
  `List()` returns every item.

## Contracts

In `app/lib/src/model/floor_model.dart`:

```dart
/// The Floor header's attention line (factory-legibility D10): counts that
/// are not zero, joined with " · ", or "Nothing on the floor" when all are.
String attentionLine(List<FloorOrderSummary> orders);
```

In `web/bridge/occurrences.go`:

```go
const occurrenceKindFactory = "factory"

// occurrenceFactoryWords is a factory decision as one line a notification
// carries: the item's title and what stopped it.
func occurrenceFactoryWords(i FactoryItem) string
```

## Task 1: One name

**Goal:** every word a person reads says "work item", not "work order" or
"order".

**Files:**
- `app/lib/src/ui/new_work/project_composer.dart`
- `app/lib/src/ui/new_work/new_work_dialog.dart`
- `app/lib/src/ui/shell/shell.dart`
- `app/lib/src/ui/kit/dag_canvas.dart`
- `app/lib/src/ui/floor/floor_screen.dart`
- `app/lib/src/ui/floor/floor_queue.dart`
- `app/lib/src/ui/floor/floor_inspector.dart`
- `app/lib/src/model/floor_model.dart`
- the tests that pin these strings: `rg -l "work order|New order|active order" app/test`

**Steps:**
1. Re-run the search from Assumptions. In each user-facing string literal:
   - "work order" becomes "work item";
   - "Work order" becomes "Work item";
   - "New work order" becomes "New work item";
   - "order" or "orders", standing for the thing, becomes "work item" or
     "work items";
   - "an order" becomes "a work item";
   - "Drag to rank this order" becomes "Drag to rank this work item".

   Leave code comments, identifiers and the gallery's sample text alone.
2. The subtitle strings at `floor_screen.dart:469` and `:610` are replaced in
   task 2. Rename them here only if task 2 is not done in the same change.
3. Update every test that pins one of these strings to its new words.

**Verify:**
- `rg -n -i "work order" app/lib/src` finds only comments.
- `cd app && flutter test` passes.

Parallel-safe with: Task 4.

## Task 2: The attention line

**Goal:** the Floor header's subtitle counts what needs attention, instead of
"{n} active orders".

**Files:**
- `app/lib/src/model/floor_model.dart`
- `app/lib/src/ui/floor/floor_screen.dart`
- `app/test/model/floor_model_test.dart`
- `app/test/ui/floor/floor_screen_test.dart`

**Steps:**
1. `attentionLine(orders)` counts, in this order:
   - **need you**: orders whose `status` is `ThreadStatus.needsYou`;
   - **waiting on checks**: orders that are not `needsYou`, whose
     `item.state` is `checking`;
   - **running**: orders whose `status` is `ThreadStatus.running`, and which
     are not already counted as waiting on checks;
   - **queued**: orders whose `item.state` is `queued`.

   It joins the non-zero counts as "{n} need you", "{n} waiting on checks",
   "{n} running" and "{n} queued", separated by " · ". When every count is
   zero it returns "Nothing on the floor".
2. In `floor_screen.dart`, the `TelemetryBar(subtitle: …)` in `_telemetryBar`
   and the summary `Text(…)` in the narrow header both use
   `attentionLine(model.allOrders)`.

**Tests:**
- `attention line leaves out zeros`: two needing you, one running, and none
  checking or queued give "2 need you · 1 running".
- `a checking item counts once`: a running item in state `checking` counts as
  waiting on checks and not as running.
- `an empty floor says so`.
- In `floor_screen_test.dart`, update the existing subtitle expectations, and
  add `the header shows the attention line`.

**Verify:**
- `cd app && flutter test test/model/floor_model_test.dart test/ui/floor/floor_screen_test.dart test/overflow_test.dart`
  passes.

## Task 3: Shots

**Goal:** the renamed and recounted screens look right.

**Files:**
- `app/test/goldens/` (regenerated on Linux only)

**Steps:**
1. Run `scripts/ui-shots.sh "floor"` and `scripts/ui-shots.sh "new work"`, and
   read each PNG:
   - the header line fits at the narrow width;
   - no "order" remains in visible text.

**Verify:**
On Linux, `flutter test --update-goldens test/gallery_test.dart`, then a clean
`flutter test test/gallery_test.dart`.

## Task 4: A factory stop is an occurrence

**Goal:** the occurrence ledger reads each factory item that holds a decision
as an occurrence of kind `factory`, so the notification path delivers it.

**Files:**
- `web/bridge/occurrences.go`
- `web/bridge/contract/notifications.go` (the comment that lists the kinds)
- `app/lib/src/model/marshal_model.dart` (the comment that lists the kinds)
- `web/bridge/occurrences_factory_test.go` (new)

**Steps:**
1. Add `occurrenceKindFactory` beside the other kinds. Add it to the
   `read.Kinds` map in `localRead`, but only when `l.s.factory` is non-nil:
   a daemon with no factory must not mark factory asks resolved.
2. In `localRead`, after the pull asks, when `l.s.factory` is non-nil, go
   through `l.s.factory.List()`. For each item whose `Decision` is non-nil,
   whose `Decision.ID` is non-empty and whose state is not terminal, append an
   `occurrenceAsk` with:
   - `Ref`: `{InstanceID: instance, Kind: occurrenceKindFactory, ID: item.Decision.ID}`;
   - `Host`: `occurrenceLocalHost`;
   - `ProjectID`: from `l.s.fleet.ws.ProjectID(item.ProjectRoot)` when known;
   - `Ask`: `occurrenceFactoryWords(item)`;
   - `Thread`: `item.ID`;
   - `Destination`: `"/thread/" + url.PathEscape(occurrenceLocalHost) + "/" + url.PathEscape(item.ID)`.

   An item is terminal when its state is `complete` or `stopped`. There is no
   shared helper for this. Write the check inline, and confirm the state names
   against the states `FactoryStore` writes: search `factory_store.go` and
   `factory_controller.go` for `State = "`.
3. `occurrenceFactoryWords(i)` returns a title-led line. The ledger already
   clips every ask with `occurrenceClip`, so this function does not.
   - `{title}: {words}`. The words are plan 2's stop title for the decision
     kind, repeated here in Go as a small switch:
     - `worker_failed`: "The work stopped";
     - `ci_unavailable`: "GitHub can't be reached";
     - `ci_wait`: "The checks are taking a long time";
     - `conflict`: "The pull request changed outside the factory";
     - `exhausted`: "The repair rounds are used up";
     - `no_progress`: "The last repair changed nothing";
     - `recovery`: "The factory lost track of the worker";
     - `question`: "The worker has a question";
     - `delivery_decision`: "Choose what happens to the delivery";
     - anything else: "Needs you".
   - With no title, the line is the words alone.
4. Remote hosts are unchanged: their read covers only approvals and questions
   (`remoteHosts`), so it never marks a factory ask resolved.
5. Update the two comments that list the occurrence kinds.

**Tests:**
- `TestOccurrenceLedgerReadsAFactoryDecision`:
  - A server whose factory API holds one item with a `ci_unavailable`
    decision.
  - `localRead` returns one ask of kind `factory`, keyed by the decision id,
    with destination `/thread/<local>/<itemId>` and words starting with the
    item's title.
- `TestOccurrenceLedgerResolvesAnAnsweredFactoryDecision`:
  - After the decision is cleared, the next read has no such ask.
  - The ledger records it resolved. Follow
    `TestOccurrenceOfAnAnsweredAskReadsResolved` in `occurrences_test.go`.
- `TestOccurrenceLedgerWithoutAFactoryCoversNoFactoryAsks`:
  `read.Covers("factory")` is false when `l.s.factory` is nil.
- `TestOccurrenceFactoryDecisionIsDeliveredOnce`: follow
  `TestOccurrenceIsDeliveredOncePerDestination`, with a factory decision.

**Verify:**
- `go test ./web/bridge -run 'TestOccurrence' -count=1` passes.
- `go vet ./web/bridge` is clean.

## Final verification

- `cd app && flutter analyze && flutter test` passes.
- `go test ./web/bridge -run 'TestOccurrence|TestWebIsStdlibOnly' -count=1`
  passes.
- `rg -n -i "work order" app/lib/src` finds only comments.
- Live check on a host with notifications configured:
  - Stop an item with a decision. The device receives "{title}: {words}", and
    opening it lands on the work item.
  - Answering clears the occurrence, and no second notification follows.
