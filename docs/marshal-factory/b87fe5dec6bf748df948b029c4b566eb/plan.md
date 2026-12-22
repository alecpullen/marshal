# Factory unpublished round — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md)
**Factory key** `factory-unpublished-round`
**Needs** None.
**Not alongside** `factory-delegated-recovery` (0ee78d05): both edit
`factory_recovery.go`'s completion paths.
**Authored against** `main` at `f58a6a932`. Re-find the anchors on your base.
**Skill:** `marshal-writing-plans`

## Goal

A completed implement round is always published before the item waits on
checks, however it was completed.

## Assumptions

- In `web/bridge/factory_recovery.go`:
  - `collectWorkerEffect(item, e)` (around line 1005) completes a dispatched
    or uncertain effect from the worker's ended turn;
  - the `recoveryOutcome` branch in `reconcile` clears `recovery` decisions
    only when `next.State != "recovering"`.
- In `web/bridge/factory_controller.go`:
  - `parkWaiting(ctx, i, obs)` parks the last unparked worker when
    `i.Decision != nil`, with `ResumeTo: factoryResumeTo(i, now)`
    (around line 976);
  - the derivation's `case "park", "rerun", "freshrun":` (around line 2295)
    handles an implementer park with an empty `ResumeTo`, either through the
    legacy branch or the post-publish rule (checks, then reviewer);
  - `factoryRoundCIState(i, r)` is around line 114;
  - `factoryRealignAdoptedRound` and the `pr_head_adopted` events are in
    `factory_adopt_head.go`.

## Task 1: completion clears its recovery decision

**Files:** `web/bridge/factory_recovery.go`, and a new
`web/bridge/factory_unpublished_round_test.go`.

**Steps:**
1. Add a helper
   `factoryClearSettledRecovery(dst *FactoryItem, effectID string)`:
   - when `dst.Decision != nil`, `Decision.Kind == "recovery"`, the effect with
     `effectID` is now `completed`, and no effect is `dispatched` or
     `uncertain`: set `dst.Decision = nil`;
   - if `dst.State` is `recovering` or `needs_input`, set it to
     `factoryStateAfterRecovery(effect)`.
2. Call it in `collectWorkerEffect`'s success update, in the
   `recoveryOutcome` completion in `reconcile`, and in the normal
   turn-completion path (the dispatch's completion handler: grep
   `CompleteFactoryEffect(` in `factory_controller.go`). That covers a turn
   which ends while a stale recovery decision is up.

**Tests:**
- `TestCollectedImplementClearsRecoveryDecision`.
- `TestCompletionWithOtherUncertainKeepsDecision`.

**Verify:** `go test ./web/bridge -run 'ClearsRecovery|KeepsDecision' -count=1`
passes.

## Task 2: an unpublished round resumes into publish

**Files:**
- `web/bridge/factory_controller.go`
- `web/bridge/factory_unpublished_round_test.go`

**Steps:**
1. Add
   `func factoryRoundUnpublished(i FactoryItem) bool`. It is true when:
   - there is a last round with `HeadSHA != ""`;
   - there is a last PR, and `HeadSHA != round.HeadSHA`;
   - no `pr_head_adopted` event names the round's head.
2. In `factoryResumeTo`: if the last effect is a completed implementer
   `implement` with a non-partial report, and `factoryRoundUnpublished(i)`,
   return `"publish"`.
3. In the derivation's park case, before the legacy branch: if
   `last.WorkerRole == "implementer"`, `last.ResumeTo == ""` and
   `factoryRoundUnpublished(i)`, set `kind = "publish"` and
   `role = "implementer"`, and append a `round_unpublished` event in the
   caller's update. If events are added only in updates, set a flag the
   caller uses.
4. Safety net: where the post-publish rule reads `factoryRoundCIState` for an
   implementer park, check `factoryRoundUnpublished` first and derive
   `publish`.

**Tests:**
- `TestStaleDecisionParkStillPublishes`: replays the spec's sequence; the next
  effect is `publish`.
- `TestUnpublishedRoundNeverWaitsOnChecks`.
- `TestPublishedRoundStillWaitsOnChecks`.
- `TestAdoptedHeadRoundNotUnpublished`.

**Verify:** `go test ./web/bridge -run 'Unpublished|StaleDecisionPark|PublishedRound' -count=1`
passes.

## Final verification

```bash
gofmt -l web/ | (! grep .)
go vet ./web/...
go test ./web/bridge/... -count=1
```
