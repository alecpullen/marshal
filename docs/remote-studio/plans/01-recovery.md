# Daemon recovery and startup implementation plan

> For implementation, use the executing-plans or subagent-driven-development workflow task by task.

**Goal** — keep Studio reachable after a restart and preserve every retained checkout until an explicit disposal.
**Architecture** — the fleet persists operator intent independently from transient runtime observations. A cancellable recovery worker shares admission with interactive actions. Factory retains ownership of its own recovery.
**Tech stack** — Go, ACP, fleet.json, Flutter. **Spec** — [remote Studio programme](../README.md), F01 and F02.

## Global Constraints

Use private test directories and fake children. Preserve existing session, checkout and agent IDs. An older record with no pause marker has unknown prior intent. A live container or historical “busy” value alone cannot prove that a model turn completed.

## Review Focus

Unpublished files on load failure, queued agents above capacity, legacy pause ambiguity, ambiguous interrupted turns, and competing resume/retire requests each have a case below.

## Task 1: Separate failed restoration from explicit retirement

- [ ] Add `TestRecoveryRetainsCheckout` to `web/bridge/fleet_test.go`. Persist an ordinary Git agent with a modified tracked file and a new file. Inject transport construction, child-start and session-load failures separately. Repeat through manual Resume. Require both files, the record and session ID to survive, the failed runtime to release its slot exactly once, and a second attempt to restore that checkout.
- [ ] Run `scripts/test.sh full ./web/bridge -run TestRecoveryRetainsCheckout` against the baseline. Confirm the child-start or load case loses the file.
- [ ] In `web/bridge/fleet.go` give failed recovery a cleanup operation distinct from explicit retirement. Handle partially constructed runtimes, pooled workspaces, a shared project child and still-running containers by ownership. Join a child created by the failed attempt, or retain an uncertain runtime for reconciliation. Keep the existing explicit discard path and the Factory worker recovery path.
- [ ] Re-run the regression and existing fleet lifecycle tests. Verify an explicit discard still removes an owned disposable checkout. Commit the cleanup split.

## Task 2: Serve management during recovery

- [x] Add startup tests in `cmd/webbridge/main_test.go` and fleet tests in `web/bridge/fleet_test.go`: two retained ordinary records, one slot, plus a paused record. Require API status to respond while a restore is blocked, a new pause to survive restart, excess records to report waiting, and a released slot to wake the next eligible record. Include two resume attempts and a retire racing a queued restore.
- [x] In `web/bridge/workspace.go` add an optional persisted desired lifecycle for ordinary agents. Serialize explicit Pause/Resume/retire with recovery by agent ID. Read pre-change records conservatively, reattach provably live work once and expose uncertain records for operator resume. Persist before acknowledging intent. Write failure must leave a consistent intent and runtime.
- [x] Update `cmd/webbridge/main.go`, `web/bridge/fleet.go` and `web/bridge/queue.go` to expose listeners once stores and routes are ready, then recover with bounded concurrent attempts and cancellable waits. Reconcile already-running workers with capacity before admitting new starts. A recovering target returns a recoverable status to writes. Coordinate Factory startup, scheduler admission, idle sweeps, restart and shutdown so one worker has exactly one owner.
- [x] Run `scripts/test.sh full ./cmd/webbridge ./web/bridge -run 'Startup|Recover|Reattach|Pause|Resume|Slot'` and the affected packages with `-race`. Require a responsive listener and a clean shutdown while work is queued. Commit.

## Task 3: Show the operator what survived

- [x] Extend `web/bridge/contract/agents.go` and `daemon.go` in that contract directory with additive recovery status and per-agent reason. Distinguish waiting for capacity, paused, recovering, ready and needs intervention. Surface retained checkout, last known state and available recovery action in the existing agent view. Use unknown/interrupted for a lost turn and retire obsolete approval IDs. Preserve the existing planner and Factory evidence semantics.
- [x] Pin each state and a mixed-version response in bridge and Flutter fixtures. Exercise a recovered session with history and a stale approval link. A second device must be able to inspect and retry the original agent; retrying recovery must never send the previous prompt again.
- [x] Regenerate the contract, run `scripts/test.sh full ./web/bridge ./cmd/webbridge` and the affected Flutter state and overflow tests. Record capacity, interrupted turn and retained workspace in the Plan 7 restart scenario. Commit.

**Evidence note (gap closed after this task).** The task advertises a per-agent `action: "resume"`, and when it was written no route sent it: `Fleet.Pause`/`Fleet.Resume` existed with persisted intent (Task 2) and only the fleet's own code called them. The control is now sendable. `POST /api/agents/{id}/pause` and `POST /api/agents/{id}/resume` (`web/bridge/http.go`) call those same two methods — no second lifecycle — and answer 202 with the agent's `AgentStatus` row as `GET /api/agents` serves it, 409 in the bridge's own words when the action does not apply to the record's state (a Factory worker's parking, a record waiting for a slot), 404 for an unknown agent, and 503 `agent_recovering` with a `Retry-After` while recovery still drives it. The daemon advertises `recoveryControl` (`contract.CapabilityRecoveryControl`), so a client hides the control where the routes do not exist. `web/bridge/recovery_control_test.go` drives pause then resume over the real routes with a fake child (one save of the intent per accepted action, the runtime following it), the conflict, the 404, the retryable 503, the row's shape against the fleet list, and a forwarded host; the Studio binds it in `app/lib/src/ui/fleet/recovery_panel.dart` with `pauseAgent`/`resumeAgent` on the bridge client. Both are ordinary `/api/` routes, so the socket, the web listener and the host forward all carry them. The task above is unchanged.
