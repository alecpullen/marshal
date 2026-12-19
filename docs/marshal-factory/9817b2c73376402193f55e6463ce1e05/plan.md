# Factory cancel reconciliation — implementation plan

**Factory key** `factory-cancel-reconciliation`
**Needs** None (coordinate with `factory-unsettled-recovery` if both touch `reconcile`).
**Spec** [feature-spec.md](feature-spec.md).
**Authored against** `origin/main` at `4dfc11469`.
**Executed as** one commit per task, `factory-cancel-reconciliation: task N — <title>`.

**Goal** Effects left `uncertain` by `context canceled` or bridge shutdown are
automatically reconciled from journal and observation evidence when safe, and
only escalate to `needs_input` when ownership or remote state is genuinely
unverifiable.

## Review focus

- Never double-dispatch while `c.executing(e.ID)` is true or `obs.TurnIdle` is
  false/unknown.
- Never charge a round on a re-dispatched un-admitted turn.
- Mutating Git/forge effects require positive observation proof before settling.
- Bounded retries survive a daemon restart (journaled, not in-memory).
- Old journals stay byte-stable.

## Task 1 — Classify cancel-interrupted effects in `reconcile`

**Files**
- `web/bridge/factory_recovery.go`
- `web/bridge/factory_cancel_reconcile_test.go` (new)

- [ ] Add failing tests:
  - `TestCancelReconcileResumesIdleOrAbsent`
  - `TestCancelReconcileLeavesExecutingEffectAlone`
  - `TestCancelReconcileDefersToCollectWhenTurnNamed`
  - `TestCancelReconcileEscalatesUnknownRemoteMutation`
- [ ] Add `factoryCancelInterrupted(item FactoryItem, e FactoryEffect) bool`
  matching a `recovery` event `!h.At.Before(e.CreatedAt)` containing
  `context canceled` or `bridge shut down before effect outcome was confirmed`
  for the newest `uncertain` effect with `e.Outcome == nil`.
- [ ] Handle lifecycle/read-only effects (`park`, `resume`, `rerun`, `describe`)
  inside `reconcile` when `!c.executing(e.ID)`, journaling `cancel_reconciled`
  and completing or clearing with a confirmed outcome as specified in D1.
- **Verify** `scripts/test.sh quick ./web/bridge -run 'TestCancelReconcile|TestFactoryEffectWithoutDelegatedTurnKeepsLegacyBytes|TestWebIsStdlibOnly'`

## Task 2 — Re-dispatch un-admitted cancelled worker turns safely

**Files**
- `web/bridge/factory_recovery.go`
- `web/bridge/factory_controller.go`
- `web/bridge/factory_cancel_reconcile_test.go`

- [ ] Add failing tests:
  - `TestCancelReconcileRetriesUnadmittedImplementWithoutChargingRound`
  - `TestCancelReconcileRetriesUnadmittedReviewWithoutChargingRound`
  - `TestCancelReconcileExhaustsBudgetAndNamesCause`
- [ ] When `e.Kind` is `implement` or `review`, `e.TurnID == ""`,
  `!c.executing(e.ID)`, and observation proves the worker is either idle
  (`RuntimeKnown && TurnIdle && ActiveWorkKnown && WorkIdle`) or absent and
  interrupted, settle `e` as confirmed-cancelled (not started) so the
  derivation re-dispatches the same step without charging a round.
- [ ] Enforce a bounded journaled retry limit (e.g. 3) before escalating to a
  `recovery` decision naming what remained interrupted.
- **Verify** `scripts/test.sh quick ./web/bridge -run 'TestCancelReconcile|TestFactoryRecovery'`

## Task 3 — Reuse Git/forge proof helpers for cancelled mutating effects

**Files**
- `web/bridge/factory_recovery.go`
- `web/bridge/factory_cancel_reconcile_test.go`

- [ ] Add failing tests verifying `seed`, `publish`, and `restack` cancelled
  effects settle automatically when existing proof helpers confirm no remote or
  branch change, and escalate cleanly when observation is ambiguous.
- [ ] Ensure `reconcile` runs `factoryCancelInterrupted` only after `recoveryOutcome`
  and the existing proof helpers (`factorySeedDidNotRun`,
  `factoryPublishDidNotLand`, `factoryRestackRefusedOnBase`,
  `factoryRestackDidNotRun`) have had their chance to prove the outcome.
- [ ] Run `scripts/test.sh quick ./web/bridge -run 'TestCancelReconcile|TestRestack|TestFactorySeed|TestFactoryPublish|TestWebIsStdlibOnly'`
