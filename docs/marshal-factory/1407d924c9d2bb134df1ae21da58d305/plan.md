# Stacked early start — implementation plan

**Factory key** `factory-queue-parallelism-3-stacked-early-start`
**Needs** None (builds on PR #611 and PR #616, already on `main`).
**Spec** [03-stacked-early-start-spec.md](03-stacked-early-start-spec.md).
**Authored against** `origin/main` at `29ded43f3`.
**Executed as** one commit per task, `factory-qp-3: task N — <title>`.

**Goal** Allow a `queued` item to start stacking onto its parent's PR as soon as
every `need` has published a clean Round 1 head (CI green or running), while
keeping `set_ready` merge-gated on the parent merging.

## Task 1 — Define `factoryNeedStartSatisfied` in `factory_stack.go`

**Files**
- `web/bridge/factory_stack.go`
- `web/bridge/factory_queue_context.go`
- `web/bridge/factory_early_start_test.go` (new)

- [ ] Add failing tests:
  - `TestEarlyStartAllowsChildAfterRound1PublishWithPendingCI`
  - `TestEarlyStartAllowsChildAfterRound1PublishWithGreenCI`
  - `TestEarlyStartBlocksChildBeforeRound1Publish`
  - `TestEarlyStartStillBlocksSetReadyUntilParentMerges`
  - `TestEarlyStartRespectsOptOutFlag`
- [ ] Add `factoryNeedStartSatisfied(need FactoryItem) bool`: true when closed
  or when Round 1 has a non-empty `HeadSHA`, a confirmed clean `publish` effect
  for that head, and an open PR.
- [ ] Wire `factoryNeedStartSatisfied` into the queue start check in
  `factory_queue_context.go` (keeping the existing `set_ready` merge gate
  strictly tied to `closed`).
- **Verify** `scripts/test.sh quick ./web/bridge -run 'TestEarlyStart|TestFactoryStack|TestRestack|TestWebIsStdlibOnly'`

## Task 2 — Add optional per-item opt-out and verify restack flow

**Files**
- `web/bridge/contract/factory.go`
- `app/lib/src/client/contract.g.dart` (regenerated)
- `web/bridge/factory_early_start_test.go`

- [ ] Add `EarlyStart *bool \`json:"earlyStart,omitempty"\`` to `FactoryConfig`
  (nil defaults to enabled).
- [ ] Regenerate the Dart contract.
- [ ] Add an end-to-end test where parent Round 1 publishes, child starts,
  parent pushes Round 2, and child restacks cleanly onto Round 2 without
  hitting a `conflict` or `restack` loop.
- **Verify** `scripts/test.sh quick ./web/bridge ./web/bridge/contract/dartgen -run 'TestEarlyStart|TestDartContractIsCurrent|TestFactoryJournalBytesStable'`
