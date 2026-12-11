# Release acceptance and first adoption implementation plan

> For agentic workers, use superpowers:subagent-driven-development or superpowers:executing-plans to implement one checked task at a time.

**Goal** — Prove a staged update preserves running work before the feature is offered to a busy host.

**Architecture** — Exercise the production binaries over real sockets and run the operator journey against two disposable hosts. Keep the live Strix transition in a separate operator procedure.

**Tech stack** — Go subprocess fixtures, Flutter integration tests, Python remote-operator harness and existing CI.

**Spec** — [Restarting a busy daemon](../durable-restart-drain.md). Requires plans 1–6. [First-adoption procedure](../durable-restart-first-adoption.md) is for the operator after acceptance.

## Global Constraints

Read the approved design at `docs/daemon/durable-restart-drain.md` and follow the numbered implementation order in its plan index. Use only fixture service accounts, private temporary directories, scripted providers and fake external effects. CI must count an unavailable required fixture as a failure. This plan never instructs an implementation agent to operate Strix.

## Review Focus

Exercise a forgotten SSH client, work accepted on a direct viewer, two browser devices on different hosts, restart failure with the socket down and an older service already watching a replaced binary.

### Task 1: Rehearse the Strix-shaped workload through real sockets

**Files** — Create `cmd/webbridge/drain_e2e_test.go` alongside `restart_test.go`. Reuse real exec and ACP subprocess fixtures. Add a tagged or isolated Linux container lane for owned workspace agents if the staging fixture needs a runtime.

**Interfaces** — Start two project sessions with scripted turns and ten idle fleet rows. Record instance, generation, session/work IDs, checked-out files, provider requests and tool-effect counters in the fixture.

- [ ] Add `TestDurableDrainEndToEnd` covering a CLI request followed by disconnect, direct viewer admission, replying to a permission request, a late detached command, a held submission and a staged update. Assert original turns finish once, the new generation serves the requested pair, the two session IDs reattach, and the queue releases exactly once.
- [ ] Run `scripts/test.sh full ./cmd/webbridge -run TestDurableDrainEndToEnd` and observe the new assertion or missing interface fail.
- [ ] Drive the fixture only through production entry points; coordinate with channels or acknowledged fixture events instead of sleeps. Add withdrawal, same-version replacement, pre-ready crash with offline diagnosis, unsupported child, repeat watch and target-change runs. Retain the last confirmed generation and owner/blocker timeline as failure diagnostics.
- [ ] Repeat the focused command. Run the fixture on supported host layouts; run `scripts/test.sh full -race ./web/bridge/... ./internal/acp/... -run Drain` and existing `TestWebIsStdlibOnly` and `TestTUIStaysOnTheClientSeam`. Confirm pending work neither disappeared nor duplicated.
- [ ] Commit the tested slice as `test: exercise durable restart from a busy daemon through activation`.

### Task 2: Rehearse the operator journey in two Studio clients

**Files** — Extend `scripts/e2e/{remote_operator_fixture,checks_remote_operator}.py` and add `app/integration_test/daemon_drain_test.dart`. Extend `.github/workflows/go-checks.yml` using the existing remote-operator and Flutter lanes.

**Interfaces** — Use independent Studio client state on the published origin and an enrolled fixture host reached through the real tunnel. Record the target daemon instance ID, receipt and both client observations.

- [ ] Add a two-device journey that opens the forwarded host, starts a drain on one device, closes it, reads the same operation on the other, follows a blocker, answers the ask and reconnects after activation. Repeat with destination opt-in disabled and with withdrawal. Assert a lost response never displays unverified success.
- [ ] Run `python3 scripts/e2e/run_e2e.py --groups J --remote-operator --require-fixtures` and observe the new assertion or missing interface fail.
- [ ] Give the fixture a staged pair and a session whose approval gates completion. Exercise the host detail and composer via the real Flutter widgets too; run `cd app && flutter test integration_test/daemon_drain_test.dart -d linux` under a virtual display in CI. Build the Studio with `--no-web-resources-cdn`. Attach nonsecret screenshots and receipts for failure diagnosis.
- [ ] Repeat the focused command. Both the browser interaction journey and forwarded HTTP checks must run. Check an unsent draft, the queue receipt and legacy status as well as the successful restart.
- [ ] Commit the tested slice as `test: rehearse the two-device studio drain journey`.

### Task 3: Prove first installation and failure recovery in a disposable service

**Files** — Extend `scripts/dev-daemon-drain_test.sh`, `internal/daemon/generation_launcher_test.go`, `docs/dev-loop.md` and the linked adoption procedure. Run Linux service behavior on systemd and cover plist/service-manager behavior on macOS.

**Interfaces** — Exercise the exact migration and recovery commands against an old unit, a busy legacy child, and a candidate that passes preflight but exits before readiness. Record executable hashes, component versions, unit entry point and attempt count.

- [ ] Add a `legacy-adoption` scenario to the shell fixture: normal helper returns unsupported while busy, watched binary digests and unit stay intact. Simulate a legacy passive restart already pending. After controlled idle migration assert the stable entry point serves the new pair and the next busy update drains normally.
- [ ] Run `sh scripts/dev-daemon-drain_test.sh legacy-adoption` and observe the new assertion or missing interface fail.
- [ ] Pin the actual CLI syntax and sample status fields in the operator procedure from fixture output. Exercise failed exec, a second manager invocation, offline status and explicit compatible-pair recovery. Verify the macOS signed launcher, original Studio location and helper args resolve from real installation layouts. Keep the acceptance transcript limited to fixture facts.
- [ ] Repeat the focused command. Run `scripts/test.sh full ./internal/daemon ./cmd/marshal ./cmd/webbridge` and the isolated migration scenario. Review the first-install evidence before scheduling any host change.
- [ ] Commit the tested slice as `test: verify managed daemon adoption and offline recovery`.
