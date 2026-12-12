# Factory legibility 2: stop cards that explain themselves

**Spec:** [factory-legibility.md](../factory-legibility.md), decisions D3, D4
and D5.
**Authored against:** `main` at `59140ebd`.
**Runs after:** plan 1, which adds `FactoryItemStatus`, `FactoryStore.statusOf`
and zero-round retries in the bridge.

## Goal

Every factory stop card says what happened in a sentence, and every Retry or
Keep waiting button says what the item will do next. A retry that is not about
rounds takes one click. A command that changed nothing says so on its card.

## Non-goals

- The Now panel and the activity wording: plan 3.
- New kit components. Every surface uses `AskCard`, `AskAction.note` and the
  existing `RecoveryForm`.
- Cards for needs (`need_failed`, `need_conflict`, `retarget_unavailable`),
  questions, delivery choices, drafts and completions. They keep their current
  words.

## Assumptions

- `asksOf(String host, FactoryItem item)` (`app/lib/src/model/work_item_model.dart`)
  builds an item's asks. It is also called by the inbox model
  (`app/lib/src/model/inbox_model.dart`, the loop over
  `factory?.items(host: host.name)`).
- The kit's `AskAction` (`app/lib/src/ui/kit/ask_card.dart`) already has
  `note`. The model's `AskAction` (`app/lib/src/model/inbox_model.dart`) does
  not.
- `ItemAsks._action` (`app/lib/src/ui/factory/item_asks.dart`) maps a model
  action to a kit action, and sets `note` only for blocked actions today.
- Design-system.md §8 governs the words: sentence case, no trailing full stop
  on a title, and plain verbs.

## Contracts

In `app/lib/src/model/work_item_model.dart`:

```dart
/// What a stop card says: its title and the one sentence that explains it.
@immutable
class StopCopy {
  const StopCopy(this.title, this.explanation);
  final String title;
  final String explanation;
}

/// The words for a stop, from its decision kind and the bridge's cause
/// (factory-legibility D2, D3).
StopCopy stopCopyOf(
  String kind,
  String cause, {
  String role = '',
  String step = '',
  String agent = '',
});

/// What a retry continues into, as a button's note, or null when the bridge
/// named no step (factory-legibility D3).
String? nextStepNote(String next, int nextRound);

/// A step's words in a sentence: "publishing the work", "the review".
String stepWords(String kind);

/// The one line a command that changed nothing leaves on its card, or null
/// when the item moved (factory-legibility D5).
String? commandOutcomeOf(FactoryItem before, FactoryItem after);

const keepWaitingLabel = 'Keep waiting';
const changeRetryLabel = 'Change rounds or profile';
const retryNote = 'Retry from the Studio';
```

In `app/lib/src/model/inbox_model.dart`, the model `AskAction` gains:

```dart
const AskAction(this.label, {this.primary = false, this.kind = AskActionKind.option, this.note});
final String? note;
```

The new field takes part in `==`, `hashCode` and `toString`.

Changed signatures:

```dart
List<Ask> asksOf(String host, FactoryItem item, {FactoryItemStatus? status});
factory WorkItemView.of(String host, FactoryItem item,
    {List<FactoryItem> items = const [], FactoryItemStatus? status});
// WorkItemView gains:
final bool retryNeedsRounds;
// FactoryStore gains:
String? outcomeOf(String host, String id);
// ItemAsks gains:
final String? outcome;
```

## Task 1: Stop copy and next-step notes

**Goal:** the words of D3 exist as pure functions with tests.

**Files:**
- `app/lib/src/model/work_item_model.dart`
- `app/test/model/work_item_model_test.dart`

**Steps:**
1. Add `StopCopy`, `stopCopyOf`, `nextStepNote`, `stepWords` and the three
   constants from Contracts. Put them near `failedAskTitle`, which stays for
   any kind with no copy below.
2. `stepWords(kind)` maps each step kind to its words; any other kind returns
   `kind`:

   | Kind | Words |
   |---|---|
   | `publish` | `publishing the work` |
   | `implement` | `the implementation` |
   | `resume` | `reopening the implementer` |
   | `spawn` | `starting a worker` |
   | `seed` | `preparing the checkout` |
   | `create_pr` | `opening the pull request` |
   | `park` | `parking the worker` |
   | `review` | `the review` |
   | `set_ready` | `marking the pull request ready` |
   | `set_draft` | `returning the pull request to draft` |
   | `restack` | `moving the work onto its new base` |
   | `stack` | `making the base` |

3. `stopCopyOf(kind, cause, …)` returns exactly the D3 table's title and
   explanation. `{role}` is `roleWords(role)` in lower case, defaulting to
   "the worker".
   - Cause decides first, for `report_rejected`, `worker_stopped`,
     `step_failed`, `forge_retrying`, `forge_unreachable` and
     `checks_blocked`.
   - Then kind, for `ci_wait`, `conflict`, `exhausted`, `no_progress` and
     `recovery`.
   - `step_failed`: the title is "{Step} failed", where Step is `stepWords`
     with its first letter capitalised. The explanation is "The factory could
     not finish {stepWords}."
   - `recovery`: the explanation names `agent` when it is non-empty, and "the
     worker" otherwise.
   - Anything else: the title is `failedAskTitle` and the explanation is empty.
