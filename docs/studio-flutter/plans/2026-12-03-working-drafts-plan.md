# A handoff is kept as a working draft

A plan to make the factory's working drafts usable from the Studio: a handoff
autosaves while it is being reviewed, can be reopened from the composer, and
becomes a work item by conversion, so a review that is never approved is not
lost. The **Findings** section is the spec. The behaviour the bridge already
implements is in `docs/studio-fleet-factory/factory-working-drafts-spec.md`.
This plan wires the Studio to it and fixes what stops it.

- **Authored against**: `main` at `b7b238db` (PR 219, the factory-ready plan).
- **Executed as**: one commit per task, `working-drafts: task N — <title>`. This
  is the first plan meant for the factory itself.
- **Verification runs on Linux.**

## How the findings were gathered

On 2026-12-03, by reading `main`. Nothing was run. The bridge's conversion has
integration tests (`working_draft_integration_test.go`), but they use a fake
factory whose settings version and project ETag are one string. Finding 1 is
exactly the case those fakes cannot show.

## Findings

**The bridge**

1. **A conversion is refused whenever the agent reports subagent defaults.**
   *(read)* `PrepareFrozen` returns `factorySettingsVersion`, which is the
   project's ETag plus `:` and the control session's subagent digest
   (`factory_http.go:218`). The converter reserves that value, then rechecks it
   against `c.settings.ProjectSettingsETag`, the ETag alone, because
   `workingDraftSetup` passes `concrete.fleet.ws` as the settings source
   (`working_draft_http.go:80`). The two never match when a digest is reported,
   and `subagentDefaultsOf` reports one as soon as the runtime has derived its
   defaults (`internal/acp/service/service.go:621`). The reservation is then
   abandoned with "project settings changed while reserving the conversion".
2. **The convert body is not in the contract.** *(read)*
   `workingDraftConvertBody` is private to the bridge
   (`working_draft_types.go:36`), so the Dart client has no type for it and no
   call. The answer, `{draft, item}`, has no type either.

**The Studio**

3. **Nothing creates a `DraftsModel`.** *(read)* `HandoffModel` accepts one and
   autosaves through it (`handoff_model.dart`, `_autosave`), but `handoffFor` in
   `main.dart` never passes it. Every review is unsaved.
