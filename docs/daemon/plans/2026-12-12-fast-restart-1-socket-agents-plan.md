# Fast restart 1: agents outlive the daemon process

Factory: `key: fast-restart-1`, `needs: []`, `notAlongside: []`.

Host agents and project children serve ACP on a unix socket instead of the
daemon's pipes, in their own process group. The daemon keeps a record per
agent, so a re-executed daemon reconnects to agents that are still running
instead of starting new ones. A plain stop still ends them.

- **Design:** [fast-restart.md](../fast-restart.md), R1.
- **Authored against:** `main` at `f26ea6d2c`.
- **Executed as:** one commit per task, `fast-restart-1: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move.

## Findings

1. **Pipes.** `processTransport.Open` (`web/bridge/transport.go:55`) starts
   `marshal acp` with stdin, stdout and stderr pipes. `Detach` (line 121)
   sends SIGTERM, because "a bare process has no name to reattach by".
2. **The transport seam.** `agentTransport` (`transport.go`, top of file)
   has `Open`, `Wait`, `Signal`, `Kill` and `Detach`. `Child.spawn`
   (`web/bridge/child.go`) calls `Open` and reads frames from what it
   returns. `Child.Detach` (around `child.go:360`) closes stdin, then calls
   the transport's `Detach`.
3. **Containers already do this.** `containerTransport`
   (`web/bridge/container.go`) runs `marshal acp --listen unix://…`
   (`buildRunArgs`, line 182), dials the socket (`dialSocket`, line 344) with
   a bounded wait (`dialWait`, `reattachWait`), and its `Detach` (line 412)
   leaves the container running so `Open` reattaches by name.
4. **The listening agent.** `acp.ListenAndServe` and
   `ListenAndServeWithViewers` (`internal/acp/listen.go:26`, `:171`) serve one
   connection at a time, keep sessions across a hangup, and unlink the socket
   on return. `cmd/marshal/main.go:130–175` chooses between stdio, stdio with
   viewers, and listen with or without viewers.
5. **Where agents start.**
   - Project children: `Fleet.projectChildForRoot`
     (`web/bridge/projectchild.go:144`), with `--viewers unix://<socket>`
     (line 150).
   - Host agents: the runtime factory `NewFleet` installs
     (`web/bridge/fleet.go:597`; the arguments at line 674).
6. **Shutdown.** `Fleet.Close` (`fleet.go:4636`) calls
   `stopProjectChildren` (`projectchild.go:651`), then detaches every agent
   runtime that is not on a project child. `releaseAgent` (`fleet.go:2755`)
   detaches a runtime it does not destroy.
7. **Re-exec.** `cmd/webbridge/main.go:905–930` replaces the process image
   with `syscall.Exec` for both `errReexec` and `errActivate`, keeping the
   process ID. `errActivate` and `errReexec` are returned at lines 1546–1548.
8. **Factory reattach.** `reattachFactoryWorker`
   (`web/bridge/factory_ownership.go:132`) reattaches a containerized worker
   to its running container, and restores a host worker's saved session on a
   new runtime (`restoreHostFactoryWorker`), because "a host worker's process
   died with the daemon".
9. **Peer credentials.** `peerUID` (`web/bridge/peercred_linux.go`,
   `peercred_darwin.go`, `peercred_other.go`) reads the peer's user ID only.

## Decisions

1. **A new transport.** `socketTransport` serves both host agents and project
   children. It starts `marshal acp --listen unix://<socket>` with the same
   viewer arguments as today, in its own process group, and dials the socket.
2. **Socket and record paths.** Sockets go under `<state>/c/`, named by the
   same hash scheme as the viewer sockets (`agentViewerSocketPath`,
   `projectchild.go:92`). Records go under `<state>/agents/`, one private
   JSON file per agent, written atomically with mode 0600. A record holds the
   key (agent ID or project root), process ID, token, socket path, the
   `marshal` path and its version, and when it started.
3. **The token.** A random token is passed to the agent in one environment
   variable, which `marshal acp` reads once and removes before any runner
   starts, the way it already handles the container viewer variable. A new
   ACP method, `agent/identity`, answers with the token and the process ID.
4. **Reattach.** `Open` reads the record. If the record's process is alive,
   the socket's peer process ID matches it, and `agent/identity` returns the
   token, `Open` uses that connection. Otherwise it removes the record and
   socket and starts a new process.
5. **Detach and stop.** `Detach` closes the connection and leaves the process
   and its record. `Kill` and a stop end the process group and remove the
   record.
