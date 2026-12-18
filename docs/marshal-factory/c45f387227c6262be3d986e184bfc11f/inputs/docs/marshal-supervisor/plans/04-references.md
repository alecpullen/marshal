# Attach work to Marshal conversations

## Global Constraints

Make Discuss with Marshal and the reference picker share a safe draft path. No new daemon grants or automatic sends.

Factory predecessors — 02. Base `main` at `b3b1d41ab` plus merged prerequisites.
Use the [supervisor design](../design.md) in `docs/marshal-supervisor/`.
Keep existing host-qualified identities, capability checks, freshness and route semantics.
Use Ember components. Keep wire types behind the model boundary. Tests use fake clients
and clocks. Never dispatch against a real daemon during verification.
Run commands from repository root. Commit each task after its checks pass.

## Task 1: Model references and preserve the outgoing draft

Depends on: none

**Files**

- `app/lib/src/model/marshal_reference.dart`
- `app/lib/src/model/marshal_model.dart`
- `app/test/model/marshal_reference_test.dart`
- `app/test/model/marshal_model_test.dart`

**Regression cases**

Test duplicate titles, host collision, escaped newlines, removed chip, editing or failing the first send, scope revocation, two drafts and a receipt for an older draft. No mutation while attaching.

**Steps**

1. Create marshal_reference.dart and its test.
2. Use typed immutable references with kind, owning instance, project, canonical resource ID, display name and verified source link when available.
3. Cover host, project, item, submission, PR, check and worker/session.
4. Store chips by serving host and draft or task.
5. Deduplicate by typed identity, validate scope at attach and send, and render a bounded plain-text reference block with stable identifiers through the existing message path.
6. Preview that block.
7. Exclude raw logs, hidden URLs, credentials and tool instructions.
8. Use identical content on retry and clear only after acknowledged send.

**Verify**

```sh
cd app && flutter test test/model/marshal_reference_test.dart test/model/marshal_model_test.dart
```

The named tests must pass with the regression cases above.

## Task 2: Wire contextual entry and the picker

Depends on: 1

**Files**

- `app/lib/src/ui/shell/shell.dart`
- `app/lib/src/ui/marshal/marshal_place.dart`
- `app/lib/src/ui/marshal/reference_picker.dart`
- `app/lib/src/ui/thread/thread_composer.dart`
- `app/lib/src/ui/pulls/pulls_place.dart`
- `app/test/ui/floor/ask_marshal_navigation_test.dart`
- `app/test/ui/floor/ask_marshal_test.dart`
- `app/test/ui/thread/mentions_test.dart`
- `app/test/ui/shell/coordinator_test.dart`
- `app/test/ui/pulls/pulls_place_test.dart`

**Regression cases**

Test Floor, PR and local picker entry, a remote target, Cancel and Back, unsent text, visible removable chips, existing @ file mentions, receipt failure and a denied target. Assert the outbound reference appears exactly once.

**Steps**

1. Create reference_picker.dart.
2. Extend _askMarshalAbout and the existing _marshalAbout/prefillComposer flow, retaining host qualification and the Floor access check.
3. Offer Discuss from the PR view for readable sources.
4. Add an optional reference slot to the shared composer and draft composer.
5. Keep file mentions and attachment shortcuts intact.
6. Search only already authorized resources.
7. A compatible open conversation receives editable context.
8. For incompatible scope offer a new draft on the correct daemon and leave the previous draft intact.

**Verify**

```sh
cd app && flutter test test/ui/floor/ask_marshal_navigation_test.dart test/ui/floor/ask_marshal_test.dart test/ui/thread/mentions_test.dart test/ui/shell/coordinator_test.dart test/ui/pulls/pulls_place_test.dart
```

The named tests must pass with the regression cases above.

**Integration**

Format edited Dart files. Run `cd app && flutter analyze && flutter test` and resolve
regressions in this scope. For UI changes also render the affected registered screens
using `scripts/ui-shots.sh` from the repository root and inspect the PNGs. Record
commands, outcomes and any verification limitations in the work item.
