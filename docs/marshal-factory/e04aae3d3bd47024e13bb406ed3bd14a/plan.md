# Factory worker teardown: prevent slot double-release and egress leaks — plan

**Factory key** `factory-recovery-2-runtime-teardown`
**Needs** None.
**Not alongside** `key:factory-recovery-1-startup-and-collect`.
**Spec** `02-factory-runtime-teardown-spec.md` (included as this submission's spec).
**Authored against** `origin/main` at `29ded43f3`.
**Executed as** one commit per task, `factory-recovery-2: task N — <title>`.

**Goal** Fix `Fleet.endFactoryRuntime` so it removes the parked worker from
`f.egress` and never double-releases a slot when the runtime was already
dropped.

**Tech stack** Go (`web/bridge`, standard library only).

Read `AGENTS.md` and `web/bridge/factory_workers.go` (lines 2164–2420) before
editing.

## Global constraints

- `web/` is standard library only (`TestWebIsStdlibOnly`).
- No wire contract or journal schema changes.
- Tests pass under `go test -race`.

## Review focus

- Calling `endFactoryRuntime` when `rt` is no longer in `f.runtimes` does not
  call `f.slots.release()` or inflate `f.slots.available()`.
- Normal `endFactoryRuntime` releases exactly one slot, notifies
  `drainOwnerProcessGone`, and removes `worker.AgentID` from `f.egress`.

## Task 1 — Guard slot release and clean up egress in `endFactoryRuntime`

**Files**
- `web/bridge/factory_workers.go`
- `web/bridge/factory_runtime_teardown_test.go` (new)

- [ ] Add failing tests in `web/bridge/factory_runtime_teardown_test.go`:
  - `TestEndFactoryRuntimeDoesNotDoubleReleaseSlot`: acquire 1 slot for a
    worker, remove `f.runtimes[worker.AgentID]` (simulating a concurrent
    teardown that already dropped the runtime and released its slot), then call
    `endFactoryRuntime`; assert `f.slots.available()` does not exceed the pool
    capacity (or `f.slots.release` was not invoked a second time).
  - `TestEndFactoryRuntimeCleansUpEgress`: register an egress policy/entry for
    `worker.AgentID` on `f.egress`, call `endFactoryRuntime`, and assert the
    egress entry is removed and exactly one slot is released.
- [ ] In `Fleet.endFactoryRuntime` (`web/bridge/factory_workers.go:2243-2260`):
  - add `if f.egress != nil { f.egress.remove(worker.AgentID) }`, and
  - move `f.slots.release()` inside `if dropped { ... }`.
- **Verify** `scripts/test.sh quick ./web/bridge -race -run 'TestEndFactoryRuntime|TestPark|TestStopFactoryWorker|TestWebIsStdlibOnly'`