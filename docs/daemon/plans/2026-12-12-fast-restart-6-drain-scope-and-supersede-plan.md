# Fast restart 6: the factory keeps moving, and a newer build takes over

Factory: `key: fast-restart-6`, `needs: []`, `notAlongside: [fast-restart-3]`.

Three changes to the drain that do not depend on agents surviving:

- Short bridge-run factory effects keep running while a longer blocker holds
  the drain.
- A newer staged build can replace the one a waiting drain targets, without
  thawing.
- The drain record keeps its timing.

- **Design:** [fast-restart.md](../fast-restart.md), R6, R7 and R8's record.
- **Authored against:** `main` at `f26ea6d2c`.
- **Executed as:** one commit per task, `fast-restart-6: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move.
Plan 3 edits the same coordinator. Whichever lands second carries the other's
fields: a superseded target recomputes plan 3's drain kind if it exists.

## Findings

1. **What the drain holds in the factory.**
   - `FactoryController.reserveDispatch` (`web/bridge/factory_controller.go`,
     around line 3318) asks the drain seam to admit every effect before it
     moves from prepared to dispatched. A refusal leaves the effect prepared
     (lines 3811–3819).
   - The bridge-run kinds are in `factoryEffects.Execute`
     (`web/bridge/factory_effects.go:371`): `spawn`, `seed`, `publish`,
     `create_pr`, `stack`, `restack`.
   - Worker turns go through `factoryWorkers`.
2. **CI polling is not an effect.** Checking and ready items are read in the
   controller's loop (`readyPollInterval` and `pollDelay`, around
   `factory_controller.go:2300`). The drain does not gate them.
3. **The coordinator.** `drainCoordinator` (`web/bridge/drain.go`):
   - `ReserveRoot` (line 1049) admits bridge work while a drain is installing
     or draining;
   - `blockersLocked` (line 679) lists what holds it;
   - `holdChangedTargetLocked` (line 1142) moves the operation to
     `target_changed` when a different build appears at the installed path.
     A target change then needs a withdrawal and a new request.
4. **The deploy helper.** `scripts/dev-daemon.sh` runs `marshal daemon
   restart --drain --target <pair>` (lines 764–772).
5. **The record.** `drainstate.Record` (`web/bridge/drainstate/store.go`)
   records the request time. Nothing records when the drain activated, which
   blocker it waited on longest, or for how long.

## Decisions

1. **Short bridge effects during a drain.**
   - While any blocker other than a bridge reservation holds the drain, the
     factory's seam admits the bridge-run kinds. That is a worker turn, an
     agent's turn, watch or command, or an owner still installing its gate.
   - Once every remaining blocker is a bridge reservation, it refuses them
     as today.
   - `spawn` is excluded: it starts an agent, which a full drain must not do.
   - The check and the admission happen under the coordinator's lock, so
     they cannot race with activation.
2. **Supersede.**
   - A new coordinator transition, `Supersede(instanceID, drainID,
     newTarget)`, is accepted in `installing`, `draining` and
     `target_changed`.
   - It validates the new pair as `Start` does, replaces the record's target
     in one durable commit, and keeps every gate closed.
   - It is refused once the drain is `activating` or settled.
   - Owner acknowledgements stay valid: a target change does not change
     anyone's work.
3. **The CLI and the helper.**
   - `marshal daemon restart --drain --target P --supersede D` calls it.
   - `scripts/dev-daemon.sh` reads `marshal daemon status --json`. When a
     drain is waiting, it supersedes that drain with the pair it just
     staged, instead of starting a second request.
   - The daemon never supersedes on its own.
4. **Timing.** The record gains:
   - `activatedAt`;
   - `longestBlocker`: the blocker's kind, its name, and how long it held;
   - `supersededFrom`: earlier target IDs.

   `DrainStatus` reports them, so `marshal daemon status --json` shows how
   long each deploy took and why.

## Non-goals

- Admitting worker turns during a full drain.
- Deciding on its own that one build descends from another.

## Contracts

- `drainCoordinator.Supersede(instanceID, drainID string, target
  drainstate.Pair)`; the management socket route for it, peer-checked like
  the other drain routes and not served on the web listener.
- `drainstate.Record`: `ActivatedAt`, `LongestBlocker` (`{kind, name,
  seconds}`), `SupersededFrom` (list of target IDs). `contract.DrainStatus`
  mirrors them. Regenerate the Dart contract.
- CLI flag `--supersede ID`.

## Tasks

1. **Short bridge effects during a drain.** Implement Decision 1.
   - Tests:
     - `TestPublishRunsWhileAWorkerTurnHoldsTheDrain`;
     - `TestCreatePRRunsWhileAWorkerTurnHoldsTheDrain`;
     - `TestBridgeEffectsAreRefusedOnceOnlyBridgeWorkRemains`;
     - `TestSpawnIsStillRefusedDuringADrain`;
     - `TestAdmissionAndActivationDoNotRace` (barriers at the admission
       check and the activation commit).
2. **Supersede.** Implement Decision 2.
   - Tests: `TestSupersedeKeepsGatesClosedAndAcknowledgementsValid`,
     `TestSupersedeFromTargetChanged`,
     `TestSupersedeOfAnActivatingDrainIsRefused`,
     `TestSupersedeValidatesTheNewPair`,
     `TestSupersedeSurvivesADaemonRestart`.
3. **The CLI and the helper.** Implement Decision 3.
   - Tests: `TestRestartSupersedeFlagCallsTheRoute`, and a case in the
     deploy helper's fixture that stages twice during one drain and gets one
     activation.
4. **Timing.** Implement Decision 4.
   - Tests: `TestDrainRecordsActivationAndLongestBlocker`,
     `TestStatusReportsDrainTiming`.
5. **Documentation.** Update `docs/daemon/durable-restart-drain.md` (*Work
   that gets to finish* and *Operator workflow*) and mark R6 and R7 done in
   `fast-restart.md`.

## Verification

`CGO_ENABLED=1 go test ./web/bridge/... ./cmd/... ./internal/daemon/...`,
`go vet ./...`, `gofmt -l .`, the Dart contract currency test, and the deploy
helper's fixture (the *update helper's fixture* CI job).
