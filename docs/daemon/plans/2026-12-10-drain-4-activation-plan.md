# Staging, activation and offline recovery implementation plan

> For agentic workers, use superpowers:subagent-driven-development or superpowers:executing-plans to implement one checked task at a time.

**Goal** — Launch exactly the verified pair once and give operators a recovery path when it cannot serve.

**Architecture** — Choose an instance-private generation directory and a stable separately installed copy of the signed `marshal` executable running a narrow launcher subcommand. The service always starts this copy. A paired daemon update never replaces the launcher.

**Tech stack** — Go, SHA-256, same-filesystem rename and sync, systemd user units and launchd plists.

**Spec** — [Restarting a busy daemon](../durable-restart-drain.md). Uses plan 1’s store and plan 3’s activation decision. CLI/API exposure and deploy-helper integration follow in plan 5.

## Global Constraints

Read the approved design at `docs/daemon/durable-restart-drain.md` and follow the numbered implementation order in its plan index. One writer owns admission and fleet state. Preserve named instance paths, service arguments, helper environment, project roots, Studio discovery, container images and macOS signing. Use an isolated service manager or fake in tests.

## Review Focus

Test mixed binary pairs, equal version strings, staging interrupted midway, process death on each side of exec/readiness, and unit paths containing spaces or symlinks.

### Task 1: Stage both immutable artifacts

**Files** — Create `web/bridge/drainstate/generations.go` and `generations_test.go`. Modify `cmd/marshal/daemon.go` to expose local `marshal daemon stage --from DIR`.

**Interfaces** — `StagePair(dir, source string) (Target,error)` copies exactly `marshal` and `webbridge` to a private temporary directory and computes a pair ID from the two labeled content digests. `Target` holds both versions and hashes. A durable atomic catalog selects one staged ID.

- [ ] Add `TestDrainStagePair`: identical version output with different bytes changes the ID, failed second copy or preflight leaves the prior staged target selected, and replacing source files after publication cannot change the launched bytes. Include two concurrent staging attempts, a symlink destination and wrong architecture.
- [ ] Run `scripts/test.sh full ./web/bridge/drainstate -run TestDrainStagePair` and observe the new assertion or missing interface fail.
- [ ] Preserve executable mode and signed bytes; verify both private copies with bounded `--version`. Publish by same-filesystem rename plus sync before updating catalog. Use the journal lock for selection, compare against the staged ID again at commit, and hold `target_changed` on mismatch until withdrawal and explicit fresh request. Keep the active and previous good pair. Check managed legacy install locations for unexpected replacements during drain; refuse silent retargeting.
- [ ] Repeat the focused command. Test staging without modifying any executable, symlink or asset used by the running service. No new image is claimed for an existing container.
- [ ] Commit the tested slice as `feat: stage verified marshal and webbridge generations`.

### Task 2: Install the stable service entry point and support offline recovery

**Files** — Modify `internal/daemon/{daemon,manager,units,conflicts,find,status}.go`, `cmd/marshal/daemon.go`; create `internal/daemon/generation_launcher.go` and `generation_launcher_test.go`.

**Interfaces** — Service invokes `<instance-private-dir>/launcher/marshal daemon launch-generation` with explicit instance state and original service arguments after `--`. `marshal daemon recover --drain ID --target PAIR_ID` handles a failed activation only. Status can read private state offline.

- [ ] Write `TestDrainLauncher` against both unit renderers and a subprocess selection fixture. Assert paths, collision detection, default/named instances and service arguments round-trip. For activating with a consumed attempt, assert no second candidate exec, no admission, and an actionable offline reason. Refuse wrong operation, live concurrent writer, unverified pair or unknown record version.
- [ ] Run `scripts/test.sh full ./internal/daemon ./cmd/marshal -run 'TestDrainLauncher|Unit|Collision'` and observe the new assertion or missing interface fail.
- [ ] Support explicit legacy-unit migration with `marshal daemon install --adopt-generation` from the candidate pair. Carry forward the existing instance, configuration, collision identity, and explicit or discovered Studio asset location, resolving them from the existing unit before migration. Never infer these resources from the scratch build directory. Ordinary installation against a running legacy unit must direct the operator to the first-adoption procedure before writing anything. Seed the verified active pair and install the stable launcher once during managed setup. For an approved activation the launcher atomically consumes one attempt before exec. On a failed exec record the OS error; on a pre-ready candidate exit record the consumed attempt, missing readiness and service-log location. On relaunch with that attempt already consumed, the launcher exits successfully into operator recovery so neither service manager loops. Online/offline recovery share a writer lock and explicit target selection, then start the unit through its normal manager. A prior verified pair requires compatible persistent state; document restore/migration instructions when that cannot be established.
- [ ] Repeat the focused command. Exercise Linux and macOS layouts, including retained install/Studio paths, argv escaping, registry identity and signing. Offline status is evidence, never permission to force-start a live owner.
- [ ] Commit the tested slice as `feat: launch managed daemon generations with bounded recovery`.

### Task 3: Wire activation and readiness to actual startup

**Files** — Modify `cmd/webbridge/main.go`, `cmd/webbridge/restart_test.go`, `internal/daemon/generation_launcher.go` and `web/bridge/drainstate/store.go`.

**Interfaces** — On `TryActivate`, sync activating intent, retire the old process through normal shutdown and exec the stable launch entry point. Pass candidate-specific `--marshal-bin` and pinned Studio origin/path; use the deployment catalog for subsequent build discovery.

- [ ] Add `TestDrainActivationCrashPoints` with a real Unix socket and subprocesses. Old process dies during draining, after commit before attempt, after consuming attempt before exec, before management bind, during retained-work reconciliation and after readiness. Feed one executable which passes `--version` but exits before bind.
- [ ] Run `scripts/test.sh full ./cmd/webbridge ./internal/daemon -run 'TestDrainActivationCrashPoints|Reexec'` and observe the new assertion or missing interface fail.
- [ ] Load and restore admission before opening Factory, starting workers or publishing any write-capable management handler. Bind management reads while gated; reconcile live work and classify retained queue entries without dispatching new work. Verify running executable and host marshal digests, new boot identity and socket readiness. Persist `active` before reopening dispatch to avoid duplicate release after crash. Reject corrupt state and ambiguous effects with named remediation. Startup already on the requested bytes without a matching activating record cannot declare success.
- [ ] Repeat the focused command. Prove pre-consumption death makes one launch possible, post-consumption death forbids a second candidate launch, and post-readiness death uses normal recovery. Run on Darwin and Linux CI.
- [ ] Commit the tested slice as `feat: verify daemon readiness before releasing drained work`.
