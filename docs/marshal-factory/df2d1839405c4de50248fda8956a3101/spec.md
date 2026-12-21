# Spec: Never-started queued items wedged in `recovering` after forge 503

## Observed (2026-12-20 11:29Z)
During a brief GitHub 503 (`forge API returned 503`), 6 never-started `queued` items (`1a856697`, `2c97abc1`, `4a749b3b`, `ac1edfce`, `ada4aa3c`, `f0f83536`, all with `len(Effects) == 0` and no workers/PRs) moved to `state: "recovering"`, `decision.kind: "recovery"`. Reconcile bumped their version without clearing `recovering`, and `retry` refused with 409 ("wait for the recovery to settle").

## Root cause
In `web/bridge/factory_recovery.go`:
- Lines 1418–1424 move any item to `recovering` on `obs.Error != ""`, even when it has never started (`queued`, no effects, no workers, no PRs).
- Line 1425 only clears `recovering` when `len(item.Effects) > 0`, leaving never-started items permanently wedged.

## Constraints
- `web/` remains standard-library only; no wire contract or journal format changes.
