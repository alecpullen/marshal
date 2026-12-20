# Studio ask flow: the answer field above its actions, and no repeated decision question

**Factory key** `studio-ask-answer-flow`
**Needs** None. **Not alongside** `e6abe8d6f44d2529623bb0c804924097`, `144632c889bb53c58988378430c73e07`, `46f1802d207252057119dc46b4a20f51`, `cf5aa1dbd65d982c55230928594aa82b`, `2c97abc1f6a248d3961fc03792e53ee9`, `19febe0d99e481ce5bb1d19bc6a79cec`.
**Spec** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Authored against** `main` at `07c4bfe02`.
**Executed as** one commit per task, `studio-ask-answer-flow: task N — <title>`.

**Goal** Two Noticeable/Minor findings about a decision ask, fixed on the
surfaces that answer one: `ItemAsks` draws the "Your answer" field inside the
ask card and ahead of the `Answer` button it enables, and the Floor inspector's
node card says "Waiting on your decision" instead of printing the decision
question a second time below the ask card that already asks it.

**Tech stack** Dart / Flutter 3.50, the Studio screens in `app/lib/src/ui/`.

Read AGENTS.md and `docs/studio-flutter/design-system.md` (§5, §7) before
editing, and `docs/studio-flutter/factory-floor.md` §7 for the Floor inspector.
Re-read every anchor named here on your execution base: line numbers drift
between the base the plan was authored against and the base it runs on.

## Global constraints

- Screens and kit build from `tokens.dart` only: no new number, colour or size
  (`app/test/design_rules_test.dart`).
- `ui/` never imports Material or Cupertino, and never imports `client/`
  (`app/test/boundary_test.dart`).
- Every `Tip` carries a non-empty message (`app/test/tooltips_test.dart`); every
  screen keeps its loading, empty, error and stale states
  (`app/test/states_test.dart`).
- The `AskCard` kit component is not edited here: the kit's own layout changes
  belong to `studio-kit-marks`. These tasks change only the screens and their
  tests.
- No control is removed, and no action is renamed: `Answer`, its disabled state
  until there are words, and the timings of the `Answer` callback are unchanged.
- No model or bridge change; the decision question still comes from
  `dag_model.dart` as before.

## Review focus

- A decision ask shows the question, then the "Your answer" field inside the
  card, then the actions, in that order on both the work item screen and the
  Floor inspector; the `Answer` button is still disabled until there are words.
- The Floor inspector prints the pending decision question once — in the ask
  card's title — and its node card reads "Waiting on your decision". A node
  whose ask card is not drawn still shows the question in the node card.
- Every existing answer path still posts the same body: a chosen label, the
  free text, and a retry naming the decision.

## Task 1 — `ItemAsks` draws the answer field inside the ask card, above its actions

**Files**
- `app/lib/src/ui/factory/item_asks.dart`
- `app/test/ui/factory/item_asks_test.dart`

- [ ] Update the failing test first in
  `app/test/ui/factory/item_asks_test.dart`: rename
  `'the answer field follows its decision'` to `'the answer field sits inside
  its ask card, above its actions'` and assert instead that the one `Field` is a
  descendant of the `AskCard`
  (`find.descendant(of: find.byType(AskCard), matching: find.byType(Field))`
  finds one widget) and that `tester.getTopLeft(find.byType(Field)).dy` is less
  than `tester.getTopLeft(find.widgetWithText(Btn, 'Answer')).dy`. Run it and
  see it fail while the field is still drawn below the card.
