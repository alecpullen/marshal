# Headless setup and project trust implementation plan

> For implementation, use the executing-plans or subagent-driven-development workflow task by task.

**Goal** — install an unattended execution host deliberately, verify how clients reach it, and take a checkout from clone to first run entirely through Studio after provisioning.
**Architecture** — system setup stays with the installer and service manager. Studio exposes readiness and scoped owner decisions. Trust lives in the engine and reaches Studio over a narrow bridge contract.
**Tech stack** — Go CLI, systemd/launchd, ACP, Flutter. **Spec** — [remote Studio programme](../README.md), F08–F10.

## Global Constraints

Keep the default service identity, user-level installation, existing config precedence, proxy login and loopback/Unix listeners. Per-account deployments can use today's installer. An explicitly named independent instance must isolate operator state, runtime children and credentials. Avoid changing system services or contacting a real keyring in automated tests.

## Review Focus

Exercise a config that changes after display, custom data paths, an unavailable user credential store, a restart before interactive login, and two independent instances on one physical server.

## Task 1: Use the engine's trust decision throughout Studio

- [ ] Add a read-only engine operation for a registered project's effective trust, the revision/fingerprint the operator is reviewing, and the affected configuration/workspace files. Use the canonical root, actual configured data directory and existing hash/evaluation functions in `internal/trust/`. Extend the existing typed ACP trust seam. Replace `web/bridge/trustinfo.go`'s independent file read in project health, workspace selection and Factory preflight. Report unavailable distinctly when authoritative status cannot be obtained.
- [ ] Add a dedicated browser owner action bound to (daemon ID, registered project ID, reviewed fingerprint). Show the relevant config and workspace changes for review, then accept permanent trust or decline. Recheck against the reviewed content at application and persistence, and use the existing in-place trust/reload behavior. A changed revision returns conflict and opens the new review. Keep terminal session-only trust scoped to its session. Enable the new owner action explicitly for a proxy-protected listener at provisioning and show how to enable it when off.
- [ ] In `internal/acp/settings.go`, `internal/acp/service/trust.go`, `internal/app/clienttrust.go` and the bridge, route the operation through a trusted owner control path. Keep general ACP host methods, container viewers, model tools and unauthenticated public endpoints separate from owner decisions. Browser input identifies a registered project. It cannot supply an arbitrary filesystem path.
- [ ] Add tests in `internal/trust`, `internal/acp/service` and `web/bridge/trustinfo_test.go` for config drift, workspace-file-only changes, custom XDG paths, races, denied access and a clone with no config. Exercise the Health UI from clone through successful Factory preflight using scripted dependencies. Run the trust, workspace, preflight, boundary and Flutter state tests. Commit.

## Task 2: Make server provisioning verifiable

- [ ] Extend `cmd/marshal/daemon.go`, `internal/daemon/status.go`, `daemoninfo.go` in the bridge, and `docs/DEPLOYMENT.md` with a server setup/check flow. Report service identity and boot policy, listener, public Studio origin, proxy login result, stream heartbeat, independent preview origin, remote SSH readiness and provider readiness as separate checks. Expose only sanitized results in Studio's existing connection-check view. Label which checks require an external browser to prove.
- [ ] Give a private-network and an authenticated reverse-proxy recipe, including socket ownership, proxy login, origin matching, API streaming and previews. Provide copyable bootstrap steps for a new remote from Add Host, the account that must run them, a verified host-key step, optional binary path and a retry check. Document opening the central URL directly from a fresh device, including a desktop that also has a local native Studio. A missing remote daemon is a provisioning issue, not a reason to install software automatically over SSH.
- [ ] On Linux verify lingering from the service context and surface a failed or unknown boot check. On macOS identify the installed LaunchAgent's GUI-login dependency. Document and exercise a separately installed, explicit boot-service option for operators needing pre-login service, running as the configured unprivileged account with explicit home/environment. Keep privileged installation an operator action and supply scoped rollback. Gate the boot-service claim on a real cold-boot test.
- [ ] Surface provider-specific readiness. Exercise local and API-key setup with fake endpoints. For Codex subscription login, check whether the intended daemon account can store and refresh tokens without a desktop session. Offer a documented host-side sign-in with the existing loopback redirect through an operator-controlled SSH forward. Detect and explain an inaccessible keyring. Advertise browser-only sign-in only if a supported provider flow is implemented and tested. Keep token material off URLs, status reports and logs other than protocol-required one-time authorization parameters on their designated endpoints.
- [ ] Run `scripts/test.sh full ./cmd/marshal ./internal/daemon ./web/bridge -run 'Studio|Install|Linger|Daemon|Preview'`, fake provider auth tests, and a logged-out Linux and cold-boot macOS smoke test for each documented claim. Commit the runbook with the behavior.

## Task 3: Support multiple independent services on one server

- [ ] Document one daemon/many projects, a separate OS account per independent daemon, and their differing authority. For same-account named deployments introduce an optional instance selector carried through install, status, restart, uninstall, attach, fleet, SSH status probes and Studio URL printing. Use the existing unnamed unit, paths and identities when absent. A same-account instance is an operational separation; separate OS accounts supply an OS permission boundary.
- [ ] Extend `internal/daemon/daemon.go`, `units.go`, `manager.go`, `internal/fleetprofile/` and the CLI to namespace service label, config/data, keys, credential names, sockets, tunnels, registry, projects directory defaults and published endpoints. Detect socket, port, checkout and service collisions before writing or starting. Duplicate a clean config only by explicit import. Keep the new instance's stable identity distinct on first boot. Specify the target instance when two host aliases use the same SSH destination.
- [ ] Test default and named installations under the same fixture home. Start two, stop or uninstall one and compare the other's state, trust, provider setup, socket and worktree. Check Linux and macOS path/label constraints. Reject ambiguous selection. Run `scripts/test.sh full ./internal/daemon ./internal/fleetprofile ./internal/tunnels ./cmd/marshal` and the two-instance journey from plan 7. Commit.
