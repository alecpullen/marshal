# Factory delegated recovery — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md)
**Factory key** `factory-delegated-recovery`
**Needs** None.
**Not alongside** `factory-self-resolving-stops` (f84a080e): both edit
`factory_recovery.go`'s recovery branches.
**Authored against** `main` at `f58a6a932`. Re-find the anchors on your base.
**Skill:** `marshal-writing-plans`

## Goal

An uncertain delegated effect whose worker is gone can settle: by the person's
confirmation that the worker stopped, and for reviews by the factory's own
restart recovery. Reconcile never returns silently with nothing journalled.

## Assumptions

- In `web/bridge/factory_recovery.go`, `reconcile(ctx, item, attest bool,
  reason string)` handles the last effect when it is dispatched or uncertain,
  in this order:
  1. stop confirmed idle;
  2. drain refusal;
  3. provider limit;
  4. `reconcileRestartCasualty`;
  5. `verify_criteria`;
  6. `if e.Delegated != nil { return c.reconcileDelegated(ctx, item, e, obs) }`
     (around line 1317);
  7. `collectWorkerEffect`;
  8. `recoveryOutcome`;
  9. the seed, restack and publish settlers;
  10. the spawn ownership tag;
  11. attestation (`factoryAttestationRefusal`; `internalUpdate(item,
      "attested", …)`, which records `operator_attestation`);
  12. finally the `recovering` decision.
- `reconcileDelegated(ctx, item, e, obs)`, around line 691, switches on
  `d.State`. For `factoryDelegatedDispatched`/`factoryDelegatedUncertain` it
  tries `continuationEvidence` plus `recoveryOutcome`, then
  `collectWorkerEffect`. Then
  `if d.State == factoryDelegatedUncertain { return item, nil }`.
- `delegatedUncertain(item, e, reason)` journals `continuation_uncertain` and
  a recovery decision.
- `factoryWorkerAttestationRefusal(item, w, obs, reason)` and
  `factoryDelegatedSettled(d, obs)` exist.
- In `web/bridge/factory_restart_proof.go`, `factoryRestartCasualty` returns
  false whenever `e.Delegated != nil`.
- In `web/bridge/factory_restart_recovery.go`, `recoverRestartCasualty`
  re-prepares a `review`/`describe` with `reprepareRestartCasualty`.
- `FactoryEffect.Delegated` is `*FactoryDelegation{EffectID, WorkerID,
  SessionID, ParentTurnID, ChildIDs, ContinuationID, State}`. The state
  constants are `factoryDelegated*`; find them with
  `grep -n 'factoryDelegated[A-Z][a-z]* *=' web/bridge/*.go`.

## Task 1: attestation settles a delegated effect

**Files:**
- `web/bridge/factory_recovery.go`
- `web/bridge/factory_delegated_recovery_test.go` (new)

**Steps:**
1. Change the signature to `reconcileDelegated(ctx, item, e, obs, attest bool,
   reason string)` and update its caller(s); grep for them.
2. Extract the body of the existing attested `internalUpdate` into
   `c.attestEffect(item, e, known FactoryWorker, reason string)
   (FactoryItem, error)`, so both paths share it. The non-delegated path calls
   it unchanged; its existing tests must still pass.
3. In `reconcileDelegated`'s `dispatched/uncertain` case, after
   `collectWorkerEffect` fails:
   - pick `w`: the item worker whose `AgentID == d.WorkerID`, falling back to
     `factoryAttestedWorker(item, &e)`;
   - if `attest`, and `factoryWorkerAttestationRefusal(item, w, obs, reason)`
     returns "", and either `factoryDelegatedSettled(d, obs)` or `w.AgentID` is
     in `obs.AbsentWorkers`: call `attestEffect`. Inside the same update, set
     `last.Delegated.State` to a terminal value. Use an existing settled
     constant if there is one; otherwise add
     `factoryDelegatedAbandoned = "abandoned"` and handle it wherever states
     are switched on (grep `case factoryDelegated`), treating it as terminal;
   - if `attest` but refused: use `delegatedUncertain(item, e, "attestation
     refused: "+refused)`, so the person sees why.
4. Replace the silent `return item, nil` with the D3 behaviour: if the item's
   decision reason already equals the new reason, return the item unchanged;
   otherwise call `delegatedUncertain(item, e, "worker runtime gone; confirm
   worker <id> stopped to settle")`. Use "continuation outcome unconfirmed"
   when the runtime is live.

**Tests:**
- `TestDelegatedReviewAttestSettles`: f84a080e's shape (review uncertain,
  delegated uncertain with 3 children, worker absent, no live runtime).
  `reconcile(attest=true, reason naming the worker)` completes the effect.
  The item returns to `reviewing`, with a prepared review effect from the
  normal derivation after one scheduling pass, and an `operator_attestation`
  event.
- `TestDelegatedAttestRefusedWithLiveRuntime`.
- `TestDelegatedAttestRefusedWithRunningChild`: runtime present, child
  unsettled.
- `TestDelegatedUncertainExplainsOnce`: two reconciles without attestation
  give one event, and the decision reason names the worker.

**Verify:** `go test ./web/bridge -run 'Delegated|Attest' -count=1` passes,
and so does `go test ./web/bridge -run 'Reconcile|Recovery' -count=1`.

## Task 2: restart recovery for delegated reviews

**Files:**
- `web/bridge/factory_restart_proof.go`
- `web/bridge/factory_restart_recovery.go`
- `web/bridge/factory_delegated_recovery_test.go`

**Steps:**
1. In `factoryRestartCasualty`, replace the blanket delegated refusal with:
   refuse unless `e.Kind` is `review` or `describe`, the effect's `BootID`
   differs from this boot, `d.WorkerID` (or the effect's worker) is in
   `obs.AbsentWorkers`, and `obs.Error == ""`. Keep the comment's reasoning
   for `implement`.
2. In `reprepareRestartCasualty`, when the effect has `Delegated`, clear it
   (`last.Delegated = nil`). The re-run review starts a fresh turn with no
   continuation.

**Tests:**
- `TestDelegatedReviewRestartCasualtyRepreparesItself`: same shape with an
  earlier `BootID`. Reconcile without attestation returns to `reviewing`, the
  effect is `prepared`, `Delegated` is nil, and a
  `factoryRestartRecoveryKind` event is recorded.
- `TestDelegatedImplementNotRestartRecovered`.

**Verify:** `go test ./web/bridge -run 'RestartCasualty|Delegated' -count=1`
passes.

## Final verification

```bash
gofmt -l web/ | (! grep .)
go vet ./web/...
go test ./web/bridge/... -count=1
```
