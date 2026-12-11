# Daemon updates in Marshal Studio implementation plan

> For agentic workers, use superpowers:subagent-driven-development or superpowers:executing-plans to implement one checked task at a time.

**Goal** — Let an operator find the work holding a host update, answer it, and manage the drain from Studio.

**Architecture** — Build on Settings → Hosts and the existing per-host bridge client. Use daemon status as the shared truth across devices, host switches and reconnects. Keep work navigation and draft receipts in their existing models.

**Tech stack** — Flutter, generated Dart contract, kit components and optional drain actions.

**Spec** — [Restarting a busy daemon](../durable-restart-drain.md). Uses plan 5’s capabilities and exact wire routes. The host model can run against fixtures ahead of backend integration.

## Global Constraints

Read the approved design at `docs/daemon/durable-restart-drain.md` and follow the numbered implementation order in its plan index. Read `docs/studio-flutter/design-system.md`. Keep transport in client, state in model, screens in ui. Apply the kit, token, tooltip, state and fixture rules; keep mobile keyboard and screen-reader access.

## Review Focus

Exercise a late response from a previous host, a lost confirmation, the same alias pointing to a new daemon, duplicate-looking build versions and composing a prompt on a draining host.

### Task 1: Read and mutate the selected host’s operation

**Files** — Modify `app/lib/src/client/bridge_client.dart`, `app/lib/src/model/{hosts_model,per_host}.dart`, and host model construction. Add `app/test/model/host_drain_test.dart` and direct/relayed cases to client tests.

**Interfaces** — Add `BridgeClient.startDrain(instanceId,targetId,observedRevision)` and `withdrawDrain(instanceId,drainId)`. Expose per-host last confirmed status/time, capability, pending action, reachability and conflict. Use existing `daemon()` on the selected host's client.

- [ ] Add a model test group for two hosts with the same build version but distinct instance and pair IDs, an alias repointed, late response after switching hosts, lost start/withdraw response, stale tunnel, legacy restart and unsupported control. Assert an unknown mutation outcome triggers a read before further action.
- [ ] Run `cd app && flutter test test/model/host_drain_test.dart` and observe the new assertion or missing interface fail.
- [ ] Send the revision from the displayed status in If-Match. Route by selected host and key state by stable instance. Fetch on open/reconnect/switch; cancel observation on disposal and refresh pending operations until a terminal phase. Preserve last-known facts and timestamp offline. After conflict invalidate the open sheet target and require a fresh selection. Never infer success from disconnection, version text or a single button click.
- [ ] Repeat the focused command. Test stale async responses cannot overwrite another host. Reloading the application reads an operation started on another device.
- [ ] Commit the tested slice as `feat: model per-host daemon updates in studio`.

### Task 2: Render host update status and controls

**Files** — Modify `app/lib/src/ui/settings/hosts_section.dart`, `app/test/ui/settings_hosts_test.dart`, `app/test/support/screens.dart`; use shared work navigation and existing ask/Factory destinations.

**Interfaces** — A host row summarizes staged, active-drain or attention state. Host detail presents **Daemon update**, host name and running/staged builds, phase, last observation, blocker rows with `WorkRef` links, plus permitted actions.

- [ ] Add widget tests for two named project runs with idle fleet rows, presenting and withdrawing on the correct host, named builds in the sheet, legacy waiting reason, read-only CLI guidance and reconnecting/failed/active outcomes. Open a blocker on its owning host. Cover loading, empty, stale, error, unavailable and narrow layouts.
- [ ] Run `cd app && flutter test test/ui/settings_hosts_test.dart` and observe the new assertion or missing interface fail.
- [ ] Use the existing host detail, Rows/RowItem, Sheet, Btn and StateMessage. Label actions `Restart when work finishes` and `Withdraw restart`. Display `Preparing to drain` while gates install. Keep the confirmation bound to the target and instance displayed. Wire keyboard activation, tooltips and existing ask links. Prefer established components; if a new kit primitive proves necessary follow design-system §10.
- [ ] Repeat the focused command. Run `cd app && flutter test test/design_rules_test.dart test/tooltips_test.dart test/states_test.dart test/overflow_test.dart test/boundary_test.dart`. Check both host fixtures in the gallery on a narrow viewport.
- [ ] Commit the tested slice as `feat: show daemon update controls in studio host details`.

### Task 3: Preserve unsent drafts and surface real queue receipts

**Files** — Modify `app/lib/src/model/composer_model.dart`, `app/lib/src/ui/thread/thread_composer.dart`, `app/lib/src/ui/new_work/project_composer.dart`, submit/intake bindings and `app/test/model/{composer_model_test,composer_receipts_test}.dart`.

**Interfaces** — Map `daemon_draining` on independent sends to unsent draft plus host detail action. Map only a persisted submission receipt to queued. Use the receipt's owning host and existing request ID/reconciliation path.

- [ ] Add cases to the composer suites for a refused draft with edits, held durable intake, lost receipt, host switch, pending approval and permitted steering. Assert an unaccepted draft is still editable, a lost receipt is reconciled before retry and a queued ID appears once.
- [ ] Run `cd app && flutter test test/model/composer_model_test.dart test/model/composer_receipts_test.dart` and observe the new assertion or missing interface fail.
- [ ] Render `Queued on <host>` or `Draft kept on this device` at the originating composer with a link to that host. Continue to route approval replies normally. Clear a draft only for the revision acknowledged by the daemon and preserve newer edits. Check new-work and existing-thread entry points.
- [ ] Repeat the focused command. Run `cd app && flutter test`. Register the new host and composer states; verify no extra success message appears when navigating back during an in-flight update.
- [ ] Commit the tested slice as `feat: distinguish queued work from retained studio drafts`.
