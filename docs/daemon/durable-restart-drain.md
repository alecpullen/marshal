# Restarting a busy daemon

Approved design, 10 December 2026.

## Implementation order

| Plan | Milestone |
| --- | --- |
| [1. Durable intent and coordinator](plans/2026-12-10-drain-1-coordinator-plan.md) | A request survives disconnect and no stale acknowledgement can commit activation. |
| [2. ACP owners](plans/2026-12-10-drain-2-acp-owners-plan.md) | Direct viewers, turns, commands and watch wakes respect the same child gate. |
| [3. Fleet admission](plans/2026-12-10-drain-3-fleet-admission-plan.md) | Fleet, Factory and background producers reach one final restart decision. |
| [4. Staging and activation](plans/2026-12-10-drain-4-activation-plan.md) | A verified pair launches once and a failed candidate can be diagnosed offline. |
| [5. Operator controls](plans/2026-12-10-drain-5-operator-api-plan.md) | CLI, host-authorized Studio API and deployment helper reach the same operation. |
| [6. Marshal Studio](plans/2026-12-10-drain-6-studio-plan.md) | Operators manage a selected host's drain and resolve its blockers across devices. |
| [7. Release acceptance](plans/2026-12-10-drain-7-acceptance-plan.md) | Real sockets, a forwarded host, two Studio clients and first-install recovery are rehearsed in disposable fixtures. |

Execute the numbered plans in order. The [first-adoption procedure for Strix](durable-restart-first-adoption.md) is a separate operator action after acceptance.

A deployment should be one request the operator can leave running on the host. A turn already doing work gets to finish, including the tool calls and answers it still needs. When all work that depends on the old daemon has finished, Marshal activates the staged build and resumes admission.

The motivating host had ten idle fleet agents and two active project runs. A fleet count alone would have permitted a restart that interrupted both. Today the bridge checks project state and fleet agent status twice, then shuts down Factory and the fleet before re-executing itself. Work can enter between the final check and shutdown. The explicit wait also belongs to the requesting connection. The relevant paths are [the restart decision](../../web/bridge/selfrestart.go), [project recycling](../../web/bridge/restart.go), [daemon shutdown](../../cmd/webbridge/main.go), and [the restart CLI](../../cmd/marshal/daemon.go).

## Operator workflow

1. Stage the build. On a drain-capable daemon, run the proposed `marshal daemon restart --drain`. It validates the staged target, durably records the request and returns a drain ID. Closing SSH after acceptance has no effect. Repeating the request for the same target returns the existing operation.
2. Use `marshal daemon status` or its JSON form from any subsequent connection. Show the requested and running builds, phase, blocker kind and project/session/agent or Factory item, time waiting and the next available action. A pending approval links to the existing request. An unresponsive child is named explicitly. Reading status or keeping a viewer open never prolongs an explicit drain.
3. Leave work to finish, answer an outstanding request, or withdraw this deployment with `marshal daemon restart --cancel-drain ID`. Withdrawal reopens admission on the old build. Restart never gains permission to interrupt work through elapsed time.
4. Report activation only after the new process serves its management socket, verifies its own executable against the requested target and completes the startup admission checks. Show the outcome in status after the requesting shell has gone away.

The CLI uses the existing peer-checked management socket. Add a daemon capability and an explicit new route. An old server can ignore unknown JSON fields on the existing restart route, so a new client must never encode a drain as an extra field on the legacy request. An unsupported or unreachable daemon receives no fallback restart or service-manager action. Existing plain restart keeps its connection-scoped wait and Ctrl-C semantics. The explicitly destructive `--now` remains a separate operator action.

## Marshal Studio

In v1, put **Daemon update** in the selected host's detail under **Settings → Hosts**. A host row shows a short update when a build is staged, a drain is underway or activation needs attention. The detail names the host, running and staged builds, and last confirmed state. With the Strix example it would show “Waiting for 2 project runs” and list both session titles. Each blocker with a resolvable work reference opens the existing session, approval or Factory item on that host. Use the daemon's blocker list even when the fleet shows zero running agents.