4. `nextStepNote(next, nextRound)` returns D3's note table. `implement` reads
   "Starts implementation round {nextRound}", or "Starts another implementation
   round" when `nextRound` is 0. An empty `next` returns null.

**Tests** (in a new `group('stop copy', …)` in `work_item_model_test.dart`):
- `a rejected report names the worker and keeps the work`: role `implementer`
  gives the title "The worker's report couldn't be read" and an explanation
  containing "the implementer" and "kept in the checkout".
- `a forge stop says GitHub`.
- `a retrying forge stop says it carries on by itself`.
- `a failed step names the step`: `step_failed` with step `publish` gives
  "Publishing the work failed".
- `checks blocked and forge unreachable differ`.
- `recovery names the agent`.
- `an unknown kind falls back to the work stopped`.
- `next step notes`: `publish`, then `implement` with round 3, then an empty
  next, which gives null.

**Verify:**
`cd app && flutter test test/model/work_item_model_test.dart` passes.

## Task 2: Asks use the status

**Goal:** `asksOf` builds factory stop cards from `stopCopyOf` and the status.
Action notes come from `nextStepNote`. `ci_wait` offers Keep waiting.

**Files:**
- `app/lib/src/model/inbox_model.dart` (the model `AskAction` gains `note`)
- `app/lib/src/model/work_item_model.dart`
- `app/test/model/work_item_model_test.dart`

**Steps:**
1. Add `note` to the model `AskAction` as in Contracts.
2. Give `asksOf` the optional `status` parameter. In its last decision branch,
   the one that today chooses between `recoveryAskTitle`, `deliveryAskTitle`
   and `failedAskTitle`, keep `delivery_decision` exactly as it is. For every
   other kind:
   - **Copy.** `copy = stopCopyOf(decision.kind, status?.cause ?? '',
     role: <last effect's workerRole>, step: <last effect's kind>,
     agent: workerIDOf(item))`.
   - **Title.** `copy.title`.
   - **Body.** `copy.explanation`, then a blank line, then
     `The factory said: {reason}` when the reason is non-empty. When the
     explanation is empty, the body is the reason alone, as today.
   - **Actions.**
     - `recovery`: `checkAgainLabel` (primary) and `workerStoppedLabel`, as
       today. Neither gets a note.
     - `ci_wait`: one primary `keepWaitingLabel`, with note
       `nextStepNote(status?.next ?? '', status?.nextRound ?? 0)`.
     - Every other kind: one primary `retryLabel`, with that same note, plus
       a non-primary `changeRetryLabel`.
3. Keep `recoveryAskTitle`. `stopCopyOf('recovery', …)` returns the new title,
   so the constant is now used only by tests that pin the old words. Update
   those tests to the new title.
4. In `WorkItemView.of`, add the `status` parameter. Pass it to
   `asksOf(host, item, status: status)`. Set `retryNeedsRounds` to
   `status?.retryNeedsRounds ?? true`: with no status, keep today's form.
5. In `inbox_model.dart`, change the call in the factory loop to
   `asksOf(host.name, item, status: factory?.statusOf(host.name, item.id))`.

**Tests:**
- `a rejected report card explains and notes the next step`: a `worker_failed`
  item, with a status of cause `report_rejected` and next `publish`, gives the
  title from task 1, a body ending with "The factory said: factory worker
  result invalid: …", and a Retry whose note is "Pushes the kept work, then
  waits for checks".
- `ci_wait offers keep waiting`.
- `without a status the card still explains from the kind`: `exhausted` with
  no status gives "The repair rounds are used up".
- `recovery keeps its two actions`.

**Verify:**
- `cd app && flutter test test/model/work_item_model_test.dart test/model/inbox_model_test.dart`
  passes.

## Task 3: One-click Retry on the card

**Goal:**
- Retry and Keep waiting send at once, with zero rounds and `retryNote`.
- The rounds and profile form appears only when the status says rounds are
  needed, or after Change rounds or profile.
- Notes are drawn under their buttons.

**Files:**
- `app/lib/src/ui/factory/item_asks.dart`
- `app/test/ui/factory/item_asks_test.dart`

**Steps:**
1. In `_ItemAsksState`, add `bool _changing = false`.
2. Change `_retries(ask)` to say whether the card shows the form. That is when
   the ask has a `retryLabel` action and either `widget.item.retryNeedsRounds`
   or `_changing` is true. The form block in `_card` is gated on it as today.
3. In `_act`, case `model.AskKind.recovery`:
   - `retryLabel` and `keepWaitingLabel` send `widget.onRetryWork`:
     - with `_choice` when the form is showing;
     - otherwise with `const RecoveryChoice(rounds: 0, note: retryNote)`.
   - `changeRetryLabel` sets `_changing = true` and sends nothing.
4. In `_action`:
   - `retryProblem(_choice)` applies only while the form is showing.
   - When the action has no blocking note, pass the model action's `note` as
     the kit action's `note`.
   - `changeRetryLabel` is hidden (not built) while the form is already
     showing.
