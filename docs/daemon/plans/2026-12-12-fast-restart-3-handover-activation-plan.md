# Fast restart 3: hand-over activation

Factory: `key: fast-restart-3`, `needs: [fast-restart-1, fast-restart-2]`, `notAlongside: [fast-restart-6]`.

When the staged pair can drive the agents already running, a drain waits only
for work in the bridge process, then re-executes. Agent turns, watches and
commands keep running in their agents, and the new daemon reattaches to them.
Any other pair takes the full drain, as today.

- **Design:** [fast-restart.md](../fast-restart.md), R3.
- **Authored against:** `main` at `f26ea6d2c`, plus fast-restart plans 1–2.
- **Executed as:** one commit per task, `fast-restart-3: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move.

## Findings

1. **The coordinator.** `drainCoordinator` (`web/bridge/drain.go`) holds one
   operation. `Start` (line 766) records the request, `RegisterOwner` and
   `AcknowledgeOwner` (lines 907, 947) track each owner's gate and blockers,
   `ReserveRoot` and `ReserveTransfer` (lines 1049, 1062) count bridge-side
   operations, and `TryActivate` (line 1191) commits activation once every
   owner has acknowledged with no work and no bridge reservation is left.
2. **Owners.** Project children and agent children each own a gate. A
   factory effect's reservation (`admitDispatch`,
   `web/bridge/factory_effects.go:73`) is held "until its outcome is
   recorded", which for a worker turn means the whole turn.
3. **The pair.** `drainstate.Target` (`web/bridge/drainstate/generations.go`)
   carries a `Marshal` and a `Bridge` `Artifact`, each with its private copy's
   path, digest and the version word `--version` reported.
4. **Activation.** `cmd/webbridge/main.go:1530–1548` returns `errActivate`
   for a committed activation, and `main` (lines 905–930) executes the
   instance's launch entry point, which runs the verified pair. Both paths use
   `syscall.Exec`, so the process ID is kept, and plan 1 detaches
   socket-served agents on both.
5. **Gates survive with the agents.** Plan 1 keeps agents running across the
   re-exec. Each agent's gate was closed by the old daemon's drain, and stays
   closed in the agent process until something opens it.
6. **Status.** `contract.DrainStatus` (`web/bridge/contract/daemon.go:615`)
   is what `marshal daemon status` and the Studio read.

## Decisions

1. **Protocol level.** Both binaries report a daemon–agent protocol level
   in `--version` output, as `acp-control <level> (accepts <lowest>)`.
   - `marshal` declares the level it speaks.
   - `webbridge` declares the level it speaks and the lowest agent level it
     can drive.
   - Staging records both in the pair's artifacts.
   - The level starts at 1. A change that a daemon of the previous level could
     not drive raises it.
   - The two constants live in `internal/acpwire` and `web/bridge/contract`. A
     test outside `web/` holds them equal.
2. **The drain's kind.** At `Start`, and whenever its target changes, the
   coordinator computes `handover` or `full`.
   - **`handover`:** every live agent is socket-served, and the target's
     bridge accepts the level each live agent's build reports.
   - **`full`:** anything else. A full drain records its reason: the pair is
     not compatible, or it names the agents that are not socket-served, for
     example pipe fallback or a platform without peer process IDs.
   - The kind is recomputed while waiting. An agent started on the pipe
     fallback during the drain turns a hand-over into a full drain.
3. **What a hand-over waits for.**
   - **Holds activation:** bridge reservations for work that runs in the
     bridge process. That is bridge-run factory effects (git, `gh`, pushes,
     merges and pull request creation), management actions, and
     bridge-owned terminals.
   - **Does not hold activation:** a factory worker turn's reservation, and
     each socket-served agent's own turns, watches and commands. The agent
     still acknowledges its gate, and its blockers are still shown, marked
     as carried over.
   - **Admission stays closed** for the short wait, as today.
4. **After the re-exec.** The new process reattaches to every agent (plan 1)
   and picks up running turns (plan 2). It then opens each reattached
   agent's gate for the drain ID it records as active, before opening its own
   admission. An agent that cannot be reattached is reported. Its sessions
   restore through the existing recovery path.
5. **The first version's rule still holds.** A hand-over never cancels or
   shortens a turn. It moves where the turn is supervised from.
6. **Status.** `DrainStatus` gains `kind`, and `fullReason` for a full
   drain. Blockers that a hand-over carries over are marked so.

## Non-goals

- Agents on an older `marshal` keep running it until plan 4 rolls them.
- Yielding turns, which is plan 5.

## Contracts

- `internal/acpwire` and `web/bridge/contract`: constants
  `ControlProtocolLevel` and, in the contract only,
  `LowestAgentControlLevel`.
- `drainstate.Artifact` gains `ControlLevel` and `AcceptsControlLevel`
  (integers, omitempty for records written before).
- `contract.DrainStatus` gains `Kind` (`"handover"` or `"full"`) and
  `FullReason` (string, omitempty). `contract.DrainBlocker` gains
  `CarriedOver` (bool). Regenerate the Dart contract.
- `--version` output of both binaries gains the `acp-control` line.

## Tasks

1. **Protocol levels.** Implement Decision 1 and record the levels at
   staging.
   - Tests: `TestControlLevelsMatchAcrossTheBoundary`,
     `TestVersionReportsTheControlLevel` (both binaries),
     `TestStagingRecordsControlLevels`,
     `TestPairWithoutLevelsIsNotHandover` (a record staged before this plan).
2. **The drain's kind.** Implement Decision 2 and the status fields.
   - Tests: `TestCompatiblePairWithSocketAgentsIsHandover`,
     `TestIncompatiblePairIsFullWithReason`,
     `TestPipeAgentMakesTheDrainFull`,
     `TestPipeAgentStartedDuringTheDrainTurnsItFull`.
3. **What a hand-over waits for.** Implement Decision 3 in the coordinator
   and the factory's admission.
   - Tests: `TestHandoverActivatesWithAWorkerTurnRunning`,
     `TestHandoverWaitsForABridgeRunMerge`,
     `TestHandoverWaitsForABridgeTerminal`,
     `TestFullDrainStillWaitsForTheTurn`.
4. **Opening gates after the re-exec.** Implement Decision 4.
   - Tests: `TestNewGenerationOpensReattachedGatesBeforeAdmission`,
     `TestUnreattachableAgentIsReportedAndRecovered`.
5. **End to end.** A fixture daemon on the real socket, with a scripted agent
   (`internal/acp/acptest`) running a long turn for a factory worker and a
   question pending:
   - stage a compatible pair and request a drain: it activates without
     waiting for the turn;
   - the question is answered on the new process, the turn finishes, and the
     factory completes the step once;
   - repeat with an incompatible pair: the drain is full and waits.

   Tests: `TestHandoverDeployKeepsTheTurnAndCompletesTheStep`,
   `TestIncompatibleDeployWaitsForTheTurn`.
6. **Documentation.** Update `docs/daemon/durable-restart-drain.md`
   (*Alternatives and scope* now points at the hand-over) and the operator
   workflow, `scripts/dev-daemon.sh`'s messages, and mark R3 done in
   `fast-restart.md`.

## Verification

`CGO_ENABLED=1 go test ./web/bridge/... ./cmd/... ./internal/acp/...
./internal/daemon/...`, `go vet ./...`, `gofmt -l .`, the Dart contract
currency test, and `TestWebIsStdlibOnly`.

On the development daemon, start an agent on a long task, deploy a bridge-only
change, and confirm the restart activates within seconds while the task keeps
running and finishes on the new process.
