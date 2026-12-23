# Studio: seven faults seen in the live build

**Goal.** The seven faults in the spec are fixed, each with a test that fails without it.

**Spec.** `docs/studio-live-fixes/feature-spec.md`.

**Base.** `main` at `a56a8061b`, which has the Work page (#753), the transcripts (#748) and
the agent option menus (#749).

**Non-goals.** No Go change, no contract change, no new kit component.

**Assumptions.** Read `docs/studio-flutter/design-system.md` before editing anything under
`app/lib/src/ui/`. Paths below are under `app/` unless they start with `docs/`.

## Contracts

`lib/src/model/agent_options_model.dart`, on `AgentOptionView`:

```dart
/// What the option's chip says: the value in use, or the option's own name
/// when the value is not known. It never guesses a value.
String get chipLabel;
```

`lib/src/model/fleet_store.dart`, on `FleetStore`:

```dart
/// Whether a snapshot read of [host] has come back since this store started,
/// answered or failed. It never goes back to false. False means nothing is
/// known of the host yet, which is loading and not a host that is silent.
bool hasRead(String host);
```

`lib/src/model/new_work_model.dart`, a new optional named parameter of `NewWorkModel`,
`NewWorkModel.forHosts` and `NewWorkModel.forProject`:

```dart
/// What a host still needs now, asked each time a start is judged. It is used
/// ahead of the setups the model was built with; null, or a null answer, falls
/// back to those.
HostSetup? Function(String host)? setupOf,
```

`lib/src/ui/tokens.dart`, a changed signature:

```dart
/// A sentence's inline spans: `**bold**` or `__bold__` is drawn in [base] at
/// weight 600. With [code], a run between backticks is drawn in it and nothing
/// inside the run is read as a marker; without it, backticks are drawn as they
/// are. The markers are not drawn. An unclosed marker is text.
List<InlineSpan> emphasis(String sentence, TextStyle base, {TextStyle? code});
```

## Task 1: The option chips stay when the value is unknown

**Goal.** L1.

**Files.** `lib/src/model/agent_options_model.dart`,
`lib/src/ui/thread/thread_composer.dart`, `test/model/agent_options_model_test.dart`,
`test/ui/thread/external_agent_options_test.dart`.

**Steps.**
1. Add `chipLabel` to `AgentOptionView`: `currentName ?? name`.
2. In `ThreadComposer`'s `build`, pass `modelOption?.chipLabel` where `Composer`'s `model`
   takes `modelOption?.currentName`, and `effortOption?.chipLabel` for `effort`. An agent
   that offers no option still draws no chip. The branch for Marshal's own agent
   (`model.model`) does not change.
3. Tests:
   - `the chip label falls back to the option name` in the model test: with a current
     value, without one, and with one the agent does not list.
   - `an unknown current value still draws both chips` in the widget test: options with
     `current` empty draw "Model" and "Effort", the menu opens with its values and none
     marked, and choosing one calls the set route and shows its name.

**Verify.** `cd app && flutter test test/model/agent_options_model_test.dart test/ui/thread/external_agent_options_test.dart`
passes.

## Task 2: The start page waits for its host and then follows it

**Goal.** L2.

**Files.** `lib/src/model/fleet_store.dart`, `lib/src/model/new_work_model.dart`,
`lib/main.dart`, `lib/src/ui/places/thread_place.dart`,
`test/model/fleet_store_test.dart`, `test/model/new_work_model_test.dart`,
`test/ui/new_work/start_page_reload_test.dart` (new).

**Steps.**
1. In `_HostState` add `bool read = false;`. In the snapshot refresh (the method whose
   `try` sets `..modelsAnswered = models.answered`), set it true in both places that end a
   current read: just before the success path's final `notifyListeners()`, after the
   `_startsOnAnAgent` await, and in the `catch` beside `state.failure = describeFailure(cause)`.
   A superseded read (`generation != state.generation`) sets nothing. `hasRead` answers it.
2. In `NewWorkModel`, store `setupOf` and read `_setupOf?.call(_host) ?? _setups[_host]`
   in `startBlocker`, in place of `_setups[_host]`. Pass the parameter through both
   factories.
3. In `main.dart`'s `newWorkFor`, pass `setupOf: store.setup` in both returns. `setup` has
   an optional named parameter, so the tear-off fits.
4. In `ComposerPlaceHost.build`, wrap what it returns in a `ListenableBuilder` on
   `services.fleet.store`. While `store.hasRead(host)` is false, draw
   `StateMessage.loading()` with the padding a loading place uses; otherwise draw
   `_ComposerPlace` as now, with its key unchanged, so a typed draft and the model survive
   every later notification. The model is then built only once the host has been read,
   which also gives it the host's real projects and routes.
5. A fixture store in an existing test that never reads its host now draws loading. Give
   that fixture a completed read. Do not add a way around the wait.
6. Tests:
   - `hasRead is false until a snapshot comes back, answered or failed` in the store test.
   - `a live setup unblocks a start the opening setup blocked` in the model test:
     `setupOf` first answers unreachable and then ready; `startBlocker` goes from words to
     null with no rebuild of the model.
   - In the new widget test: `the start page loads until its host is read` (no "did not
     answer" before the read, Send enabled after it), and `a host that failed says so and
     recovers` (a failed read shows "did not answer."; a later good read removes it and
     keeps the typed prompt).

**Verify.** `cd app && flutter test test/model/fleet_store_test.dart test/model/new_work_model_test.dart test/ui/new_work test/ui/shell/new_work_test.dart`
passes.

## Task 3: Findings read as they were written

**Goal.** L3 and L4.

**Files.** `lib/src/ui/tokens.dart`, `lib/src/ui/kit/finding_row.dart`,
`lib/src/model/factory_job.dart`, `lib/src/ui/gallery/gallery.dart`,
`test/kit/finding_row_test.dart`, `test/model/factory_job_test.dart`,
`docs/studio-flutter/design-system.md`, `docs/studio-transcripts/feature-spec.md`.

**Steps.**
1. Give `emphasis` its `code` parameter. With it, the pattern is exactly this, in this
   order, so that `__init__` or `**` inside code is not read as bold:

   ```dart
   RegExp(r'`([^`]+)`|\*\*(.+?)\*\*|__(.+?)__')
   ```

   Without it the present pattern stays, and the two present callers do not change.
2. In `FindingRow`, draw `title` with `Text.rich` over
   `emphasis(title, e.bodyStrong, code: e.mono)`, and `detail` the same way with
   `e.small.tint(e.muted)` and `e.monoSmall.tint(e.muted)`.
3. In `factory_job.dart`, `findingsHeading` counts by severity. A severity that is neither
   `blocking` nor `nit` counts as should-fix, as `mustFix` reads it now. The parts, joined
   with " · ", are: `N blocking`; `N should be fixed`; `1 nit` or `N nits`. When the first
   two counts are zero the first part is `Nothing must be fixed`. Update its doc comment.
4. In the gallery, give the first `FindingRow` a code run in its title and its detail, and
   regenerate the gallery goldens on Linux.
5. Update `FindingRow`'s row in the design system (the title and sentence draw code and
   bold). In the transcripts spec, add the heading's other form beside its example.
6. Tests: `code and bold are drawn without their markers` and `a marker inside code is
   text` in `finding_row_test.dart` (assert the plain text and the code run's family). In
   `factory_job_test.dart` replace `1 must be fixed · 1 nit` with `1 blocking · 1 nit`, and
   add `1 blocking · 2 should be fixed · 1 nit` and `1 should be fixed`.

**Verify.** `cd app && flutter test test/kit/finding_row_test.dart test/model/factory_job_test.dart test/ui/thread/reading_test.dart test/gallery_test.dart`
passes.

## Task 4: The stopped stage and the linked value

**Goal.** L5 and L6.

**Files.** `lib/src/ui/now/now_detail.dart`, `lib/src/ui/kit/property_list.dart`,
`test/ui/now/now_detail_test.dart`, `test/kit/property_list_test.dart`,
`docs/studio-flutter/design-system.md`.

**Steps.**
1. In `_propertyList` of `now_detail.dart`, for an entry whose `kind` is
   `NowGroupKind.stopped`, use `view?.stageName` where the others use `view?.stageWords`.
   `entry.round` still comes first.
2. In `_PropertyRow`, wrap the `Press` of a linked value in an `Align` with
   `alignment: Alignment.centerLeft` and `heightFactor: 1`. `Press` centres its child in
   the tight width `Expanded` gives it; loose constraints let it take its own width. When
   the value is linked and `MediaQuery.sizeOf(context).width < Layout.narrow`, the row's
   `crossAxisAlignment` is `center`, because the target is 44 there; otherwise it stays
   `start`.
3. Add to `PropertyList`'s row in the design system: a linked value starts at the value
   column, and on the narrow layout its label is centred on the 44 target.
4. Tests: `a stopped item's stage names the stage alone`; `a linked value starts at the
   value column`, comparing the left edge of a linked and a plain value at 390 and 1440;
   `a linked value is centred on its label on a phone`, comparing the two centres' `dy`
   within one pixel, with a target of at least `Sizes.touch`.

**Verify.** `cd app && flutter test test/ui/now test/kit/property_list_test.dart test/ui/factory`
passes.

## Task 5: One New in the shell

**Goal.** L7.

**Files.** `lib/src/ui/shell/shell.dart`, `test/ui/shell_test.dart`,
`test/ui/shell/keys_test.dart`, `test/ui/shell/new_work_test.dart`,
`docs/studio-flutter/design-system.md`.

**Steps.**
1. In `_bar`, the place-level `newMenu` is added only when
   `(narrow || widget.place.kind == PlaceKind.settings)` holds as well as the two present
   conditions. `narrow` is the local already computed there.
2. Update the comment above `hasOwnNew`, and the design system's paragraph "The shell's bar
   appends the place-level `New` only when", to the rule in L7.
3. The present tests that look for the bar's `New` at a wide width look for the sidebar's
   instead. Add `a wide page has one New, in the sidebar` (Pull requests at 1440: one
   control with the tooltip `New`, not inside the `TopBar`), `a phone page keeps the bar's
   New` (390), and `Settings keeps the bar's New` (1440).

**Verify.** `cd app && flutter test test/ui/shell_test.dart test/ui/shell test/tooltips_test.dart`
passes.

## Final verification

```bash
cd app
dart format --output=none --set-exit-if-changed lib test
flutter analyze
flutter test
flutter build web --wasm --web-content-hash --base-href / --no-web-resources-cdn --output build/studio-live-fixes
```

All pass. Then render `scripts/ui-shots.sh` for the start page, a thread on an external
agent, a finished review, Now with a stopped item, and a work item, with
`UI_SHOTS_WIDTHS=390,1440`, and check each picture against the spec.

**Integration note.** PR #750 also edits `thread_composer.dart` and
`agent_options_model.dart`, for conversations on Marshal's own agent. Whichever merges
second keeps `chipLabel` for both kinds of conversation.
