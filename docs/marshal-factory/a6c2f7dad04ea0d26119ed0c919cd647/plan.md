# Factory polish 3: a retried decision, a stop and a dropped need each leave the item runnable

Factory: `key: factory-polish-3-controller-decisions`, `needs: []`, `notAlongside: []`.

Make three controller applies leave the item in a state the scheduler can move
from: a retry of a `readiness_revoked` decision re-derives the step the round's
evidence now owns (R1), a stop clears the item's decision and stopping refuses
decision answers (R2), and dropping a need on a started item restores a started
state instead of `queued` (R3).

- **Design:** [../feature-spec.md](../feature-spec.md): findings F1–F3,
  requirements R1–R3, decisions D1–D3.
- **Authored against:** `main` at `2dbe66184`.
- **Executed as:** one commit per task, `factory-polish-3: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move as
other work lands.

---

## Findings

1. **`web/bridge/factory_controller.go`.**
   - `CompleteFactoryEffect` `case "set_draft"` fallthrough at line 3964 raises
     `factoryDecision(&i, "readiness_revoked", "PR readiness revoked after
     revision or CI evidence changed", now)` when none of the
     `factoryDraftFor*` markers matches.
   - `deriveFactoryEffect` `case "set_draft"` starts at 2525; after its marker
     branches it falls to `i.State = "needs_input"; return i, nil, nil`
     (2670–2671).
   - The ready-state set_draft derivations that journal no marker event:
     `observed.Error != ""` at 1743–1748; `observed.PR == nil || observed.CI
     == nil` at 1875–1878; `observed.CI.HeadSHA != head || ciState !=
     "passed"` at 1881–1884. Each builds its draft with `factoryNext(&i,
     "set_draft", "", 0, now)` and sets `i.State = "checking"`.
   - The marker pattern to copy: `factoryDraftForWork`, `factoryDraftForConflict`
     and the adopted-head branch at 2586–2665 (`factoryDraftForOwnership(i,
     last.ID) || factoryDraftForAdoptedHead(i, last.ID)`), which reads the
     newest round's CI and derives `set_ready`, a reviewer spawn or waits in
     `checking`.
   - `factoryApplyCommandFrom` starts at 7455. `case "stop":` is 7512–7525:
     it sets `i.State = "stopping"` and settles a prepared effect, and does not
     touch `i.Decision`. `case "retry":` starts at 7537; line 7544 refuses only
     `i.Decision == nil`. Retry clears `i.Decision` and sets
     `i.State = "repairing"` in the block around 7620–7630.
   - `factoryStateAfterRecovery(e FactoryEffect) string` is in
     `factory_recovery.go:1385`.
   - `scheduleItem` is 5793; its queued gate is 5805–5837, `parkWaiting` is
     5610, `factoryHoldsLane` is 796.
2. **`web/bridge/factory_queue.go`.**
   - `factoryApplyDropNeed` is 522–561; the decision-named branch is 555–558
     with `i.State = "queued"` at 557.
3. **Tests.** `web/bridge/factory_controller_test.go`,
   `web/bridge/factory_act_test.go`, `web/bridge/factory_queue_test.go` (or
   `factory_stack_test.go` for the drop-need fixture) hold the neighbouring
   tests; find the fixture with `grep -rn 'factoryApplyDropNeed'
   web/bridge/*_test.go`.

## Contracts

One new helper in `web/bridge/factory_controller.go` (the marker predicate):

```go
// factoryDraftForReadyEvidence reports whether the draft last effect effectID
// was the ready pull request returned to draft because its readiness evidence
// changed (F1): the round's CI is re-read once the decision is answered.
func factoryDraftForReadyEvidence(i FactoryItem, effectID string) bool
```

The marker event kind written by the ready block at the three sites above:
`ready_evidence_changed` (with `EffectID: e.ID`).

No contract change and no Dart change.

---

## Task 1: Retrying `readiness_revoked` re-derives the step

**Goal.** A completed draft for a readiness-evidence change carries a marker
event; after the person retries the `readiness_revoked` decision, the
derivation reads the round's CI and derives the step the evidence supports
rather than a decisionless `needs_input`.

**Files.** `web/bridge/factory_controller.go`,
`web/bridge/factory_readiness_test.go` (new).

**Steps.**

1. Add `factoryDraftForReadyEvidence` to `factory_controller.go` beside the
   other `factoryDraftFor*` helpers (find one with `grep -n 'func
   factoryDraftFor' web/bridge/*.go` and copy its shape): scan `i.History` for
   `EventID == effectID && Kind == "ready_evidence_changed"`.
2. In the ready block at the three sites (1743–1748, 1875–1878, 1881–1884),
   after `e := factoryNext(&i, "set_draft", "", 0, now)` append:
   `FactoryEvent{At: now, Kind: "ready_evidence_changed", EffectID: e.ID,
   Message: "<why>"}` — one reason per site: the observation error, the
   missing PR/CI, and the CI not passed on the head.
3. In `deriveFactoryEffect` `case "set_draft"`, add a branch before the final
   `i.State = "needs_input"; return i, nil, nil` (2670), guarded by
   `factoryDraftForReadyEvidence(i, last.ID) && last.Outcome != nil &&
   last.Outcome.Confirmed && last.Outcome.Error == ""`, with the comment: "The
   ready pull request lost its readiness evidence and was returned to draft:
   the decision that raised is answered, so re-read the round's CI and derive
   what the evidence now says (factory-polish D1)."

   Behaviour the branch implements (same shape as lines 2586–2665):
   - require `len(i.Rounds) > 0`, else `i.State = "checking"; return i, nil, nil`;
   - take `r := &i.Rounds[len(i.Rounds)-1]`; when `observed.CI != nil &&
     observed.CI.HeadSHA == r.HeadSHA`, copy the CI onto `r.CI` as the
     adopted-head branch does;
   - `evidence := r.CI != nil && r.CI.HeadSHA == r.HeadSHA`; when `!evidence`
     set `i.State = "checking"` and `return i, nil, nil` (wait for CI);
   - evaluate CI with `EvaluateFactoryCI(*r.CI, conf.ExpectedChecks,
     conf.NoRequiredCIAcknowledged)`:
     - `"passed"` and (`factoryRoundReviewed(i, *r)` or
       `factoryReviewCarried(i)`) → `kind, role = "set_ready", ""`;
     - `"passed"` without a review of the head → `kind, role = "spawn",
       "reviewer"`;
     - `"failed"`: when `factoryDirectCIRepairFor(i, *r, observed, conf)` is
       ok → `kind, role = "implement", "implementer"`, otherwise `kind, role =
       "spawn", "reviewer"` (the park branch at ~2288–2320 is the model);
     - `"waiting"` → `i.State = "checking"`, `factoryNoteChecksWait(...)`, then
       `return i, nil, nil`;
     - default → `factoryDecision(&i, "ci_unavailable", factoryChecksBlockedReason, now)`.
4. In a new `web/bridge/factory_readiness_test.go`, write
   `TestFactoryRetryOfReadinessRevokedDerivesTheStep`: drive the existing
   controller/stack fixture from a ready item whose observation has CI failing
   on the head (or `observed.CI == nil`) to the `set_draft` effect, complete it
   and assert the `readiness_revoked` decision; apply `retry` (the fixture's
   `Command`/`stopCommand` shape) and advance with CI passed and the round
   reviewed, asserting `set_ready` is derived (not a nil effect with
   `needs_input`). Add a sibling assertion for the no-evidence case: advancing
   with `observed.CI == nil` leaves the item in `checking` and derives no
   effect, never `needs_input` with a nil decision.

**Verify.**

```bash
go test ./web/bridge -run 'TestFactoryRetryOfReadinessRevokedDerivesTheStep' -count=1
```

Passes. Before the change the retried item derives no effect and ends in
`needs_input` with `Decision == nil`.

---

## Task 2: A stop clears the decision and stopping refuses decision answers

**Goal.** `case "stop"` clears `i.Decision` in the same apply; while an item is
`stopping`, `stopped`, `closed` or `discarded`, `retry`, `answer`, `accept`,
`drop_need` and `adopt_head` are refused with a message naming the state.

**Files.** `web/bridge/factory_controller.go`,
`web/bridge/factory_stop_command_test.go` (new).

**Steps.**

1. In `factoryApplyCommandFrom` `case "stop":` (7512), after the prepared-effect
   settlement and beside `i.State = "stopping"`, set `i.Decision = nil` (D2).
2. Add a state guard at the top of `factoryApplyCommandFrom` (directly after
   `factoryCancelCarriedMerge(...)`, line ~7458), covering exactly the
   decision-answering kinds:

   ```go
   switch c.Kind {
   case "retry", "answer", "accept", "drop_need", "adopt_head":
       switch i.State {
       case "stopping", "stopped", "closed", "discarded":
           return fmt.Errorf("%w: the item is %s and takes no decision answer", ErrFactoryConflict, i.State)
       }
   }
   ```

   Because `factoryAdmittedActions` (`factory_actions.go`) probes through this
   function, the refusals also remove these actions from the served list.
3. Add `TestFactoryStopClearsTheDecision` to `factory_stop_command_test.go`:
   take an item in `needs_input` with a decision, apply `stop` through the
   controller's command path, assert `got.Decision == nil`, `got.State ==
   "stopping"`, and that `factoryAdmittedActions(got, ...)` contains none of
   `retry`, `answer`, `accept`, `drop_need`, `adopt_head`. Assert one direct
   `factoryApplyCommandFrom(&probe, retryProbe, ...)` on a stopping item
   returns `ErrFactoryConflict`.

**Verify.**

```bash
go test ./web/bridge -run 'TestFactoryStopClearsTheDecision|TestFactoryStop|TestFactoryAct' -count=1
```

All pass. Before the change the `retry` probe succeeds on a stopping item and
sets `State = "repairing"`.

---

## Task 3: Dropping a need on a started item restores a started state

**Goal.** `factoryApplyDropNeed` sets `State = "queued"` only for an item with
no effects; a started item takes the state its last completed effect implies
(and never `queued`, so the scheduler's queued gate cannot strand it).

**Files.** `web/bridge/factory_queue.go`, `web/bridge/factory_queue_test.go`.

**Steps.**

1. In `factoryApplyDropNeed` (`factory_queue.go:555–558`), replace
   `i.State = "queued"` with:

   ```go
   if len(i.Effects) == 0 {
       i.State = "queued"
   } else if last := factoryLastEffect(i); last != nil {
       // A started item goes back to the state its last completed effect
       // implies, never queued: the scheduler's queued gate would strand a
       // live worker while a remaining need is not failed (factory-polish D3).
       i.State = factoryStateAfterRecovery(*last)
       if i.State == "queued" {
           i.State = "checking"
       }
   } else {
       i.State = "queued"
   }
   ```

   `factoryLastEffect` is `factory_controller.go:771`; `factoryStateAfterRecovery`
   is `factory_recovery.go:1385` (same package).
2. Add `TestFactoryDroppedNeedOnAStartedItemKeepsItStarted` to
   `factory_queue_test.go` (or where the existing drop_need rules are tested —
   find with `grep -rn 'drop_need' web/bridge/*_test.go`): an item with an
   effect and a live unparked worker plus one waiting need, raise its
   `need_failed` decision, apply `drop_need` for that need, assert
   `got.State != "queued"`, assert the remaining unmet need does not make
   `scheduleItem` return without deriving/parking, and assert
   `factoryHoldsLane` is false after the next pass parks the worker (or that
   the item derives an effect). Follow the existing drop_need test's fixtures.

**Verify.**

```bash
go test ./web/bridge -run 'TestFactoryDroppedNeedOnAStartedItemKeepsItStarted|TestFactoryDropNeed|TestFactoryNeeds' -count=1
```

Passes.

---

## Final verification

```bash
gofmt -l web/bridge
go vet ./web/bridge/...
go test ./web/bridge/... -count=1
```

`gofmt -l` prints nothing and every test passes.

**Integration notes.**

- No contract change, no Dart regeneration, no migration: journals replay
  unchanged. Items that already sit in stopping-with-decision or in decisionless
  `needs_input` are covered by the state guard / derivation branches without a
  journal rewrite.
- Task 1's marker event is only consumed by the new derivation branch; an item
  mid-flight when this lands derives through the existing marker branches
  first.
