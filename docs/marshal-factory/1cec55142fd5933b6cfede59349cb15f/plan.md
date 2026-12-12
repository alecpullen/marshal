# B11 — Factory & Coordinator state-machine hardening

- **Goal:** Eliminate the continued-delivery-merge factory starvation loop, fix `AdvanceFactory` error handling on `implement` and `review`, park attested in-flight workers so `retry` resumes the right worker and step, settle `stopping` items with in-flight `Delegated` effects without starving the factory, fix `ResumeFactoryWorkerFresh` and `Fleet.spawn` slot/runtime leaks, raise `need_failed` for already-started dependents, resume stopping local assignments in `coordinatorSuperviseStoppingTask`, and guard `seed_not_run` against active executions.
- **Non-goals:**
  - Do **not** import anything outside the Go standard library into `web/bridge/` (`TestWebIsStdlibOnly` must stay green).
  - Do **not** alter `web/bridge/contract/` wire schemas or Factory routing config formats (direct-models Factory routing lives in `docs/direct-models/`).
  - Do **not** touch `egress_*`, `preview*`, `container.go`, `projectchild.go`, or `terminal.go` (owned by B8–B10).
- **Assumptions:** Pure Go stdlib under `web/bridge/`; `CGO_ENABLED=1` for full-repo verification.
- **Base commit:** `6f933be06`
- **Spec:** [`../spec.md`](../spec.md) §2 Domain B11

## Contracts

No new cross-package exported types are required. All fixes operate within `web/bridge` Factory and Coordinator internal state transitions and preserve existing journal and HTTP contracts.

---

## Task 1: Fix Factory tick starvation (`external_closure` & `advanceDelegated`) and `stopping` + `Delegated` stall

- **Goal:** Stop continued-delivery-merge items and `cancelDelegatedChildren` errors from starving every other item in the factory, and allow `stopping` items with in-flight `Delegated` effects to settle cleanly to `"stopped"`.
- **Files:**
  - `web/bridge/factory_controller.go`
  - `web/bridge/factory_recovery.go`
  - `web/bridge/factory_controller_test.go`
  - `web/bridge/factory_completion_run_test.go`
