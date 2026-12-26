# Studio: five small fixes: plan

- **Goal:** fix the five small problems in the spec, each in its own commit.
- **Spec:** `docs/studio-small-fixes/feature-spec.md` (S1–S5)
- **Base commit:** `85422604d` on `main`. Every anchor below was checked there.
- **Non-goals:** daemon changes, new kit components, new screens.
- **Assumptions:** `FactoryItemStatus.waitingItems` is already in the Dart contract; the backlog's `PUT` already accepts `state: open` on a dropped entry.

Read `docs/studio-flutter/design-system.md` before changing anything under
`app/lib/src/ui/`. Use only the kit and `tokens.dart`.

## Contracts

In `app/lib/src/model/floor_list_model.dart`, replacing `_lower`:

```dart
/// A work item's title inside a sentence, as written and in quotes:
/// "Waits for “Claude's plan usage”".
String _quoted(String title) => '\u201C$title\u201D';

/// The title of the item a need wait names: the first of the status's
/// `waitingItems`, else the first of [needs]. Null when neither names one, or
/// when [titles] does not hold it.
String? _neededTitle(
  FactoryItemStatus? status,
  List<String> needs,
  Map<String, String> titles,
);
```

In `app/lib/src/ui/kit/narration.dart`, on `_NarrationState`:

```dart
/// A run of prose as it is drawn. In a document a line break inside a
/// paragraph is a space, as Markdown reads it; elsewhere it is kept, because a
/// reply's writer broke the line on purpose.
String _prose(String text);
```

In `app/lib/src/ui/factory/overview_sections.dart`:

```dart
/// [text] with its Markdown code marks taken out, for a line that draws plain
/// words only.
String withoutCodeMarks(String text);
```

In `app/lib/src/model/backlog_picker_model.dart`, on `BacklogPickerModel`:

```dart
/// Whether the last drop can still be undone: it dropped something, and
/// nothing was chosen or dropped since.
bool get canUndoDrop;

/// Reopens what the last drop dropped, one entry at a time over its stored
/// version, then reads the backlog again. [outcome] says how many came back
/// and which did not and why. Does nothing while [busy] or when there is
/// nothing to undo.
Future<void> undoDrop();
```

## Task 1: Titles keep their capitals

**Goal:** a waiting row quotes the title as written and names the item it waits for.

**Files:** `app/lib/src/model/floor_list_model.dart`, `app/test/model/floor_list_model_test.dart`

**Steps:**

1. Add `_quoted` and `_neededTitle`; delete `_lower`.
2. In the ready case use `'Ready to merge after ${_quoted(title)} ($short)'`.
3. In `_queuedNowLine`, use `_quoted(title)` in the `not_alongside` line. In the `need` case, after the held words, take the title from `_neededTitle(status, needs, titles)`: null gives `'Waits for a need'`, otherwise `'Waits for ${_quoted(title)}'`. This replaces the `needs.isEmpty` return, because the status can name a need the row's item does not list. Use the same helper, with a null status, in the fallback under the switch.
4. Update the expectations that lower-case a title, such as `'Waits for the queue spec'`, which becomes `'Waits for “The queue spec”'`, and the same strings anywhere else under `app/test`.

**Tests**, in the group `a queued row says what it waits for`:

- `a title that starts with a name keeps its capital`: a need titled `Claude's plan usage` reads `Waits for “Claude's plan usage”`.
- `the need the daemon names is the one named`: an item with needs `item-1` and `item-3` and `waitingItems: ['item-3']` names the title of `item-3`.

**Verify:** `cd app && flutter test test/model/floor_list_model_test.dart` passes, and `git grep -n '_lower(' -- app/lib/src/model/floor_list_model.dart` finds nothing.

**Commit:** `studio-small-fixes: task 1 — titles keep their capitals`, with the trailer `Plan-step: 1`.

## Task 2: A plan reads as paragraphs

**Goal:** a document's wrapped lines flow, and the Plan tab is drawn as a document.

**Files:** `app/lib/src/ui/kit/narration.dart`, `app/lib/src/ui/factory/plan_tab.dart`, `docs/studio-flutter/design-system.md`, `app/test/kit/narration_test.dart`

**Steps:**

1. Add `_prose`: when `widget.document` is true, replace each newline together with the spaces and tabs around it by one space; otherwise return the text unchanged.
2. In `_inline`, pass `node.text` in the `md.Text` case and `node.textContent` in the `strong` and `a` cases through `_prose`. Leave `code`, `pre` and `br` alone: a `br` is a break the writer asked for.
3. In `plan_tab.dart`, make `Narration(text: plan)` `Narration(text: plan, document: true)`.
4. In the `Narration` row of the design system's component table add: "In a document a single line break inside a paragraph is a space; a reply keeps its breaks."

**Tests**, in `narration_test.dart`:

- `a document joins a wrapped paragraph`: `'one\ntwo'` with `document: true` is found as `one two`.
- `a document joins a wrapped list item`: `'- one\n  two'` with `document: true` shows `one two`.
- `a reply keeps its line breaks`: the same paragraph without `document` still holds the newline.
- `a document keeps a break that was asked for`: `'one  \ntwo'` with `document: true` still breaks.

**Verify:** `cd app && flutter test test/kit/narration_test.dart test/ui/factory/plan_source_test.dart test/gallery_test.dart` passes. If a gallery golden changed because its document text was wrapped, regenerate it on Linux with `flutter test --update-goldens test/gallery_test.dart` and commit it.

**Commit:** `studio-small-fixes: task 2 — a plan reads as paragraphs`, with the trailer `Plan-step: 2`.

## Task 3: What changed is drawn as Markdown

