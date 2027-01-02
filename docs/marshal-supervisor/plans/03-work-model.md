# Managed work, dependency and activity projections

## Global Constraints

Build read-only Work and Activity projections with explicit ownership. Never group Factory records by title, PR number or approximate time.

Factory predecessors — 01. Base `main` at `b3b1d41ab` plus merged prerequisites.
Use the [supervisor design](../design.md) in `docs/marshal-supervisor/`.
Keep existing host-qualified identities, capability checks, freshness and route semantics.
Use Ember components. Keep wire types behind the model boundary. Tests use fake clients
and clocks. Never dispatch against a real daemon during verification.
Run commands from repository root. Commit each task after its checks pass.

## Task 1: Build the submission graph

Depends on: none

**Files**

- `app/lib/src/model/marshal_work.dart`
- `app/test/model/marshal_work_test.dart`
- `app/test/model/queue_graph_layout_test.dart`

**Regression cases**

For nine items use 01→03, 02→05, 03→05, 04→05, 05→06, 06→07, 07→08, 08→09. Expect three dependency-free drafts and three direct needs for 05. Test unknown readiness, incomplete membership, stale worker, reused host-local IDs, missing provenance, closed without business completion and a cycle.

**Steps**

1. Create both marshal_work files.
2. Build MarshalWork from SupervisorSnapshot, scoped item summaries and loaded details.
3. Separate observed threads, owned assignments, other Factory submissions and single items.
4. Join by canonical owner, project and typed IDs.
5. Associate submissions to the current session only through verified creation provenance or explicit linkage.
6. IntakeID is not a submission ID.
7. Group submission members by position and ID, check size, unresolved external needs, duplicates and cycles.
8. Project both needs and reverse edges plus separate notAlongside exclusions.
9. Expose completion from durable completion evidence and readiness from scheduler evidence.

**Verify**

```sh
cd app && flutter test test/model/marshal_work_test.dart test/model/queue_graph_layout_test.dart
```

The named tests must pass with the regression cases above.

## Task 2: Build a scoped event history

Depends on: 1

**Files**

- `app/lib/src/model/marshal_activity.dart`
- `app/test/model/marshal_activity_test.dart`
- `app/test/model/audit_log_model_test.dart`

**Regression cases**

Test repeated polls, two revisions of one assignment, equal timestamps, unavailable remote source, a single event observed twice, redacted content and an inaccessible destination. No synthetic event on a quiet refresh.

**Steps**

1. Create marshal_activity.dart and its test.
2. Project MarshalActivity rows from accessible audit events, item history, assignment result revisions and PR observations.
3. Surface current observations as such when event history is missing.
4. Link by daemon-provided Place or validated existing destinations.
5. Deduplicate using origin plus durable event ID or typed revision.
6. Sort by source timestamp with deterministic tie breaks.
7. Mark partial coverage and missing ages.
8. Reuse AuditLogModel wording where appropriate.
9. Avoid fetching every item history or showing unrelated host audit data.

**Verify**

```sh
cd app && flutter test test/model/marshal_activity_test.dart test/model/audit_log_model_test.dart
```

The named tests must pass with the regression cases above.

**Integration**

Format edited Dart files. Run `cd app && flutter analyze && flutter test` and resolve
regressions in this scope. For UI changes also render the affected registered screens
using `scripts/ui-shots.sh` from the repository root and inspect the PNGs. Record
commands, outcomes and any verification limitations in the work item.
