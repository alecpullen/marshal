# Factory worker exit — log a worker process that dies, and settle the step it swallowed

**Factory key** `factory-worker-exit`
**Needs** None. **Not alongside** None.
**Spec** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Authored against** `main` after #667 (`factory-collect-ended-turn`) merged.
**Executed as** one commit per task, `factory-worker-exit: task N — <title>`.

**Goal** When a worker's `marshal acp` process exits unexpectedly, the daemon
logs the exit status and stderr tail. A factory step whose request was lost to
that exit is settled from the restored session's turn state: re-dispatched,
collected, or, only when nothing can be proven, left for the person as today.

**Tech stack** Go (cgo for tree-sitter), the `web/bridge` factory, SQLite.

Read AGENTS.md and docs/ARCHITECTURE.md before editing. Re-read every anchor
named here on your execution base, because line numbers drift.

## Global constraints

- `web/` is standard library only; no wire change.
- Old journals stay byte-stable: no new stored field.
- Already-journalled texts are unchanged.
- Tests use `testenv.Run`, injected clocks and fake transports and hosts. Never
  enable `MARSHAL_CREDENTIALS_LIVE_TEST`.

## Review focus

- A deliberate stop never logs as an unexpected exit, and the log line carries
  no secret (stderr is bounded and masked).
- The re-dispatch happens only when the session proves the prompt never ran.
  A new turn, running or finished, is collected, never sent twice.
- Classification uses `errors.Is` or `syscall.Errno` where the error chain
  allows, and text matching only as a fallback.
- Reuse `settleStreamStalled` and `collectWorkerEffect`; do not fork them.

## Task 1 — An unexpected child exit is logged

**Files**
- `web/bridge/child.go` (`supervise`, `StderrLog`, the `Child` fields)
- `web/bridge/child_exit_log_test.go` (new)

- [ ] Write failing tests first:
  - `TestChildUnexpectedExitIsLogged`: a fake transport whose process writes to
    stderr, then exits with status 2. Capture `slog`. Assert one WARN line naming
    the exit status, the generation and the owner label, with the stderr tail;
    then the respawn.
  - `TestChildStopIsNotLoggedAsExit`: the exit follows `Stop`. Assert no such
    WARN.
  - `TestChildRespawnFailureIsLogged`: the respawn fails. Assert a WARN naming
    the error.
- [ ] Keep `tr.Wait()`'s error in `supervise` instead of discarding it. Before
  `failPending`, log the WARN when not `stopping`. Add an owner label to
  `Child`, set where the fleet and project children are constructed, if none
  exists. Bound the stderr tail (for example the last 2 KiB) and pass it through
  the bridge's existing redaction for child output.
- [ ] Run `go test ./web/bridge -run Child -count=1`.

## Task 2 — A dispatch lost to a dying worker is settled from the session

**Files**
- `web/bridge/factory_workers.go` (where a worker request's transport error
  returns: `Execute`, the describe path)
- `web/bridge/factory_controller.go` (the dispatch goroutine that turns an
  execute error into `uncertain` and a `recovery` decision; `settleStreamStalled`)
- `web/bridge/factory_recovery.go` (`collectWorkerEffect`)
- `web/bridge/factory_dispatch_child_exit_test.go` (new)

- [ ] Write failing tests first:
  - `TestDispatchLostToChildExitIsRedispatched`: a fake host whose worker request
    fails with a broken-pipe error, and whose restored session's last turn equals
    the effect's `PreTurn` with nothing running. Assert the effect goes back to
    `prepared`, `StallRetries` is 1, history has a `stall_retry` naming the exit,
    and there is no decision.
  - `TestDispatchLostToChildExitWithNewTurnIsCollected`: the same failure, but
    the session shows a new turn running or finished. Assert the effect stays
    `dispatched` and collection starts.
  - `TestDispatchLostToChildExitUnprovenStaysUncertain`: the turn state cannot be
    read. Assert today's `uncertain` plus `recovery` decision, with the text
    unchanged.
  - Cover a `describe` effect as well as `implement`. The observed failure was a
    `describe`.
- [ ] Add `factoryChildExited(err) bool`.
- [ ] Before an execute error becomes `uncertain`, check it. On a match, read
  the session's turn state through the worker runtime (as `Collect` does) and
  route per the spec's R2. Use `settleStreamStalled` with cause "the worker
  process exited before the step started", under `c.mu` as it requires.
- [ ] Run `go test ./web/bridge -run 'Dispatch|Collect|Stall|Child' -count=1`,
  then `scripts/test.sh`.
