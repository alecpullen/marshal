# ACP work ownership during a drain implementation plan

> For agentic workers, use superpowers:subagent-driven-development or superpowers:executing-plans to implement one checked task at a time.

**Goal** — Let sessions finish accepted work while closing every child-side entry point to independent work.

**Architecture** — One owner lives for the lifetime of an ACP process across all its connections and sessions. A separate drain gate composes with ordinary work membership and conversation ending.

**Tech stack** — Go, ACP JSON-RPC, session work membership, managed commands and watch events.

**Spec** — [Restarting a busy daemon](../durable-restart-drain.md). Uses plan 1’s IDs, phases and generation rules. Can be tested before the bridge drives the handshake.

## Global Constraints

Read the approved design at `docs/daemon/durable-restart-drain.md` and follow the numbered implementation order in its plan index. Keep control methods off all viewer connections, including container viewers. Keep the TUI on its client seam. Embedded sessions without a daemon retain ordinary admission. Only the work owner can mint continuation identity.

## Review Focus

Cover a second viewer racing installation, watch fires between check and prompt, a detached command outliving its turn, session replacement, and a forged continuation on a viewer call.

### Task 1: Fence a process across sessions and connections

**Files** — Create `internal/acpwire/drain.go`, `internal/acp/drain.go`, `internal/acp/drain_test.go`; modify `internal/acp/host.go`, `viewers.go` and owner startup wiring in `cmd/marshal`.

**Interfaces** — Add owner-control methods `daemon/drain_install`, `daemon/drain_state`, `daemon/drain_thaw` on the supervising connection. Replies carry drain ID, process boot ID, membership epoch, gate state, blocker list and final-empty acknowledgement. Control clients discover support during initialize.

- [ ] Add `TestDrainOwnerAcrossViewers`: install through control while two direct viewers race to submit on different sessions. Operations admitted before the fence appear in membership; later submissions receive typed `daemon_draining`. Each control method from either viewer, including a container viewer, is refused. Repeated install/thaw is idempotent; an old ID cannot thaw a newer gate.
- [ ] Run `scripts/test.sh full -race ./internal/acp/... ./internal/acpwire -run TestDrainOwnerAcrossViewers` and observe the new assertion or missing interface fail.
- [ ] Share the gate at host construction, ahead of viewer listener readiness. Bootstrap a child created during a drain with its drain ID set before serving. Install, enumerate and acknowledge under the same owner synchronization as admission. Extend the control path for project, dedicated host and container children; keep viewer method lists unchanged.
- [ ] Repeat the focused command. Also run the existing viewer boundary tests. No control RPC from an attached viewer succeeds.
- [ ] Commit the tested slice as `feat: add a process-wide ACP drain gate`.

### Task 2: Register roots and preserve their continuations

**Files** — Modify `internal/app/session/session.go`, `internal/app/runtime.go`, `internal/acp/turn.go`, `internal/acp/service/turns.go`, `internal/acp/work.go`, `internal/tools/native/jobs_manager.go`; add `internal/app/session/drain_test.go` and `internal/acp/drain_work_test.go`.

**Interfaces** — Give the registration path a process-scoped opaque reservation; root and descendant registrations have distinct constructors. Use the existing parent/turn group for membership. Child registration precedes release of the parent. Project state and drain blockers can read the same underlying work identities.

- [ ] Add `TestDrainWorkContinuations` covering prompt, slash/pipeline, swarm and agent-run roots, a permission response, steering, subagent and tool work, detached shell exit and session replacement. Pause between parent completion and command exit. Assert the process remains blocked until exit is recorded, and viewer-provided session/parent fields cannot create work on a closed gate.
- [ ] Run `scripts/test.sh full -race ./internal/acp/... ./internal/app/session ./internal/tools/native -run TestDrainWorkContinuations` and observe the new assertion or missing interface fail.
- [ ] Fence at the shared operation entry point before side effects, including concurrent session creation/load that would start work. Carry reservations internally through provider retries, tools and delegated operations. Keep reads, existing-session reconnect, replies and explicit stops available. Wrap effectful session commands that bypass prompt admission. Use existing recorded outcomes, including lost/unknown; uncertain ownership requires reconciliation. Never call conversation end to drain.
- [ ] Repeat the focused command. Add a pipe-client regression for typed refusal and preserved TUI input at the normal submit path; run its named test alongside the Go fixture.
- [ ] Commit the tested slice as `feat: preserve admitted turns and managed commands through a drain`.

### Task 3: Carry watch ownership through delivery

**Files** — Modify `internal/acp/watch.go`, `internal/acp/watch_detached.go`, `internal/acp/host.go`, `internal/acp/turn.go` and the existing attached watch-consumption path. Add cases to `internal/acp/drain_work_test.go`.

**Interfaces** — Associate each active watch and pending wake with an owner reservation. Atomically consume a specific undelivered wake into the resulting prompt reservation. The viewer can claim only a wake issued by the owner.

- [ ] Add `TestDrainWatchDelivery` for one-shot, repeat, watch stop, disconnect between take and submit, and concurrent attached/detached wake handlers. Expect exactly one resulting run per delivery, an unresolved wake to stay visible, and the repeat watch to block until explicitly stopped.
- [ ] Run `scripts/test.sh full -race ./internal/acp/... -run 'TestDrainWatchDelivery|TestDrainWorkContinuations'` and observe the new assertion or missing interface fail.
- [ ] Register a watch before arming it and guard its transfer through both `ResumeIfIdle` and the viewer resume path. On reconnect reconcile the pending delivery. Fence a new independent watch; preserve reads and ordinary watch stop. Test a new session on an already fenced process as well as an existing session.
- [ ] Repeat the focused command. A final empty acknowledgement can first appear only after the last resulting run, delivery and watch have settled.
- [ ] Commit the tested slice as `feat: keep watch deliveries owned across daemon drains`.
