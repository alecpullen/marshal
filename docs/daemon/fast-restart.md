# Restarting without stopping the work

Draft design, 12 December 2026. It builds on
[Restarting a busy daemon](durable-restart-drain.md), whose *Alternatives and
scope* names this as the possible second version: the new daemon takes over
work the old one started, instead of waiting for all of it to finish.

## Order

| Plan | Milestone | Needs | Status |
| --- | --- | --- | --- |
| 1. Agents outlive the daemon process | A host agent or project child keeps running across a daemon re-exec, and the new daemon reconnects to it. | — | **done** (R1) |
| 2. A turn and its asks survive a reconnect | A turn running when its connection closes keeps its pending approvals and questions, and the next connection collects its outcome. | 1 | **done** (R2) |
| 3. Hand-over activation | A deploy whose pair can hand over waits only for the bridge's own short work, then re-executes with the agents still running. | 1, 2 | **done** (R3) |
| 4. Children roll onto a new agent build | An agent on an old `marshal` moves to the new one at its own next quiet moment. Nothing else is held. | 3 | planned |
| 5. Yield at a safe point | On request, a factory worker turn stops after its current tool call and continues on the new build, with no round spent. | 2 | planned |
| 6. The factory keeps moving, and a newer build takes over | Read-only factory work continues during a drain, and a newer staged build replaces a waiting one without a second drain. | — (not beside 3) | planned |
| 7. The Floor shows a restart | The Floor says what a restart waits on and for how long, and offers *Pause running work now*. | 3, 5, 6 | **done** (R8) |