5. In `recovery_form.dart`, leave `retryProblem` as it is. It refuses 0 rounds
   in the form, which is right: the form appears only when rounds are needed or
   the person chose to change them.

**Tests:**
- `retry sends at once with no rounds`:
  - Pump `ItemAsks` with a `worker_failed` view whose `retryNeedsRounds` is
    false.
  - Tap Retry. `onRetryWork` receives rounds 0 and note `Retry from the
    Studio`.
  - The Extra rounds field is not present.
- `an exhausted card shows the form`: with `retryNeedsRounds` true, the Extra
  rounds field is present and Retry sends the form's choice.
- `change rounds or profile opens the form`.
- `the next step note is drawn`: the text "Pushes the kept work, then waits
  for checks" is found.

**Verify:**
- `cd app && flutter test test/ui/factory/item_asks_test.dart` passes.
- `flutter test test/tooltips_test.dart test/design_rules_test.dart` passes.

## Task 4: A command that changed nothing says so

**Goal:** the store records an outcome line when a command leaves the item's
decision as it was, and the card draws it.

**Files:**
- `app/lib/src/model/work_item_model.dart` (`commandOutcomeOf`)
- `app/lib/src/model/factory_store.dart`
- `app/lib/src/ui/factory/item_asks.dart`
- `app/lib/src/ui/shell/shell.dart`
- `app/test/model/factory_store_test.dart`
- `app/test/ui/factory/item_asks_test.dart`

**Steps:**
1. `commandOutcomeOf(before, after)` returns
   `'Sent. Nothing changed: the factory still holds this decision.'` when both
   have a decision with equal `kind` and equal trimmed `reason`. Otherwise it
   returns null. The ids may differ: a reconcile that re-raises the same
   decision writes a new id.
2. In `FactoryStore`:
   - Add `final _outcomes = <String, ({int version, String text})>{};`, keyed
     the way `_conflicts` is keyed.
   - In `command`, after a successful send, compute
     `commandOutcomeOf(current, answered)` from the item before the send and
     the item it returned.
     - When it is non-null, store it with the answered item's version.
     - Otherwise, remove the key.
   - In `_read`, drop an outcome whose item's version is now greater than the
     stored version.
   - Add `outcomeOf(host, id)`.
3. In `ItemAsks`:
   - Add the `outcome` field.
   - In `build`, after the conflict text, draw `outcome` when non-empty, as
     `Text(outcome, style: e.small.tint(e.muted))` followed by
     `SizedBox(height: Space.s8)`. That is the same shape as the conflict line,
     muted rather than error-tinted.
4. In `shell.dart`, wherever `ItemAsks` or `WorkItemScreen` receives
   `conflict: _error ?? store.conflictOf(host, item.id)`, pass the outcome the
   same way:
   - the work item screen near the `WorkItemView.of(host, item, items: …)`
     call;
   - the floor inspector host near `final view = WorkItemView.of(host, item);`.

   Thread the value through `WorkItemScreen` and `FloorInspector` to `ItemAsks`
   as a new optional `outcome` parameter beside `conflict`. Also pass
   `status: store.statusOf(host, item.id)` to both `WorkItemView.of` calls.

**Tests:**
- In `factory_store_test.dart`, `a reconcile that changes nothing leaves an
  outcome`:
  - The fake bridge answers the command with the same decision kind and reason
    under a new id.
  - `outcomeOf` returns the line.
  - After a refresh that serves a newer version, it returns null.
- In `item_asks_test.dart`, `an outcome is drawn under the actions`.

**Verify:**
- `cd app && flutter test test/model/factory_store_test.dart test/ui/factory/item_asks_test.dart test/ui/factory/work_item_test.dart test/ui/floor/floor_inspector_test.dart`
  passes.

## Task 5: Screens, fixtures and shots

**Goal:** the registered screens show the new cards, and the gallery and
states tests cover them.

**Files:**
- `app/test/support/screens.dart`
- `app/test/goldens/` (regenerated on Linux only)

**Steps:**
1. Add these work item cases to `screens.dart`, beside `work item · a failure`
   and `work item · an unknown outcome`. Each is built with a
   `FactoryItemStatus`:
   - `work item · a rejected report` (cause `report_rejected`, next `publish`);
   - `work item · GitHub unreachable` (`ci_unavailable`, cause
     `forge_unreachable`);
   - `work item · rounds used up` (`exhausted`, `retryNeedsRounds` true).
2. Render them with `scripts/ui-shots.sh "work item"` and look at each PNG.
   - Each title is one line at 1440px.
   - The note is under its button.
   - The form appears only on the rounds-used-up card.

**Verify:**
- `cd app && flutter test test/states_test.dart test/overflow_test.dart test/tooltips_test.dart`
  passes.
- On Linux: `flutter test --update-goldens test/gallery_test.dart`, then
  `flutter test test/gallery_test.dart`.

## Final verification

- `cd app && flutter analyze` is clean.
- `cd app && flutter test` passes.
- `scripts/ui-shots.sh "work item"` renders every work item case.
- Read the three new PNGs: each card states a cause and, where it retries, a
  next step.
