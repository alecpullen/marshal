# Plan: Prevent never-started queued items from wedging in `recovering` on forge 503

## Task 1 — Settle `recovering` when `len(item.Effects) == 0` and avoid entering it on observe errors
Files: `web/bridge/factory_recovery.go`, `web/bridge/factory_recovery_test.go` (or existing recovery test file)
1. In `web/bridge/factory_recovery.go:1425-1431`:
   - Remove the `&& len(item.Effects) > 0` dead-end: when `item.State == "recovering" && item.Decision != nil && item.Decision.Kind == "recovery"` and `obs.Error == ""`:
     - If `len(dst.Effects) == 0` (and no live worker/PR), clear `dst.Decision = nil` and set `dst.State = "queued"`.
     - Otherwise keep `dst.State = factoryStateAfterRecovery(dst.Effects[len(dst.Effects)-1])` as today.
2. In `web/bridge/factory_recovery.go:1418-1424`:
   - When `item.State == "queued"` and `len(item.Effects) == 0` and `len(item.Workers) == 0` and `len(item.PRs) == 0`, a transient `obs.Error` (e.g. `forge API returned 503`) must NOT move the item into `recovering` or raise a `recovery` decision; return `item, nil` so it stays `queued` until the next pass.
3. Add unit tests covering:
   - A never-started `queued` item observing `obs.Error = "forge API returned 503"` stays `queued` with `Decision == nil`.
   - A never-started item already wedged in `recovering` with `Decision.Kind == "recovery"` and `len(Effects) == 0` automatically clears to `queued` with `Decision == nil` on the next clean pass (`obs.Error == ""`).
   - Existing `recovering` items with `len(Effects) > 0` preserve `factoryStateAfterRecovery`.

## Verification
- `go test ./web/bridge -run 'TestFactoryRecover|TestWebIsStdlibOnly' -v`
- `go vet ./web/bridge/...`

## Scope
No wire contract changes, no journal format changes, `web/` stays standard-library only.