Plans 1 and 2 are implemented; the sections that describe them are
[R1](#r1-host-agents-serve-their-control-channel-on-a-socket) and
[R2](#r2-a-turn-and-its-asks-survive-a-reconnect) below, and
[`durable-restart-drain.md`](durable-restart-drain.md) (*Agents that outlive
the daemon process*, *Work that gets to finish*) documents how they behave in
the running daemon. The rest of this document is design, not shipped
behaviour.

## The problem

On 12 December, strix was redeployed five times, once for each factory fix.
Each deploy staged a pair and requested a drain, then waited for every running
turn to finish:

- **The wait is the longest running turn.** Implementer turns run 10–30
  minutes, so a deploy waited up to half an hour.
- **The whole factory stops while it waits.** No new worker turn starts on any
  item until activation. With about twenty-five items in flight, every one of
  them sat idle for the slowest turn.
- **Every deploy restarts every agent.** All five fixes changed only
  `web/bridge`, yet each restart ended every agent process.
- **Workers that were running lost their place.** Until #331, a worker running
  at the restart came back as *worker failed*. #331 now recovers it, but the
  turn it was running is still lost.
- **Deploys run one at a time.** A second build staged while a drain waits
  holds at `target_changed` until someone retargets it.

## Why every agent died

Three facts decided it.

1. **Agents speak ACP over pipes the daemon holds.** `processTransport.Open`
   (`web/bridge/transport.go`) starts `marshal acp` with stdin and stdout
   pipes. The daemon re-executes itself with `syscall.Exec`
   (`cmd/webbridge/main.go`), which keeps its process ID but closes every
   descriptor marked close-on-exec, which Go marks every pipe. The agent reads
   end-of-file and exits.
2. **The daemon stops them first anyway.** `Fleet.Close`
   (`web/bridge/fleet.go`) stopped every project child, then detached every
   agent. `processTransport.Detach` sent SIGTERM: "a bare process has no name
   to reattach by".
3. **Containers already survived.** A containerized agent runs
   `marshal acp --listen unix://…` (`web/bridge/container.go`).
   `ListenAndServe` (`internal/acp/listen.go`) keeps sessions across a hangup:
   "this is what makes a containerized agent survive a control-plane restart".
   Its `Detach` leaves the container running, and `Open` reattaches by name. A
   turn that outlives its connection keeps running (`agentHost.serveConn`,
   `internal/acp/host.go`).

So the pieces for survival existed and were used for containers. Host agents
and project children did not use them.

## Decisions

### R1. Host agents serve their control channel on a socket

**Status: done.** Implemented in `web/bridge/socket.go`,
`web/bridge/socketproc_*.go`, `internal/acp/listen.go`,
`internal/acp/orphan.go`, `internal/acp/viewers.go`, the `peerPID` helpers and
`cmd/marshal`'s `acp` dispatch; the running behaviour is described in
[`durable-restart-drain.md`](durable-restart-drain.md).

A host agent and a project child start the way a container's agent does:
`marshal acp --listen unix://<state>/c/<hash>.sock`, with their viewer socket
as before. The daemon dials that socket instead of holding pipes.

- **Own process group.** Each agent runs in its own process group, so a
  signal to the daemon's group does not reach it.
- **A route back.** The daemon writes one private record per running agent:
  the agent or project it serves, its process ID, a random token handed to
  the process when it starts, its socket, and the build it runs. `Detach`
  keeps the process running and the record in place.
- **Reattach first.** `Open` on a new daemon reconnects when the socket's
  peer is the recorded process and the agent answers a handshake with the
  recorded token. The peer-credential helpers (`web/bridge/peercred_*.go`)
  read the peer's user today; they gain its process ID.
  Otherwise it starts a new process, as today.
- **No orphans.** At start-up, a record whose process is gone is removed,
  with its socket. A listening agent that has had no connection, and no turn,
  watch or command, for ten minutes exits by itself, so an agent whose record
  was lost does not run forever.
- **Reaping.** A re-exec keeps the daemon's process ID, so agents it started
  remain its children and the new image waits on them by ID. An agent the
  daemon did not start, which only happens after a service-manager restart,
  is watched by polling its process ID and re-checking its token.

A service-manager stop still ends every agent: systemd's default kill mode
ends the unit's whole control group, and launchd ends the job. That is the
right behaviour for a stop. A service-manager *restart* therefore costs what
it costs today.

### R2. A turn and its asks survive a reconnect

**Status: implemented.**

Today a closed connection fails every outbound request
(`Server.shutdown`, `internal/acp/server.go`), so an approval or a question
pending at the restart is answered as a failure. And a turn's result is the
response to one long `session/prompt` request, which belongs to the connection
that sent it.

- **Outbound asks wait for the next connection.** *Implemented.* On a
  listening agent, a permission request or question pending when the connection
  closes stays pending in the host (`askHub`, `internal/acp/asks.go`). The next
  connection receives it again, under a new request ID, with the same tool call
  ID, and its answer settles the original wait. The rule that permission waits
  are unbounded still holds, and a session cancel drains a held ask exactly as
  it drains an ordinary one. A stdio agent keeps today's behaviour: its
  connection is its life.
- **The turn outlives the connection.** *Implemented, and this was missing from
  the design as drafted.* A handler's context is cancelled when its connection
  closes, so a turn could not previously survive a hangup at all. A listening
  agent's `session/prompt` now runs on the process lifetime
  (`WithDurableHandlers`), and the connection's teardown neither cancels nor
  waits for it.
- **The turn can be asked about.** *Implemented.* `session/turn` reports, for a
  session: whether a turn is running, its ID, when it started and whether it is
  held, and for the last finished turn its ID, stop reason, final message and
  stack position. It is a read, served to any connection, like `session/stack`.
  Turn IDs are the session's own stop-group identity, so they are stable across
  a reconnect.
- **A turn's end reaches the next connection.** *Implemented.* A turn that ends
  after the connection that sent its prompt closed announces its end as a
  `session/update` of kind `turn_end`, carrying the turn ID and stop reason, to
  whichever connection the host serves now. A turn that ends on its own
  connection announces nothing: its `session/prompt` response already said so.
- **The bridge picks up a running turn.** *Implemented.* On a (re)attach,
  `Registry.resumeTurns` asks each session it follows for its turn
  (`session/turn`). A running turn is adopted — busy, counted by the fleet and
  the drain, and shown as running in the Studio — without being claimed as the
  bridge's own prompt, so the agent's `turn_end` update ends it. A held ask is
  parked again rather than denied while the registry is reattaching, so the
  approval the agent kept is shown again and answerable.
  - **The restore path does the same, and it is the one a re-exec takes.** A
    socket-served agent's first generation after the daemon swaps *is* the
    reattach (`socketTransport.Open` dials before it ever spawns), so no
    generation boundary fires and `resumeAll` never runs. `startRuntime`
    therefore opens the restore window before the child starts
    (`Registry.beginRestore`), and `restoreSession` closes it with
    `Registry.finishRestore`, which runs the same per-session pickup. The
    window has to open first because the agent's hub re-asks a held approval as
    soon as the connection attaches — before `session/load` has tracked the
    session that approval names. A restore that never loads the session
    denies its parked asks instead of leaving them waiting.
  - **The pickup cannot wedge a session.** A turn can end between the read that
    finds it and the adoption that counts it, and its end update is then
    dropped as an end for a turn nothing counts. The pickup reads again after
    adopting and clears the adoption when nothing is running.
  - **A cancel from another connection is the same cancel.** A session cancel
    that arrives on a connection which did not send the prompt reaches the turn
    through the host ledger, and goes through the same `cancelTurn` a local
    cancel does: the turn's attached commands are stopped through the service
    first, the turn is marked client-cancelled, and only then is its context
    cancelled. The ledger's last entry, and the `turn_end` update built from it,
    therefore carry `cancelled` rather than an empty reason.
  - **Scope of the read.** `session/turn` reports turns admitted through the ACP
    turn path. A session served through the marshal capability's in-process
    service seam (`ControlManager.Prompt` → `service.Session.Prompt`) keeps its
    own run records and is not reported here. That path is reachable on viewer
    connections only; the bridge's control connections initialize without the
    capability, so the factory and fleet flows above always take the recorded
    path.
- **The factory collects a handed-over turn.** *Implemented.* At dispatch
  `Execute` and `Continue` journal the turn the step started (`TurnID`, from
  `session/turn` right after the prompt is admitted) and the pre-turn facts they
  read (`PreTurn`: the last final's identity, the stack's length, and the
  children it already showed). After a restart `reconcile` hands such an effect
  to `factoryWorkers.Collect`, which waits for a turn still running, completes a
  turn that finished, and leaves the step uncertain only when the turn cannot be
  found or a different one is running. `Collect` and `Execute` share one
  completion tail, so a collected step reaches the same outcome its own
  dispatcher would have.

### R3. A compatible pair hands over instead of draining

**Status: implemented** (plan 3, including its end-to-end fixture).

The drain coordinator has a second way to activate.

- **Hand-over.** *Implemented.* When the staged pair can hand over (below), the
  drain waits only for work in the bridge process: bridge-run factory effects
  (git, `gh`, merges and pushes), management actions, and bridge-owned terminals.
  Turns, watches and commands inside socket-served agents do not hold
  activation: the coordinator is told, by the owner's own report and the
  reservation's own marking, which holds are carried over, because only the
  fleet knows whether a hold is the agent's work or the bridge's own. A carried
  owner is also not a "longer hold", so a stream of short bridge effects cannot
  postpone the swap. `DrainBlocker.CarriedOver` shows what the restart leaves
  running. At activation the daemon detaches every agent instead of stopping it,
  and the new process holds its own admission shut until it has opened each
  carried agent's gate for the operation the record names as active
  (`Fleet.OpenHandoverGates`), reporting any agent it could not reattach.
- **Which pairs can.** *Implemented.* Both binaries report a daemon–agent control
  protocol level with `--version`: `acp-control <level>` from `marshal`, and
  `acp-control <level> (accepts <lowest>)` from `webbridge`, each on a line of
  its own so the version word stays the banner's second word. Staging records
  both levels on each artifact and on the pair, so a waiting drain decides from
  its own record. A pair hands over when every live agent is socket-served and
  the staged bridge accepts the control level that agent's build reports; an
  agent's level is recorded when the daemon starts it, and refreshed from
  `agent/identity` when it is reattached. Any other pair, an agent that reports
  no level, or an agent that is not socket-served takes the full drain as before.
  `TestControlLevelsMatchAcrossTheBoundary` holds the two declarations together —
  they live in different packages because `web/` is standard-library only.
- **What is still waited for.** *Implemented.* An agent turn is never cut short
  by a hand-over. The design rule of the first version still holds: activation
  never interrupts work. It now moves work instead of waiting for it.
- **Status.** *Implemented.* A drain reports its kind: `handover` or `full`. If it
  is full, `fullReason` names why: the pair names no level, the staged bridge
  drives a different range, or the agents that are not socket-served. The kind is
  recomputed on every transition and on every status read, so a pipe-served agent
  started during the wait turns a hand-over into a full drain.
- **What this does not hand over yet.** A containerized agent survives a
  re-exec, but its build is the image's and its control level is not recorded on
  the host, so it currently forces the full drain and is named in the reason.
  Agents on an older `marshal` keep running it until R4 rolls them; their
  recorded level is what the decision compares.

### R4. Agents roll onto a new agent build

**Status: done.** An agent is stale when the marshal digest its socket record
names differs from the daemon's own (`Fleet.staleAgents`, `web/bridge/roll.go`);
a factory worker is parked at its step boundary with `ResumeTo` naming the step
the derivation would send next (`parkStaleWorker`), and an operator's agent is
restarted when idle (`RollStaleAgents`, one at a time, the longest idle first).
`DaemonInfo.Rolling` lists each stale agent with its build and what holds it.

After a hand-over, agents keep running the old `marshal`. Each one moves to
the new build at its own next quiet moment, without a global freeze.

- **Project children** already restart when their binary changes and they are
  idle (`recycleProjectChild`, `web/bridge/restart.go`). That stays.
- **Factory workers** move at a step boundary: a worker whose build is older
  than the daemon's pair is parked after its step completes, and the next step
  resumes it on the new build. This is the park and resume path #331 already
  uses, so no round or grant is spent.
- **Fleet agents** an operator drives restart on the new build when they are
  idle and no viewer is typing. A viewer sees one line saying so, as a
  project child's viewers do today.
- **New work goes to the new build.** A new agent, project child or worker
  always starts on the daemon's pair.
- **Status.** The daemon's status lists agents still on an older build. The
  roll is not a drain and holds nothing.

### R5. Yield at a safe point, on request

**Status: done.** The record and its status carry `Yield`;
`marshal daemon restart --drain --yield` sets it when the request is made and
`--yield-drain ID` sets it on a drain already waiting, as does the Studio's
host-level action on the same opt-in. A yield that cannot be recorded is a
refusal, never a plain restart.

Some changes cannot hand over: an incompatible pair, or a fix that must reach
a turn already running. For these, the operator may ask the drain to yield
factory worker turns.

- **Explicit.** `marshal daemon restart --drain --yield`, or *Pause running
  work now* in the Studio, sets the yield on that drain. It is never the
  default. This is the one exception to the first version's rule that a drain
  never cancels or parks: it applies only when the operator asks for it.
- **At a boundary.** The bridge holds the turn with `session/hold`
  (`internal/acp/hold.go`), which pauses it before its next tool or model
  call. Once it is held, the bridge ends the turn and parks the worker. No tool
  call is cut short.
- **Same round.** The factory records the step as yielded. It is not
  completed and not failed. On the new build the worker resumes, and the same
  step continues with a short prompt saying the turn was paused for a daemon
  update and should carry on from where it stopped. No round is spent and no
  decision is raised.
- **Only the factory.** Interactive turns are not yielded: they hand over
  (R3) or finish. Their state belongs to a person.

### R6. The factory keeps moving during a drain

**Status: planned.**

CI polls and ready-item reads already continue during a drain: they run in the
controller's loop, not as effects. What the drain holds is every effect,
including the short ones the bridge runs itself: `seed`, `publish`,
`create_pr`, `stack` and `restack`. Holding a push or a pull request's
creation also holds the CI run it would start, which is often the longest
wait an item has.

- **Short bridge effects run while something longer holds the drain.** While
  the drain is held by a worker turn or another agent's work, the factory
  admits bridge-run effects as it does outside a drain. Each holds activation
  only for its own seconds.
- **They stop once they are all that is left.** When the only remaining
  blockers are bridge reservations, admission of new bridge-run effects
  closes, so a stream of them cannot postpone activation.
- **Worker turns are still held** in a full drain, as today.

### R7. A newer build takes over a waiting drain

**Status: planned.**

A second staged pair during a drain no longer has to wait for a manual
retarget.

- `marshal daemon restart --drain --target P --supersede D` retargets drain
  `D` to pair `P` in one transition. Its gates stay closed, so nothing thaws
  and refreezes, and the drain's kind is recomputed for the new pair.
- `scripts/dev-daemon.sh` uses it when a drain is already waiting, so merging
  three fixes in a row costs one restart.
- The daemon cannot know whether one build descends from another, so it never
  supersedes on its own. The operator or the helper asks.

### R8. A restart is visible, and it is measured

**Status: done.**

- **The Floor.** While a drain waits, the Floor's health area says
  "Restarting to `<build>`" with the kind, what it waits on, and for how long.
  For a full drain with factory turns running, it offers *Pause running work
  now* (R5). An older daemon that reports no kind keeps the row it had. The row
  links to the host's *Daemon update*, which adds the kind, the full reason,
  blockers marked carried over, and the timing.
- **The record.** The drain record keeps when it was requested, when it
  activated, its kind, and its longest blocker. `marshal daemon status --json`
  reports them, so improvements can be compared with today's numbers;
  `DrainStatus.RequestedAt` carries the request time the Studio measures
  "waiting" from.

## What a deploy costs afterwards

- **A bridge-only fix** (all five deploys on 12 December): seconds of waiting
  for bridge-run effects, then a re-exec. Every agent keeps running, and
  workers keep their turns.
- **A change to `marshal`:** the same quick swap, then each agent moves to the
  new build at its own quiet moment. No item waits for another item's turn.
- **An incompatible pair:** the full drain, as today, unless the operator asks
  to yield. Then the wait is about one tool call per running worker turn.

## Non-goals

- **Service-manager restarts.** A `systemctl` or `launchctl` restart still
  ends every agent. Running agents in their own systemd scope would avoid
  that, and could come later.
- **Containers.** Containerized agents already survive. They gain R2's turn
  pickup, and are otherwise unchanged.
- **Other hosts.** Each host drains on its own, as today.
- **Serving during the swap.** Clients reconnect across the re-exec, as they
  do today. The listeners already carry over.

## Risks

- **Process records.** A wrong reattach would drive the wrong agent. The
  record's process ID, start time and agent handshake must all match.
- **Protocol drift.** A missed protocol level change would hand a new daemon
  an agent it cannot drive. Plan 3 tests a pair with a higher level against an
  old agent build.
- **A long gap.** Notifications sent while no daemon is connected are lost.
  Every view the bridge keeps must rebuild from `session/stack` and
  `session/turn` on reattach, as the Studio's views already do after a
  reconnect.