4. **Approving bypasses the draft.** *(read)* `HandoffModel.approve` always
   posts `create` (or the capture's handoff route). A review that had been saved
   would leave its draft `editing` forever beside the item it became, and
   reopening it would create a second item.
5. **A draft stores effective values, not choices.** *(read)* `draftContent`
   writes the branch, both profiles and the rounds the sheet shows, whether the
   person chose them or the project did. The spec says a blank override follows
   the project at conversion (§2). Storing the profile name also loses the
   overrides a project's stored route carries: conversion turns it into
   `{"profile": name}` (`working_draft_convert.go:386`), where the direct create
   sends the stored object (factory-ready decision 2).
6. **A draft cannot be read back into a review.** *(read)* There is no way to
   build a `HandoffModel` from a `WorkingDraftContent`. `DraftsModel.adopt`
   holds the draft, but the fields would show the project's defaults.
7. **The drafts menu is never shown.** *(read)* `ProjectComposer` and the
   unused `newWorkDialog` draw `Drafts` only when `onOpenDraft` is given, and
   the shell gives neither a list nor a callback (`shell.dart`, `_ComposerPlace`).
   `DraftVersion` has no `id`, so a chosen entry could not be opened anyway.
8. **The list includes converted drafts.** *(read)* `GET …/working-drafts`
   excludes only tombstones (spec §3). A menu of them would offer work that is
   already an item.
9. **A conflict is never drawn.** *(read)* `DraftConflictBar` and
   `DraftPersistenceLine` (`ui/factory/draft_conflict.dart`) are used only by
   their own test. The sheet shows neither where the draft stands nor a stale
   save.
10. **An uncertain conversion cannot be told from a conflict.** *(read)* Both
    answer 409, with `code` `uncertain` or `conflict` in the body
    (`working_draft_http.go:128`). `BridgeFailure` keeps only the status and the
    raw body.

## Decisions

1. **The converter compares like with like.** The recheck after reservation
   reads the same composed version `PrepareFrozen` returned, through the factory
   API, not the workspace.
2. **A review opened without a capture is a working draft.** One opened from a
   planning thread keeps its capture-bound route and saves nothing. The planner
   is being replaced (`docs/external-agents/`), and its capture is already
   durable.
3. **A draft is created on the first autosave, not on opening.** Opening the
   sheet and cancelling it at once leaves nothing behind. Once a draft exists,
   cancelling keeps it, and the sheet says so.
4. **A draft holds what was chosen.** A field the project states is stored blank
   while it is inherited. A value the sheet chose because the project states
   none (a repository's branch, the host's default profile) is stored, because a
   blank would inherit nothing.
5. **Approving a draft converts it.** The Studio sends no `factoryRequest`, so
   the bridge builds the item from the stored content. It does send the
   settings version the review read.
6. **After a refused conversion, the Studio reads the draft back.** Its state
   says what happened: `converting` means the outcome is unknown, `editing`
   with an `error` means it was refused, and `converted` means it is done. No
   error code needs parsing.
7. **The menu lists drafts being edited or converting.** A converted draft is
   on the board as its item.
8. **A conflict is resolved by choosing a version, not field by field.** The
   Svelte Studio offered a field-level merge (spec §5). Its port keeps
   `DraftsModel`'s keep-mine and take-theirs. Field merging is a later plan if
   anyone asks for it.

## Non-goals

- Browser-local offline storage and per-tab recovery (spec §4). The bridge is
  the only store, as `DraftsModel` already states.
- Field-level conflict merging (decision 8).
- Drafts from a planning thread's capture (decision 2).
- Removing `newWorkDialog`, which nothing in the app opens. It receives the same
  parameters so its tests keep compiling.

## Contracts

```go
// web/bridge/contract/drafts.go — moved from working_draft_types.go and exported

// WorkingDraftConvertRequest is the POST /api/factory/working-drafts/{id}/convert
// body. FactoryRequest is omitted to accept the bridge's own reading of the
// draft; SettingsVersion is the version the review displayed.
type WorkingDraftConvertRequest struct {
	RequestID       string         `json:"requestId"`
	ExpectedVersion uint64         `json:"expectedVersion"`
	FactoryRequest  *FactoryCreate `json:"factoryRequest,omitempty"`
	SettingsVersion string         `json:"settingsVersion"`
}

// WorkingDraftConversion is what a conversion answers: the draft, and the item
// when one is known.
type WorkingDraftConversion struct {
	Draft WorkingDraft `json:"draft"`
	Item  *FactoryItem `json:"item,omitempty"`
}

// web/bridge/working_draft_convert.go — settingsVersionSource becomes
type settingsVersionSource interface {
	// FactorySettingsVersion is the version PrepareFrozen returns for root.
	FactorySettingsVersion(root string) (string, error)
}
```

```dart
// app/lib/src/client/bridge_client.dart
//   Future<WorkingDraftConversion> convertWorkingDraft(
//       String id, WorkingDraftConvertRequest request);

// app/lib/src/model/drafts_model.dart
//   DraftVersion gains `final String id;` (the draft's id, '' when unsaved).
//   DraftsModel gains, beside `create`, `save`, `read`, `list` and `remove`:
//     required Future<WorkingDraftConversion> Function(
//         String id, WorkingDraftConvertRequest request) convert,
//   and:

/// Where a conversion stands, after the last attempt.
enum DraftConversion { none, refused, uncertain, converted }

//     DraftConversion get conversion;
//     String? get itemID;                // set once converted
//     /// Saves anything queued, then converts the draft the editor holds.
//     /// Answers the item id, or null when it did not convert.
//     Future<String?> convert({String? settingsVersion});

// app/lib/src/model/handoff_model.dart
//   HandoffModel gains a named parameter `WorkingDraftContent? restoring`,
//   applied after the defaults: every non-blank field becomes an override.
//   void restore(WorkingDraftContent content);  // what take-theirs calls
//   bool get keepsDraft;                        // drafts != null && !boundToSnapshot

// app/lib/src/ui/shell/shell.dart
//   HandoffBuilder gains a named parameter `WorkingDraft? draft`.
//   typedef DraftsBuilder = DraftsModel Function(String host, String project);
//   Shell gains `final DraftsBuilder? draftsFor;`
```

## Task 1: A conversion compares like with like

**Goal.** A working draft converts on a bridge whose control session reports
subagent defaults.

**Files.** `web/bridge/working_draft_convert.go`, `web/bridge/working_draft_http.go`,
`web/bridge/factory_http.go`, `web/bridge/working_draft_integration_test.go`,
`web/bridge/working_draft_convert_test.go`

**Steps.**
1. Write the failing test first: `TestWorkingDraftConvertsWithSubagentDefaults`
   in the integration test, on a real `factoryAPI` whose control agent answers
   `session/status` with a `subagentDefaults` that carries a digest. Convert a
   valid draft with the settings version read from
   `GET /api/factory/settings-version`. Expect 200 and an item. Watch it fail
   with the reservation's "changed while reserving" refusal.
2. Change `settingsVersionSource` as in Contracts. `factoryAPI` gains
   `FactorySettingsVersion(root)`, which calls `factorySettingsVersion` with a
   background context. `workingDraftSetup` passes `concrete`, not
   `concrete.fleet.ws`.
3. The recheck in `Convert` calls the new method. The fake in the tests gains it
   and answers the composed value, so the existing tests keep passing.
4. Add `TestWorkingDraftRefusesASettingsChangeDuringReservation`, which changes
   the project's settings between `PrepareFrozen` and the recheck (the fake
   factory's hook) and expects the draft back in `editing` with an error, as
   now.

**Verify.** `go test ./web/bridge -run 'TestWorkingDraft' -count=1`

## Task 2: The conversion is in the contract

**Goal.** The convert request and its answer are contract types, and the client
can send one.

**Files.** `web/bridge/contract/drafts.go`, `web/bridge/working_draft_types.go`,
`web/bridge/contract/factory_tags_test.go`, `app/lib/src/client/contract.g.dart`
(regenerated), `app/lib/src/client/bridge_client.dart`,
`app/test/client/bridge_client_test.dart`

**Steps.**
1. Move the body to `contract.WorkingDraftConvertRequest` and add
   `WorkingDraftConversion` (Contracts). `workingDraftConvertBody` becomes an
   alias, as the other draft bodies are. `FactoryRequest` gains `omitempty`.
   The handler still reads an absent request as the zero value.
2. Add both to the tag test's table.
3. Regenerate the Dart module:
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
4. Add `convertWorkingDraft` (Contracts) to the client: `POST
   /api/factory/working-drafts/{id}/convert`, read as `WorkingDraftConversion`.
5. Tests: `'convert posts the version and no factory request'` and `'convert
   reads the item when there is one'`, against the client's fake transport.

**Verify.** `go test ./web/bridge/contract/... -count=1 && cd app && flutter analyze && flutter test test/client`

## Task 3: The drafts model converts

**Goal.** `DraftsModel` converts the draft it holds and says what happened, from
the draft's own state.

**Files.** `app/lib/src/model/drafts_model.dart`, `app/test/model/drafts_model_test.dart`

**Steps.**
1. `DraftVersion` gains `id`.
2. `drafts` keeps only the states `editing` and `converting`, newest
   `updatedAt` first.
3. Add `convert` (Contracts). It cancels the timer and awaits `saveNow`. When a
   conflict stands, it converts nothing and answers null. It sends a request id
   made once per draft version, so a retry of the same version replays. It sends
   the editor's `expectedVersion` and the given settings version, and no factory
   request.
4. On success, the draft is adopted, `conversion` is `converted` and `itemID`
   is the item's id. On any `BridgeFailure`, it reads the draft back with
   `read`: `converting` → `uncertain`; `converted` → `converted`, with
   `factoryItemId` as `itemID`; `editing` → `refused`, with the draft's `error`
   (or the failure's message) as `failure`. A read that fails leaves `uncertain`
   and sets `failure`. Nothing is retried automatically.
5. `persistenceLabel` and `persistenceConsequence` are unchanged.
   `conversion` has its own words: `refused` → the failure; `uncertain` → `The
   bridge has not said whether this became a work item. Check again before
   changing it.`
6. Tests: `'convert saves what is queued first'`, `'a converted draft names
   its item'`, `'a refused conversion keeps the draft editable and says why'`,
   `'an unknown outcome is uncertain, not failed'`, `'a retry of the same version
   sends the same request id'`, `'the list leaves out converted drafts'`, and
   `'a conflict stops a conversion'`.

**Verify.** `cd app && flutter analyze && flutter test test/model/drafts_model_test.dart`

## Task 4: A review saves what was chosen, and reads it back

**Goal.** `draftContent` holds the person's choices and blanks for what the
project decides, and a review built from a draft shows the same fields.

**Files.** `app/lib/src/model/handoff_model.dart`, `app/test/model/handoff_model_test.dart`

**Steps.**
1. `draftContent` writes, for each field, the override when there is one.
   Otherwise:
   - **branch**: blank when the project states a target branch, else the value
     the sheet shows.
   - **profiles**: blank when the project's route or its own profile supplies
     the value, else the profile shown (the host's default).
   - **rounds**: blank.
   - **workspace and native**: unchanged.
   - **checks**: `none` when acknowledged; `custom` with the typed text when
     overridden; `inherit` otherwise.
2. Add the `restoring` parameter and `restore` (Contracts). A non-blank
   `repoID`, `targetBranchOverride`, `implementerOverride`, `reviewerOverride`
   or `maxRoundsOverride` becomes that field's override. `checksMode` `custom`
   types its text, and `none` acknowledges. `native`, with `nativeChosen`,
   picks the environment. `restore` notifies once and does not autosave.
3. `approve`: when `keepsDraft`, it calls `drafts.convert(settingsVersion:
   settingsVersion)` instead of `create`, and the item it answers is
   `_created`. The blockers and the settings check before it are unchanged. A
   `refused` conversion sets `failure` to the draft's reason. An `uncertain` one
   sets `failure` to the conversion's words and keeps the action enabled, so
   approving again replays.
4. Tests: one per row of step 1 (each with a project that states the value and
   one that does not); `'a draft read back shows the same review'` (a round trip
   of `draftContent` through `restoring` gives equal `draft`s);
   `'an inherited stored route stays the project’s after a round trip'`;
   `'approving a kept draft converts it'`; `'approving a capture-bound review
   still posts the handoff'`.

**Verify.** `cd app && flutter analyze && flutter test test/model/handoff_model_test.dart`

## Task 5: The Studio keeps, lists and reopens drafts

**Goal.** A work item started from the composer is saved as it is reviewed. The
composer's `Drafts` menu reopens it, and the sheet says where it stands.

**Files.** `app/lib/main.dart`, `app/lib/src/ui/shell/shell.dart`,
`app/lib/src/ui/factory/handoff_sheet.dart`, `app/lib/src/ui/new_work/project_composer.dart`,
`app/test/ui/factory/handoff_sheet_test.dart`, `app/test/ui/shell/handoff_passthrough_test.dart`,
`app/test/ui/new_work/project_composer_drafts_test.dart` (new),
`app/test/support/screens.dart`

**Steps.**
1. `main.dart` builds a `DraftsModel` for the host's client in a new `draftsFor`
   (Contracts), with the five routes and `convert`. `handoffFor` gives
   `HandoffModel` one when no snapshot is bound, and with `draft` it adopts that
   draft and passes its content as `restoring`.
2. `_ComposerPlace` builds the drafts for its project, loads them, reloads when
   the project chip changes, and passes `drafts` and `onOpenDraft`. Opening one
   calls `handoffFor(…, draft:)` with the draft read by its id, then the same
   path as `_openNewWorkItem`. The composer's menu entry reads the title, `Saved
   <relative time>`, and `Converting` for a converting draft.
3. The sheet draws `DraftPersistenceLine` under its title and
   `DraftConflictBar` above the fields when `keepsDraft`. Taking theirs calls
   `model.restore`. An `uncertain` conversion adds a `Check again` action, which
   approves again.
4. When `keepsDraft` and a draft exists, `Cancel` becomes `Keep as a draft`,
   and a `Discard draft` action opens a `ConfirmAction` whose loss reads `The
   plan and its settings are deleted from the bridge.`, then calls
   `drafts.delete()` and closes.
5. The models are disposed in order: the sheet's form flushes, then the shell
   awaits that flush before disposing the review and its drafts. The
   `unawaited` flush in `dispose` becomes an awaited `flush` before the sheet
   pops, for both actions and for a dismiss.
6. Register screen cases for the sheet with a saved draft, a conflict, a
   refused conversion and an uncertain one, and for the composer with drafts and
   with none.
7. Tests: `'a work item is saved after the first edit'`, `'cancelling an
   untouched review leaves no draft'`, `'a draft reopens with its fields'`, `'the
   composer lists only unfinished drafts'`, `'discarding confirms, then
   deletes'`, `'approving a draft opens its item'`, and `'an uncertain
   conversion offers check again'`.

**Verify.** `cd app && flutter analyze && flutter test test/ui/factory test/ui/shell test/ui/new_work test/states_test.dart test/tooltips_test.dart test/overflow_test.dart test/design_rules_test.dart test/boundary_test.dart`

## Task 6: A draft converts to the item the sheet would create

**Goal.** The content the Studio saves and the request it posts are one handoff,
checked on both sides.

**Files.** `web/bridge/testdata/studio_working_draft.json` (new),
`web/bridge/studio_factory_create_test.go`, `app/test/model/handoff_wire_test.dart`

**Steps.**
1. The fixture is the `WorkingDraftContent` the Studio saves for the same
   review as `studio_factory_create.json`. Its project states no target
   branch, so the branch is stored, and the profiles come from the host's
   default, so `single` is stored.
2. `handoff_wire_test.dart` gains `'the draft the review saves is the
   fixture'`, built from the same `HandoffModel` as the create fixture's test.
3. `TestStudioWorkingDraftConvertsAsTheSheetCreates` creates a working draft
   from the fixture on the same server as `TestStudioFactoryCreateIsAccepted`.
   It converts the draft with the settings version, then compares the item's
   resolved `Config` with the item the create fixture makes, ignoring only
   `requestId`.

**Verify.** `go test ./web/bridge -run 'TestStudioFactoryCreate|TestStudioWorkingDraft' -count=1 && cd app && flutter test test/model/handoff_wire_test.dart`

## Final verification

1. `go vet ./... && CGO_ENABLED=1 go build ./...`
2. `scripts/test.sh` from the repository root.
3. `cd app && flutter analyze && flutter test`
4. `cd app && flutter build web --base-href / --no-web-resources-cdn --output ../share/marshal/studio`
5. Revert each of these alone and watch a named test fail: task 1's settings
   source; task 3's read-back after a failure; task 4's blank for an inherited
   profile; task 5's awaited flush.
6. On a throwaway daemon with its own home and state, built from this tree:
   start a work item from the composer, edit it, close it, and reopen it from
   `Drafts`. Then approve it and confirm `GET /api/factory/working-drafts`
   lists it no more and the item exists. Record the requests in the PR
   description.

## Integration notes

- Task 1 changes a bridge interface that only the converter and its tests use.
- `docs/external-agents/` replaces the planner. A capture-bound review keeps its
  own route here, so nothing in this plan depends on it.
- A draft saved by an older Studio stores effective values. It still converts,
  with those values as overrides.
