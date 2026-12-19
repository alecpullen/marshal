# Studio polish 4: the Floor's plan-change card and the stage strip

Factory: `key: studio-polish-4-floor-plan-change`, `needs: []`, `notAlongside: []`.

Make `FloorItemView` (pinned panel, modal and phone sheet) draw the
`PlanChangeCard` for an item with a waiting plan change, wired from the shell
the way `WorkItemScreen` wires it (R18), and make `StageStrip` truncate a stage
name with an ellipsis instead of breaking "Implement" mid-word (R19).

- **Design:** [../feature-spec.md](../feature-spec.md): findings F16–F17,
  requirements R18–R19, decision D8.
- **Authored against:** `main` at `2dbe66184`.
- **Executed as:** one commit per task, `studio-polish-4: task N — <title>`.

Read `docs/studio-flutter/design-system.md` §3 (truncate with an ellipsis) and
§7 before starting.

---

## Findings

1. **`app/lib/src/ui/floor/floor_item_view.dart`.**
   - `FloorItemView` constructor is 94–136; its fields include `now`,
     `itemView` (a `WorkItemView?`), `models`, `workerAsk`, `onProposeChange`,
     `onRetryWork` (120), `onOpenItem`, `onOpenFullPage`.
   - `_asks(BuildContext)` is 484–541: it draws `workerAsk` (via
     `_workerAskCard`) and `ItemAsks` when `item` (`itemView`) has asks, a
     completion receipt, conflict or outcome (`showItem`). It never reads
     `item.planChange`; `grep -rn 'planChange\|PlanChangeCard'
     app/lib/src/ui/floor/` finds nothing.
   - `_stage` is 549–560 and draws `StageStrip(labels: floorStageLabels, ...)`.
   - `PlanChangeCard` is `app/lib/src/ui/factory/plan_change_card.dart:16–51`:
     it takes `change: PlanChangeView`, `now`, `onAuthorize: Future<void>
     Function(String routing, String strategy)?`, `onReject`, `onWithdraw`,
     `onRepropose`, `onRetry`, `itemStopped`.
   - `WorkItemScreen` draws it at `app/lib/src/ui/factory/work_item_screen.dart:
     525–540`, with the callbacks' types at 340–358:
     `Future<void> Function(String routing, String strategy)?
     onAuthorizePlanChange`, `Future<void> Function()? onRejectPlanChange` /
     `onWithdrawPlanChange` / `onReproposePlanChange`; `onRetry` is the existing
     `onRetryWork` when `item.planChange?.authorizedNotApplied == true`.
2. **`app/lib/src/ui/shell/shell.dart`.**
   - `WorkItemScreen`'s plan-change wiring is 5679–5720: each callback guards on
     `view.planChange == null ? null : () => store.<authorizeRevision|rejectRevision|
     withdrawRevision>(host, item.id, proposalId: …, proposalVersion: …)` (the
     retry/propose path uses `_propose(context, host, view, proposed: …)`).
   - `_FloorItemHostState._inspector` builds `FloorItemView` at 6658–6780; it
     currently passes `onProposeChange: store == null ? null : () =>
     unawaited(_propose(context, host, view))` (6775–6777) and has `store`,
     `host`, `item`, `view` in scope. `_FloorItemHostState._propose` is at
     6551.
3. **`app/lib/src/ui/kit/stage_strip.dart`.** `StageStrip.build` is 39–76; the
   labels row is 52–65:

   ```dart
   Expanded(
     child: Text(
       label,
       style: index == current ? e.bodyStrong : e.small.tint(e.faint),
     ),
   ),
   ```

   with no `maxLines`, `overflow` or `softWrap`. `TextOverflow` comes from
   `package:flutter/widgets.dart` (already imported).
