# Factory authoring 7: the Studio — discard, refusal reasons and sources

Factory: `key: factory-authoring-7`, `needs: [factory-authoring-1, factory-authoring-2, factory-authoring-5]`, `notAlongside: []`.

Give the Studio the parts of the factory-authoring work a person uses:

- a *Discard draft* action and its confirmation;
- discarding a submission's drafts together;
- a read-only page for a discarded item;
- refusal reasons shown where the field is;
- the source line, and *Refresh* on a plan or spec read from the repository.

- **Specs:**
  - [spec 1](../factory-authoring-1-discard-spec.md) §4.3 and D4's page row;
  - [spec 2](../factory-authoring-2-reasons-and-dry-run-spec.md) D2's Studio
    sentence;
  - [spec 4](../factory-authoring-4-sources-and-submissions-spec.md) D2's Studio
    bullet.
- **Authored against:** `main` at `64aeb565`, with plans 1, 2 and 5 merged and
  the contract regenerated.
- **Executed as:** one commit per task, `factory-authoring-7: task N — <title>`.
- **Read first:** `docs/studio-flutter/design-system.md`. It is normative for
  every file under `app/lib/src/ui/`.

## Findings

1. **Commands.**
   - The Studio sends factory commands through `FactoryStore.command`
     (`app/lib/src/model/factory_store.dart:422`).
   - Its named helpers include `approve` (line 593) and `stopItem` (line 750).
   - The client's route is `BridgeClient.factoryCommand`
     (`app/lib/src/client/bridge_client.dart:1737`).
2. **The work item page.**
   - `WorkItemScreen` (`app/lib/src/ui/factory/work_item_screen.dart:32`)
     takes `onApprove` (line 45) and `onStop` (line 53).
   - Stop confirms through `_confirmStop` (line 412) before calling back.
3. **A reason sheet exists.** `ReasonSheet` (`app/lib/src/ui/factory/reason_sheet.dart:14`)
   asks for a command's reason, and takes `required`, so an optional reason
   reuses it.
4. **Submissions.** `ApproveTogetherSheet`
   (`app/lib/src/ui/factory/approve_together_sheet.dart:93`) groups a
   submission's drafts (`ApproveSubmission`, line 10; `ApproveDraft`, line 34).
5. **State words.** `work_item_model.dart` words each state in two switches,
   at lines 79 and 223 ('closed' => 'Closed'), and lists terminal states at
   lines 22, 42, 138, 377 and 1438. `factory_store.dart:286` and
   `dag_model.dart:407` do the same.
6. **Failures.**
   - `bridgeFailure` (`app/lib/src/client/transport.dart:72`) keeps the
     answer's whole body as `BridgeFailure.message`, so a factory refusal shows
     as raw JSON wherever a sheet prints the message.
   - `client/` is the only lane that may parse it (the boundary rules in
     AGENTS.md).
7. **Plan and spec.** `PlanTab` (`app/lib/src/ui/factory/plan_tab.dart:12`)
   draws a draft's or an approval's plan and spec.

## Decisions

1. **`discarded` is a terminal state in the model.**
   - It is worded "Discarded" in both switches of finding 5.
   - It is listed beside `closed` in each terminal check.
   - Its stage is the end stage.
   - Its status is idle.
   - As a need, it counts as failed, matching the bridge.
2. **Discarding one draft.**
   - `FactoryStore.discard(host, id, {reason})` sends the `discard` command.
     `FactoryStore.discardMany(host, ids, {reason})` calls a new
     `BridgeClient.factoryDiscard` on `POST /api/factory/discard`.
   - `WorkItemScreen` gains `onDiscard`, shown only for a draft, as a `Btn` in
     the danger tone beside *Approve*, with a `Tip`.
   - The confirmation is `ReasonSheet` with:
     - `required: false`;
     - the intro "Discard this draft? It leaves the Floor and the queue, and
       cannot be undone.";
     - the hint "Why (optional)";
     - the primary "Discard draft".
   - When the factory store holds live drafts that need this one, the sheet's
     `detail` lists them by title, and the primary becomes "Discard {n} drafts",
     which discards them all through `discardMany`. A dependent that is not a
     draft is listed with "is not a draft; drop its need first", and the
     primary is disabled with that reason.
3. **Discarding a submission's drafts.** `ApproveTogetherSheet` gains a
   secondary action, *Discard these drafts*. It confirms with the same
   `ReasonSheet` and calls `discardMany` with the group's draft ids.
4. **After a discard,** the shell navigates to the Floor and shows a `Notice`:
   "Discarded {n} draft" or "Discarded {n} drafts".
5. **The discarded page.** `WorkItemScreen` for a discarded item:
   - shows a `Notice`, "Discarded on {date} by {who}", from the history's
     `discarded` event, with the reason under it when there is one;
   - keeps the plan and spec tabs;
   - offers no actions.