| What the host reports | What the operator sees and can do |
| --- | --- |
| Verified build available | **Restart when work finishes** names the selected host and build. The sheet explains that current work can finish and new work will wait. The action submits that target once. |
| Request accepted or waiting | Show “Preparing to drain” while gates are installing, then the actual blockers and time waiting. **Withdraw restart** names the drain and explains that new work can start again. Closing the panel or browser leaves the request active. |
| Activating or unreachable | Keep the last confirmed host, target, phase and timestamp. Reconnect and read the operation again. A lost response to start or withdraw also triggers a fresh read. Display success only after the daemon confirms that target is active. |
| Active, withdrawn or failed | Show the durable outcome. On failure, show the reason and the host's recovery instruction. A host still offline after restart stays marked stale until an operator can establish its state. |
| Older daemon or read-only access | Show the capabilities and status the host actually reports. A legacy pending restart uses its existing waiting reason. A capable host with Studio controls disabled shows the socket CLI command for the operator to run on that host. |

On a new prompt held by a drain, distinguish “Queued on Strix” from “Draft kept on this device” at the composer. A link opens that host's drain. Existing approval and question controls stay usable from their usual screens. Build these surfaces from the Studio kit and existing host detail and work navigation. Use the shared Go contract and generated Dart types. Fetch fresh status on open, reconnect and host switch, and refresh while a drain is pending.

**Browser control is a host-level opt-in.** Expose a read-only projection on the host's existing daemon status API. Add separate, narrowly scoped Studio actions for starting a drain of an already staged build and withdrawing a specific drain. Both call the same coordinator as the CLI. The destination daemon must explicitly enable Studio drain control and enforce it on every such request, including those forwarded over an SSH tunnel to its socket. The operator's existing proxy controls who can use that Studio. Enabling it grants these two actions to everyone with write access through that Studio, including via connected fleet hosts. The browser API takes only the expected daemon instance ID and staged target ID or drain ID. It accepts no binary path, upload, shell command or force option. If the target, instance or operation changed, refresh and show the new state before accepting another action. Keep the peer-only CLI routes excluded from web and forwarded traffic.

## Work that gets to finish

The unit of admission is an independently submitted operation. The process that can actually start it must be able to close that admission path. For an already accepted operation, carry an internal ownership reference through each continuation. A continuation can start only while the parent still owns a live reservation. Register it before releasing the parent's reservation. A caller-supplied session ID or a matching prompt is insufficient.

| Work during a drain | Behaviour |
| --- | --- |
| Running turn, pipeline, swarm or delegated task | Let it complete, including later tool calls, subagents, provider retries, approval answers and steering of that turn. Count detached commands until exit even if the originating turn finishes first. |
| Existing watch or interactive terminal whose state would be lost | Keep it live and visible as a blocker. Preserve delivery of a pre-existing watch's wake through its resulting run. A repeating watch or open terminal can hold a drain indefinitely. Keep the ordinary stop/close controls available. |
| New interactive prompt, spawn or terminal | For an entry point with an existing durable intake queue, acknowledge once its record is saved. Otherwise return a typed retryable draining response and keep the user's draft. The interface must distinguish queued from unsent. |
| Factory, schedules, intake, pollers and recovery | Finish admitted effects through their durable outcome or an existing recoverable boundary. Leave prepared work queued and pause fresh dispatch. A recurring source retains its cursor or due occurrence under its existing delivery semantics. Never acknowledge, advance a cursor, or mark an effect dispatched for work that the gate refused. |
| Session attach, inspection, replies and explicit cancellation | Continue to serve operations on existing work, including a reconnect needed to answer it. Defer any independent work an attach would normally create. A drain itself never sends a cancel, ends a conversation, stops a watch or parks a worker. |

Durably parked work can outlive the process only where its existing owner can reconstruct the next action unambiguously. In-memory pending input, an unresolved dispatch, or a command with an unknown owner remains a blocker until reconciled. An external CI wait already journaled by Factory can wait across the restart. Other fleet hosts keep their own admission policy.

## Closing the last race

