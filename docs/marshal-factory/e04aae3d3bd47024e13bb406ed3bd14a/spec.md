# Factory worker teardown: prevent slot double-release and egress leaks

**Factory key** `factory-recovery-2-runtime-teardown`
**Authored against** `origin/main` at `29ded43f3`.

## Problem

`Fleet.endFactoryRuntime` (`web/bridge/factory_workers.go:2224-2261`), called
whenever a factory worker is parked (`ParkFactoryWorker`) or stopped by the
operator (`StopFactoryWorkerRuntimes`), has two bookkeeping bugs that do not
exist in its sibling `stopFactoryRuntimeForRetry` (`:2382-2418`):

1. **Unconditional `f.slots.release()` inflates the agent-slot pool.**
   ```go
   f.mu.Lock()
   dropped := false
   if f.runtimes[worker.AgentID] == rt {
       delete(f.runtimes, worker.AgentID)
       delete(f.sessionAgent, worker.SessionID)
       dropped = true
   }
   f.mu.Unlock()
   if dropped {
       f.drainOwnerProcessGone(worker.AgentID)
   }
   f.slots.release()
   ```
   If another teardown path already removed `rt` from `f.runtimes` and released
   its slot, `dropped` is `false`, yet `f.slots.release()` still executes—
   silently increasing `f.slots.available()` above the configured host slot
   limit (or triggering a spurious extra release).
2. **Leaked egress entries on every parked worker.**
   `stopFactoryRuntimeForRetry` (`:2402-2404`) removes the worker from
   `f.egress` (`if f.egress != nil { f.egress.remove(a.ID) }`), whereas
   `endFactoryRuntime` never calls `f.egress.remove(worker.AgentID)`, leaking
   egress entries across every park/resume cycle.

## Decisions

### D1 — Gate `f.slots.release()` behind `if dropped` and remove egress entry

In `Fleet.endFactoryRuntime` (`web/bridge/factory_workers.go:2224-2261`):
- Call `if f.egress != nil { f.egress.remove(worker.AgentID) }` after stopping
  the runtime (matching `stopFactoryRuntimeForRetry`).
- Move `f.slots.release()` inside the `if dropped { ... }` block so a runtime
  already dropped by another path never releases a slot twice.

## Constraints

- `web/` stays standard library only (`TestWebIsStdlibOnly`).
- No wire contract or journal schema changes.
- Keep `ParkFactoryWorker` and `StopFactoryWorkerRuntimes` idempotent and
  race-free under `go test -race`.