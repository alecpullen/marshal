# Cross-device handoff and safe sends implementation plan

> For implementation, use the executing-plans or subagent-driven-development workflow task by task.

**Goal** — a fresh device can reopen active work, resume typing and determine whether its last send reached the agent.
**Architecture** — the execution daemon resolves work, saves versioned operator edits and records send receipts. The home daemon remembers the operator's recent destinations. Use the daemon/project identity contract from [plan 4](04-federation.md) for durable links.
**Tech stack** — Go bridge, ACP, Flutter client/model/UI. **Spec** — [remote Studio programme](../README.md), F04 and F12.

## Global Constraints

Preserve old bookmarks, existing Factory draft versions and current first-send claims. Draft text is private operator data. Access follows project permissions and authenticated Studio routes. Local caches can keep unacknowledged edits across reconnects.

## Review Focus

A planner URL from a fresh browser, colliding IDs, simultaneous edits, an unknown send result after a crash, and two clients sending to one idle session are the five acceptance cases.

## Task 1: Make work discoverable and reopenable by type

> **Amended on merge with `main`.** The planner subsystem was removed upstream in
> `be09ef74` ("external-agents plan 5: task 8 — the planner is removed"), which
> deleted `web/bridge/planner_service.go` and its store, types and routes
> (`/api/planners`), the app's planning model and screen, and `contract/planner.go`.
> Cross-device discovery survives as **runs only**: a plan run is an agent's own
> session, so main's existing `GET /api/runs` (its run digests) is the listing
> surface and the typed `/run/<id>` place is the destination. No second list route
> and no `PlannerList` contract type were kept, and `TestNothingNamesThePlanner`
> holds the removal. The two bullets below that named the planner are struck
> through rather than ticked: what they described no longer exists.

- [x] Add a fresh-window case in `app/test/ui/shell_test.dart` where a plan run is opened on a device whose fleet lists never carried it and the initiating window is gone. Assert the run screen, its digest and a working next action. Repeat with a closed session and an offline owner. (The planner half of this case went with the planner.)
- [x] ~~Expose a bounded project-scoped planner list from `web/bridge/planner_store.go` and `planner_service.go`… Include planners and runs in recent work.~~ **Superseded:** the planner list was dropped with the planner; recent work is what `GET /api/runs` already reports, newest first, and the run's own routes (`GET /api/runs/{agentId}`) carry its content. No keyset-cursored second list was kept, because duplicating `/api/runs` was worse than reusing it.
- [x] Extend `app/lib/src/model/place.dart`, `app/lib/src/ui/shell/shell.dart` and `app/lib/main.dart` with typed destinations. Read the owner on a cold open; distinguish missing, inaccessible and still loading. Resolve a legacy untyped link only when unambiguous. Preserve browser Back and reload. (`PlaceKind.run`, `/run/<id>`, `/run/<host>/<id>` and `place_host.dart`'s owner read remain; `PlaceKind.planner` and its branches are gone.)
- [x] Run `scripts/test.sh full ./web/bridge` (including `TestNothingNamesThePlanner`) and `cd app && flutter test test/model/place_test.dart test/ui/shell_test.dart`. Commit.

## Task 2: Keep work context across devices

- [x] Add two independent browser-profile fixtures. Type a reply on A, reopen it on B, edit on both, close/reload A offline, and reconnect. Verify the shared base revision, both conflicting texts and an explicit choice. Dismiss one pull-request occurrence and confirm the dismissal follows the operator while a later occurrence remains visible.
- [x] Add a private operator-state store under the daemon state directory with conditional save/delete by revision. Store ordinary composer drafts by (daemon, work kind, ID), and dismissals by occurrence. Save recent destinations on the home daemon. Separate local appearance and density preferences. Hook up `thread_view_state.dart`, `selection.dart`, `inbox_model.dart` and the composer via `bridge_client.dart`. Import an existing local last-place value only when no shared record exists. Avoid replaying input fields used for secrets.
- [x] Debounce saves, flush on navigation when possible, retain local dirty edits on failure, and clear only the revision actually sent. Give a fresh device a “Continue” destination even if the original tab disappeared. Preserve the existing Factory handoff draft store. Run the new store and Flutter conflict tests plus existing draft and selection tests. Commit.

## Task 3: Make ordinary prompt admission and receipts durable

- [x] In `web/bridge/http_test.go` race two clients on an idle session, drop a successful response, repeat after completion and restart between admission and dispatch. Assert one accepted operation per request ID, conflict for changed text, and a truthful unknown outcome when dispatch cannot be proved. Cover a steer crossing turn completion.
- [x] Extend `web/bridge/contract/session.go` with optional request ID and a receipt lookup scoped to session and operation. Persist the ID, payload fingerprint and admission state before acknowledging or dispatching. Serialize admission with the registry's turn ownership. Link the runtime operation where supported. Reuse existing spawn/steering receipt patterns. An unknown operation is reconciled or explicitly resubmitted by the operator using a new ID. Existing clients may omit the ID.
- [x] Update `composer_model.dart` and the client to persist the pending ID with the draft before the first attempt, and reconcile upon reconnect. A conflicting second send keeps its draft. Hide retry-as-safe on an older daemon without receipt capability.
- [x] Run `scripts/test.sh full ./web/bridge -run 'Prompt|Steer|Receipt'` and the Flutter composer/second-device tests. Check acceptance, replay and unknown are visually distinct. Commit.