**Goal:** no raw backticks on an item's Overview.

**Files:** `app/lib/src/ui/factory/overview_sections.dart`, `app/lib/src/ui/factory/work_item_screen.dart`, `app/test/ui/factory/work_item_overview_test.dart`

**Steps:**

1. In `OverviewChanged`, replace `Text(changed.text, style: e.body)` with `Narration(text: changed.text)`. A `Narration` ends each block with its own `Space.s12`, so delete the `SizedBox(height: Space.s4)` before the line that names the round.
2. Add `withoutCodeMarks`: it removes every backtick and changes nothing else.
3. In `work_item_screen.dart`, under `Label(leftForPersonLabel, …)`, name each `RowItem` `withoutCodeMarks(step)`.

**Tests**, in `work_item_overview_test.dart`:

- `what changed draws code as code`: a summary holding `` `go vet` `` shows `go vet` and no backtick.
- `a step left for a person shows no backticks`: the same for one `leftForPerson` step.

**Verify:** `cd app && flutter test test/ui/factory/work_item_overview_test.dart test/design_rules_test.dart` passes.

**Commit:** `studio-small-fixes: task 3 — what changed is drawn as Markdown`, with the trailer `Plan-step: 3`.

## Task 4: Undo a drop

**Goal:** the picker's outcome line offers *Undo* after a drop.

**Files:** `app/lib/src/model/backlog_picker_model.dart`, `app/lib/src/ui/marshal/backlog_picker.dart`, `app/test/model/backlog_picker_test.dart`, `app/test/ui/talk/backlog_picker_test.dart`

**Steps:**

1. Keep the picks the last drop dropped in a private list. `drop` clears it when it starts and fills it from `picks` whose ids are in `dropped`, before its final `notifyListeners`. `toggle` and `chooseFile` clear it where they clear `_outcome`. `canUndoDrop` is that the list is not empty and `_busy` is false.
2. Write `undoDrop`. Set `_busy`, clear `_outcome`, notify. For each pick, and for each id in its `also`, read `_bridge.backlogEntry(id)` for the version and send `updateBacklogEntry` with `state: 'open'`, a request id from `mintRequestId('backlog-reopen')` and no `note`, because the daemon refuses a note with any state but `dropped`. An entry already open counts as reopened and is not written. A `BridgeFailure` on one id is collected and the rest go on.
3. Count picks, not ids: a pick is reopened when its own id is. The outcome is `Reopened N.`, followed by `Not reopened: “title”, because reason.` for the picks that failed, with `describeFailure` as the reason. Any other error ends the loop and adds `The undo did not finish.` and its words.
4. Clear the list, whether or not all came back, clear `_busy`, notify, then `await load()`, as `drop` ends. Check `_disposed` after the loop as `drop` does.
5. Change `drop`'s sentence `Dropped N. Reopen from the project's Backlog tab.` to `Dropped N.`, since the way back is beside it.
6. In `backlog_picker.dart`, where the outcome words are drawn under the `Hairline`, make the `Text` a `Row` of an `Expanded` with the same `Text` and, when `_model.canUndoDrop`, `Btn('Undo', onTap: () => unawaited(_model.undoDrop()))` after a `SizedBox(width: Space.s8)`. Keep the `Semantics` live region around the words only.

**Tests**, in `test/model/backlog_picker_test.dart`:

- `a drop can be undone`: after dropping one written entry and one note with one `also`, `undoDrop` sends three `PUT`s with `state: open` and no note, and the outcome is `Reopened 2.`
- `undo names what it could not reopen`: a 409 on one entry leaves the other reopened and names the first.
- `choosing something ends the undo`: `canUndoDrop` is false after `toggle`.

In `test/ui/talk/backlog_picker_test.dart`:

- `Undo is offered after a drop and gone after it is used`.

**Verify:** `cd app && flutter test test/model/backlog_picker_test.dart test/ui/talk/backlog_picker_test.dart` passes.

**Commit:** `studio-small-fixes: task 4 — undo a drop from the backlog picker`, with the trailer `Plan-step: 4`.

## Task 5: The credential menus tick the one in use

**Goal:** both credential menus show the current choice.

**Files:** `app/lib/src/ui/settings/connections_section.dart`, `app/lib/src/ui/shell/new_project_sheet.dart`, `app/test/ui/settings_connections_test.dart`, `app/test/ui/shell/new_project_test.dart`

**Steps:**

1. In `_credentialChoice`, give each stored credential's `MenuChoice` `selected: choice.id == current`. The *A new credential* and *No credential* choices stay unselected: *No credential* is only offered while one is in use.
2. In `new_project_sheet.dart`, give *Host's own git* `selected: model.credential == null` and each credential `selected: model.credential == choice.id`.

**Tests:**

- In `settings_connections_test.dart`, `the credential in use is ticked`: open the menu and find the one `MenuChoice` in `Menu.choices` with `selected` true; its name is the connection's credential.
- In `new_project_test.dart`, `the chosen credential is ticked`: *Host's own git* is selected at first, and the credential is after it is chosen.

**Verify:** `cd app && flutter test test/ui/settings_connections_test.dart test/ui/shell/new_project_test.dart` passes.

**Commit:** `studio-small-fixes: task 5 — the credential menus tick the one in use`, with the trailer `Plan-step: 5`.

## Final verification

```bash
cd app
dart format --output=none --set-exit-if-changed lib test
flutter analyze
flutter test
```

All pass.

## Integration note

The tasks can be reviewed one at a time. No route or contract changes. Screens
with a waiting row, a plan or an Overview look different, so the pull request
should show the Plan tab, the Overview and the picker after a drop.
