# Factory subagents 3: children on the Floor

A worker card on the Factory Floor shows the worker's children: a summary line
that opens into one row per child, and each row opens that child's
transcript. The [design](../factory-subagents-design.md), D5, is the contract.

- **Authored against**: `main` at `ef270028`.
- **Executed as**: one commit per task, `factory-subagents-3: task N — <title>`.
- **Depends on**:
  - plan 2, which puts `subagents` on `AgentStatus` and in the app's fleet
    store;
  - the Floor pull request from branch `fix/floor-lanes-parked-workers`, which
    reworks the worker card (live summary, todo and plan-task progress, model
    and provider, parked workers) and the rack model.

  This plan changes the card that PR leaves behind. Re-read the files below
  on `main` before starting; their shape will have changed.

## Before you start

Read `docs/studio-flutter/design-system.md`. It is normative under
`app/lib/src/ui/`:
- kit components only;
- every number and colour from `tokens.dart`;
- a tooltip on every unlabelled control;
- loading, empty, stale, error and unavailable handled;
- new screens registered in `app/test/support/screens.dart`.

A piece the kit lacks is added to the design system first (§10): the
document, the kit, the gallery and the goldens. It is never a one-off in a
screen.

## Findings

Read from `main`. The Floor PR changes these files.

1. **The worker rack** is the kit component `WorkerRack` with
   `RackSlotData` and `_RackSlotCard` (`app/lib/src/ui/kit/worker_rack.dart:14,35,115`).
   It is fed by `RackSlot` in `app/lib/src/model/rack_model.dart:9`. The
   Floor PR extends both with the new card lines.
2. **The transcript popup** is `buildTranscriptModalSheet`
   (`app/lib/src/ui/floor/transcript_modal.dart:9`). It opens a worker's
   transcript over the Floor and offers to copy the TUI command.