4. **Tests.** `app/test/ui/floor/floor_item_view_test.dart` and
   `floor_item_wiring_test.dart` exist; `app/test/kit/stage_strip_test.dart`
   exists; `app/test/ui/factory/plan_change_card_test.dart` is the card's own
   test; `app/test/support/screens.dart` has `work item · a plan change
   waiting` but no Floor plan-change shot case.

## Contracts

Four new optional callbacks on `FloorItemView` (same types as
`WorkItemScreen`'s):

```dart
  final Future<void> Function(String routing, String strategy)?
  onAuthorizePlanChange;
  final Future<void> Function()? onRejectPlanChange;
  final Future<void> Function()? onWithdrawPlanChange;
  final Future<void> Function()? onReproposePlanChange;
```

No kit or contract change for the stage strip; no Go change.

---

## Task 1: `FloorItemView` draws the plan-change card and the shell wires it

**Goal.** A work item that has `planChange != null` shows `PlanChangeCard` in
the Floor's pinned panel, modal and phone sheet with the same actions and
guards `WorkItemScreen` gives it; without a change nothing changes.

**Files.** `app/lib/src/ui/floor/floor_item_view.dart`,
`app/lib/src/ui/shell/shell.dart`,
`app/test/ui/floor/floor_item_view_test.dart`,
`app/test/ui/floor/floor_item_wiring_test.dart`.

**Steps.**

1. In `FloorItemView`: add the four fields from Contracts to the constructor
   (`this.onAuthorizePlanChange`, …) and field declarations beside
   `onProposeChange`.
2. In `_asks` (484–541): compute `final planChange = item?.planChange;`.
   Change the early-out to
   `if (workerAsk == null && !showItem && planChange == null) return const [];`
   and add the card to the `Column` children before `ItemAsks` (plan change
   decides what the work is, so it comes first — same comment as
   `WorkItemScreen:525`):

   ```dart
   if (planChange != null) ...[
     PlanChangeCard(
       change: planChange,
       now: widget.now,
       itemStopped: (item?.asks.isNotEmpty ?? false) ||
           (item?.decisionKind.isNotEmpty ?? false),
       onAuthorize: widget.onAuthorizePlanChange,
       onReject: widget.onRejectPlanChange,
       onWithdraw: widget.onWithdrawPlanChange,
       onRepropose: widget.onReproposePlanChange,
       onRetry: item?.planChange?.authorizedNotApplied == true &&
               widget.onRetryWork != null
           ? () => widget.onRetryWork!()
           : null,
     ),
     const SizedBox(height: Space.s16),
   ],
   ```

   Import `../factory/plan_change_card.dart`. Match the exact `item` variable
   name `_asks` already uses for `widget.itemView`.
3. In `shell.dart` `_FloorItemHostState._inspector` (6658–6780), pass the four
   callbacks on `FloorItemView(...)` mirroring the `WorkItemScreen` wiring at
   5679–5720, using the in-scope `store`, `host`, `item`/`view`:
   - `onAuthorizePlanChange: view.planChange == null ? null : (routing,
     strategy) => store!.authorizeRevision(host, item.id, proposalId:
     view.planChange!.id, proposalVersion: view.planChange!.version,
     baseRevision: view.planChange!.baseRevision,
     baseHash: view.planChange!.baseHash,
     candidateHash: view.planChange!.candidateHash, routing: routing,
     strategy: strategy)`;
   - `onRejectPlanChange` → `store!.rejectRevision(host, item.id, proposalId:
     view.planChange!.id, proposalVersion: view.planChange!.version)`;
   - `onWithdrawPlanChange` → `store!.withdrawRevision(...)` same arguments;
   - `onReproposePlanChange` → `() => _propose(context, host, view, proposed:
     view.planChange!.proposed)` (check `_FloorItemHostState._propose`'s
     signature at 6551: if it takes no `proposed` parameter, add the same
     optional `proposed` parameter the WorkItemScreen `_propose` has at 5857 and
     thread it into the `RevisionModel` like that call does).
   Guard all four on `store == null || view.planChange == null` so a host with
   no factory leaves the card's controls off (`PlanChangeCard` says "Null
   leaves no control that would do nothing").
4. Tests:
   - `floor_item_view_test.dart`: `FloorItemView draws the plan-change card`:
     pump with a `WorkItemView` whose `planChange` is a waiting change (reuse
     the factory fixture from `plan_change_card_test.dart`), assert the card's
     title/Authorize control is present; pump with `planChange == null` and
     assert none.
   - `floor_item_wiring_test.dart`: `FloorItemHost passes the plan-change
     callbacks`: use the existing Floor host fixture, assert `FloorItemView`'s
     `onAuthorizePlanChange` is non-null for a view with a waiting change and
     invokes `authorizeRevision` (or simply assert the card is rendered in the
     host's subtree).
   - Optionally register a `floor item · a plan change waiting` shot case in
     `app/test/support/screens.dart` beside the work-item one, reusing
     `_floorItemScreen`/the plan-change fixture, and run
     `scripts/ui-shots.sh "floor"` to eyeball it.

**Verify.**

```bash
cd app && flutter test test/ui/floor/floor_item_view_test.dart test/ui/floor/floor_item_wiring_test.dart test/ui/factory/plan_change_card_test.dart test/states_test.dart test/tooltips_test.dart
```

All pass. Before the change no `PlanChangeCard` is in `FloorItemView`'s tree.

---

## Task 2: `StageStrip` truncates stage labels with an ellipsis

**Goal.** At every width (including 390 px and the 360 px pinned panel) each
stage label is one line, truncated with an ellipsis; "Implement" never wraps as
"Implemen / t".

**Files.** `app/lib/src/ui/kit/stage_strip.dart`,
`app/test/kit/stage_strip_test.dart`.

**Steps.**

1. In `StageStrip.build` (52–65), give the label `Text`:

   ```dart
   child: Text(
     label,
     maxLines: 1,
     softWrap: false,
     overflow: TextOverflow.ellipsis,
     style: index == current ? e.bodyStrong : e.small.tint(e.faint),
   ),
   ```

   Keep the row's `Expanded`, `Space.s4` gaps and the `endWord` line unchanged.
   Add one sentence to the doc comment: a stage name longer than its segment
   truncates with an ellipsis rather than wrapping (design-system §3).
2. In `app/test/kit/stage_strip_test.dart`, add
   `StageStrip truncates a long stage name on one line`: pump
   `StageStrip(labels: ['Plan', 'Implement', 'Checks', 'Review', 'Ready'],
   current: 1, status: Status.running)` inside a `SizedBox(width: 342)`;
   assert every rendered `Text` for the labels has `maxLines == 1` and
   `overflow == TextOverflow.ellipsis`; if `overflow_test.dart` has a helper
   for text layout height, assert the label row is one line
   (`tester.getSize` height equals the single-line style height).
3. Run the gallery golden test: `cd app && flutter test test/gallery_test.dart`
   — the stage strip's golden may change at narrow widths only; if a golden
   changes on Linux, regenerate with `flutter test --update-goldens
   test/gallery_test.dart` and commit the updated PNG (goldens are Linux-pinned;
   this host is Linux).

**Verify.**

```bash
cd app && flutter test test/kit/stage_strip_test.dart test/overflow_test.dart test/gallery_test.dart
```

All pass (or the regenerated golden is committed).

---

## Final verification

```bash
cd app && flutter analyze && flutter test
```

No analyzer issues, all tests pass.

**Integration notes.**

- `FloorItemView`'s new callbacks are optional: every existing caller (tests,
  the phone sheet, the pinned panel, the modal) compiles unchanged and shows no
  controls when a callback is null, because `PlanChangeCard` already leaves
  each control off for a null callback.
- No Go or contract change; `scripts/ui-shots.sh "floor"` renders the updated
  views for the lead's visual pass.