The bridge owns one coordinator per daemon instance. Serialize drain transitions with admission to the operations the bridge owns, including in-flight child creation, recovery, scheduler dispatch and management actions that change work ownership. Register an operation before its first side effect. A child starting or recycling counts from reservation through registration or verified exit. Suppress independent child recycling and idle teardown where either could invalidate a drain acknowledgement.

Ask every live work owner to enter the same drain ID, including shared project ACP children and dedicated host or container agent children. The child gate is shared across connections and sessions. It covers attached TUI viewers, Studio/bridge commands and internal wakeups. Install it before taking the work snapshot, under the synchronization used to register new independent work. Extend the existing session work membership for this purpose and account for watches, terminals, outstanding answers and other work outside that membership. Conversation ending and Factory shutdown currently stop or quiesce work and cannot implement drain admission.

An owner acknowledges its process generation and the drain ID. It reports reservations and blockers while draining. Its final acknowledgement means independent admission is closed, all admitted operations and their descendants have crossed a safe boundary, and the gate stays closed until withdrawal or shutdown. If an owner changes generation, invalidate its acknowledgement. Reattach/recovery must identify existing work before admitting anything new. A timeout, unsupported handshake, unknown process state or unaccounted owner holds activation. Show the remediation in status. Never infer safety from silence or an empty HTTP list.

Request acceptance means the bridge has saved the intent and closed its own gate. Status distinguishes owners still installing their gates from owners waiting for existing work. Work that wins admission at a direct child before that child's gate closes joins the drain. This allows distributed installation without losing a racing submission. An unsupported owner can finish its work and leave through its ordinary lifecycle, or the operator can withdraw the deployment. Replacing an unsupported owner solely to obtain an acknowledgement would violate the drain.

For a continuation crossing owners, the live parent acquires a transfer reservation from the coordinator before dispatch. In that same serialized operation the coordinator invalidates the destination's empty acknowledgement. Release the transfer only after the destination registers the work or confirms it was refused before admission. An ambiguous transfer remains a blocker. A child created for such work inherits the drain gate before it exposes its viewer socket. Once the last parent, transfer and receiver are accounted for, a stale empty acknowledgement cannot permit activation.

Under the same coordinator lock, require final acknowledgements from the complete owner set and zero bridge reservations before committing activation. Keep gates closed through teardown. Automatic build detection and the legacy non-forced restart must use this final barrier too. Passive detection may wait for the existing quiet interval before attempting the barrier and release it if busy. An explicit drain owns priority once recorded. A concurrent legacy request cannot start a second activation. An explicit force request must be distinguishable in the durable outcome if it overrides a drain.

## Durability and failed activation

Store one private, atomically replaced and synced drain record beside daemon state. Record the instance and request IDs, target version and executable digest, source process generation, phase, request time and any refusal. Use durable replacement including directory sync before acknowledging a transition. Start from the current owner set after a process failure. Stored blocker snapshots are for display only.

Validate the target with the existing bounded build check. Pin the validated executable contents for activation, for example using a private immutable staged copy on the same filesystem with the installed path preserved for discovery, future sweeps and relative resources. A second build appearing at the installed path before activation puts the request on hold for an explicit retarget or withdrawal. Rechecking a version string or executing a mutable path after hashing it would leave a race. A paired deployment should identify the host `marshal` artifact as well as `webbridge`; scope status to the artifacts actually verified. Existing containers keep their image identity.

Persist the request and its gate-installation phase before acknowledging it, advance to `draining` when all current owners have installed gates, and save `activating` before teardown. On startup, restore the admission decision before listeners can accept work or recovery, pins, Factory or schedules can dispatch. A different process generation running the requested build reconciles retained work, records `active` and opens admission. A process that restarted unexpectedly while still draining first reconciles any interrupted work using the existing recovery rules. It reports ambiguous effects for operator action and never replays a prompt to complete the drain.

For managed deployments the service manager retains a stable launch entry point outside the pair being replaced. Keep both generations until readiness and persist a single consumed launch attempt before executing the candidate. On service-manager relaunch with that attempt consumed and no readiness commit, enter operator recovery: leave admission closed and make the failure and prior generation available to the CLI from private local state even with the socket down. The launch entry point must honor this decision independently of either candidate binary. Expose an explicit recovery action to select a compatible verified pair after inspecting the failure; switching back across incompatible state migrations requires the release's recovery procedure. A crash after readiness instead follows ordinary service recovery. The fixture must include a binary that passes `--version` and exits before opening its socket.

