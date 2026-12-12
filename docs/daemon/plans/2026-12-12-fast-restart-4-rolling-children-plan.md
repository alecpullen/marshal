# Fast restart 4: agents roll onto a new agent build

Factory: `key: fast-restart-4`, `needs: [fast-restart-3]`, `notAlongside: []`.

After a hand-over, agents keep running the `marshal` they started on. This
plan moves each one to the daemon's current `marshal` at its own next quiet
moment, one at a time, without holding any other work. A factory worker moves
between steps by the park and resume path. An operator's agent moves when it
is idle and nobody is typing.

- **Design:** [fast-restart.md](../fast-restart.md), R4.
- **Authored against:** `main` at `f26ea6d2c`, plus fast-restart plans 1–3.
- **Executed as:** one commit per task, `fast-restart-4: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move.

## Findings

1. **Project children already roll.** The restart sweep in
   `web/bridge/restart.go` reports a project child whose binary or config
   changed as `Stale` (line 31). It recycles the child at an idle moment with
   `recycleProjectChild` (line 233), which first sends one note to its live
   viewers.
2. **Fleet agents do not.** An agent runtime keeps its process until it is
   stopped. Nothing compares its build with the daemon's pair.
3. **Park and resume.** A factory worker is parked by a prepared `park`
   effect with `ResumeTo` naming the next step. The controller derives
   `resume` first for a parked worker, and `resume` restores the saved session
   on a new runtime.
   - `factory_controller.go:230–255` holds the lane and the resume ordering.
   - #331 added `factorySettleRestartedWorker`
     (`web/bridge/factory_restart_worker.go:104`), which journals such a park
     without spending a round.
4. **Agent builds.** Plan 1's record names the `marshal` path and version an
   agent runs. Plan 3's pair names the daemon's current `marshal` by digest
   and version.

## Decisions

1. **Stale agents.** An agent is stale when its record's `marshal` digest
   differs from the active pair's. Containerized agents are stale by their
   image, as the existing image check decides. They are not rolled by this
   plan.
2. **Factory workers roll between steps.**
   - A stale worker is parked when:
     - its last step has completed;
     - no effect of its item is in flight;
     - its item is not waiting on a decision.
   - The park is journalled with `ResumeTo` set to the step the derivation
     would send next. The next step resumes it on the current build.
   - No round, grant or decision is used.
   - A worker in the middle of a delegated turn is not parked until the
     continuation settles.
3. **Operator agents roll when idle.** A stale fleet agent that is not a
   factory worker restarts on the current build when:
   - it has no turn, watch or command running;
   - it has no pending ask;
   - none of its viewers has typed in the last minute.

   Its viewers see one line first, as a project child's do: "Restarting on
   `<version>`". Its session is restored as a daemon restart restores it
   today.
4. **One at a time.** At most one agent per host rolls at once, chosen by
   longest idle. A resume costs a full prompt, so a burst after a deploy would
   spend the prompt cache of every worker together.
5. **Status.** The daemon's status gains a `rolling` list: each stale agent
   with its build and why it has not rolled yet (turn running, viewer typing,
   waiting its turn). Nothing in the roll holds a drain or admission.
6. **New work.** A new agent, worker, resume or project child always starts on
   the active pair's `marshal`. This is true today; a test holds it.

## Non-goals

- Containerized agents' images.
- Moving a turn that is running. It finishes on the old build, then its agent
  rolls.

## Contracts

- `contract.DaemonStatus` (the `GET /api/daemon` body) gains `Rolling`: a
  list of `{agentId, projectRoot?, build, waiting}`. Regenerate the Dart
  contract.
- `web/bridge`: `Fleet.staleAgents()` and the roll loop's one-at-a-time
  scheduler.

## Tasks

1. **Stale agents.** Implement Decision 1 and the status list.
   - Tests: `TestAgentOnAnOlderMarshalIsStale`,
     `TestAgentOnTheActivePairIsNotStale`, `TestContainerAgentIsNotRolled`.
2. **Factory workers roll between steps.** Implement Decision 2 in the
   controller's derivation, reusing the restarted-worker park.
   - Tests: `TestStaleWorkerIsParkedAfterItsStepAndResumedOnTheNewBuild`,
     `TestStaleWorkerIsNotParkedWithAStepInFlight`,
     `TestStaleWorkerOnADecisionIsNotParked`,
     `TestStaleWorkerRollSpendsNoRound`,
     `TestStaleWorkerInADelegatedTurnWaitsForTheContinuation`.
3. **Operator agents roll when idle.** Implement Decision 3.
   - Tests: `TestIdleStaleAgentRestartsOnTheNewBuildWithItsSession`,
     `TestStaleAgentWithAViewerTypingWaits`,
     `TestStaleAgentWithAPendingAskWaits`,
     `TestViewersSeeTheRestartLine`.
4. **One at a time.** Implement Decision 4.
   - Tests: `TestOnlyOneAgentRollsAtOnce`, `TestLongestIdleRollsFirst`.
5. **New work on the new build.** Implement the test for Decision 6:
   `TestNewWorkerAfterHandoverStartsOnTheActivePair`.
6. **Documentation.** Describe the roll in
   `docs/daemon/durable-restart-drain.md` and mark R4 done in
   `fast-restart.md`.

## Verification

`CGO_ENABLED=1 go test ./web/bridge/...`, `go vet ./...`, `gofmt -l .`, and
the Dart contract currency test.

On the development daemon after a hand-over that changed `marshal`, confirm
that `marshal daemon status` lists the stale agents and that they move to the
new build one at a time as they go quiet.
