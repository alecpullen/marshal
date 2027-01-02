# Connect work cards to the shared transcript

## Global Constraints

Connect management actions to evidence in the conversation. Keep the existing transcript behavior for every non-Marshal caller. Coordinate edits with the shared session transcript work.

Factory predecessors — 06, 07. Base `main` at `b3b1d41ab` plus merged prerequisites.
Use the [supervisor design](../design.md) in `docs/marshal-supervisor/`.
Keep existing host-qualified identities, capability checks, freshness and route semantics.
Use Ember components. Keep wire types behind the model boundary. Tests use fake clients
and clocks. Never dispatch against a real daemon during verification.
Run commands from repository root. Commit each task after its checks pass.

## Task 1: Resolve references from evidence rather than model prose

Depends on: none

**Files**

- `app/lib/src/model/marshal_cards.dart`
- `app/test/model/marshal_cards_test.dart`
- `app/test/model/stack_store_test.dart`

**Regression cases**

Test the actual factoryToolSubmitResult shape in web/bridge/mcp_factory_tools.go, a refusal, replay, text pretending to be a tool, duplicate labels, a changed revision, unrelated results, denied project, and grouping that preserves call IDs. No rendering path sends an action.

**Steps**

1. Create both card files.
2. Derive typed card descriptors keyed by task, stack node and call ID.
3. Prefer explicit typed references from this conversation, recorded handoffs and verified submission links.
4. For a completed factory_submit_plans call, use its complete structured result only as a lookup hint.
5. Validate projectId, submissionId, plans[].itemId and version against fresh authorized store data and the owning host.
6. Never follow arbitrary result links.
7. Reject malformed, truncated, ambiguous, cross-scope and stale data.
8. Without a reliable association show standalone Work rows and plain transcript text.
9. Keep historical receipts separate from current state.
10. If only the current handoff or a user-attached reference is evidenced, show its card once at the attached message or handoff boundary.
11. Never infer a parent message by time proximity.

**Verify**

```sh
cd app && flutter test test/model/marshal_cards_test.dart test/model/stack_store_test.dart
```

The named tests must pass with the regression cases above.

## Task 2: Open the right detail without leaving the conversation

Depends on: 1

**Files**

- `app/lib/src/ui/thread/transcript.dart`
- `app/lib/src/ui/marshal/conversation_card.dart`
- `app/lib/src/ui/marshal/supervisor_panel.dart`
- `app/lib/src/ui/marshal/marshal_place.dart`
- `app/lib/src/ui/shell/shell.dart`
- `app/test/ui/marshal_cards_test.dart`
- `app/test/ui/thread/transcript_test.dart`
- `app/test/ui/thread/following_test.dart`
- `app/test/ui/shell/coordinator_test.dart`

**Regression cases**

Exercise check-in → PR → worker → Discuss → Back and nine drafts → review → partial approval → refreshed card. Confirm no repeated tool text, duplicate commands, parent scroll jump or accidental send. Verify non-Marshal Transcript fixtures, folding and copy still pass.

**Steps**

1. Create conversation_card.dart and marshal_cards_test.dart.
2. Add an optional caller-supplied accessory keyed to original transcript evidence, leaving default callers unchanged.
3. Render compact submission progress, PR/check and blocker cards with timestamp, source and review links.
4. Wire the same panel routes from Work, Needs you, Activity and inline cards.
5. Present blocker_detail and worker_detail through these routes.
6. Discuss adds a removable reference to the coordinator.
7. Preserve handoff delivery and retry.
8. Back restores the previous tab, filters, scroll and draft.
9. A phone uses a single sheet.

**Verify**

```sh
cd app && flutter test test/ui/marshal_cards_test.dart test/ui/thread/transcript_test.dart test/ui/thread/following_test.dart test/ui/shell/coordinator_test.dart
```

The named tests must pass with the regression cases above.

**Integration**

Format edited Dart files. Run `cd app && flutter analyze && flutter test` and resolve
regressions in this scope. For UI changes also render the affected registered screens
using `scripts/ui-shots.sh` from the repository root and inspect the PNGs. Record
commands, outcomes and any verification limitations in the work item.