- **Steps:**
  1. **Continued delivery merge starvation (`factory_controller.go:1915-1956`, `L313-332`):**
     - In `tick()`'s external-closure loop (`L1915-1956`):
       - Before calling `internalUpdate(item, "external_closure", ...)`, skip appending a no-op journal entry when `factoryDeliveryMergeContinued(item, *o.PR)` is true and the item already recorded this closure (e.g., `item.Decision != nil && item.Decision.Kind == "delivery_decision"`, or the delivery PR's closed/merged state was already recorded and `factoryBeginClosure` would be a no-op).
       - When `factoryBeginClosure` keeps the item continued (`saved.State != "stopping" && saved.State != "closed"`), `continue` to the next item instead of executing `return nil` at `L1955` so `retargetMergedNeeds`, `advanceDelegated`, and `factoryScheduleOrder` still run for the rest of the factory!
  2. **`stopping` + `Delegated` stall & error starvation (`factory_controller.go:2206, 2262-2274, 2463-2470`, `factory_recovery.go:353-376`):**
     - In `advanceDelegated` (`factory_controller.go:2463-2470`): when `item.State == "stopping"`, do **not** return `(dispatched, err)` to abort `tick()` on `cancelDelegatedChildren` error — log/journal the cancellation error for that item and `continue`.
     - After cancelling delegated children for a `"stopping"` item, check whether all delegated children are settled (reusing the settlement check from `stopDelegated` in `factory_recovery.go:353-376`); once settled, mark the in-flight delegated effect completed/cancelled so `scheduleItem` (`L2206` → `L2262`) parks workers and transitions the item to `"stopped"`.
  3. Add tests in `factory_controller_test.go` / `factory_completion_run_test.go`:
     - `TestTickContinuedDeliveryMergeDoesNotStarveOtherItemsOrBloatJournal`: places item A in continued `delivery_decision` with a merged PR and item B in `queued`; runs multiple `tick()` calls and asserts item B advances and item A's journal does not grow on subsequent ticks.
     - `TestStoppingDelegatedItemSettlesAndDoesNotStarveFactory`: stops an item with an in-flight `Delegated` effect (including a transient cancel error on one tick, then child settlement on the next) and asserts other items still schedule and the stopping item transitions to `"stopped"`.
- **Verify:** `go test -race -count=1 ./web/bridge -run 'TestTickContinuedDeliveryMerge|TestStoppingDelegated|TestFactoryCompletion'` — all pass.
- **Commit:** `bh-11: task 1 — fix continued-merge factory starvation and stopping delegated stall`

---

## Task 2: Fix `AdvanceFactory` error handling on `implement`/`review`, in-flight worker attestation, `seed_not_run`, `create_pr` base check, and started-item `need_failed`

- **Goal:** Prevent retries after failed `implement`/`review` or attested in-flight effects from jumping to the wrong step or worker, guard `seed_not_run` with `!c.executing(e.ID)`, compare stacked `create_pr` recovery against `factoryPRBase(item)`, and surface `need_failed` for already-started dependent items.
- **Files:**
  - `web/bridge/factory_controller.go`
  - `web/bridge/factory_recovery.go`
  - `web/bridge/factory_controller_test.go`
  - `web/bridge/factory_recovery_test.go`
  - `web/bridge/factory_attest_completed_test.go`
  - `web/bridge/factory_queue_test.go`
- **Steps:**
  1. **`AdvanceFactory` error outcomes (`factory_controller.go:564-571, 705-707, 109-117`):**
     - In `case "implement":` (`L564-571`): check `if last.Outcome != nil && last.Outcome.Error != ""` (matching `case "seed":` and `case "restack":`) and re-derive `kind = "implement"`, `role = "implementer"` (or `"spawn"` if no usable implementer worker exists / route changed) instead of falling through to `kind = "publish"`.
     - In `case "review":` (`L705-707`): when `last.Outcome != nil && last.Outcome.Error != ""`, re-derive `kind = "review"`, `role = "reviewer"` (or `"spawn"` if no usable reviewer worker exists) instead of parking the failed reviewer and bouncing back to `implement`.
     - Verify `factoryResumeTo` (`L109-117`) reflects the same error rule so parking after a failed `implement` or `review` sets `ResumeTo` to the failed step rather than the next step.
  2. **In-flight worker attestation (`factory_recovery.go:504-514` vs `L641-666`, `factory_controller.go:3156-3171`):**
     - In `reconcile`'s in-flight attestation block (`factory_recovery.go:504-514`): mark the attested worker `Parked = true` in `dst.Workers` and record a `"park"` effect (carrying the attested worker's `Worker` and `ResumeTo` for the interrupted effect `e.Kind`), matching `attestSettledWorker` (`L641-666`), so a subsequent `retry` (`factory_controller.go:3156-3171`) resumes the attested worker role and returns to the interrupted step (`"review"`, `"publish"`, `"create_pr"`, `"restack"`, `"seed"`, or `"implement"`).
  3. **`seed_not_run` active-execution guard & stacked `create_pr` base (`factory_recovery.go:464-478, 193-197`):**
     - At `factory_recovery.go:464`: guard with `!c.executing(e.ID)` (`if e.Kind == "seed" && !c.executing(e.ID) && factorySeedDidNotRun(item, obs)`) matching adjacent `spawn_not_run` (`L479`).
     - At `factory_recovery.go:193-197`: compare `o.PR.BaseRef` against `factoryPRBase(item)` (falling back to `TargetBranch` when unstacked) so uncertain `create_pr` recovery adopts draft PRs for stacked items.
  4. **Started dependent `need_failed` (`factory_controller.go:2217-2248, 462-472, 720-730`):**
     - When an already-started non-terminal owned item (`"checking"` / `"ready"` / etc.) has `!factoryReadyNeedsMet(view, i)` and `len(failedNeeds) > 0` (a `need` stopped or closed without merging) and `i.Decision == nil`, raise the `need_failed` decision (after any `set_draft` demotion settles) so the operator can `drop_need` or `stop` instead of stranding the item in `"checking"`.
  5. Add tests:
     - `factory_controller_test.go`: `TestAdvanceFactoryRetriesFailedImplementInsteadOfPublishing`, `TestAdvanceFactoryRetriesFailedReviewInsteadOfImplementing`.
     - `factory_attest_completed_test.go`: `TestAttestInFlightReviewParksReviewerAndRetryResumesReview`.
     - `factory_recovery_test.go`: `TestReconcileSeedNotRunSkippedWhileExecuting`, `TestReconcileCreatePRAdoptsStackedPRBase`.
     - `factory_queue_test.go`: `TestStartedDependentRaisesNeedFailedWhenNeedStops`.
