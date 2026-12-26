# Inspect blockers and worker transcripts

## Global Constraints

Open the affected work beside the coordinator, with evidence and a safe route to recovery. This item owns only the detail components and their models. Wiring lands in 08.

Factory predecessors — 05. Base `main` at `b3b1d41ab` plus merged prerequisites.
Use the [supervisor design](../design.md) in `docs/marshal-supervisor/`.
Keep existing host-qualified identities, capability checks, freshness and route semantics.
Use Ember components. Keep wire types behind the model boundary. Tests use fake clients
and clocks. Never dispatch against a real daemon during verification.
Run commands from repository root. Commit each task after its checks pass.

## Task 1: Explain the exact blocker and available actions

Depends on: none

**Files**

- `app/lib/src/model/marshal_blocker.dart`
- `app/lib/src/ui/marshal/blocker_detail.dart`
- `app/test/model/marshal_blocker_test.dart`
- `app/test/ui/marshal_blocker_test.dart`
- `app/test/model/pulls_model_test.dart`

**Regression cases**

Test a failed check with two dependents, two repos both having PR 559, missing log, a force-push while open, a decision replaced before confirm, no direct rerun capability, denied action, conflict and confirmed retry. Assert no command on a stale target.

**Steps**

1. Create the blocker model, detail widget and first two test files.
2. Join MarshalWork to scoped FactoryStore item detail, PullView checks and recorded PR head via stable identifiers.
3. Show status, failing check, available failure tail, age and reverse dependency links with a reason.
4. Keep an unknown or moved head distinct from a current failure.
5. Offer Open check against its verified source and Discuss.
6. Never relabel PullsModel.fix, retryAssignment or FactoryStore.retry as a CI rerun.
7. When the daemon offers an eligible item retry, review host, project, item, decision and effect, revalidate and dispatch the existing retry.
8. Uncertain results require reconciliation.

**Verify**

```sh
cd app && flutter test test/model/marshal_blocker_test.dart test/ui/marshal_blocker_test.dart test/model/pulls_model_test.dart
```

The named tests must pass with the regression cases above.

## Task 2: Render a read-only worker beside Marshal

Depends on: 1

**Files**

- `app/lib/src/ui/marshal/worker_detail.dart`
- `app/lib/src/model/parked_transcript_store.dart`
- `app/test/ui/marshal_worker_test.dart`
- `app/test/model/parked_transcript_store_test.dart`
- `app/test/ui/floor/transcript_modal_test.dart`

**Regression cases**

Test live, parked, lost host, permission denial, missing transcript, task change during load and close. Count subscriptions and commands. The operator can inspect a worker without changing the recipient of the parent draft.

**Steps**

1. Create worker_detail.dart and marshal_worker_test.dart.
2. Accept the selected worker identity and injected live or parked store builder.
3. Reuse Transcript and the parked viewer behavior with independent cursor and scroll.
4. Display route, owner, availability, recorded report, Open full conversation and Discuss with Marshal callbacks.
5. No worker input or implicit parent command.
6. Open a single selected subscription and balance every FactoryStore.open with close.
7. Discard obsolete responses after switching A to B.
8. Show recorded evidence on loss of drillability.

**Verify**

```sh
cd app && flutter test test/ui/marshal_worker_test.dart test/model/parked_transcript_store_test.dart test/ui/floor/transcript_modal_test.dart
```

The named tests must pass with the regression cases above.

**Integration**

Format edited Dart files. Run `cd app && flutter analyze && flutter test` and resolve
regressions in this scope. For UI changes also render the affected registered screens
using `scripts/ui-shots.sh` from the repository root and inspect the PNGs. Record
commands, outcomes and any verification limitations in the work item.
