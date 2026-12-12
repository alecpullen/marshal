# Fast restart 2: a turn and its asks survive a reconnect

Factory: `key: fast-restart-2`, `needs: [fast-restart-1]`, `notAlongside: []`.

A listening agent keeps a pending approval or question when its connection
closes, and asks the next connection again. A new `session/turn` read tells a
reconnecting daemon whether a turn is running and how the last one ended. The
bridge picks up running turns on reattach, and the factory completes a step
whose turn finished while no daemon was connected.

- **Design:** [fast-restart.md](../fast-restart.md), R2.
- **Authored against:** `main` at `f26ea6d2c`, plus fast-restart plan 1.
- **Executed as:** one commit per task, `fast-restart-2: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move.

## Findings

1. **A closed connection fails every outbound request.** `Server.shutdown`
   (`internal/acp/server.go:905`) calls `failOutbound` with
   "acp: connection closed". A permission request is sent with
   `c.server.Request` (`internal/acp/permissions.go:26`), and a question
   through `session/request_question` (`internal/acp/questions.go`). Both
   wait on the connection that sent them.
2. **Turns outlive the connection.** `agentHost.serveConn`
   (`internal/acp/host.go:1089`) keeps the connection's canceller "in the host
   chain: a turn that outlives the connection must remain cancellable". The
   turn keeps running. Its result is the response to `session/prompt`, which
   is lost with the connection.
3. **The bridge's side of a turn.** `Registry.PromptResult`
   (`web/bridge/registry.go:644`) calls `beginTurn`, sends one
   `session/prompt` request and waits for it, then `endTurn`.
   `handleChildRequest` (`registry.go:1026`) brokers `session/request_permission`
   and `session/request_question` to the Studio and the fleet.
4. **How the factory reads a turn.** `factoryWorkers.Execute`
   (`web/bridge/factory_workers.go:202`) reads the session's stack before the
   prompt, takes `oldFinal` from it (`factoryFinal`), sends the prompt with
   `PromptResult`, reads the stack again, checks for a delegated turn
   (`delegatedTurn`, line 616), then resolves the report from the stack after
   (`resolveReport`). `Continue` (line 822) does the same for a continuation.
5. **In-flight steps after a restart.** `reconcile`
   (`web/bridge/factory_recovery.go:542`) treats a `dispatched` or
   `uncertain` effect as unknown, and `reconcileDelegated` (line 428) settles
   a delegated continuation from evidence. A host worker's turn that may have
   been running "stays interrupted for the recovery decision"
   (`factory_ownership.go:132`).
6. **The effect record.** `contract.FactoryEffect`
   (`web/bridge/contract/factory.go:414`) has no field naming the worker turn
   a step started.

## Decisions

1. **Held asks.** On a listening agent, an outbound permission request or
   question pending when the connection closes stays pending in the agent
   host, not the connection. When a connection attaches, the host sends every
   pending ask to it again, with a new JSON-RPC request ID and the same
   session ID and tool call ID. The first answer on any connection settles the
   original wait. A cancel of the session still drains them, as today. A
   stdio agent (the pipe fallback) keeps today's behaviour: its connection is
   its life.
2. **`session/turn`.** A new read, answered on any connection:
   - `running`: the running turn's ID, when it started, and whether it is held;
   - `last`: the last finished turn's ID, stop reason and final message, and
     its position in the stack;
   - turn IDs are the transcript's own turn identities, stable across
     reconnects.
3. **Turn end reaches every connection.** When a turn ends while a connection
   other than the one that sent the prompt is attached, the agent sends a
   `session/update` turn-end notification carrying the turn ID and stop
   reason. The bridge already follows sessions through updates.
4. **The bridge picks up running turns.** On every attach of a `Child`
   (`OnRestart` and the first attach after a reattach), `Registry` asks
   `session/turn` for each session it follows. A running turn calls
   `beginTurn` for that session, so the fleet, the drain and the Studio count
   it, and the turn-end notification calls `endTurn`.
5. **The factory names its turn.** `Execute` and `Continue` record, on the
   dispatched effect, the turn the prompt started (`TurnID`, from
   `session/turn` right after the prompt is admitted) and the pre-turn facts
   they read (`PreTurn`: the `oldFinal` digest and the stack position).
   Recording them is one journal write after admission, before the turn
   result is awaited.
6. **Collecting a turn after a restart.** A new `factoryWorkers.Collect`
   reads `session/turn` for a dispatched effect with a `TurnID`:
   - still running: it waits for that turn's end, then completes the step
     exactly as `Execute` would, from the stack after and the recorded
     `PreTurn`;
   - finished: it completes the step at once, the same way;
   - not found, or a different turn running: the step stays uncertain, as
     today.

   `reconcile` calls `Collect` for such an effect when its worker's runtime is
   live (reattached by plan 1), instead of raising the recovery decision.

## Non-goals

- Activation still waits for running turns. Plan 3 stops that.
- Notifications sent while no daemon was connected are not replayed. Views
  rebuild from `session/stack` and `session/turn`.

## Contracts

- `internal/acp`: method `session/turn`, params `{sessionId}`, result
  `{running?: {turnId, startedAt, held}, last?: {turnId, stopReason,
  finalMessage, stackIndex}}`. A `session/update` of kind `turn_end` with
  `{turnId, stopReason}`.
- `web/bridge/contract`: `FactoryEffect.TurnID` (string, omitempty) and
  `FactoryEffect.PreTurn` (object, omitempty). Regenerate the Dart contract
  (`go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent
  -update`).
- `web/bridge`: `Registry.Turn(ctx, sessionID)`;
  `factoryWorkers.Collect(ctx, item, effect)`.

## Tasks

1. **Held asks in the agent host.** Implement Decision 1.
   - Tests: `TestPermissionPendingAtHangupIsAskedAgainOnReconnect`,
     `TestQuestionPendingAtHangupIsAskedAgainOnReconnect`,
     `TestAnswerOnTheNewConnectionSettlesTheOriginalWait`,
     `TestSessionCancelStillDrainsHeldAsks`,
     `TestStdioAgentStillFailsAsksOnClose`.
2. **`session/turn` and turn-end updates.** Implement Decisions 2 and 3.
   - Tests: `TestSessionTurnReportsARunningTurn`,
     `TestSessionTurnReportsTheLastFinishedTurn`,
     `TestTurnEndReachesAConnectionThatDidNotSendThePrompt`.
3. **The bridge picks up running turns.** Implement Decision 4, and re-raise
   held asks to the Studio and fleet as new pending requests, dropping the
   old request IDs.
   - Tests: `TestRegistryCountsATurnRunningAtReattach`,
     `TestRegistryEndsTheTurnOnItsTurnEndUpdate`,
     `TestApprovalPendingAtRestartIsShownAgainAndCanBeAnswered`.
4. **The factory names its turn.** Implement Decision 5 and the contract
   fields.
   - Tests: `TestDispatchedImplementRecordsItsTurnAndPreTurn`,
     `TestContinuationRecordsItsTurn`.
5. **Collecting after a restart.** Implement Decision 6.
   - Tests: `TestFactoryCollectsATurnThatFinishedWhileNoDaemonWasConnected`,
     `TestFactoryWaitsForATurnStillRunningAfterReattach`,
     `TestFactoryCollectedReportMatchesExecute` (the same scripted turn,
     completed once by `Execute` and once by `Collect`, gives the same
     outcome), `TestFactoryTurnNotFoundStaysUncertain`,
     `TestFactoryDifferentTurnRunningStaysUncertain`.
6. **Documentation.** Update `docs/daemon/durable-restart-drain.md`
   (*Work that gets to finish*) and mark R2 done in `fast-restart.md`.

## Verification

`CGO_ENABLED=1 go test ./internal/acp/... ./web/bridge/...`, `go vet ./...`,
`gofmt -l .`, and the Dart contract currency test.
