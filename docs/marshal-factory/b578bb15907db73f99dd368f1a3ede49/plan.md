# Idle-slot backfill lane — implementation plan

**Factory key** `factory-queue-parallelism-5-idle-backfill`
**Needs** None (works standalone; complements Plans 1–4).
**Spec** [05-idle-slot-backfill-spec.md](05-idle-slot-backfill-spec.md).
**Authored against** `origin/main` at `29ded43f3`.
**Executed as** one commit per task, `factory-qp-5: task N — <title>`.

**Goal** Automatically start approved, zero-dependency `queued` items whenever
worker slots sit idle because higher-priority chains are blocked, without ever
auto-approving drafts.

## Task 1 — Add backfill pass to the scheduler

**Files**
- `web/bridge/factory_queue_context.go`
- `web/bridge/factory_controller.go`
- `web/bridge/factory_backfill_test.go` (new)

- [ ] Add failing tests:
  - `TestBackfillStartsApprovedIndependentItemWhenPriorityChainBlocked`
  - `TestBackfillNeverAutoApprovesDrafts`
  - `TestBackfillRespectsProviderHoldAndPause`
  - `TestBackfillRespectsNotAlongside`
  - `TestBackfillRespectsConcurrencyLimit`
- [ ] After normal priority scheduling in the scheduler pass, scan remaining
  `queued` items with zero unmet `needs` and no active `notAlongside` holder
  and dispatch them while capacity remains, journaling `backfill_started`.
- [ ] Respect `factoryPaused`, `providerHolds`, and drain mode.
- **Verify** `scripts/test.sh quick ./web/bridge -run 'TestBackfill|TestFactoryQueue|TestWebIsStdlibOnly'`

## Task 2 — Add optional `reserveSlotsForPriority` setting

**Files**
- `web/bridge/contract/factory.go`
- `web/bridge/factory_backfill_test.go`
- `app/lib/src/client/contract.g.dart` (regenerated)

- [ ] Add `ReserveSlotsForPriority int \`json:"reserveSlotsForPriority,omitempty"\``
  to host settings (default `0`, keeping all slots available for backfill).
- [ ] Regenerate the Dart contract and verify backfill leaves
  `reserveSlotsForPriority` slots free when set.
- **Verify** `scripts/test.sh quick ./web/bridge ./web/bridge/contract/dartgen -run 'TestBackfill|TestDartContractIsCurrent|TestFactoryJournalBytesStable'`
