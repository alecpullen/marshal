# Studio polish 3: the work item's Checks tab state, its Changes tab and its states

Factory: `key: studio-polish-3-work-item-states`, `needs: []`, `notAlongside: []`.

Make the Checks tab keep each finding's open panel and add result to that
finding and survive a changed findings list (R14), make the Changes tab say the
change is not being read instead of claiming the host is down (R15), give the
unavailable state a real age and the unauthorized state its host (R16), and
remove the no-op "Nothing to do" buttons and give the approve-together discard
an in-flight state (R17).

- **Design:** [../feature-spec.md](../feature-spec.md): findings F14, F15,
  F18–F20, requirements R14–R17, decision D7.
- **Authored against:** `main` at `2dbe66184`.
- **Executed as:** one commit per task, `studio-polish-3: task N — <title>`.

Read `docs/studio-flutter/design-system.md` §7 first: every state drawn here
uses the kit (`StateMessage`), never a bespoke widget.

---

## Findings

1. **`app/lib/src/ui/factory/checks_tab.dart`.**
   - Field declarations: `int? _open` (line 54); `_adding`, `_note`, `_failure`
     (403–409 and 430–436).
   - Build: the finding row's `onTap` sets `_open = index` (157); the panel at
     160–161 is `if (_open case final index?) _finding(context, index,
     item.findings[index])` — an unbounded index, no `didUpdateWidget`.
   - Action: `_action(context, index, finding)` (377–409) reads the tab-level
     `_note` and `_adding`; the Add button is disabled when `note != null`
     (385). `_add` (441–466) writes the shared `_note`/`_failure`.
   - `WorkItemFinding` (`work_item_model.dart:2444–2473`) has `title`,
     `detail`, `round`, `attribution` and no id.
2. **`app/lib/src/ui/factory/work_item_screen.dart`.**
   - `_tabContent` case 3 (789–801): `widget.changes ?? StateMessage.unavailable(
     host: widget.item.host, lastSeen: 'now', action: onRetry …)`.
   - `_stateMessage` (864–886): `StateKind.unauthorized => const
     StateMessage.unauthorized()` (873); `StateKind.unavailable =>
     StateMessage.unavailable(host: widget.item.host, lastSeen: 'now', …)`
     (875–878); `StateKind.stale => const StateMessage.stale(age: 'now')`.
   - `_now` is `widget.now ?? DateTime.now()` (380); `relativeAge(item.lastActive,
     _now)` is used at 498; `widget.item.host` and `item.lastActive` exist.
   - The design note `docs/studio-flutter/f6-1-work-items.md` ("Not done"):
     the Changes tab slot "says the change is not being read when the host
     passes none".
3. **`app/lib/src/ui/kit/state_message.dart`.**
   - `StateMessage.empty({required String this.message, required StateAction
     this.action})` (48–54); `StateKind.empty` build renders
     `Btn(action!.label, onTap: action!.onTap)` (170–180).
   - `StateMessage.unauthorized({super.key, String? host})` (105).
   - Fields: `final StateAction? action;` (134) is already nullable.
4. **No-op empty actions.** `agents_tab.dart:27`, `pulls_tab.dart:51`,
   `work_item_screen.dart:698`, `checks_tab.dart:65` and `:345`,
   `backlog_tab.dart:198` — each `StateAction('Nothing to do', onTap: () {})`.
5. **`app/lib/src/ui/factory/approve_together_sheet.dart`.**
   - `_discard` is 300–327: awaits the reason sheet, then
     `await widget.onDiscard?.call(ids, reason)`; no `_running` is set.
   - `_running` is set only in `_run` (363–417) and cleared in its `finally`;
     the discard button's guard is `_running || _discardTargets.isEmpty`
     (555–560).
6. **Tests.** `app/test/ui/factory/ocr_test.dart` and
   `criteria_checks_test.dart` pump `ChecksTab`;
   `app/test/kit/state_message_test.dart` exists; `app/test/states_test.dart`,
   `design_rules_test.dart`, `tooltips_test.dart` guard the kit's states;
   `app/test/support/screens.dart` registers the screens the shot harness
   renders (`scripts/ui-shots.sh`).

## Contracts

Kit change in `app/lib/src/ui/kit/state_message.dart`:

