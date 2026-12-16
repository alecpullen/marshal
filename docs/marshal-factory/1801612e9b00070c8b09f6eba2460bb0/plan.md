# A turn that survives a restart completes its step

Factory: `key: collected-turn-completes`, `needs: []`, `notAlongside: []`.

A worker's turn that keeps running through a daemon restart is collected by
the next image, and its outcome completes the step it was dispatched for, as
if no restart had happened. No person is asked to settle a step whose turn
the factory could read.

- **Design:** [fast-restart.md](../fast-restart.md), R2 decision 6 (a step
  whose turn survived a restart is collected from that turn; the effect stays
  dispatched for the next boot to collect).
- **Authored against:** `main` at `c944a7115`.
- **Executed as:** one commit per task, `collected-turn-completes: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move.

## Findings

1. **Seen on strix, 17 December 2026, after two drain restarts** (14:31Z and
   22:57Z). Each time every item whose worker was mid-turn went to
   `needs_input` with "factory effect outcome uncertain: context canceled",
   while its worker kept running. Ten items after the 22:57Z restart: their
   workers ran on for over half an hour, the operator sent `reconcile` to
   each, and none ever left `needs_input`; their history shows no collection
   event. The operator had to stop each worker, attest it, and retry.
2. **The shutdown marks the step uncertain.** `FactoryController.Quiesce`
   (`web/bridge/factory_controller.go`) cancels the in-flight executions and
   collectors, then journals `shutdown_uncertain` for every item whose last
   effect is still `dispatched`, setting it `uncertain` with a recovery
   decision. Its own comment says the opposite for a collected turn: "the
   effect stays dispatched, so the next boot collects it again".
3. **The collector only completes a dispatched step.** On the next image,
   `reconcile` reaches `collectWorkerEffect`
   (`web/bridge/factory_recovery.go`) for a `dispatched` or `uncertain`
   effect whose worker is live, and starts a collector. When the turn ends,
   `applyCollected` returns without writing anything unless the last effect's
   status is `dispatched`. So for an `uncertain` step the collection is
   started, runs to the turn's end, and is thrown away.

## Decisions

1. **A worker turn the next image can collect stays dispatched.** At
   shutdown, an `implement` or `review` effect that names its turn
   (`TurnID`, `PreTurn`, `Worker`) and has no delegated work is left
   `dispatched`, as R2 decision 6 says; the other effects are marked
   `uncertain` as today.
2. **A collected turn completes an uncertain step too.** `applyCollected`
   accepts a step that is `uncertain` because of a shutdown or a cancelled
   dispatch: it completes the step with the collected outcome and clears the
   recovery decision, journalled as a collection. This settles journals
   written by images before decision 1, and any step marked uncertain for the
   same reason.
3. **A failed collection still asks.** When the collection cannot prove an
   outcome (the runtime is gone, the agent no longer names the turn), the
   step is `uncertain` with the recovery decision, as today.

## Non-goals

- How the Floor shows a step being collected (the surviving-turn plan).
- Cutting fewer connections at a restart.

## Tasks

1. **Reproduce.** A test that dispatches an implement turn on a live worker,
   runs `Quiesce`, opens a new controller over the same journal and
   reconciles, then ends the turn, and asserts the step completes with the
   turn's outcome and no decision is left. It fails on `main`.
2. **Keep it dispatched** (decision 1), with a test that other effects are
   still marked uncertain.
3. **Complete an uncertain step** (decision 2), with a test over a journal
   whose step is already `uncertain` from a shutdown.
4. **A failed collection asks** (decision 3), kept by a test.

## Verification

- `go test ./web/bridge/...` and `TestWebIsStdlibOnly`.
- On a running factory: run `marshal daemon restart --drain` while a worker
  is mid-turn, and see its item carry on to its next step when the turn
  ends, without a person's decision.
