# Factory worker exit: log a worker process that dies, and settle the step it swallowed

**Factory key** `factory-worker-exit`

## Problem

On 2026-12-21 at 05:00:14Z, ML-04 (`7ec559e82b4bc3c6609ac919286777ff`)
resumed its implementer worker for a `describe` step. That worker's `marshal acp`
process exited on its own about 33 seconds later. The process's own log ends
with no error.

`Child.supervise` (`web/bridge/child.go`) respawned the process and reattached
its session through `Registry`'s `OnRestart`. Nothing in the daemon's log
records the exit, its status, or the stderr tail the `Child` keeps. So why
the process died cannot be found afterwards.

The `describe` request was being written as the process died. It failed with
`write unix …/state/c/<hash>.sock: write: broken pipe`. The factory recorded
"factory effect outcome uncertain" and raised a `recovery` decision. The item
stopped for a person, although the replacement process was live and the restored
session could show whether the prompt ever ran.

## Requirements

1. **R1 — An unexpected child exit is logged.** When `supervise` finds a child
   exited unexpectedly (not `stopping`), it logs one WARN line before
   respawning. The line includes the agent or project it serves, the
   generation, the exit status or signal, and a bounded tail of `StderrLog()`
   (masked the way the bridge already masks child output). A failed respawn is
   logged the same way. A stop the bridge asked for logs nothing new.
2. **R2 — A send lost to a dying process is settled from the session.** A worker
   dispatch whose request failed because its child process exited is classified
   by reading the restored session's turn state, the evidence `Collect` already
   uses. Such failures include `bridge: child exited`, `bridge: respawn`, and an
   `EPIPE` or `ECONNRESET` on the control socket.
   - If the session's last turn is still the one recorded before the dispatch
     (`PreTurn`) and nothing is running, the prompt never ran. The effect returns
     to `prepared` through the bounded re-dispatch (`settleStreamStalled`,
     `factoryStallRetryLimit`), with a cause naming the exit. No repair round is
     charged and no decision is raised.
   - If a new turn is running or has finished, it is collected the way a
     restarted daemon collects one (`collectWorkerEffect`).
   - Only when neither can be proven does the step stay `uncertain` with the
     recovery decision it raises today.

## Constraints

- Old journals stay byte-stable: no new stored field. Reuse `StallRetries`,
  `StallCause` and `Checkpoint`.
- `web/` stays standard library only; no wire change.
- Already-journalled texts are unchanged.
- Tests use `testenv.Run`, injected clocks and fake transports and hosts; no real
  daemon, forge or provider.

## Out of scope

- Why that particular process exited: R1 is what makes the next occurrence
  diagnosable.
- Restarting or rolling workers differently.
