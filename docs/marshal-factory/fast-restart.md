# The fast-restart design: where it lives, and what is done

The plan in
[`70e19fc8828c912ae59822e3aee9e1ea/plan.md`](70e19fc8828c912ae59822e3aee9e1ea/plan.md)
cites its design as `../fast-restart.md`, decisions R6 and R7, and R8's record.
The factory commits the design it was submitted with beside the plan, so the
design of record is
[`70e19fc8828c912ae59822e3aee9e1ea/spec.md`](70e19fc8828c912ae59822e3aee9e1ea/spec.md),
"Restarting without stopping the work" — the marks for R6 and R7 are written
there, in the first blockquote under each decision's heading.

This file exists so the plan's relative link resolves, and to say in one place
which of the cited decisions are in the tree:

| Cited by the plan | State |
| --- | --- |
| R6, the factory keeps moving during a drain | Done in fast restart 6. |
| R7, a newer build takes over a waiting drain | Done in fast restart 6. |
| R8's record: when a drain activated, and what held it longest | Done in fast restart 6. |
| R8's Floor: the health area, the wait, *Pause running work now* | Plan 7. Not in this tree. |

## R6, the factory keeps moving during a drain

`drainCoordinator.ReserveBridge` (`web/bridge/drain.go`) decides and takes the
reservation under one lock, so a check cannot race an activation;
`FactoryEffects.admitDispatch` sends the kinds in `factoryBridgeEffects`
(`seed`, `publish`, `create_pr`, `stack`, `restack`, `update`) through it while
a longer blocker holds the operation, and a refusal there leaves the effect
`prepared` as before. `spawn` and every worker turn take the ordinary gate.
Tests: `TestPublishRunsWhileAWorkerTurnHoldsTheDrain`,
`TestCreatePRRunsWhileAWorkerTurnHoldsTheDrain`,
`TestBridgeEffectsAreRefusedOnceOnlyBridgeWorkRemains`,
`TestSpawnIsStillRefusedDuringADrain`, `TestAdmissionAndActivationDoNotRace`,
`TestEveryBridgeEffectKindRunsWhileAWorkerTurnHoldsTheDrain` (one subtest per
kind, `update` included), and `TestBridgeEffectKinds`, which parses
`factoryEffects.Execute` so a kind added there must be decided one way or the
other instead of quietly stalling an item.

## R7, a newer build takes over a waiting drain

`drainCoordinator.Supersede` replaces the target of an operation in
`installing`, `draining` or `target_changed` in one durable commit, keeping
every gate closed and every owner acknowledgement valid, and is refused once
the operation is `activating` or settled. It is served on the peer-checked
management socket as `POST /api/daemon/drain/supersede`
(`daemonDrainSupersedePath`, `web/bridge/selfrestart.go`) and never on the web
listener, asked for by `marshal daemon restart --drain --target P --supersede D`
and by `scripts/dev-daemon.sh` when a drain is already waiting. The daemon
never supersedes on its own. Tests:
`TestSupersedeKeepsGatesClosedAndAcknowledgementsValid`,
`TestSupersedeFromTargetChanged`, `TestSupersedeOfAnActivatingDrainIsRefused`,
`TestSupersedeValidatesTheNewPair`, `TestSupersedeSurvivesADaemonRestart`,
`TestRestartSupersedeFlagCallsTheRoute`, the drain-socket route test, and the
helper fixture's supersede case.

## R8's record

`drainstate.Record` carries `ActivatedAt`, `LongestBlocker` (`kind`, `name`,
`seconds`) and `SupersededFrom`; `contract.DrainStatus` mirrors them and
`app/lib/src/client/contract.g.dart` is regenerated from it, so
`marshal daemon status --json` reports how long a deploy took and what held it.
`LongestBlocker` counts a hold once it ends, so a status read mid-wait shows
the longest *finished* hold; the blocker still holding is in `blockers`.
Tests: `TestDrainRecordsActivationAndLongestBlocker`,
`TestStatusReportsDrainTiming`.

The R8 Floor half — the health area saying *Restarting to `<build>`*, what it
waits on, and the *Pause running work now* control — is plan 7 and is not in
this tree. The operator-facing half of the design is also written for readers
outside the factory in
[`../daemon/durable-restart-drain.md`](../daemon/durable-restart-drain.md)
(*Work that gets to finish*, *Operator workflow*).