6. **When the daemon detaches.** `Fleet.Close` gains a mode. On a re-exec or
   an activation, it detaches socket-served project children and agents. On
   any other exit (a signal, a plain stop) it stops them, as today. The drain
   has already waited for their work before either re-exec, so this plan does
   not change what a restart waits for. Plan 3 does.
7. **Waiting on a reattached process.** A process this daemon image started,
   or an earlier image of the same process started, is its child: `Wait`
   waits on it by process ID. A process started by another daemon process
   (after a service-manager restart) is polled: alive and still answering with
   its token.
8. **Orphans.** `marshal acp --listen` gains `--orphan-after DURATION`. With
   no connection, and no turn, watch or detached command, for that long, the
   agent exits. The socket transport passes ten minutes.
9. **Fallback.** `[daemon] agent_transport = "pipe"` keeps today's pipes, for
   one release, in case a platform cannot run the socket transport.
   `"socket"` is the default. Containerized agents are unchanged.

## Non-goals

- A turn running at the re-exec. The drain still waits for it. Plan 2 makes a
  turn survive a reconnect, and plan 3 stops waiting for it.
- Service-manager restarts, which still end the unit's processes on Linux.

## Contracts

- `web/bridge`: type `socketTransport`, implementing `agentTransport`;
  functions `agentSocketPath(stateDir, key)` and `agentRecordPath(stateDir,
  key)`; type `agentRecord`; function `peerPID(conn)` on Linux and macOS.
- `internal/acp`: method `agent/identity`, answering `{token, pid}`.
- `cmd/marshal`: flag `--orphan-after` on `acp --listen`; environment variable
  `MARSHAL_AGENT_TOKEN`, read once and removed.
- Config: `[daemon] agent_transport`, `"socket"` or `"pipe"`.

## Tasks

1. **Identity and orphan exit in the agent.**
   - Add `agent/identity` and the token variable.
   - Add `--orphan-after`. "Idle" means no connection and nothing the drain
     membership would count as work.
   - Tests: `TestAgentIdentityAnswersTheTokenItWasGiven`,
     `TestTokenVariableIsNotInheritedByTools`,
     `TestListeningAgentExitsAfterOrphanTimeout`,
     `TestListeningAgentWithARunningTurnDoesNotExit`.
2. **Peer process ID.** Add `peerPID` beside `peerUID` for Linux and macOS.
   Other platforms report that it is unsupported, and the socket transport
   falls back to pipes there.
   - Tests: `TestPeerPIDNamesTheDialedProcess` on Linux and macOS.
3. **The socket transport and its records.**
   - Implement Decisions 1–5 and 7.
   - Tests: `TestSocketTransportStartsAndServesOverItsSocket`,
     `TestSocketTransportReattachesToARecordedAgent`,
     `TestReattachRefusesAWrongToken`, `TestReattachRefusesADeadProcess`,
     `TestRecordWithADeadProcessIsRemovedWithItsSocket`,
     `TestKillEndsTheProcessGroupAndRemovesTheRecord`.
4. **Use it.** Start project children and host agents on the socket transport
   unless `agent_transport` is `"pipe"`.
   - Tests: the existing project child and fleet suites pass with both
     settings. Add `TestPipeSettingKeepsThePipeTransport`.
5. **Detach on re-exec.** Implement Decision 6, and make
   `reattachFactoryWorker` reattach a host worker whose process is alive, as
   it does a container whose container is running.
   - Tests:
     - `TestReexecKeepsIdleAgentsAndTheNewFleetReattaches`: a fleet starts a
       project child and an agent with a session, closes for re-exec, and a
       second fleet on the same state directory reattaches. The session is
       still there, and no new process started.
     - `TestPlainStopEndsSocketAgents`.
     - `TestIdleFactoryWorkerIsReattachedNotRestored`: no resume, no park.
6. **Documentation.** Describe the socket transport, the records, the token
   and the fallback in `docs/daemon/durable-restart-drain.md` (*Durability*)
   and `docs/ARCHITECTURE.md`. Mark R1 done in `fast-restart.md`.

## Verification

`CGO_ENABLED=1 go test ./internal/acp/... ./web/bridge/... ./cmd/...`, plus
`go vet ./...` and `gofmt -l .`. `TestWebIsStdlibOnly` must pass: everything
added under `web/` uses the standard library only.

On a development daemon (`scripts/dev-daemon.sh`), start an agent, run
`marshal daemon restart` with no work running, and confirm with `ps` that the
agent's process ID is unchanged and its session answers.
