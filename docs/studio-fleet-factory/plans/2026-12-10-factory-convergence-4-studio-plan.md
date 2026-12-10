# Factory convergence 4: the Studio offers accept, more rounds, or stop

When an item stops on `exhausted`, `not_converging` or `no_progress`, the
Studio shows its open findings and the trend of its rounds. It offers three
answers: accept and mark ready, more rounds, or stop. The
[design](../factory-convergence-design.md), C5, is the contract.

- **Authored against**: `main` at `296fb68c`.
- **Executed as**: one commit per task, `factory-convergence-4: task N — <title>`.
- **Depends on**: plan 3, which adds the `accept` command, the
  `not_converging` decision and `FactoryAcceptance` in the contract and the
  Dart module. Re-read the files below on `main` before starting.

## Before you start

Read `docs/studio-flutter/design-system.md`. It is normative under
`app/lib/src/ui/`:
- kit components only;
- every number and colour from `tokens.dart`;
- a tooltip on every unlabelled control;
- loading, empty, stale, error and unavailable handled;
- new cases registered in `app/test/support/screens.dart`.

Reuse `AskCard` and `StateMessage`, and never draw a second version. A piece
the kit lacks is added to the design system first (§10).

## Findings

All anchors are on `main` at `296fb68c`.

1. **A decision's answers are offered in two places:**
   - the work item's recovery form, `app/lib/src/ui/factory/recovery_form.dart`
     (`RecoveryChoice`: profile, rounds, note), used by `work_item_screen.dart`
     and `floor_inspector.dart`, and wired in the shell
     (`app/lib/src/ui/shell/shell.dart:4101–4120`) to `FactoryStore.retry` and
     `stopItem`;
   - the item's asks, `app/lib/src/ui/factory/item_asks.dart`.
2. **The store's commands** are in `app/lib/src/model/factory_store.dart`:
   - `command` (`:321`);
   - `retry` (`:417`), which posts `additionalRounds`;
   - `stopItem` (`:505`).
3. **The inbox's ask model** (`app/lib/src/model/inbox_model.dart`) has
   `AskActionKind`, with `retry` handled at `:709` and `:779`. It renders
   asks with `AnswerableAsk` (`app/lib/src/ui/inbox/answerable_ask.dart`).

## Task 1: The model

**Goal:** a stopped item's view carries the findings and the trend the card
shows, and the store can accept.

**Steps:**
1. **The store.** Add `accept(host, id, decisionId, reason)` to
   `FactoryStore`, posting the `accept` command the way `retry` posts its
   command. It returns the item, and surfaces a conflict's reason as an
   error.
2. **The view.** In the work item's view model, for an item whose decision
   is `exhausted`, `not_converging` or `no_progress`, expose:
   - **The open findings** of the latest round's review, ordered blocking,
     should-fix, then nit, each with its title and path. A finding whose
     `reportedSeverity` differs shows "reported as should-fix" as its detail.
   - **The trend:** the blocking and should-fix count of each complete review
     under the current approval, oldest first.
   - **Whether accept is possible,** and if not, why. There are three
     reasons:
     - "A blocking finding is open";
     - "Checks have not passed";
     - "The latest round has not been reviewed".

     These are the same rules the bridge applies. The bridge still decides:
     the model only explains.
3. **The decision kind.** Give `not_converging` a headline: "Review rounds
   are not converging".

**Tests** (`app/test/model/`, beside the work item model's tests):
- the order of the findings;
- the trend;
- each of the three "cannot accept" reasons;
- a `reportedSeverity` detail;
- `accept` posts the command and surfaces a conflict.

**Verify:** `cd app && flutter test test/model/`.

## Task 2: The card

**Goal:** the person sees what is open, and can choose among accept, more
rounds and stop.

**Steps:**
1. **The findings.** In the recovery form, or wherever the work item answers
   these decisions after task 1's read, show:
   - the decision's headline;
   - the trend, as one line such as "Should-fix per review: 4 → 2 → 1 → 1 → 1";
   - the open findings as a compact list, with blocking and should-fix
     first. Nits are behind a disclosure when there are more than three.
2. **The actions:**
   - **Accept and mark ready** is primary only when accept is possible. It
     opens a short sheet asking for the reason, which is required, and
     states that the findings will be listed on the pull request. When
     accept is not possible, the control is disabled, and its tooltip gives
     the reason from task 1.
   - **More rounds** is the existing retry, unchanged.
   - **Stop** is the existing stop, unchanged.
3. **Errors.** A refused accept shows the bridge's reason with
   `StateMessage`, and keeps the reason the person typed.

**Tests** (widget tests beside the recovery form's):
- accept is enabled with a should-fix and passed checks;
- it is disabled with a tooltip for each reason;
- the reason sheet refuses a blank reason;
- an accept posts once;
- a refusal shows the reason and keeps the text;
- more rounds and stop behave as before.

**Verify:**
- `cd app && flutter test test/ui/factory/ test/tooltips_test.dart test/design_rules_test.dart`.

## Task 3: The Floor and the inbox

**Goal:** wherever a stopped item appears, the decision reads correctly, and
leads to the card.

**Steps:**
1. **The Floor inspector** (`floor_inspector.dart`) uses the same form as the
   work item, so check that it shows the findings and actions.
2. **The inbox's ask** for these decisions names the decision's headline and
   opens the work item. It does not offer accept inline: accepting needs the
   findings in view.
3. **Stage words.** Any stage or status word list in the model that
   enumerates decision kinds gains `not_converging`. Find them with
   `rg -n "no_progress" app/lib`.

**Tests:**
- an inbox ask for `not_converging` has the headline and an open action;
- the Floor inspector shows the accept action.

**Verify:** `cd app && flutter test test/ui/ test/model/`.

## Task 4: Screens and shots

**Goal:** the registered screens show the three cases, and the shots look
right.

**Steps:**
1. **Register the cases** in `app/test/support/screens.dart`:
   - `work item · not converging`, with should-fix findings, a trend and
     passed checks;
   - `work item · exhausted with a blocking finding`, with accept disabled;
   - `work item · accept refused`.

   Give each the states the other work item cases have.
2. **Render and look.** Render with `scripts/ui-shots.sh "work item"`, and
   read each PNG at 1440px and at the narrow width.
   - The findings come before the actions.
   - The disabled accept's tooltip is reachable.
   - The trend line does not wrap badly at 390px.

**Verify:**
- `cd app && flutter test test/states_test.dart test/overflow_test.dart test/tooltips_test.dart`;
- on Linux, `flutter test --update-goldens test/gallery_test.dart` if the kit
  changed, then a clean `flutter test test/gallery_test.dart`.

## Final verification

- `cd app && flutter analyze` is clean.
- `cd app && flutter test` passes in full.
- `scripts/ui-shots.sh "work item"` renders the three new cases.

**Live check on a factory host** with plan 3 deployed. Accept an item stopped
on `exhausted` or `not_converging` from the Studio, with a reason. It goes to
ready, and its pull request lists the known findings.