```dart
  /// One sentence saying what would appear here, and one action when the
  /// screen has one to offer (design-system.md §7).
  const StateMessage.empty({
    super.key,
    required String this.message,
    this.action,
  }) : kind = StateKind.empty,
       hostUp = false,
       detail = null,
       lines = 0;
```

`StateKind.empty` renders the `Btn` only when `action != null`.

---

## Task 1: `ChecksTab` keeps state per finding and is bounds-safe

**Goal.** Each finding owns its open panel and its add result; a changed or
shortened `findings` list never throws `RangeError`; adding finding A leaves
finding B's Add button enabled.

**Files.** `app/lib/src/ui/factory/checks_tab.dart`,
`app/test/ui/factory/checks_tab_test.dart` (new).

**Steps.**

1. Replace the `_open`, `_note`, `_failure`, `_adding` fields with a stable
   finding key and per-key state:

   ```dart
   /// A finding's identity across polls: the round and the text the reviewer
   /// wrote, which the poll rebuilds into a new list every time.
   String _keyOf(WorkItemFinding finding) =>
       '${finding.round}\u0000${finding.title}\u0000${finding.detail}';

   String? _openKey;
   final Map<String, ({bool adding, String? note, String? failure})> _sends = {};
   ```

2. In `build`, compute `final keys = [for (final f in item.findings)
   _keyOf(f)];` and the indexed row loop sets
   `setState(() => _openKey = key)`; (keep the `index` for `onAddToBacklog`).
   The panel is drawn only when `_openKey` is present in the current list:
   `final openAt = _openKey == null ? -1 : keys.indexOf(_openKey!); if (openAt
   >= 0) _finding(context, openAt, item.findings[openAt]);`.
3. `_finding`/`_action` take the finding's key (or finding + current index) and
   read/write `_sends[key]` instead of the shared fields: `_add` sets
   `_sends[key] = (adding: true, note: null, failure: null)`, awaits, then
   updates that entry on success/failure. The Add button is disabled only when
   that finding's entry is adding or has a note.
4. No `didUpdateWidget` is needed: nothing is indexed by a stored position.
5. Add `app/test/ui/factory/checks_tab_test.dart` with
   - `ChecksTab keeps each finding's add note to that finding`: two findings;
     tap the first's row, run its Add (a fake `onAddToBacklog` returning
     `(words: 'In the backlog', ok: true)`), then tap the second's row and
     assert its note is absent and its **Add to backlog** `Btn` has a non-null
     `onTap`.
   - `ChecksTab survives a findings list that shrinks`: open the second finding
     (index 1), rebuild the same `ChecksTab` with a one-finding item and assert
     `tester.takeException()` is null.

**Verify.**

```bash
cd app && flutter test test/ui/factory/checks_tab_test.dart test/ui/factory/ocr_test.dart test/ui/factory/criteria_checks_test.dart
```

All pass. Before the change the second Add is disabled and the shrink rebuild
throws.

---

## Task 2: The Changes tab says the change is not read; states show real ages and name the host

**Goal.** With `widget.changes == null`, case 3 of `_tabContent` draws a state
that says the change is not being read (no "unreachable", no "now ago", no
retry that cannot fill the slot); the unavailable state passes
`relativeAge(item.lastActive, _now)`; the unauthorized state names
`widget.item.host`.

**Files.** `app/lib/src/ui/factory/work_item_screen.dart`,
`app/test/ui/factory/work_item_screen_test.dart`.

**Steps.**

1. In `_tabContent` case 3 (789–801), replace the `StateMessage.unavailable`
   fallback with:

   ```dart
   3 =>
     widget.changes ??
         const StateMessage.planned(
           name: 'The change',
           note: 'This Studio does not read a work item’s branch yet.',
         ),
   ```

   (The `planned` state is the design system's "capability not built yet,
   never drawn as working"; the retry button is dropped because re-reading the
   item cannot fill the slot. Use the `kp`/design copy exactly, with the
   apostrophe as above.)
2. In `_stateMessage` (864–886):
   - `StateKind.unauthorized => StateMessage.unauthorized(host: widget.item.host)`;
   - `StateKind.unavailable => StateMessage.unavailable(host:
     widget.item.host, lastSeen: relativeAge(widget.item.lastActive, _now),
     action: retry)`;
   - `StateKind.stale => StateMessage.stale(age: relativeAge(
     widget.item.lastActive, _now))`.
3. `relativeAge(DateTime? at, DateTime now)` already exists and is used at
   line 498; call it the same way here. No new helper.
