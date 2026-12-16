# A worker the fleet shows running is checked, not trusted

Factory: `key: stale-worker-status`, `needs: []`, `notAlongside: []`.

A fleet agent's status keeps following the agent after any number of
re-execs: a finished turn or an exited process is recorded. The factory's
recovery paths ask the agent itself whether a turn is running instead of
trusting a cached status, so a worker that is idle or gone can always be
recorded as stopped and its item retried.

- **Design:** [durable-restart-drain.md](../durable-restart-drain.md) (a
  re-exec keeps the daemon's process ID, so agents it started remain its
  children, and the new image waits on them by process ID) and
  [fast-restart.md](../fast-restart.md).
- **Authored against:** `main` at `e3d92d55d`.
- **Executed as:** one commit per task, `stale-worker-status: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move.

## Findings

1. **Seen on strix, 17 December 2026.** The daemon drain-restarted twice in
   a row (13:38:58Z and 13:41:33Z, both handing activation to the stable
   launcher). Agent `77377d2b2c82ce5e`, Factory provider pools' implementer,
   survived both: it was named as a drain blocker at 13:41:18Z, and the new
   image logged "agent version differs from bridge" for it at 13:40 and
   13:42Z.
2. **Its status then froze.** From 13:55:40Z, `GET /api/agents` kept
   answering `status: running`, `activity: shell.run`, `interrupted: true`
   for it, with `updatedAt` never advancing, for over 35 minutes, and the
   drain status counted it running. Whether its process had exited or its
   turn had ended while the daemon stopped hearing about it is not known:
   an agent's process does not carry its id in its command line or
   environment, so the operator could not tell from outside. After a third
   drain restart (14:30Z) the new image observed the worker idle at once
   ("turn and active work observed idle").
3. **The factory trusted the cached status, and every way out was refused:**
   - `recover` with `confirmPreviousWorkerStopped` changed nothing: the
     attestation is refused while a runtime is live
     (`factoryWorkerAttestationRefusal`, `web/bridge/factory_recovery.go`);
   - `stop_worker` answered "turn is not confirmed idle; stop the whole item
     instead, or wait for the turn to end";
   - `retry` answered that the implement step is uncertain;
   - `stop` left the item in `stopping`, waiting for a turn that never
     ended.

   Only another drain restart freed it.
4. **Where the status comes from.** The fleet updates an agent's status from
   its connection to the agent and watches its process with
   `waitForProcess` (`web/bridge/socketproc_unix.go`: `wait4` for a child,
   `kill(pid, 0)` polling otherwise). Something stopped updating this
   agent's record after two re-execs in three minutes. Candidates: the
   status stream not resubscribed for an agent reattached after a re-exec,
   an exit watch not re-armed, or an update seen but not applied to the
   in-memory record.

## Decisions

1. **Find the cause with a reproduction first.** One test starts a
   socket-served agent with a turn running, re-executes the daemon (or
   simulates the launcher's hand-over) twice in quick succession, then lets
   the turn end; another ends the agent's process instead. Each asserts the
   fleet's record follows within the poll interval. Fix what they find.
2. **Ask, don't trust.** Wherever the factory decides from a worker's
   runtime being busy (attestation, stop worker, an item stop, collecting a
   turn, a drain's blockers), it confirms with the agent (`session/turn`, and
   the process being alive) when the cached status says running but has not
   changed for longer than a bound. An agent that answers idle, or cannot be
   reached because its process is gone, is treated as idle or stopped, and
   the fleet's record is corrected.
3. **A stop on a stale worker settles.** `stop_worker`, and `stop` on an
   item, for a worker the check in decision 2 finds idle or gone, records it
   stopped at once rather than waiting for its turn.
4. **An operator can tell.** `GET /api/agents` carries each agent's process
   id, so a person can see from outside whether it runs.

## Non-goals

- Changing how agents survive a restart.
- Containerized agents, unless the reproduction shows they share the cause.

## Tasks

1. **Reproduce.** Write the tests in decision 1 so they fail on `main`, and
   record the cause in this plan's pull request.
2. **Fix the record,** so an agent's status follows its turn and its exit
   after any number of re-execs.
3. **Ask, don't trust.** Implement decisions 2–4, with tests for an
   attestation, a stop worker, an item stop and a drain whose agent's record
   says running while the agent is idle, and while its process is gone.

## Verification

- `go test ./web/bridge/...` and `TestWebIsStdlibOnly`.
- On a running daemon: start an agent on a long command, run
  `marshal daemon restart --drain` twice, and see `GET /api/agents` follow the
  turn to its end; kill the agent's process and see it reported stopped
  within seconds.