Withdrawal and activation commit compete in one serialized transition. A successful withdrawal invalidates outstanding acknowledgements, thaws every reachable owner and releases queued work through its original dispatcher. Incomplete thaw remains visible and retryable. After activation commits, cancellation reports that activation is underway. Suppress passive activation for a withdrawn or refused target until a fresh explicit request or a different build, including across daemon restarts. Where an operator needs to retry a repaired build, create a new request linked to the prior outcome.

## Deployment and first adoption

Change the normal running-service path in `scripts/dev-daemon.sh` to stage artifacts and use the durable request. Probe capabilities **before replacing watched binaries** on a running host. A capable daemon and deployer need a coordinated staging path outside the watched installation paths, so automatic detection cannot activate a half-published pair or race ahead of the explicit request. Publish the pair as one verified deployment. Keep the Studio-only refresh available and describe separate image activation for future container starts.

The old Strix daemon cannot acquire the new admission protocol from a binary on disk. For first adoption, stage outside watched paths and arrange an operator-controlled idle window on the old build. In the observed deployment binaries had already been replaced, so its passive restart was already pending. Existing busy reasons and recovery state help an operator schedule that first transition, but only a running drain-capable daemon and cooperating owners can give the new guarantee. Never turn a missing capability into an unattended service restart. Once the compatible daemon and children are running, subsequent requests can use the durable path.

## Alternatives and scope

Waiting for the old idle sweep needs little new code, but unrelated arrivals can postpone deployment indefinitely and work can start during shutdown. A durable drain lets admitted work finish on one generation and keeps one writer for fleet state. The operator selected this approach and accepts that the longest-lived blocker determines activation time. Serving the new daemon while old workers continue would require transferring supervision, control channels, approvals and state ownership between generations. That is a possible second version.

## Acceptance

- Drive a daemon through its real socket in an isolated fixture. Start two project turns with idle fleet rows, stage an update, request a drain, disconnect the requesting client and reconnect from another. Both turns finish on their original sessions. Their transcripts and tool effects are recorded once.
- Race drain and final activation against a direct viewer prompt, child startup, a scheduled submission, Factory dispatch and a watch wake. Pause a transfer to an owner that already reported empty, then release its parent while the destination is registering work. Activation must wait through delivery and completion. Use barriers at admission and registration. Every operation is either owned and accounted for, durably pending, or visibly unsent.
- While draining, answer a permission request, let the turn launch a dependent command and finish, then let its detached command exit. Verify that activation waits for each owner. Cover an open terminal, a repeat watch and an owner that disconnects or lacks the drain capability. No timeout forces progress.
- Exercise concurrent request, cancel, passive sweep, retry and binary replacement. Inject persistence, preflight, exec and startup failures. Kill the requester, then separately crash the daemon before and after activation commit. Verify the restored gates, the named target and absence of duplicate dispatch or restart loops.
- Run the deployment helper against a daemon lacking the capability and a compatible daemon with a stale child. Verify that the former's installed files stay untouched and the latter reports the child. After successful activation, verify the new generation and digest, the restored session IDs and release of each durable queued item through its normal owner.
- Drive Studio against direct and forwarded fixture hosts. Start on one device, close it, answer an existing approval on another device, and verify the original drain and final build there. Exercise withdrawal, a lost mutation response, an alias repointed to another daemon, and a target replaced while its sheet is open. Verify the destination refuses Studio mutations with its opt-in off even over a forwarded socket. Register host-detail fixtures for staged, draining, reconnecting, completed, failed, legacy and read-only states alongside the usual loading, empty, stale, error and unavailable cases. Cover narrow layouts, keyboard access and draft retention.

The implementation plan should identify every existing admission point and its owner, choose the portable mechanism for pinning and launching the target, and exercise Linux and macOS service layouts. The existing stdlib-only bridge boundary and ACP wire contracts apply throughout.
