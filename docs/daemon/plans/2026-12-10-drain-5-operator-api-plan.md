# Operator controls and the deployment helper implementation plan

> For agentic workers, use superpowers:subagent-driven-development or superpowers:executing-plans to implement one checked task at a time.

**Goal** — Give CLI and Studio one durable operation with separate, enforced mutation surfaces.

**Architecture** — The destination host supplies status and performs all comparisons. The CLI uses peer-checked routes. Studio uses purpose-built opt-in actions. Both call the plan 1 coordinator.

**Tech stack** — Go, daemon config and service arguments, stdlib HTTP, Go-to-Dart contract and shell.

**Spec** — [Restarting a busy daemon](../durable-restart-drain.md). Depends on plans 1–4. Supplies the public contract consumed in plan 6.

## Global Constraints

Read the approved design at `docs/daemon/durable-restart-drain.md` and follow the numbered implementation order in its plan index. Keep legacy plain restart and explicit force semantics. Missing support, an unreachable daemon, or a failed stage must never fall back to a restart. Test through the socket handler, web listener and host forward.

## Review Focus

Test old servers that ignore extra JSON fields, repointed aliases, lost HTTP responses, disabled browser control reached through a tunnel and a partially upgraded development checkout.

### Task 1: Expose durable CLI start, withdrawal and status

**Files** — Modify `cmd/marshal/daemon.go`, `internal/daemon/{client,status}.go`, `web/bridge/{http,daemoninfo,selfrestart}.go`; add `web/bridge/drain_http_test.go` and cases in `cmd/marshal/daemon_test.go`.

**Interfaces** — `GET /api/daemon` supplies optional `drain`. Peer-only `POST /api/daemon/drain/start` takes `{instanceId,targetId}`; `POST /api/daemon/drain/withdraw` takes `{instanceId,drainId}`. Reply with the authoritative operation. Capability `durableRestartDrain` requires functioning coordinator, store and managed launcher; legacy owners can still appear as blockers.

- [ ] Write `TestDrainCLI` and `TestDrainSocket`: validate both flags, repeated/lost acceptance reply, daemon absent, unsupported version, conflict with force flags, competing target, withdrawal during activation, and an explicit retry after refusal. A legacy spy sees no mutation; the fake service manager records no fallback start.
- [ ] Run `scripts/test.sh full ./cmd/marshal ./web/bridge ./internal/daemon -run 'TestDrainCLI|TestDrainSocket'` and observe the new assertion or missing interface fail.
- [ ] Have `restart --drain [--target PAIR_ID]` resolve the current instance and staged pair, enforce the optional expected target, then send the observed revision in If-Match with the compare-and-start and print the receipt. `--cancel-drain ID` targets that operation only. A status-only read, including during recovery, must never activate a generation. Use existing restart for unmodified invocations. Status renders phase, builds, time, labeled blockers, next action and offline failure state; include full fields in JSON. Keep these mutation paths socket-only in both muxes and forwarding checks. Resolve response loss via status, preserving the distinction between identical retry and deliberate new operation after withdrawal.
- [ ] Repeat the focused command. Check host version and operation fields through the real handlers. `--drain` returns on durable acceptance even with a long-running turn.
- [ ] Commit the tested slice as `feat: add durable restart controls to marshal daemon`.

### Task 2: Offer limited Studio control at the destination

**Files** — Modify `internal/app/config/{types,file_types,merge,save}.go`, `cmd/marshal/daemon.go`, `internal/daemon/{daemon,units}.go`, `cmd/webbridge/main.go`, `web/bridge/{http,hostforward,daemoninfo}.go`, `web/bridge/contract/daemon.go`, derived Dart and fixtures.

**Interfaces** — Add user daemon setting `[daemon] studio_drain_control = false` by default. Studio uses `POST /api/daemon/update/start` and `/withdraw` with the same bodies as the corresponding socket actions. Advertise `studioDrainControl` only when destination opt-in and durable support are both active.

- [ ] Add `TestStudioDrainRoutes` for direct and forwarded destinations with opt-in on/off; verify read access, refused peer-only route, JSON decoding restricted to documented fields, stale instance, changed target, stale drain, and a concurrent host alias replacement. Reuse host guard tests for origin and content type.
- [ ] Run `scripts/test.sh full ./web/bridge/... ./cmd/webbridge ./internal/app/config -run 'StudioDrain|DrainStatus|DartContract'` and observe the new assertion or missing interface fail.
- [ ] Check destination opt-in on the Studio endpoints on *both* listeners, including requests forwarded to a peer socket. Bind to existing proxy/webguard semantics. Strictly accept identity and target/operation only. Bind start to the last observed operation revision using an If-Match header. A retry for the still-active same target returns its receipt; a late retry after withdrawal conflicts until the operator explicitly submits from the refreshed revision. Reject extra fields and return conflict with fresh status on mismatch. Derive control policy from host-owned configuration, never project settings or forwarded headers. Regenerate contract and explicitly test unit/config propagation.
- [ ] Repeat the focused command. Verify disabling opt-in has no effect on local peer CLI access. No browser route can stage, force, recover or supply a path.
- [ ] Commit the tested slice as `feat: expose opt-in studio drain actions per host`.

### Task 3: Stage safely from the development loop

**Files** — Modify `scripts/dev-daemon.sh` and `docs/dev-loop.md`; create `scripts/dev-daemon-drain_test.sh`. Cover service layout in `internal/daemon/units_test.go`.

**Interfaces** — Normal running-service update probes the actual daemon, builds into a scratch directory, signs artifacts when applicable, calls `daemon stage --from DIR`, then requests a drain for exactly the resulting target. Use `marshal daemon restart --drain --target PAIR_ID` from the staging receipt. `--no-restart` stages only.

- [ ] Add a fake-tool shell fixture which records binary locations, stage and activation IDs, image source, install/service calls, and initial hashes of live paths. Check offline/unsupported live service, failed build, replaced target between stage/start, `--no-build`, `--no-restart`, `--install`, `--dev-image` and Studio-only refresh.
- [ ] Run `sh scripts/dev-daemon-drain_test.sh` and observe the new assertion or missing interface fail.
- [ ] For an installed service distinguish down/unreachable from positively uninstalled before bootstrap. Probe before touching watched artifacts, including when install options were provided on a running daemon. Route unit migration to the explicit first-adoption procedure. Preserve existing image and Studio build options, build images from the intended staged marshal and report them separately. Avoid clearing an accepted drain when the helper exits.
- [ ] Repeat the focused command. Verify unsupported/offline fixtures observe zero overwrites and zero service restarts. Verify a capable busy fixture exits with a request ID and unchanged running generation.
- [ ] Commit the tested slice as `fix: stage development builds before requesting a daemon drain`.
