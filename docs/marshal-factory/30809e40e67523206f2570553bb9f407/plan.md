# Factory stop survives collection — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Factory key** `factory-stop-survives-collection`
**Needs** None.
**Authored against** `main` at `5603c25c2`. Re-find each anchor on your base.
**Skill:** `marshal-writing-plans`

## Goal

A stop that arrives while the factory is collecting a turn stays a stop.

## Non-goals

Resuming stopped items (`factory-pause-close`), and collection retries.

## Assumptions (verified at the base)

- `applyCollected(item, e, out, err)` is in `web/bridge/factory_recovery.go`, at line 1236.
- Its `if err != nil` branch and its `cerr != nil` branch each call
  `c.internalUpdate(latest, "collected_uncertain", …)`. Inside, each sets the last effect
  `uncertain`, appends `turn_collecting_failed` (lines 1295 and 1351) and calls
  `factoryDecision(dst, "recovery", …)`.
- `factoryDecision` (`web/bridge/factory_controller.go`, line 848) always sets
  `needs_input`.
- `reconcile` in the same file settles a `stopping` item whose worker is proved idle
  (`recoveryStopConfirmed`), and journals `stop_observed_idle`.

## Task 1: keep the stop

**Files:** `web/bridge/factory_recovery.go`, and
`web/bridge/factory_stop_collection_test.go` (new).

**Steps:**
1. In both branches, replace the `factoryDecision(...)` call with:

   ```go
   if dst.State != "stopping" {
   	factoryDecision(dst, "recovery", err.Error(), c.now())
   }
   ```

   using `cerr.Error()` in the second. Everything before the call stays as it is.
2. Change nothing in `factoryDecision`: its other callers rely on it.

**Tests**, using the fixtures of the existing turn-collection tests in `web/bridge`:
- `TestStopDuringCollectionStaysStopping`: the item is `stopping`, the collected turn ends
  "cancelled", and afterwards the item is `stopping`, has no decision, and its step is
  `uncertain`.
- `TestStopDuringCollectionSettles`: continuing the same item with an idle worker ends
  `stopped`.
- `TestStopDuringRejectedCollection`: the same for an outcome `CompleteFactoryEffect` rejects.
- `TestCancelledCollectionStillAsks`: an `implementing` item still gets its `recovery`
  decision.

**Verify:** `go test ./web/bridge -run 'StopDuring|CancelledCollection' -count=1`

## Final verification

```bash
gofmt -l web | (! grep .)
go vet ./web/...
go test ./web/bridge/... -count=1
```
