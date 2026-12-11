# Factory legibility 3: Now, then activity, then reference

**Spec:** [factory-legibility.md](../factory-legibility.md), decisions D6 and
D7.
**Authored against:** `main` at `59140ebd`.
**Runs after:** plan 2, which threads `FactoryItemStatus` into
`WorkItemView.of` and adds `stepWords` and `stopCopyOf`.

## Goal

The work item page answers "what is it doing, and what just happened" above
the fold:
- a Now block, from the status and the item's last effect;
- the newest five activity entries in sentences, with Show all.

The old bottom Activity block is removed.

## Non-goals

- Any Go change. Everything here reads the item record and plan 1's status.
- Changing the tabs or the PR card.
- New kit components. Now is `Label` with `Rows`/`RowItem`, the activity uses
  `ActivityRow`, and Show all opens a kit `Sheet`.

## Assumptions

- `activityOf(FactoryItem)` (`app/lib/src/model/work_item_model.dart`)
  returns entries oldest first. `ActivityEntry.text` is the bridge's message
  and `detail` is the event kind.
- `WorkItemScreen.build` (`app/lib/src/ui/factory/work_item_screen.dart`) draws
  these, in order:
  - `StageStrip`;
  - `ItemAsks`;
  - `PrCard`;
  - `Tabs` with `_tabContent`;
  - `Label('Activity', count: …)` with `_activity()`.
- `FactoryEffect` has `kind`, `status`, `workerRole` and `createdAt`.
  `FactoryPR` has `number`, `draft` and `mergeable`.
- `Sheet.show<T>(context, Sheet(title:, child:))` (`ui/kit/sheet.dart`) opens a
  modal.
- `RowItem({required name, required description, value})`
  (`ui/kit/rows.dart`).

## Contracts

In `app/lib/src/model/work_item_model.dart`:

```dart
/// One line of the Now block: a name, its words, and an optional value.
@immutable
class NowRow {
  const NowRow(this.name, this.description, {this.value});
  final String name;
  final String description;
  final String? value;
}

/// What the item is doing now, in the order the Now block draws it
/// (factory-legibility D6). Rows with nothing to say are left out.
List<NowRow> nowOf(FactoryItem item, FactoryItemStatus? status, DateTime now);

/// A history entry in a sentence (factory-legibility D7), or null when this
/// build has no words for its kind.
String? activitySentence(FactoryItem item, FactoryEvent event);

const nowLabel = 'Now';
const latestActivityLabel = 'Latest activity';
const showAllActivityLabel = 'Show all';
const latestActivityCount = 5;
```

`WorkItemView` gains `final List<NowRow> now;`, filled in `WorkItemView.of`.
`WorkItemView.of` gains `DateTime? now`, which defaults to `DateTime.now()`.

## Task 1: Activity in sentences

**Goal:** `activityOf` words the kinds D7 names, and keeps the raw message as
the detail.

**Files:**
- `app/lib/src/model/work_item_model.dart`
- `app/test/model/work_item_model_test.dart`

**Steps:**
1. Add `activitySentence(item, event)`. Find the event's effect by
   `effectID` in `item.effects`, then match on the event's kind:
   - `effect_completed`: "{stepWords(effect.kind)} finished", first letter
     capitalised, or null when the effect is not found.
   - `pr_conflicting`: "The pull request conflicts with {target}; the
     implementer will merge it". The target is the item's approved config
     `targetBranch`, falling back to "its base".
   - `parked_waiting`: "The worker was parked while the item waits".
   - `operator_attestation`: "You said the worker had stopped".
   - Any kind `stopCopyOf(kind, '')` gives a title other than
     `failedAskTitle`: that title.
   - Otherwise: null.
2. In `activityOf`:
   - `text` becomes `activitySentence(item, event)`, falling back to today's
     text when it returns null.
   - `detail` becomes the trimmed message when a sentence was used and the
     message is non-empty. Otherwise it stays `event.kind`.

**Tests:**
- `an effect completion reads as a sentence`: `effect_completed` naming a
  `publish` effect gives "Publishing the work finished", and the bridge
  message is the detail.
- `a conflicting pull request names the target`.
- `a decision kind reads as its stop title`: `ci_unavailable` gives "GitHub
  can't be reached".
- `an unknown kind keeps the bridge's words`.

**Verify:**
`cd app && flutter test test/model/work_item_model_test.dart` passes.

Parallel-safe with: Task 2.

## Task 2: The Now rows

**Goal:** `nowOf` derives D6's rows, and `WorkItemView` carries them.

**Files:**
- `app/lib/src/model/work_item_model.dart`
- `app/test/model/work_item_model_test.dart`

