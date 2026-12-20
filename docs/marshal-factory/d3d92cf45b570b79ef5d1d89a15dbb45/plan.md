# Studio floor: the empty floor says it once, and the worker rack hint says what to do

**Factory key** `studio-floor-empty-state`
**Needs** None. **Not alongside** `e6abe8d6f44d2529623bb0c804924097`, `144632c889bb53c58988378430c73e07`, `19febe0d99e481ce5bb1d19bc6a79cec`.
**Spec** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Authored against** `main` at `07c4bfe02`.
**Executed as** one commit per task, `studio-floor-empty-state: task N — <title>`.

**Goal** Two Minor findings on the Factory floor: an empty floor currently draws
five "Nothing in this station" placeholders above a centred "No active work
items on the factory floor.", stating the same emptiness six times; and the
worker rack's hint ("Click a worker to inspect transcript or copy TUI command")
narrates the interface and says "Click" on a layout that touch devices use.

**Tech stack** Dart / Flutter 3.50, the Studio screens and kit in `app/`.

Read AGENTS.md and `docs/studio-flutter/design-system.md` (§5, §7, §8) and
`docs/studio-flutter/factory-floor.md` §5 and §7 before editing. Re-read every
anchor named here on your execution base: line numbers drift between the base
the plan was authored against and the base it runs on.

## Global constraints

- Screens and kit build from `tokens.dart` only: no new number, colour or size
  (`app/test/design_rules_test.dart`).
- `ui/` never imports Material or Cupertino (`app/test/boundary_test.dart`).
- The empty floor keeps its five `PipelineBay` stations, their ordinals, labels
  and counts, and the centred `StateMessage` with its "New work item" action;
  what goes is the repeated placeholder line.
- No new `PipelineBay` parameter: `empty` already exists and its default stays
  `'Nothing in this station'`, so every other caller is unchanged.
- No control is removed and no callback changes.
- Copy changes are exactly the two strings the spec's Rewritten copy table
  names, and the tests asserting them are updated in the same commit.

## Review focus

- An empty floor at 1440 shows the five station headers, one centred "No active
  work items on the factory floor." and the "New work item" button; the phrase
  "Nothing in this station" does not appear.
- A `PipelineBay` built with no `empty` text still draws the header and the
  count and no placeholder; one built with the default still says "Nothing in
  this station".
- The worker rack hint reads "Select a worker to inspect its transcript or copy
  the TUI command".

## Task 1 — The empty floor states its emptiness once

**Files**
- `app/lib/src/ui/kit/pipeline_bay.dart`
- `app/lib/src/ui/floor/floor_screen.dart`
- `app/test/kit/pipeline_bay_test.dart`
- `app/test/ui/floor/floor_screen_test.dart`

- [ ] Add failing coverage first:
  - in `app/test/kit/pipeline_bay_test.dart`, a test
    `'an empty bay with no placeholder text draws none'`: a `PipelineBay` with
    `empty: ''`, `count: 0` and no children draws its ordinal, label and `0`,
    draws no text under them, and `tester.takeException()` is null;
  - in `app/test/ui/floor/floor_screen_test.dart`, in
    `'idle floor on desktop keeps 5 empty bays, empty state, active rack, and
    one CTA'`, replace
    `expect(find.text('Nothing in this station'), findsNWidgets(5));` with
    `expect(find.text('Nothing in this station'), findsNothing);` and add
    `expect(find.text('No active work items on the factory floor.'),
    findsOneWidget);`.
- [ ] In `pipeline_bay.dart`, draw the placeholder only when `empty` has words,
  and document the parameter:

  ```dart
          if (children.isEmpty)
            if (empty.isNotEmpty) Text(empty, style: e.small.tint(e.faint))
            else
              const SizedBox.shrink()
          else
            Column(
  ```
  and on `empty`'s field say: what an empty station says; an empty string draws
  no placeholder, for a layout whose message states the emptiness itself (the
  Floor with no work items).
- [ ] In `floor_screen.dart`'s `_bayFor`, pass the empty placeholder only when
  the bay is carrying cards:

  ```dart
    final bay = PipelineBay(
      ordinal: ordinal,
      label: label,
      count: orders.length,
      empty: emptyOnly ? '' : 'Nothing in this station',
      children: children,
    );
  ```
- [ ] Check the narrow empty layout (floor_screen.dart, the `if (isEmpty)` block
  for `isNarrow`) still draws its centred message and its rack: it does not use
  the `emptyOnly` bays, so nothing changes there. Add a narrow empty assertion
  beside the desktop one only if an existing narrow empty test is present;
  otherwise leave it.
- **Verify** `cd app && flutter test test/kit/pipeline_bay_test.dart test/ui/floor/floor_screen_test.dart test/ui/floor/floor_rack_narrow_test.dart test/design_rules_test.dart test/states_test.dart`

## Task 2 — The worker rack's hint says what to do, on touch too

**Files**
- `app/lib/src/ui/floor/floor_screen.dart`
- `app/test/ui/floor/floor_screen_test.dart`

- [ ] Update the assertion first in
  `app/test/ui/floor/floor_screen_test.dart` (the test that reads
  `rack.hint`): it now expects
  `'Select a worker to inspect its transcript or copy the TUI command'`.
- [ ] In `floor_screen.dart`'s `_workerRack`, change the `WorkerRack`'s `hint`
  to that string. Nothing else in the rack changes: the slots, their tooltips
  and the selection callback stay as they are.
- [ ] Grep for the old wording and confirm it is gone:
  `cd app && grep -rn "Click a worker" lib test` prints nothing.
- **Verify** `cd app && flutter test test/ui/floor/floor_screen_test.dart test/ui/floor/floor_rack_narrow_test.dart test/design_rules_test.dart test/overflow_test.dart`
