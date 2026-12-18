# Scope and freshness for the supervisor

## Global Constraints

Supply one immutable, permission-filtered read model for the coordinator screen. Leave command handling and layout to later items.

Factory predecessors — none. Base `main` at `b3b1d41ab` plus merged prerequisites.
Use the [supervisor design](../design.md) in `docs/marshal-supervisor/`.
Keep existing host-qualified identities, capability checks, freshness and route semantics.
Use Ember components. Keep wire types behind the model boundary. Tests use fake clients
and clocks. Never dispatch against a real daemon during verification.
Run commands from repository root. Commit each task after its checks pass.

## Task 1: Resolve the effective scope

Depends on: none

**Files**

- `app/lib/src/model/marshal_supervisor.dart`
- `app/test/model/marshal_supervisor_test.dart`

**Regression cases**

Test identical paths and IDs across hosts, alias change, stale target, denial, a host-local draft, a cross-host task and changing a picker without creating a task.

**Steps**

1. Create both files.
2. Define MarshalScope from MarshalModel.host, task identity, recorded MarshalTarget scope, chosen draft targets and current readable project bindings.
3. Use daemon instance plus canonical project ID for equality.
4. Map local empty owner to the serving instance only when proven.
5. Resolve transport aliases separately.
6. Restrict task reads to the intersection with the recorded scope.
7. For entry use the operator’s readable projects on the selected hosts.
8. Keep unresolved sources explicit.
9. Never widen an empty, revoked or ambiguous binding to all hosts.

**Verify**

```sh
cd app && flutter test test/model/marshal_supervisor_test.dart
```

The named tests must pass with the regression cases above.

## Task 2: Project one coherent operational snapshot

Depends on: 1

**Files**

- `app/lib/src/model/marshal_supervisor.dart`
- `app/test/model/marshal_supervisor_test.dart`

**Regression cases**

Test 4/5 plus 1/3, a blocked subset, duplicated attention, approved versus running, partial zero, source recovery, revoked access, late A after B, disposal and a host list without a task. A complete fresh empty result alone can say all clear.

**Steps**

1. Expose immutable SupervisorSnapshot and a disposable MarshalSupervisor listener over injected MarshalModel, FactoryStore, FleetStore, InboxModel, PullsModel and host QueueModel views.
2. Derive scoped attention, assignments, per-host coverage, snapshot age and capacity.
3. Match Floor definitions for running, waiting, blocked and review.
4. Count lanes once per owner and mark host-wide capacity explicitly when project-filtered.
5. Preserve MarshalRead.partial and limited, including cachedOnly and assignmentsFailure.
6. Deduplicate exact source identities only.
7. Invalidate on scope change, coalesce listener notifications and discard late results.
8. No new poller.

**Verify**

```sh
cd app && flutter test test/model/marshal_supervisor_test.dart
```

The named tests must pass with the regression cases above.

**Integration**

Format edited Dart files. Run `cd app && flutter analyze && flutter test` and resolve
regressions in this scope. For UI changes also render the affected registered screens
using `scripts/ui-shots.sh` from the repository root and inspect the PNGs. Record
commands, outcomes and any verification limitations in the work item.
