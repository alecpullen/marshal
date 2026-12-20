# Plan: Settle `turn_collecting_failed` uncertain implement steps on `reconcile`

## Task 1 — Allow `reconcile` to settle a `turn_collecting_failed` synthesis error
Files: `web/bridge/factory_recovery.go`, `web/bridge/factory_recovery_test.go`
1. When an item is in `needs_input` with `decision.kind == "recovery"` and its newest `uncertain` effect failed during `turn_collecting_failed` with a **report synthesis** error (the worker turn itself already completed across a restart):
   - On `reconcile` (or the recovery pass when the runtime is no longer running), settle that effect's outcome and clear `Decision = nil`, moving the item to `implementing` / `reviewing` / `checking` based on the latest worker/PR state — or allow `retry` to resume reporting on the parked worker without returning 409 ("check the item again before you retry it").
2. Add a unit test asserting that `e0220df1` / `667a59b2`-shaped state (`turn_collecting_failed` from report synthesis, effect `uncertain`) settles cleanly on `reconcile` so `retry` succeeds instead of looping on 409.

## Verification
- `go test ./web/bridge -run 'TestFactoryRecover|TestWebIsStdlibOnly' -v`
- `go vet ./web/bridge/...`

## Scope
No wire contract changes, no journal format changes, `web/` stays standard-library only.