4. In `app/test/ui/factory/work_item_screen_test.dart` add (following that
   file's pump helper):
   - `WorkItemScreen changes tab without a changes widget says it is not read`:
     pump with `changes: null`, select tab index 3 (tap the Pull requests/Changes
     control as the file does), expect the text `This Studio does not read a
     work item’s branch yet.` and no `unreachable`/`Last seen now ago`;
   - `WorkItemScreen states show a real age and the host`: pump
     `StateKind.unavailable` and expect a `Last seen` text that is not
     `now ago`; pump `StateKind.unauthorized` and expect the item host name.

**Verify.**

```bash
cd app && flutter test test/ui/factory/work_item_screen_test.dart test/states_test.dart test/design_rules_test.dart test/tooltips_test.dart
```

All pass.

---

## Task 3: No no-op "Nothing to do" buttons; the approve-together discard is pending

**Goal.** `StateMessage.empty` accepts no action; every `'Nothing to do'`
no-op is gone; `ApproveTogetherSheet._discard` sets an in-flight state, shows
a pending word and disables its buttons until the bridge answers.

**Files.** `app/lib/src/ui/kit/state_message.dart`,
`docs/studio-flutter/design-system.md` (§7 Empty), `app/lib/src/ui/factory/
{agents_tab,pulls_tab,work_item_screen,checks_tab,approve_together_sheet}.dart`,
`app/lib/src/ui/project/backlog_tab.dart`, `app/test/kit/state_message_test.dart`,
`app/test/ui/factory/approve_together_sheet_test.dart`.

**Steps.**

1. Change `StateMessage.empty` to the optional-action constructor (Contracts)
   and in the `StateKind.empty` build render `Btn` only when `action != null`
   (wrap the `SizedBox(height: Space.s12)` + `Btn` in
   `if (action case final a?) ...[ ... ]`).
2. Update `docs/studio-flutter/design-system.md` §7's Empty bullet to "one
   sentence saying what would appear here, and one action when the screen has
   one" (match the document's wording style).
3. Update every no-op site found by
   `grep -rn "'Nothing to do'" app/lib app/test`:
   - omit `action:` in the `StateMessage.empty(...)` call;
   - in `work_item_screen.dart:698`, keep the existing real retry action when
     `widget.onRetryUsage != null` and pass `null` (no action) otherwise;
   - `checks_tab.dart:345` (the `StateKind.empty` fixture mapping) passes
     `StateMessage.empty(message: …)` without an action.
4. In `app/lib/src/ui/factory/approve_together_sheet.dart`:
   - add `bool _discarding = false;` beside `_running`;
   - in `_discard`: after the reason returns and before the call, `setState(()
     => { _discarding = true; _error = null; })`; `try { await
     widget.onDiscard?.call(ids, reason); … pop … } catch … finally { if
     (mounted) setState(() => _discarding = false); }`;
   - guard `_discard` entry on `_discarding` too; disable all buttons when
     `_running || _discarding` (the Close/Approve/Discard controls at 540–565);
   - the discard button's label becomes `_discarding ? 'Discarding…' :
     discardTogetherLabel`.
5. Tests:
   - `app/test/kit/state_message_test.dart`: add a test that
     `StateMessage.empty(message: 'x')` without an action renders no `Btn`.
   - `app/test/ui/factory/approve_together_sheet_test.dart`: start a discard
     whose `onDiscard` returns a `Completer<void>().future`; assert the buttons
     are disabled and `Discarding…` is shown until the completer completes,
     then the sheet pops. Follow the file's pump helper.
   - run `cd app && flutter test` to confirm `design_rules_test.dart`,
     `states_test.dart`, `gallery_test.dart` still pass (no golden changes:
     the gallery's empty state carries an action).

**Verify.**

```bash
cd app && grep -rn "'Nothing to do'" lib test; flutter test
```

`grep` prints nothing; every test passes.

---

## Final verification

```bash
cd app && flutter analyze && flutter test
```

No analyzer issues, all tests pass. Run `scripts/ui-shots.sh "work item"`
afterwards and eyeball the unavailable/unauthorized/empty shots if a display
is available (not required for the commit).

**Integration notes.**

- The kit's `StateMessage.empty` signature gains an optional action only; all
  existing callers with an action compile unchanged.
- `scripts/ui-shots.sh` renders the screens from `app/test/support/screens.dart`;
  no screen registration changes are needed for these states.
