# Studio: pages keep their shape while they load: plan

- **Goal:** an agent's page is complete from its first frame, and every loading placeholder has the shape of what it stands for.
- **Spec:** `docs/studio-loading-screens/feature-spec.md` (L1–L6)
- **Base commit:** `f54abe1e4` on `main`. Every anchor below was checked there. This item also needs "Studio: finish the Order page and the Picture review sheet" (#856), which edits other kit files, the design system and the gallery goldens. Start from a branch that has it.
- **Non-goals:** daemon changes, new requests, any change to `app/lib/src/ui/settings/inference_section.dart` or `app/lib/src/ui/kit/inference_panel.dart`, animation.
- **Assumptions:** line numbers are from the base commit and may have moved a little; the quoted text finds the place.

Read `docs/studio-flutter/design-system.md` before changing anything under
`app/lib/src/ui/`. Use only the kit and `tokens.dart`; write no other number or
colour. A kit change edits the matching row of that document's §5 table in the
same commit. Do not change `design_rules_test.dart` or any other rule test.

## Contracts

In `app/lib/src/ui/kit/state_message.dart`:

```dart
/// What a loading placeholder stands for, which is the shape it is drawn in
/// (design-system.md §7). Every shape is still.
enum LoadingShape {
  /// Ragged lines of text: the default.
  lines,

  /// A list: a dot, a title over a shorter line, and a pill's outline at the
  /// right end, with a hairline between rows.
  rows,

  /// A diff: bordered file cards, a filled header over lines that each start
  /// with a short bar for the line number.
  changes,

  /// Settings: a name over a line of explanation, with a control's outline at
  /// the right end, a field and a switch in turn.
  fields,

  /// A conversation: a short heading bar, then lines of text, twice.
  conversation,

  /// A worker's transcript: a short heading bar, a task card, a second heading
  /// bar, then steps with a short bar at the right end of each.
  task,
}
```

`StateMessage.loading` gains one optional named parameter, and `StateMessage` the
field behind it, which every other constructor sets to `LoadingShape.lines`:

```dart
const StateMessage.loading({super.key, this.lines = 3, this.shape = LoadingShape.lines})

/// The shape a loading placeholder is drawn in. [lines] then counts what the
/// shape repeats: rows, files, settings or steps.
final LoadingShape shape;
```

In a new file, `app/lib/src/ui/kit/loading_shapes.dart`, not exported by
`kit.dart`:

```dart
/// Draws [shape] with [count] of what it repeats, for [StateMessage.loading].
/// It takes the width it is given and its own height; in a space that is too
/// short it is cut off at the bottom and never overflows.
class LoadingPlaceholder extends StatelessWidget {
  const LoadingPlaceholder({super.key, required this.shape, required this.count});
  final LoadingShape shape;
  final int count;
}
```

In `app/lib/src/model/stack_store.dart`, on `StackStore`:

```dart
/// Whether the session cannot be written to yet: nothing of it has been read
/// since this store was started. False for a seeded store, which follows no
/// session, and false once a read has answered or failed, so a failure never
/// keeps a person from trying to send.
bool get connecting => _openEvents != null && _status == StackStatus.loading;
```

In `app/lib/src/ui/thread/thread_composer.dart`, on `ThreadComposer`:

```dart
/// The transcript this composer writes under. While it is connecting, the
/// field takes text, Send is off and Stop is not drawn. Null never blocks.
final StackStore? connection;
```

In `app/lib/src/ui/kit/composer.dart`, a changed meaning and no new signature:
`sendBlocked` is the words said for a Send that is off, in every composer and
not only a talk's. It is the button's tooltip as well as its semantic label.

In `app/lib/src/ui/floor/parked_transcript_body.dart`, on `ParkedTranscriptBody`:

```dart
/// Whether the item's record says the worker is working. While the first read
/// is still running the body then draws [live] rather than placeholders.
final bool recordedLive;
```

It is optional and false by default.

## Task 1: placeholders have shapes

**Goal:** the kit can draw each of the six shapes.

**Files:** `app/lib/src/ui/kit/state_message.dart`, `app/lib/src/ui/kit/loading_shapes.dart`, `app/lib/src/ui/gallery/gallery.dart`, `docs/studio-flutter/design-system.md`, `app/test/kit/state_message_test.dart`, `app/test/goldens/`

**Steps:**

1. Add `LoadingShape`, the parameter and the field as declared. In `build`, the `StateKind.loading` case keeps its `Semantics(label: 'Loading')` and its present drawing for `LoadingShape.lines`. For every other shape its child is `LoadingPlaceholder(shape: shape, count: lines)`.
2. Write `LoadingPlaceholder`. Every bar is a `Container` in `e.border` with `Radii.bar`: `Space.s8` high for a title or a line, `Space.s6` high for the smaller line beside or under it. Bar widths are fractions of the space (`FractionallySizedBox`), taken from a short fixed list by index so neighbouring rows differ. Nothing is random.
3. Outlines are a `Sizes.border` line in `e.border` with no fill: a pill's is `Sizes.track` + `Space.s4` high with `Radii.full`; a field's and a button's are `Sizes.control` high with `Radii.control`. A card has a `Sizes.border` line in `e.border` and `Radii.panel`; the task card and a file's header are filled with `e.surface`.
4. The `task` shape's card holds a title bar, a shorter bar under it, and four button outlines in a `Wrap`, so a phone gets two rows of them as in picture 3. `count` is its number of steps. `conversation` draws `count` lines under each of its two headings. `changes` draws `count` files of five, then three, then five lines.
5. Wrap every new shape in a `SingleChildScrollView` with `NeverScrollableScrollPhysics` and `primary: false`, and in `ExcludeSemantics`. That is what cuts a tall shape off in a short space instead of overflowing it.
6. In `gallery.dart`, beside `const StateMessage.loading()` (about line 2508), show each new shape.
7. In the design system, extend the `StateMessage` row of the §5 table with the shapes, and the *Loading* item of §7 with: a page keeps its own title, tabs and controls while it loads; the placeholder takes the shape of what is coming; it never replaces content already shown.
8. Update the gallery goldens on Linux.

**Tests**, in `app/test/kit/state_message_test.dart`:

- `each shape says Loading and nothing else`: for every `LoadingShape`, one `Loading` semantics label, no `Text`, no running animation.
- `each shape fits a short space`: for every shape with `lines: 8`, in a box 320 wide and 60 high, no exception.
- `each shape fits a list`: for every shape, as the child of a `ListView`, no exception.
- `lines stay as they were`: the existing test `loading: quiet placeholder lines, no spinner` passes unchanged.

**Verify:** `cd app && flutter test test/kit/state_message_test.dart test/gallery_test.dart test/design_rules_test.dart test/contrast_test.dart` passes.

**Commit:** `studio-loading-screens: task 1 — placeholders have shapes`, with the trailer `Plan-step: 1`.

## Task 2: each page uses its shape

**Goal:** lists, diffs and settings load in their own shape.

**Files:** the files named below, under `app/lib/src/ui/`

**Steps:** add `shape:` to the existing `StateMessage.loading` calls at these places. Keep each call's `lines` unless a number is given here. Change nothing else, and leave every call not named here as it is.

1. `LoadingShape.rows`: `pulls/pulls_place.dart` (`_stateMessage`), `now/now_place.dart` (`_stateMessage`), `floor/floor_screen.dart` (`_stateMessage`), `floor/floor_queue.dart`, `floor/floor_timeline.dart`, `sections/section_page.dart` (both), `library/sessions_tab.dart` (both), `library/preferences_section.dart` (both), `library/suggestions_section.dart` (the two that set `body`), `library/mcp_tab.dart`, `marshal/talk_list.dart`, `marshal/backlog_picker.dart` (the one under `model.unread`), `project/backlog_tab.dart` (both), `settings/agent_registry_sheet.dart` (both), `settings/builds_view.dart`, `factory/checks_tab.dart`, and in `inspector/files_tab.dart` the state fixture's and the file list's, which are the first two of its four calls.
2. `LoadingShape.changes` with `lines: 2`: `inspector/changes_tab.dart` (both).
3. `LoadingShape.fields`: `project/defaults_tab.dart` (all three), `settings/factory_section.dart` (the first two; the review statistics keep lines), `settings/agent_accounts_page.dart`, `settings/host_grants_block.dart` (both), `settings/hosts_section.dart`.

**Tests**, in `app/test/states_test.dart`:

- `lists, diffs and settings load in their own shape`: pump the loading state of the screen cases for Pull requests, a thread inspector's Changes tab and a project's Defaults, and expect a `StateMessage` whose `shape` is `rows`, `changes` and `fields`. Find the cases by name in `app/test/support/screens.dart`.

**Verify:** `cd app && flutter test test/states_test.dart test/ui/floor test/ui/now test/ui/settings test/ui/thread/inspector_tabs_test.dart` passes. Run `flutter analyze` in `app`.

**Commit:** `studio-loading-screens: task 2 — pages load in their own shape`, with the trailer `Plan-step: 2`.

## Task 3: Send is off while a conversation connects

**Goal:** a composer can be on screen before its session is ready.

**Files:** `app/lib/src/model/stack_store.dart`, `app/lib/src/ui/kit/composer.dart`, `app/lib/src/ui/thread/thread_composer.dart`, `app/lib/src/ui/places/thread_place.dart`, `app/lib/src/ui/marshal/talk_page.dart`, `docs/studio-flutter/design-system.md`, `app/test/model/stack_store_test.dart`, `app/test/ui/thread/composer_test.dart`

**Steps:**

1. Add `StackStore.connecting` as declared.
2. In the kit's `Composer._sendTip`, the message is `sendBlocked` when it is set, and otherwise the words it has. Give the non-talk `Btn.primary` the same `semanticLabel` rule the talk one has. State the rule in the `Composer` row of the design system's §5 table.
3. Add `ThreadComposer.connection`. The `AnimatedBuilder` that builds the field also listens to it when it is not null. With `connecting` true: pass `onSend: null`, `onStop: null` and `sendBlocked: 'Connecting to the agent…'`.
4. In `_ThreadComposerState._send`, return first thing when `widget.connection?.connecting ?? false`. The menu's `onSuggestionChoose` also calls `_send`, so the guard belongs in it and not at the button alone. The draft is not touched.
5. In `thread_place.dart`, where `ThreadComposer(` is built, pass `connection: _store`. In `talk_page.dart`, where `ThreadComposer(` is built, pass `connection: _store`.

**Tests:**

- `stack_store_test.dart`, `a store is connecting until its first read ends`: true after `start()` with a fetch in flight; false after it answers; false after it fails; false for `StackStore.seeded`.
- `composer_test.dart`, `typing works and sending waits while connecting`: with a store whose fetch has not answered, entered text stays in the field, pressing Enter posts nothing and keeps the text, and no *Stop* is drawn for a running model; once the fetch answers, Enter sends it.
- `composer_test.dart`, `choosing from an empty menu does not send while connecting`: with `/` typed, a commands list that failed and a connecting store, Enter posts nothing.

**Verify:** `cd app && flutter test test/model/stack_store_test.dart test/ui/thread/composer_test.dart test/ui/thread/commands_test.dart test/ui/talk` passes.

**Commit:** `studio-loading-screens: task 3 — Send waits for the connection`, with the trailer `Plan-step: 3`.

## Task 4: an agent's page keeps its bar and its message box

**Goal:** only the transcript's area is a placeholder.

**Files:** `app/lib/src/ui/thread/thread_screen.dart`, `app/lib/src/ui/marshal/talk_page.dart`, `app/test/ui/thread/transcript_test.dart`, `app/test/support/screens.dart`

**Steps:**

1. In `_ThreadScreenState._thread`, remove the four early returns for `StackStatus.loading`, `unsupported`, `error` and `gone`, so the header column is always built. Move the last three messages, words and actions unchanged, into a new private method `Widget? _refusal(StackStore store)`, null for `loading` and `ready`.
2. In `_thread`, the last child is `Expanded(child: _refusal(store) ?? _body(context, store))`. Give the message the padding `EdgeInsets.all(Layout.pageSide)` and align it to the top.
3. Give `_thread` a named parameter `bool loading = false`, and let `loading || store.status == StackStatus.loading` decide in `_conversation`: the `Expanded` holds the placeholder, `_progressStrip` is not drawn, and the pull request head, the budget banner and `_composer()` are drawn as they are.
4. The placeholder is `StateMessage.loading(lines: 4, shape: …)`: `LoadingShape.task` when `widget.emptyMessage != null`, which is how a worker's page builds this screen, and `LoadingShape.conversation` otherwise. Center it in `Layout.reading` with `Layout.pageSide` at the sides, exactly as `_composer` places the message box, so its left edge is the transcript's.
5. Before that test on the status, keep the present rule that something waiting on the person is drawn: when `_hasVisibleAsks` is true the `Transcript` is drawn, loading or not.
6. In `_inspectorBodyFor`, the Overview tab draws `StateMessage.loading(shape: LoadingShape.rows)` while the store is loading, so it never says there is no plan before one has been read.
7. In `_stateOnly`, the `StateKind.loading` case calls `_thread(context, loading: true)`, so the fixture draws what a person sees.
8. In `talk_page.dart`, the `opening` placeholder, the one for a thread that is working with no session yet, and the one for a thread not listed yet use `LoadingShape.conversation`. The one in the new-thread page's notes keeps lines.

**Tests**, in `app/test/ui/thread/transcript_test.dart`:

- `an agent opening keeps its bar and its message box`: with a fetch in flight, the title, the *More actions* button and the `Composer` are on screen, and a `StateMessage` with shape `conversation`.
- `nothing moves when the transcript arrives`: at 1280 by 900 and at 390 by 844, the top left corners of the title and of the `Composer` are equal before and after the fetch answers.
- `an ask shows while the transcript is read`: with a fetch in flight and one waiting ask, the ask is drawn.
- `a transcript that cannot be read keeps the title`: with a failing fetch, the title and *Try again* are both on screen; the same for a closed session and *Reopen*.
- Tests that expected a bare message now also find the title. Change only what they count.

**Verify:** `cd app && flutter test test/ui/thread test/ui/talk test/states_test.dart` passes.

**Commit:** `studio-loading-screens: task 4 — the bar and the message box stay`, with the trailer `Plan-step: 4`.

## Task 5: a working worker opens as one

**Goal:** a worker's page does not wait for a first answer to draw its bar.

**Files:** `app/lib/src/ui/floor/worker_page.dart`, `app/lib/src/ui/floor/parked_transcript_body.dart`, `app/test/ui/marshal_worker_test.dart`, `app/test/ui/factory/worker_open_test.dart`

**Steps:**

1. In `ParkedTranscriptBody`, add `recordedLive`. The `ParkedTranscriptStatus.loading` case returns `widget.live()` when it is true, and otherwise a `StateMessage.loading(lines: 4, shape: LoadingShape.task)` in the padding it has. `initState` still calls `load()`, so the daemon's answer decides from then on.
2. In `WorkerPage.build`, compute `recordedLive` from the follower's record: `record != null && recordedStateOf(record) == WorkerState.working && live != null`. `isLive` becomes true when the store says live, or when it is loading and `recordedLive` is true. Pass `recordedLive` to the body.
3. Both cases of the body's `switch` return `widget.live()` at the same place in the tree, so the conversation built while loading is the one that stays when the answer is `live`. Do not put a key or a wrapper on one of them.

**Tests**, in `app/test/ui/marshal_worker_test.dart`:

- `a working worker opens as a conversation at once`: with the transcript read in flight and a record that is working, the live builder's widget is drawn.
- `the same conversation stays when the daemon answers`: the live builder's `State` object is the same before and after the read answers `live`.
- `a worker that turns out to be parked shows its saved transcript`: the record is working, the read answers `parked`, and the parked marker and the saved rows are drawn.
- `a parked worker waits with a task's shape`: the record is parked and the read is in flight: a `StateMessage` with shape `task`, under the worker's name.

**Verify:** `cd app && flutter test test/ui/marshal_worker_test.dart test/ui/factory/worker_open_test.dart test/ui/floor test/ui/shell_test.dart` passes.

**Commit:** `studio-loading-screens: task 5 — a working worker opens as one`, with the trailer `Plan-step: 5`.

## Task 6: one way back on a phone, and room for the title

**Goal:** a phone's conversation page has one Back and a title that can be read.

**Files:** `app/lib/src/ui/shell/shell.dart`, `app/lib/src/ui/floor/worker_page.dart`, `docs/studio-flutter/design-system.md`, `app/test/ui/shell/phone_shell_test.dart`

**Steps:**

1. In `shell.dart`, `_workerPlace` draws the `Align` with the `BackLink` only when `MediaQuery.sizeOf(context).width >= Layout.narrow`. Keep the `Column` and the `Expanded` page as they are.
2. Add a private getter `bool get _onConversation`: the place is a `PlaceKind.thread`, or a `PlaceKind.marshal` whose `talk` is not null.
3. In `_bar`, in the phone's part, `search` is null and the `NewButton` is left out when `_onConversation` is true, as they already are when `within` is not null.
4. In the `GaugeScope` this file builds, pass `iconOnly: !large && _onConversation` to `InferenceButton`.
5. A worker that is not running has no bar of its own on a phone, and the row it relied on has gone. In `WorkerPage`, when `onBack` is null, the window is narrow and `TopBarScope.maybeOf(context)` is not null, `_header` answers `scope.bar(title: …, subtitle: storedStateWord(record), extras: [the Dot])` with the title text it draws now. Otherwise it draws what it draws now.
6. In the design system, where §10 describes the phone's `TopBar`, say that a conversation's page has Back, its title and the gauge's icon on the first row, and that a page has one way back.

**Tests**, in `app/test/ui/shell/phone_shell_test.dart`, at 390 by 844:

- `a worker's page has one way back`: for a running worker and for a parked one, no `BackLink` and exactly one control with the tooltip *Back*.
- `Back from a worker returns to the page it was opened from`: opened from its work item it returns to the item; opened from Agents it returns to Agents.
- `a conversation's bar leaves room for its title`: no *Search* and no *New* control, and the title's text box is at least half the window wide with a provider at 93%.
- `a wide window keeps the row with the item's name`: at 1280 wide the `BackLink` is drawn.
- Existing tests that tapped the `BackLink` on a phone worker's page tap *Back* instead. `BackLink`s of other pages are not affected.

**Verify:** `cd app && flutter test test/ui/shell test/ui/shell_test.dart test/ui/needs_you_test.dart test/ui/factory` passes.

**Commit:** `studio-loading-screens: task 6 — one way back on a phone`, with the trailer `Plan-step: 6`.

## Final verification

1. In `app/`: `flutter analyze`, `dart format --set-exit-if-changed .`, and the whole suite, `flutter test --exclude-tags browser`.
2. `scripts/test.sh` at the repository root.
3. Render and look at the loading state of an agent's page, of a worker's page and of a Marshal thread, at both widths and in both themes: `scripts/ui-shots.sh --review "<screen case name>"` with the names in `app/test/support/screens.dart`. Compare them with pictures 1, 3 and 4.

## Integration note

`docs/transcript-opens-fast/` builds on this: it widens `StackStore.connecting`
to a conversation whose saved messages are shown while it reconnects. Nothing
here changes what the Studio asks the daemon for, so an older daemon needs
nothing.
