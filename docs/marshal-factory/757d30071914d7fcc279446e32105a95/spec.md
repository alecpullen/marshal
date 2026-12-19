# Factory polish: need conflicts and stop attestations

Date: 2026-12-18
Status: proposed — waiting for the person's approval in the Studio.
Observed on: the local daemon at `dev+97b0ced899f6` (`main` at `97b0ced89`), factory OCR 5.

Three things were found on the live box while the factory was being made ready
for a beta test with a production project. Two are defects in the factory
controller (`web/bridge/`); the third cleared itself and needs no work. This
specification is the design the two plans under `plans/` implement:

- `plans/2026-12-18-factory-polish-1-need-conflict-restack-plan.md` (R1–R3)
- `plans/2026-12-18-factory-polish-2-stop-attestation-worker-plan.md` (R4)

## Findings

**F1. An answered need conflict never stacks again.** Item `5a59e95a…`
("Factory queue priority 2: MCP surface, authoring, parity and tool-list
budget") has shown `repairing` since 14 December with no worker, no decision
and nothing running. Its only effect is a `stack` that ended in a
`need_conflict`: its two needs could not be merged into one base. A retry
answered that decision (the grant `claude-unstick-retry-5a59e95a8238`, 14
December), which cleared the decision and set the state to `repairing`.
Nothing re-derived the stack afterwards:

- the controller's step derivation returns nothing when the last effect is a
  `stack` that failed (`factory_controller.go`, the `case "stack"` of the
  derivation: "a question for the person: the item starts nothing until it is
  answered");
- the scheduler stacks an item only while it is `queued` and holds no effect
  at all (`scheduleItem`: the gate `i.State == "queued" && len(i.Needs) > 0`,
  then `i.Stack == nil && len(i.Effects) == 0`).

Both needs have since merged (#437 on 14 December, #439 on 15 December), so the
base the item needs is now the target branch alone (`factoryStackPlan`: with
every need merged, the plan is the target branch and no heads are merged). The
item holds no decision, so the Studio offers no action for it, and
`12d37f12…` ("Factory queue page 4: priority on backlog entries"), which needs
it, waits behind it.

**F2. `drop_need` cannot answer a `need_conflict` decision.** The decision's
own remedy reads "drop one of them or stop this item to go on". The Studio
builds the ask with a "Drop this need" action (`app/lib/src/model/
work_item_model.dart`, the `need_conflict` ask) but withholds it while the
decision carries no `needId` (`app/lib/src/ui/factory/item_asks.dart`), and a
`need_conflict` decision carries none. Even with the need named,
`factoryDecisionNamesNeed` accepts only a `need_failed` decision, so
`factoryApplyDropNeed` refuses the drop of an item that has started ("can be
dropped only for the decision it raised"). With F1, both remedies the decision
offers leave the item stuck; only stopping the item works.

**F3. The queued items cleared themselves.** Five items that sat queued on
16 December were admitted between then and 17 December once their needs were
met. Of the items queued now, two wait on items in progress and the third on
F1's item. No work.

**F4. A stop attestation names the wrong worker.** On item `131896ff…`
("Multi-host factory 4: factory workers on a peer") the person used
`stop_worker` on 17 December. The factory stopped the implementer's runtime
(`4e755f20…`), the only one live, and wrote `worker_runtime_stopped` naming it.
The `operator_attestation` it wrote two seconds later, on the implementer's
round-2 turn, reads "previous worker `ffee9d96…` stopped" — a reviewer spawned
after that turn began — and parks that reviewer. Every attestation path takes
"the item's last worker" (`i.Workers[len(i.Workers)-1]`) as the worker whose
outcome is unconfirmed: `factoryStopWorkerReason`,
`factoryWorkerAttestationRefusal`, the reconcile attestation, and the
`attestSettledWorker` call in `stopWorker`. The worker whose turn nobody can
read is the one the effect names (`e.Worker`), which is an earlier worker once a
reviewer has been spawned. The retry that followed resumed the implementer, so
the outcome was right; the record misleads a person reading the timeline, and a
reviewer is parked as stopped when it was not.

## Requirements

- **R1.** An item whose needs could not share a base is stacked again once its
  `need_conflict` decision is answered and nothing else has run on it. The
  item returns to the queue with a journalled event, and the scheduler stacks
  it exactly as it stacks a queued item: the plan is made from the needs' state
  now, journalled with a new `stack` effect, and the effect makes the base. A
  second conflict raises the decision again. An item already in this state,
  with no decision and nothing running, is picked up without a person.
- **R2.** A `need_conflict` decision names the needs it is about structurally:
  `needId` is one of them, so the Studio's "Drop this need" action appears, and
  `needIds` is all of them, so the bridge accepts a drop of any. Dropping one
  clears the decision, returns the item to the queue on its remaining needs,
  and R1 stacks it again.
- **R3.** A `need_conflict` decision resolves itself once every need it is
  about has merged its delivery pull request: no heads remain that could
  conflict, so the factory withdraws the question with a journalled event and
  the item is stacked on the target branch.
- **R4.** An attestation names, parks and settles the worker whose turn or
  step is unconfirmed — the worker the effect names — and falls back to the
  item's last worker only when the effect names none. The `stop_worker` reason
  names that worker, the refusal that demands a reason name a worker demands
  that one, and the history records say what happened.

## Decisions

- **D1 (R1).** The re-stack lives in `scheduleItem`, not in the controller's
  step derivation: the scheduler already owns an item's first stack and holds
  the journal view a base is planned from. An item is "never stacked" when it
  holds no effect, or every effect it holds is a completed `stack` that made
  no base. Such an item is journalled back to `queued` first, in its own pass,
  so the stack is made by the path a queued item already takes and the Studio
  reads the item as waiting rather than repairing.
- **D2 (R2).** The decision carries `needId` (the first need the conflict
  names) and the new `needIds` (all of them). `needId` is what the Studio reads
  today; `needIds` is what the bridge accepts a drop against. A decision
  journalled before this change carries neither and keeps today's behaviour;
  R1 still moves its item once the person retries it.
- **D3 (R3).** The factory withdraws the question without the person. This is
  deliberate: the item and its needs were approved, and the only thing between
  them was a merge the needs have now made themselves. The event is journalled
  so the timeline says why the question went.
- **D4 (R4).** Which worker is attestable is unchanged: for an item whose
  effects have all completed it is still the item's last worker. Only which
  worker an attestation is *about* changes.

## Non-goals

- A "Drop this need" action for each of a conflict's needs in the Studio: the
  bridge accepts either, and the Studio offers the first.
- An item that has already run a round and conflicts with its needs again: that
  is the restack repair's path and is unchanged.
- The queued items of F3.

## Acceptance

Each plan names its tests. Together the requirements hold when:

- an item whose `need_conflict` was answered by a retry, by a drop, or by its
  needs merging, is stacked again and starts work on the new base;
- `drop_need` on a `need_conflict` decision is accepted, and the Studio shows
  the action because the decision carries a `needId`;
- `stop_worker` on an item whose unconfirmed turn belongs to an earlier worker
  names, parks and settles that worker, and no history record names another;
- `go test ./web/bridge/...` passes and the Dart contract is current.
