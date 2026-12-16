# Multi-host factory 6: losing a host

Factory: `key: multi-host-factory-6`, `needs: [multi-host-factory-5]`, `notAlongside: []`.

A host that disappears costs only its unpublished work:
- its items wait, saying why;
- uncertain effects reconcile from the host's receipts when it returns;
- after a grace period, its items are placed elsewhere and start fresh from
  their published heads;
- a returning host releases every worker the home recorded lost.

An item never has two live implementers.

- **Design:** [design.md](../design.md), H7.
- **Authored against:** `main` at `144ce73e5`.
- **Executed as:** one commit per task,
  `multi-host-factory-6: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move.
Plan 5 has merged.

## Findings

1. **A restart loses workers.** `factory_restart_worker.go` (#331) settles a
   worker the daemon no longer knows
   (`FactoryWorkerRestartedError`, `factorySettleRestartedWorker`), and
   `ResumeFactoryWorkerFresh` starts a new one from the published head.
2. **Reachability.** The tunnels report per host in `GET /api/daemon`'s
   `hosts` (`internal/tunnels`). Plan 4's peer host reports a transport
   failure as unreachable, and a lost answer as uncertain.
3. **Federation's reconciliation.** Task 4 of
   `docs/remote-studio/plans/04-federation.md` keeps a per-destination
   recovery cursor and reconciles uncertain submissions by their key. The
   factory family's receipts (plan 4) support the same.

## Decisions

1. **Unreachable.** A host is unreachable when its tunnel is down, or its
   capacity call has failed for two consecutive reads.
   - Its items keep their placement and wait.
   - Their status says "waiting for <host>, unreachable since <time>".
   - No effect is sent to it.
2. **Reconciliation.** When it answers again, every effect for it that is
   prepared or uncertain is repeated with its own key. The receipt is the
   outcome: an effect that ran is recorded as having run, once.
3. **Loss.** After `hostLossGrace` (a home setting, 30 minutes by default,
   and "never" allowed), for each item placed on the host, the home:
   - records its workers lost, with the reason;
   - records what was unpublished: the last result produced, if any,
     against the published head;
   - places the item again, excluding the lost host;
   - starts fresh from the published head on the new host, through #331's
     path.

   An item pinned to the lost host waits instead, and raises a decision for
   a person.
4. **Return.** When a lost host answers again, the home sends `release` for
   every worker it recorded lost there, keyed by the loss. The host stops
   them and releases their checkouts after its grace, and their receipts say
   abandoned. Nothing the abandoned worker does after the loss reaches the
   forge, because only the home pushes.
5. **Never twice.** Before starting a replacement, the home's journal must
   hold the loss record. Before any effect on a host, the home checks the
   item's current placement. An effect for an item placed elsewhere is
   refused on the home's side and never sent.
6. **Grant revoked.** A revocation (plan 4) is a loss with no grace: the
   host has already stopped the workers.

## Non-goals

- Moving unpublished work off a lost host.
- Detecting a host that is up but stuck. That stays a worker's own failure,
  as on one host.

## Contracts

- The host reachability state on the queue and items.
- The `host_lost` history event and its unpublished record.
- `hostLossGrace` as a home setting.

Regenerate the Dart contract.

## Tasks

1. **Unreachable.** Implement Decision 1.
   - Test: `TestUnreachableHostsItemsWaitAndSaySo`.
2. **Reconciliation.** Implement Decision 2.
   - Tests: `TestUncertainSpawnReconcilesToOneWorker`,
     `TestEffectThatRanIsRecordedOnce`.
3. **Loss and re-placement.** Implement Decisions 3 and 5.
   - Tests: `TestLostHostItemMovesAfterTheGrace`,
     `TestPinnedItemRaisesADecision`,
     `TestReplacementStartsFromThePublishedHead`,
     `TestEffectForAnItemPlacedElsewhereIsNeverSent`.
4. **Return.** Implement Decision 4.
   - Tests: `TestReturningHostReleasesLostWorkers`,
     `TestAbandonedWorkersResultNeverReachesTheForge`.
5. **Revocation.** Implement Decision 6.
   - Test: `TestRevocationIsALossWithoutGrace`.
6. **Interruption across two bridges.** In the two-bridge test from plan 4:
   - cut the host mid-round;
   - restart the home;
   - bring the host back after the grace;
   - assert exactly one implementer and one published head.
7. **Documentation.** Mark H7 done in `docs/multi-host-factory/design.md`.

## Verification

`CGO_ENABLED=1 go test ./web/...`, `go vet ./web/...`, `gofmt -l web`, and
the Dart contract currency test.