**Steps:**
1. Add `NowRow`, `nowOf` and the constants from Contracts.
2. `nowOf(item, status, now)` builds these rows in order, leaving out any row
   whose condition fails:
   - **Step.** When the item has an effect, take the last one.
     - Description: `stepWords(kind)`, first letter capitalised.
     - Value: its status in words, then " · ", then the relative age of
       `createdAt` from `relativeAge`. The status words are:
       - `prepared`: "queued";
       - `dispatched`: "running";
       - `completed`: "done";
       - `uncertain`: "outcome unknown";
       - anything else: the status itself.
   - **Next.**
     - While `item.decision` is non-null: "Nothing until you answer".
     - Otherwise, when `status?.next` is non-empty: `nextStepNote(next,
       nextRound)`.
     - Otherwise the row is left out.
   - **Pull request.** When `item.pRs` is non-empty, take the last PR.
     - Description: "#{number}", then " · draft" or " · ready".
     - Then " · conflicts with {target}" when `status?.mergeable` is
       `conflicting`.
     - Value: "{passed} of {total} checks passed", when the last round's CI
       has checks. Classify them with the same function that fills
       `WorkItemView.checks`, and count the `WorkItemCheckState.passed`
       ones. `FactoryCI` carries no expected count, so the total is the
       checks it holds.
   - **Unpushed work.** Only when `status?.unpushedKnown` is true and
     `unpushed > 0`. Description: "{n} commit(s) on the worker, not on the
     pull request".
   - **Worker.** When `status?.worker` is non-null.
     - Description: `roleWords(role)`.
     - Value: "running", "parked" or "not running", for `live`, `parked` and
       `stopped`.
3. In `WorkItemView`, add the field `now`. Fill it in `WorkItemView.of` with
   `nowOf(item, status, now ?? DateTime.now())`.

**Tests:**
- `now shows the step, the next step and unpushed work`:
  - A `worker_failed` item, whose last effect is a completed `implement`.
  - A status with next `publish`, unpushed 2 and known true, and a parked
    implementer.
  - Expect the rows Step, Next ("Nothing until you answer"), Unpushed work
    ("2 commits on …") and Worker ("parked").
- `now without a status shows only what the item holds`.
- `a conflicting pull request says so`.

**Verify:**
`cd app && flutter test test/model/work_item_model_test.dart` passes.

Parallel-safe with: Task 1.

## Task 3: The page order

**Goal:** the page draws, in order:
1. the stage strip;
2. the asks;
3. Now;
4. the latest activity;
5. the PR card;
6. the tabs.

**Files:**
- `app/lib/src/ui/factory/work_item_screen.dart`
- `app/test/ui/factory/work_item_test.dart`

**Steps:**
1. After the `ItemAsks` block, when `item.now` is non-empty, draw:
   - `SizedBox(height: Space.s16)`;
   - `Label(nowLabel)`;
   - `SizedBox(height: Space.s4)`;
   - `Rows` with one `RowItem(name:, description:, value:)` per `NowRow`.
2. After Now, when `item.activity` is non-empty, draw:
   - `SizedBox(height: Space.s16)`;
   - `Label(latestActivityLabel, count: item.activity.length)`;
   - `SizedBox(height: Space.s4)`;
   - `_activity(latest: true)`.

   With `latest`, `_activity` shows the newest `latestActivityCount` entries,
   newest first. Below the box, when there are more than five entries, it
   draws `Btn(showAllActivityLabel, onTap: …)`.
3. Show all calls:
   - `Sheet.show<void>(context, Sheet(title: 'Activity', child: _activity(latest: false)))`;
   - `_activity(latest: false)` draws every entry, newest first.
4. Remove the trailing `Label('Activity', …)` and its `_activity()` after the
   tab content.
5. Keep the empty text "Nothing has happened yet." and draw it under Latest
   activity when there is no history.

**Tests:**
- `now and the latest activity come before the tabs`:
  - Find the `Now` label, the `Latest activity` label and the first tab.
  - Assert their vertical order with `tester.getTopLeft`.
- `latest activity shows five, newest first, and show all opens the rest`:
  - An item with eight history events.
  - Five `ActivityRow`s show, and the first is the newest.
  - Tapping Show all opens a sheet with eight.
- `the activity block after the tabs is gone`.

**Verify:**
- `cd app && flutter test test/ui/factory/work_item_test.dart test/ui/factory/work_item_drill_in_test.dart`
  passes.
- `flutter test test/design_rules_test.dart test/tooltips_test.dart test/overflow_test.dart test/states_test.dart`
  passes.

## Task 4: Screens and shots

**Goal:** the registered work item screens show Now, and the shots look right.

**Files:**
- `app/test/support/screens.dart`
- `app/test/goldens/` (regenerated on Linux only)

**Steps:**
1. Give the plan 2 cases a history of at least seven entries:
   - `work item · a rejected report`;
   - `work item · GitHub unreachable`;
   - `work item · rounds used up`.

   Include `effect_completed`, `pr_conflicting` and the decision's own entry,
   so Show all appears and the sentences are exercised.
2. Run `scripts/ui-shots.sh "work item"` and read every PNG at 1440px and at
   the narrow width:
   - Now sits directly under the stop card.
   - The latest five activity entries are visible without scrolling at
     1440×900.
   - No row truncates its value.

**Verify:**
- `cd app && flutter test test/states_test.dart test/overflow_test.dart`
  passes.
- On Linux, `flutter test --update-goldens test/gallery_test.dart`, then a
  clean `flutter test test/gallery_test.dart`.

## Final verification

- `cd app && flutter analyze` is clean.
- `cd app && flutter test` passes.
- `scripts/ui-shots.sh "work item"`: on every case, the first screen shows the
  cause, the next step and the latest activity.