- [ ] In `item_asks.dart`'s `_card`, build the decision's field and pass it
  through `AskCard`'s `detail` slot, with the convergence findings above it when
  there are any, instead of drawing it below the card:
  - Replace the `detail:` argument with a `Column` built from this method's
    locals:

    ```dart
    final answerField = ask.kind == model.AskKind.decision
        ? Field(
            label: 'Your answer',
            controller: _draft.answer,
            hint: 'In your own words',
            // The answer action is drawn disabled until there are words, so
            // the card is rebuilt as the person types.
            onChanged: (_) => setState(() {}),
          )
        : null;
    final detail = convergence == null && answerField == null
        ? null
        : Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            mainAxisSize: MainAxisSize.min,
            children: [
              if (convergence != null) ConvergenceFindings(view: convergence),
              if (convergence != null && answerField != null)
                const SizedBox(height: Space.s12),
              if (answerField != null) answerField,
            ],
          );
    ```
    and pass `detail: detail` to `AskCard`.
  - Delete the `if (ask.kind == model.AskKind.decision) ...[ const
    SizedBox(height: Space.s8), Field(...) ]` block from the `Column` below the
    card. Leave the error states, the `RecoveryForm`, the `ConfirmAction` and
    the `Sending…`/`Merging…` line where they are.
  - Update the comment that explained why the field followed the card: the
    field is now inside the card and ahead of the actions it enables (§5).
- [ ] Keep every existing test passing unchanged: `'a decision takes the
  person's answer'`, `'a decision's answer is disabled until there are words'`,
  `'typing still answers beside the choices'` and `'tapping a choice answers
  with its label'` (they find the `Field` and the `Answer` button by type and
  text, not by position).
- [ ] Confirm the Field stays unique: `'a question journalled before the reason
  had a field still shows its question'` still expects one `Field`.
- **Verify** `cd app && flutter test test/ui/factory/item_asks_test.dart test/ui/thread/asks_in_place_test.dart test/ui/inbox/answerable_ask_test.dart test/design_rules_test.dart test/boundary_test.dart`

## Task 2 — The Floor inspector stops repeating the decision question

**Files**
- `app/lib/src/ui/floor/floor_inspector.dart`
- `app/test/ui/floor/floor_inspector_test.dart`

- [ ] Add failing coverage first in
  `app/test/ui/floor/floor_inspector_test.dart`, beside
  `'renders ItemAsks when itemView has a pending decision'`:
  - with a `WorkItemView` whose asks carry the decision, the decision question
    `'Should the drawer dock by default?'` appears exactly once on the panel
    (`find.text('Should the drawer dock by default?')` finds one widget), and
    `find.text('Waiting on your decision')` finds one widget;
  - with the decision on the item but no asks on the view
    (`itemView: null`), the node card still shows the question
    (`find.text('Should the drawer dock by default?')` finds one widget) and
    `'Waiting on your decision'` finds nothing.
- [ ] In `floor_inspector.dart`'s `build`, compute whether the ask card for the
  pending decision is drawn above the node card:

  ```dart
    // The ask card above already asks the pending decision's question, so the
    // node card names the wait rather than printing the question twice.
    final decisionAskDrawn =
        node.hasPendingDecision &&
        (itemView?.asks.any((ask) => ask.kind == AskKind.decision) ?? false);
    final nodeDetail = decisionAskDrawn
        ? 'Waiting on your decision'
        : node.detail;
  ```
  Add `import '../../model/inbox_model.dart' show AskKind;` if `AskKind` is not
  already in scope, and use `nodeDetail` in place of `node.detail` in the node
  card's `if (node.detail.isNotEmpty)` block — change the condition to
  `if (nodeDetail.isNotEmpty)` and the `Text` to `Text(nodeDetail, style: e.body)`.
- [ ] Do not touch `dag_model.dart`: the DAG node still carries the decision
  question in `detail` for any other reader.
- [ ] Confirm the existing decision test still passes with its answer path: the
  `Answer` action still posts `'Yes, dock on wide'` from the `Field` inside the
  card.
- **Verify** `cd app && flutter test test/ui/floor/floor_inspector_test.dart test/ui/floor/floor_screen_test.dart test/design_rules_test.dart test/states_test.dart test/tooltips_test.dart`
