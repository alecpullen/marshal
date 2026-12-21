# Blocker blast radius and soft-need override — implementation plan

**Factory key** `factory-queue-parallelism-1-blast-radius`
**Needs** None.
**Spec** [01-blocker-blast-radius-spec.md](01-blocker-blast-radius-spec.md).
**Authored against** `origin/main` at `29ded43f3`.
**Executed as** one commit per task, `factory-qp-1: task N — <title>`.

**Goal** Show how many queued items each stuck item is blocking, prioritize
high-blast-radius blockers, and allow an explicit `soft_start` override when a
parent already has a published PR head.

## Task 1 — Compute and project `blockedQueuedCount`

**Files**
- `web/bridge/contract/factory.go`
- `web/bridge/factory_queue_context.go`
- `web/bridge/factory_status.go`
- `web/bridge/factory_blast_radius_test.go` (new)
- `app/lib/src/client/contract.g.dart` (regenerated)

- [ ] Add failing tests: `TestQueueContextBlockedQueuedCount` covering a linear
  chain (`A → B → C`), a diamond (`A → B, A → C, B+C → D`), a cycle guard, and
  excluding closed/non-queued items.
- [ ] Add `BlockedQueuedCount int` and `BlockedQueuedIDs []string` (`omitempty`)
  to the status/summary contract struct in `web/bridge/contract/factory.go`.
- [ ] Implement transitive reverse-dependency counting in
  `factory_queue_context.go` and populate it in `factory_status.go`.
- [ ] Regenerate `app/lib/src/client/contract.g.dart`.
- **Verify** `scripts/test.sh quick ./web/bridge ./web/bridge/contract/dartgen -run 'TestQueueContextBlockedQueuedCount|TestDartContractIsCurrent|TestFactoryJournalBytesStable|TestWebIsStdlibOnly'`

## Task 2 — Add `soft_start` command keeping merge-gating intact

**Files**
- `web/bridge/factory_actions.go`
- `web/bridge/factory_controller.go`
- `web/bridge/factory_queue.go`
- `web/bridge/factory_soft_start_test.go` (new)

- [ ] Add failing tests: `TestSoftStartBranchesFromPublishedNeedHead`,
  `TestSoftStartRefusesParentWithoutPublishedHead`, and
  `TestSoftStartStillBlocksReadyUntilNeedMerges`.
- [ ] Register `"soft_start"` in `factory_actions.go` (available on `queued`
  items whose blocking `need` has a published PR head) and handle it in
  `factory_controller.go` by journaling a `soft_started` event and stacking the
  item onto the parent's current PR head without dropping the `need` edge.
- [ ] Verify merge-gating (`set_ready`) still requires the `need` to be merged.
- **Verify** `scripts/test.sh quick ./web/bridge -run 'TestSoftStart|TestFactoryQueue|TestWebIsStdlibOnly'`

## Task 3 — Surface blast radius and override in the Studio

**Files**
- `app/lib/src/model/work_item_model.dart`
- `app/lib/src/ui/floor/floor_list.dart`
- `app/lib/src/ui/factory/work_item_screen.dart`
- `app/test/model/` & `app/test/ui/`

- [ ] Add a `Blocking 1 queued item` / `Blocking N queued items` indicator on
  blocker cards and Floor rows (reusing kit components and `tokens.dart`).
- [ ] Sort Waiting for Me items by `blockedQueuedCount` descending before
  tie-breaking on existing order.
- [ ] Add the `"Start on current head"` button on eligible queued items (with a
  tooltip and concise note that a later restack may be needed).
- [ ] Run `cd app && flutter test test/design_rules_test.dart test/tooltips_test.dart test/states_test.dart test/overflow_test.dart test/boundary_test.dart`.
