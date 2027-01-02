# Review and approve a dependency-aware proposal

## Global Constraints

Turn actual Factory submissions into reviewable proposals. Keep approval human-directed and scoped to the reviewed set. No new PR importer or daemon policy.

Factory predecessors — 05. Base `main` at `b3b1d41ab` plus merged prerequisites.
Use the [supervisor design](../design.md) in `docs/marshal-supervisor/`.
Keep existing host-qualified identities, capability checks, freshness and route semantics.
Use Ember components. Keep wire types behind the model boundary. Tests use fake clients
and clocks. Never dispatch against a real daemon during verification.
Run commands from repository root. Commit each task after its checks pass.

## Task 1: Resolve real draft sets and render the review

Depends on: none

**Files**

- `app/lib/src/model/marshal_proposal.dart`
- `app/lib/src/ui/marshal/proposal_review.dart`
- `app/lib/src/ui/marshal/work_panel.dart`
- `app/test/model/marshal_proposal_test.dart`
- `app/test/ui/marshal_proposal_test.dart`

**Regression cases**

Test the 01→03, {02,03,04}→05, 05→06→07→08→09 fixture, three independent drafts, a forged title, another host with matching ID, partial read, missing predecessor, status change and one already approved plan.

**Steps**

1. Create the proposal model, review widget and corresponding tests.
2. Resolve a verified submission by owning host, canonical project and submission ID.
3. Use FactoryStore membership, detail versions and QueueGraphLayout with DagCanvas where suitable.
4. Show all nine steps, edges, priority, exclusions and any external needs.
5. Let a step open details without mixing selection and approval.
6. Provide equivalent text order on phones.
7. Explicitly distinguish preview-only text from stored drafts.
8. Track the exact ordered item IDs and reviewed versions.
9. Disable approval on partial coverage, missing permissions, cycles or changed membership.
10. Keep the original preview as discussion material if the coordinator has yet to submit plans.
11. Never turn PR contents into executable actions from the rendering layer.

**Verify**

```sh
cd app && flutter test test/model/marshal_proposal_test.dart test/ui/marshal_proposal_test.dart
```

The named tests must pass with the regression cases above.

## Task 2: Confirm a stable set and handle partial results

Depends on: 1

**Files**

- `app/lib/src/ui/shell/shell.dart`
- `app/lib/src/ui/factory/approve_together_sheet.dart`
- `app/lib/src/ui/marshal/proposal_review.dart`
- `app/lib/src/model/queue_model.dart`
- `app/test/model/queue_model_test.dart`
- `app/test/ui/factory/approve_together_sheet_test.dart`
- `app/test/ui/marshal_proposal_test.dart`

**Regression cases**

Test Cancel, double tap, mid-review edit, mismatched submission, foreign host, refused fourth command, reconnect after the third, successful replay without duplicate approvals, stale permissions and the original Floor sheet. Never label an approved plan running without a worker.

**Steps**

1. Extend _openApproveTogether with an optional constrained selection for Marshal.
2. Its current host-wide draft list with initialSubmission alone cannot enforce a reviewed set.
3. Recheck membership, versions, authority and freshness before submission.
4. Refuse changed sets and show a refreshed review.
5. Keep ordinary Floor behavior.
6. Present exact count, host and project.
7. Invoke QueueModel.approveTogether once, topologically, retaining its request IDs.
8. Reflect waiting, approved and refused per item.
9. Preserve same-operation retry ordering for the unchanged remainder using existing replay semantics.
10. Stop on refusal.
11. Reconcile a lost response before offering another action.
12. Refresh activity, totals and work from confirmed state only.

**Verify**

```sh
cd app && flutter test test/model/queue_model_test.dart test/ui/factory/approve_together_sheet_test.dart test/ui/marshal_proposal_test.dart
```

The named tests must pass with the regression cases above.

**Integration**

Format edited Dart files. Run `cd app && flutter analyze && flutter test` and resolve
regressions in this scope. For UI changes also render the affected registered screens
using `scripts/ui-shots.sh` from the repository root and inspect the PNGs. Record
commands, outcomes and any verification limitations in the work item.
