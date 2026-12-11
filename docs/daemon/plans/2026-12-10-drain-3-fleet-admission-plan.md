# Fleet admission and the restart barrier implementation plan

> For agentic workers, use superpowers:subagent-driven-development or superpowers:executing-plans to implement one checked task at a time.

**Goal** — Account for every work owner that the old bridge could interrupt, then prove shutdown can begin.

**Architecture** — Use the plan 1 coordinator at the actual owners of side effects. Fence project, fleet, Factory and other daemon-owned operations before a restart can be committed.

**Tech stack** — Go, ACP owner control, fleet persistence, Factory journal and isolated fake adapters.

**Spec** — [Restarting a busy daemon](../durable-restart-drain.md). Depends on plans 1 and 2. Plan 4 supplies the production activation consumer.

## Global Constraints

Read the approved design at `docs/daemon/durable-restart-drain.md` and follow the numbered implementation order in its plan index. Keep `web/` stdlib-only. Deduplicate shared children by process generation. Ordinary admission stays available before a drain. An acknowledged durable queue must have an owner that releases eligible records again.

## Review Focus

Test an unready child absent from a fleet snapshot, in-flight RPCs to a previously empty owner, a due schedule racing a poll, an ambiguous external dispatch and a passive recycle racing an explicit drain.

### Task 1: Own live processes, terminals and in-flight work

**Files** — Modify `web/bridge/{fleet,child,projectchild,attach,terminal,recovery,pins,idle,registry,transport}.go` and add `web/bridge/drain_owners_test.go`.

**Interfaces** — Register owner placeholders at spawn/recover/recycle admission. Bind control connections to `(ownerID,bootID,epoch)`. Transfer work through `ReserveTransfer` before dispatch; receive acknowledgement of registered work or an explicit pre-admission refusal.

- [ ] Add `TestDrainOwnerInventory` with shared project sessions, dedicated git and container agents, a terminal and a reconnecting viewer. Pause child creation before registration, kill the control connection during transfer and send an old acknowledgement after respawn. Assert blockers identify each uncertainty, and an idle shared child is counted once.
- [ ] Run `scripts/test.sh full -race ./web/bridge -run TestDrainOwnerInventory` and observe the new assertion or missing interface fail.
- [ ] Integrate process/control lifecycle with ACP installation and thaw. Hold spawn-to-registration, terminal open-to-close and transfer-to-receipt gaps. Allow answering or attaching to existing work. An unrecognized, recycling, starting or disconnected owner blocks until reconciled or proven gone. A new dependent child must inherit its gate before exposing a socket. Suspend any sweep cleanup that invalidates ownership.
- [ ] Repeat the focused command. Verify a reply to an existing ask reaches a blocked child and an unsupported child is reported without eviction.
- [ ] Commit the tested slice as `feat: account for fleet work owners during drains`.

### Task 2: Hold independent intake at its durable boundary

**Files** — Modify `web/bridge/{intake,queue,schedules,poller,automation,occurrences,receipts,reciperun,recovery}.go`; add `web/bridge/drain_intake_test.go`.

**Interfaces** — Root admission returns an accepted reservation, an existing durable pending ID, or typed `daemon_draining` with drain and instance IDs. Separate held-for-drain entries from work awaiting human approval. Resume eligible entries through their original dispatcher and idempotency key.

- [ ] Add `TestDrainIntake` for scheduled/manual runs, inbound MCP/HTTP submissions, the poller's cursor and occurrence, and restoring a queued agent. Race dispatch with drain. Assert denied work has zero side effects, durable pending is saved before its receipt, human approval stays required, and the original dispatcher releases each eligible occurrence once after activation or withdrawal.
- [ ] Run `scripts/test.sh full -race ./web/bridge -run TestDrainIntake` and observe the new assertion or missing interface fail.
- [ ] Gate before advancing cursors, consuming capacity or claiming dispatch. Admit previously journaled work only to reconcile its outcome; defer fresh starts. Never treat an in-memory slot waiter as durable. Preserve existing catch-up, expiry, denial and approval rules. Test storage failure with the same request ID retried.
- [ ] Repeat the focused command. Inspect the fake forge, spawn and command counters as well as the queue. Each accepted action appears once.
- [ ] Commit the tested slice as `feat: hold independent fleet intake through a daemon drain`.

### Task 3: Protect Factory, distributed effects and background operations

**Files** — Modify `web/bridge/{factory_controller,factory_effects,factory_recovery,coordinator_assignments,coordinator_supervise,wsbuild,externalagents}.go` and their common work-launch paths. Add `web/bridge/drain_effects_test.go`.

**Interfaces** — Reserve before prepared → dispatched and keep ownership until durable outcome or a provably resumable boundary. Use the transfer rule for Factory continuations and cross-owner sends; preserve recipient idempotency keys.

- [ ] Write `TestDrainEffects` with blocked Factory adapter, prepared item, external CI wait, dependent worker prompt, ambiguous peer send, environment build and external-agent install. Drive launch through HTTP, MCP, incoming hooks and internal ticks. Assert no new dispatch after fencing; every launched side effect has a reservation or reconstructible outcome.
- [ ] Run `scripts/test.sh full -race ./web/bridge -run TestDrainEffects` and observe the new assertion or missing interface fail.
- [ ] Walk actual registrations in `http.go`, `mcptools.go`, hooks and background starters in `cmd/webbridge/main.go`; trace each mutating or asynchronous route to its owner. Include new-project clones, previews, exec streams, workspace provisioning, git/forge writes and non-Factory runs. Add table-driven ownership tests for paths bypassing an already fenced primitive. Reserve at the shared start, release after durable settlement. Keep remote hosts autonomous; an ambiguous outgoing send blocks its local owner. Split admission freeze from destructive Factory quiescence.
- [ ] Repeat the focused command. Verify each class via its normal entry point. A prepared or parked item survives while an unresolved external effect stays visible.
- [ ] Commit the tested slice as `feat: fence factory dispatch and bridge-owned side effects`.

### Task 4: Use one final barrier for every safe restart

**Files** — Modify `web/bridge/{selfrestart,restart,idle}.go`, `cmd/webbridge/main.go` and corresponding restart tests.

**Interfaces** — Only the coordinator can emit the one-shot activation decision. Pass decision ID and target to the main loop. The same generation/epoch check governs project recycling, passive detection and explicit non-forced restart.

- [ ] Write `TestDrainFinalBarrier`: create two busy project roots with idle fleet records, withdraw an explicit request racing a passive sweep, race a viewer admission against child recycle, and attempt a cross-owner continuation after empty acknowledgement. Include legacy Ctrl-C, explicit force override, refused/withdrawn target suppression and a quiet viewer.
- [ ] Run `scripts/test.sh full -race ./web/bridge ./cmd/webbridge -run 'TestDrainFinalBarrier|Restart'` and observe the new assertion or missing interface fail.
- [ ] Keep explicit drains durable and ignore viewer quietness for them. Legacy wait remains connection-scoped; passive attempts release temporary fences when busy. Fence only the child affected by an ordinary child recycle. Give the durable operation priority, invalidate stale acknowledgements on owner or transfer changes, and record an intentional force override. Keep admission shut through existing shutdown.
- [ ] Repeat the focused command. The fixture must observe zero cancels, one non-forced decision, and zero unowned work after the final check. Force has a separately asserted outcome.
- [ ] Commit the tested slice as `fix: close the restart race at the work admission boundary`.
