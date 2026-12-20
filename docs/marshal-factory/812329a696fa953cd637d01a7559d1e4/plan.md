# Plan: Self-resolve `nothing_to_repair` by re-observing PR/checks before parking

## Task 1 — Auto-advance or re-read instead of parking with `nothing_to_repair`
Files: `web/bridge/factory_controller.go`, `web/bridge/factory_controller_test.go` (or existing repair test file)
1. Locate where `factoryDecision(i, "nothing_to_repair", ...)` is raised.
2. Before parking in `needs_input`, if the item has an open PR and no recorded repair cause (no conflict, finding, failed check, answered question, interrupted turn, or hand-back):
   - Re-derive the state from the latest PR/CI observation: if checks are pending, move to `checking`; if checks are green and review passed, derive `set_ready`; if review is missing for the current head, derive `review`.
   - Only raise `nothing_to_repair` if a fresh reconcile pass still cannot place the item, and include the exact PR/check/review state in the message so it is actionable.
3. Add a unit test asserting a parked item with a green PR and no repair cause advances to `review` / `checking` / `set_ready` rather than raising `nothing_to_repair`.

## Verification
- `go test ./web/bridge -run 'Test.*NothingToRepair|TestWebIsStdlibOnly' -v`
- `go vet ./web/bridge/...`

## Scope
No wire contract changes, no journal format changes, `web/` stays standard-library only.
