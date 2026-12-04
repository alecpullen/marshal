# Fleet identity and cross-host coordination implementation plan

> For implementation, use the executing-plans or subagent-driven-development workflow task by task.

**Goal** — one task can delegate work to projects on different daemons, collect decisions and results, and survive the loss of any client.
**Architecture** — the home daemon owns the task ledger and reconciliation. Destination daemons own durable assignment receipts, policy, runtime, checkout, and approvals. The gateway uses its configured one-hop tunnels. Flutter renders confirmed state and the age of partial results.
**Tech stack** — Go, SSH tunnel sockets, fleet contract, Flutter. **Spec** — [remote Studio programme](../README.md), F06, F07 and F13. Cross-host delegation is an explicit operator requirement.

## Global Constraints

Preserve host-local tasks and the semantics of an empty legacy project list. Enrolling a host creates connectivity; each task still needs scope for its destinations and each destination enforces its own grants. The host implementing this programme may be a worker for another home. Task ownership is explicit and delegation never forwards recursively.

## Review Focus

Cover identical roots and IDs on two daemons, an alias pointing to a replacement daemon, an omitted source in a fleet total, dispatch with a lost response, and a stop while one destination is offline.

## Task 1: Establish stable owner identities

- [ ] In `web/bridge/daemoninfo.go` and `contract/daemon.go` expose an additive `instanceId`, generated once in private daemon state with atomic create/load. Pair it with the project's existing opaque `mcpProjectId`. Pin the expected ID at enrollment or confirmed first discovery. Detect duplicate identities and changed peers. Relabeling, a new public URL or a socket move preserves links; a replacement daemon requires explicit rebinding.
- [ ] Define a wire work reference carrying instance ID, project ID where applicable, resource kind and resource ID. Advertise support. Make discovery translate it into an enrolled transport at request time. Older hosts retain the existing scoped local operations. Distinct aliases that reach one verified instance contribute once to totals.
- [ ] Extend daemon, host-discovery and contract tests with two hosts using the same project path and IDs, alias rename, duplicate registration and a replacement at the same alias. Run the contract generator and `scripts/test.sh full ./web/bridge -run 'Daemon|Hosts|Project'`. Commit this contract before durable cross-host links or subscriptions ship.

## Task 2: Make navigation and fleet reporting agree on scope

- [ ] Change `nav_model.dart`, `place.dart`, `place_host.dart` and `shell.dart` under `app/lib/src` to carry the owning host/project key through project selection, new work and bookmarks. Group logically related repos only as a presentation option. If a legacy path matches twice, offer the two host-qualified choices before showing a writable surface.
- [ ] In `app/lib/main.dart` and `overview_model.dart` read audit and usage for the selected set of hosts. Preserve source and timestamp, apply the per-host reporting window consistently, deduplicate per source, and label partial totals when any host cannot answer. Per-host settings and automation writes show an explicit selected destination. At 390px expose host selection and New work order on a populated Floor and preserve the owner on decision cards.
- [ ] Extend `app/test/model/nav_model_test.dart`, `overview_model_test.dart`, `app/test/ui/shell_test.dart` and Floor tests. As fixtures, use two hosts with different spend but identical roots, and one offline source. Assert which client receives a mutation and inspect at 390 and 1440 pixels. Commit.

## Task 3: Give each destination an idempotent assignment operation

- [ ] Extend `web/bridge/contract/coordinator.go` with explicit qualified scopes and targets. A missing host on a legacy request means the serving daemon. An empty scope never expands to enrolled remote hosts. Reuse the existing task/assignment ledger and destination-side intake, assignment and spawn-claim semantics.
- [ ] Add a narrow daemon-to-daemon assignment interface in `web/bridge/coordinator_assignments.go` and a focused sibling transport file. Support submit, observe and stop for one owned assignment, keyed by (origin instance, task ID, assignment ID). The destination verifies its identity, resolves project ID, checks enrolled origin/grants and makes its own intake/approval decision. Bind a destination-issued grant to that origin and project over the owner-managed enrollment path; store the credential privately and support revocation. A claimed origin string alone carries no grant. Keep peer methods off the browser forwarding surface and container viewers.
- [ ] Persist the request fingerprint and destination receipt before side effects. Reuse of a key with the same payload returns its existing status/worker. A changed payload is a conflict. Link-existing, steer and create-worker retain their distinct authority and stop ownership. Project grant revocation prevents new dispatch and unauthorized detail reads.
- [ ] Add two real bridge instances with fake ACP children to `web/bridge/coordinator_assignments_test.go`. Exercise duplicate POST, changed payload, wrong host, denied scope, revocation, two homes reusing the same task ID, and a remote requiring human confirmation. Run `scripts/test.sh full ./web/bridge -run Coordinator` and commit.

## Task 4: Coordinate, reconcile and stop with all browsers closed

- [ ] In `coordinator.go`, `coordinator_store.go` and `coordinator_assignments.go`, persist one dispatch intent per selected target before sending. Keep a per-destination last observed revision and recovery cursor. An independently supervised home worker resumes observation from durable state on restart and tunnel recovery. Reconcile uncertain submissions by the existing key. A remote without this capability yields an unavailable target, while eligible siblings proceed.
- [ ] Route stop intent through the same ledger. Show stopping until the owning host confirms the fate of each owned worker. A linked pre-existing thread survives stop. Persist and deduplicate result delivery to the source conversation. Scope combined attention to explicit targets, keep decisions owned by their origin, and label an unreachable host's last evidence. A disconnected host cannot contribute a current all-clear.
- [ ] In `app/lib/src/model/marshal_model.dart` and the Marshal place, let the operator select host-qualified projects in one task. Show each worker, decision and result with an owning host, a durable deep link and recovery status. Reopen the same task on a second device after the first closes.
- [ ] Verify with the coordinator/stop suites and `cd app && flutter test test/model/marshal_model_test.dart test/ui/shell_test.dart`. Integration must cut the reply after a remote accepts, restart the home, disconnect a destination during stop, and observe exactly one worker/result after reconnect. Update the one-daemon and agent-first Studio design decisions with the shipped boundary. Commit.