6. **Refusal reasons.**
   - `BridgeFailure` gains `reason` and `field`, parsed in `bridgeFailure` from
     a JSON body that has them.
   - `message` becomes the `reason` when there is one, else the body's
     `error`, else the body as now.
   - Every sheet that shows a factory create, convert, handoff or update
     failure then shows the reason without change. To find them, search
     `ui/` for `.message` uses on factory calls.
   - Where a sheet has an input for the named field, it shows the reason under
     that field instead (the field's error slot in the kit), and not also in
     the sheet's `Notice`. The plan names the sheets it changed in its commit
     message.
7. **The source line.**
   - `PlanTab` shows a line above the plan, and one above the spec, when the
     draft or approval has `planFrom` or `specFrom`: "From {path} at {short
     commit} on {ref}".
   - For a draft, it adds a *Refresh from {ref}* `Btn` that sends the update
     with `refreshSources: true` and the current version, through a new
     `FactoryStore.refreshSources(host, id)`.
   - The answer's `refreshed` list is shown as a `Notice` ("Spec updated to
     {short commit}"), or "Already current" when the list is empty.
   - The Studio does not show "commits behind". The bridge does not serve it
     yet, and spec 4 D2 makes it optional.
8. **Fixtures.** Register in `app/test/support/screens.dart`:
   - a draft with its *Discard draft* action;
   - the discard sheet with dependents;
   - a discarded item's page;
   - a draft whose spec has a source.

   Each covers the states the screen shows.

## Non-goals

- `factory_defaults` in the Studio's sheets. Spec 3 D2 allows it, but nothing
  in the current sheets composes defaults wrongly enough to need it. Leave it
  for a later plan, and say so in the final commit.
- Moving drafts between submissions.
- Dry runs in the Studio.

## Contracts

```dart
// app/lib/src/client/transport.dart
class BridgeFailure implements Exception {
  BridgeFailure(this.status, this.message, {this.reason, this.field});
  final String? reason;
  final String? field;
}

// app/lib/src/client/bridge_client.dart
Future<List<FactoryItem>> factoryDiscard(FactoryDiscardRequest request);

// app/lib/src/model/factory_store.dart
Future<FactoryItem> discard(String host, String id, {String reason = ''});
Future<List<FactoryItem>> discardMany(String host, List<String> ids, {String reason = ''});
Future<FactoryItem> refreshSources(String host, String id);
List<FactoryItem> liveDependentsOf(String host, Set<String> ids);

// app/lib/src/ui/factory/work_item_screen.dart
// WorkItemScreen gains: final Future<void> Function(List<String> ids, String reason)? onDiscard;
const discardDraftLabel = 'Discard draft';
```

## Task 1: The model and the client

**Files:**
- `app/lib/src/client/transport.dart`
- `app/lib/src/client/bridge_client.dart`
- `app/lib/src/model/factory_store.dart`
- `app/lib/src/model/work_item_model.dart`
- `app/lib/src/model/dag_model.dart`
- their tests

**Steps:** apply decision 1, decision 6's parsing, and the store methods of
the contract.

**Tests:**
- `a factory refusal's reason becomes the message`.
- `a refusal keeps its field`.
- `a body without a reason is the message as before`.
- `discarded reads as Discarded and is terminal`.
- `discard sends the command`.
- `discardMany posts the request`.
- `liveDependentsOf finds drafts and non-drafts`.

**Verify:** `cd app && flutter test test/client test/model` passes.

## Task 2: Discarding

**Files:**
- `app/lib/src/ui/factory/work_item_screen.dart`
- `app/lib/src/ui/factory/approve_together_sheet.dart`
- `app/lib/src/ui/shell/shell.dart`
- `app/test/ui/factory/…`
- `app/test/support/screens.dart`

**Steps:** apply decisions 2–5 and the first three fixtures of decision 8.

**Tests:**
- `discard is offered only on a draft`.
- `the discard sheet lists dependents and discards them together`.
- `a dependent that is not a draft disables the discard`.
- `a submission's drafts are discarded together`.
- `a discarded item's page shows who and why, and no actions`.
- `after a discard the Floor says how many`.

**Verify:** `cd app && flutter test test/ui/factory test/design_rules_test.dart test/tooltips_test.dart test/states_test.dart test/overflow_test.dart`
passes.

## Task 3: Reasons under fields, and sources

**Files:**
- `app/lib/src/ui/factory/plan_tab.dart`
- the sheets decision 6 finds
- tests
- `app/test/support/screens.dart`

**Steps:** apply decision 6's display, decision 7, and the last fixture.

**Tests:**
- `a refusal naming a field shows under that field`.
- `the plan tab shows where the spec came from`.
- `refresh sends the update and says what changed`.
- `a draft without a source shows no source line`.

**Verify:** the enforcement suite, as in task 2, passes.

## Final verification

- `cd app && dart format --output=none --set-exit-if-changed lib test` prints
  nothing.
- `cd app && flutter analyze` is clean.
- `cd app && flutter test` passes on Linux, goldens included. If a new state
  is drawn in the gallery, regenerate the goldens on Linux.
- `scripts/ui-shots.sh` renders, at 390 and 1440:
  - the discard sheet with dependents;
  - a discarded item's page;
  - the plan tab with a source line.

  A lead checks them.

**Needs a Mac:** nothing.
