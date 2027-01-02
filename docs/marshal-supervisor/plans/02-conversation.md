# Conversation-first shell and scoped entry

## Global Constraints

Rebuild MarshalPlace around the shared transcript and composer. Preserve existing controls and destinations before integrating Factory stores. No new command transport.

Factory predecessors — none. Base `main` at `b3b1d41ab` plus merged prerequisites.
Use the [supervisor design](../design.md) in `docs/marshal-supervisor/`.
Keep existing host-qualified identities, capability checks, freshness and route semantics.
Use Ember components. Keep wire types behind the model boundary. Tests use fake clients
and clocks. Never dispatch against a real daemon during verification.
Run commands from repository root. Commit each task after its checks pass.

## Task 1: Keep entry, history and scope together

Depends on: none

**Files**

- `app/lib/src/ui/marshal/marshal_place.dart`
- `app/lib/src/ui/marshal/marshal_entry.dart`
- `app/test/ui/shell/coordinator_test.dart`
- `app/test/model/marshal_model_test.dart`
- `app/test/model/place_test.dart`

**Regression cases**

Test missing remembered task, direct task route, history resume, duplicate send, failed creation and retry, two hosts and a project switch. Opening a starter or changing scope must generate zero dispatches.

**Steps**

1. Create marshal_entry.dart.
2. Keep MarshalModel.open/load and explicit Place.marshal and Place.marshalDraft routes.
3. Restore a valid last task per serving host, with New always reaching a blank draft.
4. Show “What should we work on?”, scope, recent conversations and starters for a briefing, proposal and blocker.
5. Prefill editable text only.
6. Retain picked targets by owner and project, with an explicit new-draft choice when changing recorded scope.
7. Use MarshalDraftComposer and start once with the original request identity.

**Verify**

```sh
cd app && flutter test test/ui/shell/coordinator_test.dart test/model/marshal_model_test.dart test/model/place_test.dart
```

The named tests must pass with the regression cases above.

## Task 2: Move the operational bands out of the transcript

Depends on: 1

**Files**

- `app/lib/src/ui/marshal/marshal_place.dart`
- `app/lib/src/ui/marshal/supervisor_panel.dart`
- `app/lib/src/ui/shell/shell.dart`
- `app/test/ui/shell/coordinator_test.dart`
- `app/test/ui/marshal_access_task_test.dart`
- `app/test/ui/composition_root_test.dart`

**Regression cases**

Test panel toggle, sheet dismissal, tab switches, Stop response versus confirmed stopTask, pending acknowledgement, permission disclosure, linked work and a long remote list at 1280×800 and 390 px. A failed auxiliary read must leave a readable conversation and draft usable.

**Steps**

1. Create supervisor_panel.dart with Overview, Work and Activity selection, drill-in stack and an optional slot for each data view.
2. At _MarshalRegion keep Transcript, ThreadComposer, store and ThreadViewState mounted independently of panel changes.
3. Replace the stacked _ReadBand, _WorkBand and HandoffBand presentation with one scrollable right panel using the existing information once each.
4. Keep available handoff results, links and assignment retries.
5. Use current assignment timestamps for initial Activity.
6. Move _FactoryAccess and scope into header disclosures.
7. Provide recent conversations and New via Studio navigation or a narrow picker.
8. Use a single sheet below the existing breakpoint.
9. Keep global navigation destinations unchanged.
10. Constrain readable prose to about 720 px.
11. At 1440 px keep the existing navigation and a roughly 400 px panel.
12. Prefer a sheet to squeezing the editor on phones.
13. Keep the transcript body usable during assignment, attention or permission read failures.

**Verify**

```sh
cd app && flutter test test/ui/shell/coordinator_test.dart test/ui/marshal_access_task_test.dart test/ui/composition_root_test.dart
```

The named tests must pass with the regression cases above.

**Integration**

Format edited Dart files. Run `cd app && flutter analyze && flutter test` and resolve
regressions in this scope. For UI changes also render the affected registered screens
using `scripts/ui-shots.sh` from the repository root and inspect the PNGs. Record
commands, outcomes and any verification limitations in the work item.