3. **A child's transcript is readable today.** `BridgeClient.stack(sessionId,
   subagentId:)` and `InspectModel` take a `subagentId`
   (`app/lib/src/model/inspect_model.dart:51`).
4. **A waiting delegated turn is on the item.** The latest effect's
   `delegated` record (`contract.FactoryDelegatedTurn`: child ids and state)
   names the children an effect waits for.

## Task 1: The model

**Goal:** each worker slot carries its children in the order and words the
card draws.

**Steps:**
1. **Add the child row type.** Give the rack slot model a list of child rows,
   one per child in the agent's `subagents`, in id order. A row has:
   - the label, or "Subagent {id}" when it has none;
   - a status word: "running", "done", "failed", "cancelled", or the agent's
     own word for an unknown status;
   - a tint role: running, done, error or muted;
   - the model and provider, as the Floor PR words a worker's model, left out
     when unknown;
   - the headline, while running;
   - whether it can be opened, from `drillable`;
   - the integration word, for an isolated child that finished:
     - `integrated`: "merged";
     - `no_changes`: "no changes";
     - `discarded`: "discarded";
     - `conflict`: "merge conflict";
     - anything else: left out.
2. **Add the summary line.** For example "3 subagents: 2 running · 1 done".
   - Leave out zero counts.
   - Use the singular for one.
   - A failed child is named first, for example "1 failed · 2 running".
   - With no children it is null. A null list on the agent is unknown, and
     also null: the card says nothing about children.
3. **Add the waiting line.** When the worker's item has a latest effect with
   a `delegated` record in a waiting state, the line reads "Waiting for {n}
   subagents to finish" instead. That is the bridge's own reason the report
   is held back.

**Tests** (`app/test/model/rack_model_test.dart`):
- the summary wording, with zero counts left out and the singular;
- failed first;
- an unknown status is never counted as done;
- the waiting line;
- the integration words;
- a null list gives no line, and an empty list gives no line.

**Verify:** `cd app && flutter test test/model/rack_model_test.dart`.

## Task 2: The card

**Goal:** the card shows the summary line, and opens into the child rows.

**Steps:**
1. **Decide whether the kit needs extending.** If the kit has a disclosure
   row (a line that opens a short list below it), use it. If it does not,
   extend the design system per §10:
   - **Document:** in `design-system.md`, the component's anatomy, its tokens
     and its states (closed, open, focused), with the rule that a disclosure
     never hides the only route to an action.
   - **Kit:** the component, in `ui/kit/`, exported from `kit.dart`.
   - **Gallery:** a gallery entry.
   - **Tests:** a `kit/<component>_test.dart`.
   - **Goldens:** a note that the Linux goldens must be regenerated in CI.
     Do not regenerate them on macOS.
2. **Draw the summary line** under the card's progress rows. It is closed by
   default and stays open per worker for as long as the Floor is shown.
3. **Draw the rows.** Each child row shows its label, status (in its tint),
   model and headline. A row that can be opened is a button whose tooltip
   reads "Open {label}'s transcript". A row that cannot carries a tooltip
   that says why: "This subagent's transcript is no longer kept".
4. **Lanes.** Children never change the lane's fill. Children never appear in
   the rack as slots of their own.
5. **Narrow widths.** The rows truncate the headline first, then the model.
   The label and status never truncate. `overflow_test.dart` covers it.

**Tests** (`app/test/kit/worker_rack_test.dart`, plus the new kit test if one
was added):
- the summary line is shown, and the rows appear on opening;
- a failed child is drawn in the error tint;
- every row has a tooltip;
- a card with no children has no line;
- the lane fill is unchanged with three running children.

**Verify:**
- `cd app && flutter test test/kit/ test/tooltips_test.dart test/design_rules_test.dart test/overflow_test.dart`.

## Task 3: Opening a child

**Goal:** a child row opens the child's transcript in the same popup a
worker's transcript uses.

**Steps:**
1. **Open the same popup.** Give `buildTranscriptModalSheet` an optional
   subagent id. It reads the stack with `subagentId` set, titles the sheet
   "{worker role} · {child label}", and keeps the worker's copy-TUI button.
   The child has no TUI session of its own.
2. **Wire the row.** In the shell, where the rack's slot tap opens the
   popup, a child row's tap opens it with that child's id.
3. **Read only.** Opening a child's transcript only reads. Check that the
   path makes no request that could start or resume the worker's runtime.
   The bridge refuses to start a factory-controlled worker from a session
   read (PR #237), but the Studio must not depend on that.

**Tests:**
- a widget test that tapping a child row opens the popup with the child's
  title and requests the stack with that subagent id;
- a test that the request list contains no start or resume.

**Verify:** `cd app && flutter test test/ui/floor/`.

## Task 4: Screens and shots

**Goal:** the registered Floor screens show children, and the shots look
right.

**Steps:**
1. **Register the cases.** In `app/test/support/screens.dart`, add
   `floor · a worker with subagents`. It has:
   - two running children, with headlines and models;
   - one done child, marked merged;
   - one failed child.

   Also add `floor · waiting for subagents`, a delegated turn waiting on two.
   Give both cases the states the other Floor cases have.
2. **Render and look.** Render with `scripts/ui-shots.sh "floor"` and read
   each PNG, at 1440px and at the narrow width.
   - The summary line sits under the progress rows.
   - The open list does not push the lanes off the first screen at 1440×900.
   - The failed child is the first thing the eye lands on.

**Verify:**
- `cd app && flutter test test/states_test.dart test/overflow_test.dart test/tooltips_test.dart`;
- on Linux, `flutter test --update-goldens test/gallery_test.dart`, then a
  clean `flutter test test/gallery_test.dart`.

## Final verification

- `cd app && flutter analyze` is clean.
- `cd app && flutter test` passes in full.
- `scripts/ui-shots.sh "floor"` renders both new cases.

**Live check on a factory host**, with plans 1 and 2 deployed. While an
implementer runs children:
- the card's line counts them;
- opening it shows each child's model and headline changing;
- a child's row opens its transcript;
- the line becomes "Waiting for n subagents to finish" while the bridge holds
  the report back.
