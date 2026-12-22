# Factory revision visibility — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md)
**Factory key** `factory-revision-visibility`
**Needs** None. **Not alongside** `factory-decision-cards`, because both edit
`item_asks.dart`.
**Authored against** `main` at `65b115caf`. Re-find the anchors on your base.
**Skill:** `marshal-writing-plans`

## Goal

A proposed plan change reaches the person immediately, as a Needs-you ask.
With no planner, it never waits for a pass, and the card explains that there's
no assessment.

## Non-goals

A planner implementation, and proposal history on the Floor.

## Assumptions

- The command path (`web/bridge/factory_controller.go`) computes
  `autoAssess := c.autoAssess(before.ProjectRoot)` and passes it to
  `factoryApplyCommandFrom(…, autoAssess, …)` →
  `factoryApplyRevisionPropose(i, c, p, autoAssess, now)`. That function sets
  `AssessmentState: "not_requested"`, and switches it to `"pending"` plus an
  attempt id when `autoAssess` is true.
- `c.revisionPlannerOrDefault()` (`factory_revision_planner.go`) returns
  `unavailableRevisionPlanner{}` when `c.planner == nil`, and the planner's
  `Available(ctx, root)` reports availability.
- `factoryPendingPlanChange(i)` (`factory_revision_types.go`) is served as
  `FactoryItemStatus.PendingRevision`. It skips `pending` and `assessing`.
- Dart:
  - `asksOf(String host, FactoryItem item, {items, held, status})` in
    `app/lib/src/model/work_item_model.dart` builds an item's asks;
  - `enum AskKind` lives in `app/lib/src/model/inbox_model.dart`, with
    `blocking` and the second classifier switch below it;
  - the model kinds map to the kit's kinds in two switches:
    `app/lib/src/ui/factory/item_asks.dart`
    (`model.AskKind.recovery => AskKind.decision`) and
    `app/lib/src/ui/inbox/answerable_ask.dart`;
  - the Plan change card is `app/lib/src/ui/factory/plan_change_card.dart`.
    Its authorization sheet holds `_routing` and `_strategy`, with
    `_routings = ['amend', 'follow_up']` and
    `_strategies = ['wait_safe', 'interrupt', 'hold']`.

## Contracts

```go
// web/bridge/factory_revision_planner.go
// plannerInstalled reports whether a real revision planner is installed.
func (c *FactoryController) plannerInstalled() bool  // c.planner != nil, under c.mu
```

```dart
// inbox_model.dart
enum AskKind { …, planChange }   // blocking: true
```

## Task 1: no planner, no wait

**Goal:** without a planner, a proposal is journalled `not_requested`.

**Files:**
- `web/bridge/factory_revision_planner.go`
- `web/bridge/factory_controller.go`
- `web/bridge/factory_revision_visibility_test.go` (new)

**Steps:**
1. Add `plannerInstalled()`.
2. In the command path, change the line to
   `autoAssess := c.autoAssess(before.ProjectRoot) && c.plannerInstalled()`.
   Update the comment above it to say that a host with no planner records no
   intent, because no pass could honour it.

**Tests:**
- `TestProposeWithoutPlannerIsNotRequested`: the status's `PendingRevision` is
  non-nil straight after the command.
- `TestProposeWithPlannerIsPending`: install a fake planner with
  `setRevisionPlanner`.

**Verify:** `go test ./web/bridge -run 'ProposeWithoutPlanner|ProposeWithPlanner' -count=1`
passes, along with the existing revision tests:
`go test ./web/bridge -run 'Revision' -count=1`.

## Task 2: the plan-change ask

**Goal:** `pendingRevision` becomes a blocking ask on the Floor and in the
inbox.

**Files:**
- `app/lib/src/model/inbox_model.dart`
- `app/lib/src/model/work_item_model.dart`
- `app/lib/src/ui/factory/item_asks.dart`
- `app/lib/src/ui/inbox/answerable_ask.dart`
- `app/test/support/screens.dart`
- the model test file that covers `asksOf`; search `app/test` for `asksOf(`

**Steps:**
1. Add `AskKind.planChange`, documented as "A plan change was proposed for the
   item, and a person authorizes, rejects or withdraws it". Add it to the
   blocking set. Add it to the second classifier switch on the same side as
   `AskKind.approval`.
2. In `asksOf`, when `status?.pendingRevision` is non-null, add an `Ask` with:
   - `kind: AskKind.planChange`;
   - title "Plan change proposed";
   - body built from `createdBy`, the relative age of `createdAt`, and the
     assessment state in words: `not_requested`/`unavailable` → "not
     assessed"; `assessed` → "assessed"; `failed` → "assessment failed";
   - one action, "Review change", which opens the item page at the Plan change
     card. Use the same navigation action other asks use to open the item.
3. In both kit-mapping switches, map `model.AskKind.planChange` to the kit's
   `AskKind.decision`, the same treatment as a recovery.
4. Register fixtures: an item with a pending revision, in Floor and inbox
   states.

**Tests:**
- `asksOf adds a plan change ask when status has a pending revision`;
- `inbox lists plan change under needs you`.

**Verify:** in `app/`, the model tests and `test/states_test.dart` pass.

## Task 3: the card explains a missing assessment

**Goal:** the card states that there's no assessment, and the sheet defaults
to amend and wait_safe.

**Files:**
- `app/lib/src/ui/factory/plan_change_card.dart`
- its widget test

**Steps:**
1. When the view's `assessmentState` is `not_requested`, `unavailable` or
   `failed`, show one line, in the kit's secondary text role: "No automatic
   assessment on this host. Read the change, then choose how it's delivered."
2. In the sheet, initialise `_routing` to `'amend'` and `_strategy` to
   `'wait_safe'` when there's no assessment strategy. Today's initialisers read
   the assessment; keep that when an assessment exists.

**Tests:**
- `plan change card explains a missing assessment`;
- `authorization sheet defaults to amend and wait_safe without an assessment`.

**Verify:** in `app/`, these tests pass, along with
`test/design_rules_test.dart` and `test/tooltips_test.dart`.

## Final verification

```bash
gofmt -l web/ | (! grep .)
go vet ./web/...
go test ./web/bridge/... -count=1
```

In `app/`, the analyzer is clean and the test suite passes.
