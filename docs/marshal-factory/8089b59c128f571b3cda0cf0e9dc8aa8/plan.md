# Factory polish 9: settle an idle review on the wrong checkout and start a fresh review

Factory: `key: factory-stale-review-settlement`, `needs: []`, `notAlongside: []`.

A reviewer result whose checkout head differs from the review's expected head
is not usable, but when the exact worker's turn is proven idle and the checkout
is readable it is a known mismatch, not an unknown outcome (F2/R2/R3). Discard
the report, park that reviewer and derive a fresh reviewer at the round's head
without charging a repair round or asking a person to attest it stopped.

- **Design:** [../feature-spec.md](../feature-spec.md): F2, R2–R3, D2–D3.
- **Authored against:** `main` at `b3b1d41ab`.
- **Executed as:** one commit per task,
  `factory-stale-review-settlement: task N — <title>`.

The parked-reviewer preflight from #577 is already on `main`; re-read it and
extend it rather than duplicating it. A reviewer's checkout may be replaced
only after the matching turn is known idle and the saved ownership/session
identity agrees. Missing or contradictory evidence remains recovery.

## Findings and anchors

1. `web/bridge/factory_workers.go:594–604`: `Execute` wraps any unclassified
   error after dispatch as `ErrFactoryUncertain`.
2. `web/bridge/factory_workers.go:448–450` and `:1592–1594`:
   `completeWorkerTurn` and `Continue` return an untyped
   `factory: reviewer checkout head changed` after observing a head that does
   not match `effect.ExpectedHead`.
3. `web/bridge/factory_recovery.go:423–429`: ordinary non-delegated
   implement/review prompts have no completion receipt, so `recoveryOutcome`
   refuses to settle them, even when an idle, owned reviewer is visibly on the
   wrong head.
4. `web/bridge/factory_controller.go:2971–2995`: #577 already sends a parked
   reviewer whose spawn head is stale to a fresh spawn. Preserve that behavior;
   extend the controller to safely retire a stale review effect discovered
   after dispatch and when reconciling an older uncertain journal.
5. The affected records are Factory polish 2 (`757d3007…`) and Multi-host
   factory 5 (`82e0d136…`). Their review findings are not evidence about the
   current round head and must never be accepted.

## Task 1: add failing recovery tests

**Files:** `web/bridge/factory_workers_test.go`,
`web/bridge/factory_recovery_test.go`, `web/bridge/factory_controller_test.go`.

- [ ] Add a completed-review test where the exact reviewer and session are
  still owned, the turn and active work are idle, and the readable checkout
  head differs from the review effect's expected head. Assert the report is
  discarded, the effect records `FailureCode: review_checkout_changed`, and
  the mismatch is not classified as `ErrFactoryUncertain`.
- [ ] Add a reconciliation test for an older `uncertain` ordinary review with
  the same exact ownership, idle and stale-head evidence. Assert it settles as
  the known stale-review result, parks the obsolete reviewer, and derives a
  fresh `spawn` whose expected head is the latest round head. Assert the round
  number and approval revision do not advance.
- [ ] Add negative cases: if runtime/turn/work state is unreadable, the turn is
  still running, the agent/session/spawn identity differs, or the checkout
  head cannot be read, it remains `recovery` and does not spawn another
  reviewer. Verify that #577's already-parked preflight still selects a fresh
  reviewer.
- [ ] Run the focused tests and confirm they fail because the mismatch is
  currently treated as uncertain or ordinary review cannot be reconciled.

## Task 2: record and settle the known mismatch

**Files:** `web/bridge/factory_workers.go`,
`web/bridge/factory_recovery.go`, `web/bridge/factory_controller.go`,
`web/bridge/factory_status.go`, `web/bridge/contract/factory.go`,
`web/bridge/contract/dartgen/dartgen_test.go`,
`app/lib/src/client/contract.g.dart`.

- [ ] Append an optional `FailureCode string` field to `FactoryEffect`
  (`json:"failureCode,omitempty"`) for `review_checkout_changed` and
  `outcome_unconfirmed`; retain the existing human-readable decision `Reason`
  and preserve effects without a code. Do not classify by parsing the
  `factory:` error string.
- [ ] Classify the mismatch as a definitive invalid review only when the
  exact worker, session, idle turn/work and observed checkout head prove it.
  Do not persist the stale report as review evidence.
- [ ] Reconcile the idle stale reviewer, release it through the normal park
  effect, and let the existing #577 head check derive a fresh reviewer at the
  current round head. If the proof is incomplete, keep the recovery decision
  and the safe person-only stop attestation; never imply that the worker has
  stopped.
- [ ] Regenerate the Dart contract with
  `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
  Repeat the focused tests and ensure every negative case remains blocked.
- [ ] Commit as `factory-stale-review-settlement: task 2 — settle stale reviewer outcomes safely`.

## Verify

Run `scripts/test.sh quick ./web/bridge -run 'Test.*(Reviewer|Recovery)'`,
then `scripts/test.sh quick ./web/bridge` and
`go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent`.