- **Verify:** `go test -race -count=1 ./web/bridge -run 'TestAdvanceFactory|TestAttest|TestReconcile|TestStartedDependent|TestFactoryQueue'` — all pass.
- **Commit:** `bh-11: task 2 — fix AdvanceFactory error retries, in-flight attestation parking, seed guard, and started need_failed`

---

## Task 3: Fix `ResumeFactoryWorkerFresh` & `Fleet.spawn` slot/runtime leaks and Coordinator stopping/retry/instruction bugs

- **Goal:** Release fleet slots and runtimes on every error path after `startRuntime` in `ResumeFactoryWorkerFresh` and `Fleet.spawn`, fix `coordinatorSuperviseStoppingTask` so unsettled local assignments finish stopping, lock `coordinatorRetryAssignment`, and only set `Prompted = true` after prompt delivery succeeds.
- **Files:**
  - `web/bridge/factory_ownership.go`
  - `web/bridge/factory_ownership_test.go`
  - `web/bridge/fleet.go`
  - `web/bridge/coordinator_supervise.go`
  - `web/bridge/coordinator_supervise_test.go`
  - `web/bridge/coordinator_assignments.go`
  - `web/bridge/coordinator_assignments_test.go`
  - `web/bridge/coordinator_stop_test.go`
- **Steps:**
  1. **`ResumeFactoryWorkerFresh` slot/runtime leak (`factory_ownership.go:312-354`):**
     - Track `succeeded := false` with `defer func() { if !succeeded { f.releaseAgent(a.ID, false) } }()` right after `f.startRuntime(ctx, a)` succeeds (or before `f.slots.acquire` with slot-only release before `startRuntime`), setting `succeeded = true` only after `f.ws.PutAgent(a)` and `f.sessionAgent` update complete — ensuring `agentPath`, `session/new`, JSON unmarshal/ID mismatch, and `PutAgent` failures never leak a concurrency slot or live runtime (while preserving the factory-owned checkout).
  2. **`Fleet.spawn` final `PutAgent` leak (`fleet.go:2113-2115`):**
     - If `f.ws.PutAgent(agent)` fails at `L2113` after `startRuntime` and `session/new`, call `f.stopAgent(a.ID)` (or `f.releaseAgent(a.ID, false)`) before returning the error so the runtime and concurrency slot are not leaked.
  3. **`coordinatorSuperviseStoppingTask` local assignments (`coordinator_supervise.go:211-223`):**
     - At `L213`, remove the `s.coordinatorAssignmentRemote(rec.Assignment) &&` restriction so any unsettled assignment (local or remote: `if !coordinatorAssignmentSettled(rec.Assignment)`) triggers `s.coordinatorStopTask(ctx, task)`.
  4. **`coordinatorRetryAssignment` locking & `deliverInstruction` `Prompted` flag (`coordinator_assignments.go:774-785, 1865-1925, 2162-2175`):**
     - Acquire `unlock := svc.lockAssignment(assignmentID); defer unlock()` in `coordinatorRetryAssignment` before checking `task.Status` and resetting the assignment to `Dispatching`.
     - In `deliverInstruction` (`L774-785`, `L2162-2175`): persist `Prompted = true` only after `rt.reg.Prompt` succeeds (or clear `Prompted` / record delivery failure on error) so a transient prompt error does not permanently suppress redelivery.
  5. Add tests:
     - `factory_ownership_test.go`: `TestResumeFactoryWorkerFreshReleasesSlotAndRuntimeOnSessionNewError`.
     - `coordinator_supervise_test.go` / `coordinator_stop_test.go`: `TestCoordinatorSuperviseStoppingTaskResumesUnsettledLocalAssignment`.
     - `coordinator_assignments_test.go`: `TestCoordinatorRetryAssignmentSerializesWithStop`, `TestDeliverInstructionDoesNotMarkPromptedOnError`.
- **Verify:** `go test -race -count=1 ./web/bridge -run 'TestResumeFactoryWorkerFresh|TestFactoryOwnership|TestCoordinator'` — all pass.
- **Commit:** `bh-11: task 3 — fix fresh-resume/spawn leaks and coordinator stop/retry/delivery bugs`

---

## Final verification

```bash
go test -race -count=1 ./web/bridge -run 'TestWebIsStdlibOnly|TestFactory|TestCoordinator'
go build ./cmd/webbridge
go vet ./web/bridge/... ./cmd/webbridge/...
gofmt -l web/bridge cmd/webbridge
```

Expected: `TestWebIsStdlibOnly` and all Factory & Coordinator tests pass with `-race`, `cmd/webbridge` builds cleanly, `go vet` and `gofmt -l` produce no output.
