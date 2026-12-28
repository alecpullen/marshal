# A conversation always says what is happening: plan

**Goal:** a person can always see that their message was sent and what the agent is doing.
**Spec:** `docs/thread-progress/feature-spec.md`
**Factory key:** `thread-progress`
**Needs:** `thread-unsent-text` (it changes `talk_page.dart`, `composer_model.dart` and `thread_view_state.dart` first)
**Base commit:** `788d434059963886323be1f7bdbf199576a44de0`, plus the pull request of `thread-unsent-text`
**Non-goals:** no daemon or wire change; no change to how thinking's text is drawn; no word-by-word streaming; no change to the scrolling and following rules in `transcript.dart`; factory workers', parked and subagents' transcripts keep what they draw.

**Assumptions, verified at the base:**

- `PendingMessage` (`app/lib/src/ui/kit/turn_prompt.dart`) draws its `slow` words after a one-second timer. Its callers are `transcript.dart`, `talk_unsent.dart`, `talk_page.dart` (`_FirstMessage`) and the gallery.
- `Transcript` draws `_pending()` and then `widget.tail` in the last row's column, and again in `_asksAlone` when there are no rows. Nothing says what runs between steps.
- `readingLayout` (`app/lib/src/model/transcript_reading.dart`) lists the running calls of the current step in `inProgress`: inside the current entry when `answerFirst`, as rows of their own otherwise.
- `StackStore.connecting` is already said above the message box by `ReconnectingLine`.
- `WireRunning.startedAt` and `WireThinking.startedAt` carry starts in milliseconds; the live thinking node's id is `think:live`. A step has no start for the wait after its last call.
- `ThreadComposer` (`app/lib/src/ui/thread/thread_composer.dart`) passes `onSend` whenever the model takes messages, with an empty field too.
- The gallery is `app/lib/src/ui/gallery/gallery.dart`; kit tests are in `app/test/kit/`.

Read `docs/studio-flutter/design-system.md` before any file under `app/lib/src/ui/`. Commit each task with the subject `thread-progress: task N — <title>` and the trailer `Plan-step: N`.

## Contracts

```dart
// app/lib/src/model/turn_progress.dart

/// What an agent is doing, as the status line says it.
enum ProgressKind {
  reconnecting,
  running,
  thinking,
  writing,
  starting,
  waiting,
  working,
}

/// One thing an agent is doing now.
@immutable
class TurnProgress {
  const TurnProgress(
    this.kind,
    this.words, {
    this.key = '',
    this.startedAt,
    this.detail,
  });

  final ProgressKind kind;

  /// The words of the line, with no time in them.
  final String words;

  /// What tells one call or thought from the next of the same kind.
  final String key;

  /// When it began, where the daemon or the send says so; null when unknown.
  final DateTime? startedAt;

  /// The running call's latest line of output, or null.
  final String? detail;
}

/// What the agent of [store] is doing, or null when there is nothing to say:
/// no turn runs, or it waits for the person.
///
/// [store] is null before the thread has a session. [running] is whether the
/// host says a turn runs. [outgoing] are the messages sent from here that the
/// transcript does not hold yet; one that was taken counts as a turn about to
/// start. [asking] is whether a question waits for the person. [connected] is
/// whether the host answers. [external] is whether the agent is not Marshal's
/// own.
TurnProgress? turnProgress(
  StackStore? store, {
  required bool running,
  List<Outgoing> outgoing = const [],
  bool asking = false,
  bool connected = true,
  bool external = false,
});

/// When the thing being done began, and whether the wait has grown long.
///
/// It holds what this page has seen: a start is known when [TurnProgress] says
/// it, or when the page saw one thing change into another.
class ProgressClock {
  /// How long a wait goes without news before it is called slow.
  static const slowAfter = Duration(seconds: 30);

  /// Takes what is being done at [at]. [rev] is the store's revision: a new
  /// one is news.
  void take(TurnProgress? progress, {required int rev, required DateTime at});

  /// When the current thing began, or null when that is not known.
  DateTime? get since;

  /// Whether the model has said nothing for [slowAfter] while it is waited
  /// for. Only [ProgressKind.waiting] is ever slow.
  bool slowAt(DateTime at);
}

/// The words of a wait that has grown long.
const slowModelWords =
    'Still waiting for the model. It is slower than usual';
```

```dart
// app/lib/src/ui/kit/status_line.dart

/// How the dot of a [StatusLine] reads.
enum StatusLineTone {
  /// Work is going on: the running dot, pulsing.
  busy,

  /// Nothing has been heard for a while: the idle dot, pulsing.
  quiet,

  /// Not connected: the failed dot, still.
  off,
}

/// The last line of a conversation while its agent works (design-system.md
/// §5): a dot, a few words and the time that has passed. The words crossfade
/// as they change; the line's place does not move.
class StatusLine extends StatefulWidget {
  const StatusLine(
    this.words, {
    super.key,
    this.since,
    this.now,
    this.tone = StatusLineTone.busy,
    this.detail,
    this.child,
  });

  final String words;

  /// When it began. Null draws no time.
  final DateTime? since;

  /// The clock, for a test. Null counts by itself, once a second.
  final DateTime? now;
  final StatusLineTone tone;

  /// The latest line of output, in mono, cut to one line.
  final String? detail;

  /// Drawn under the words, in their column.
  final Widget? child;
}

/// The words under a message sent from here: "Sending", then "Sent" with a
/// tick.
class SentMark extends StatelessWidget {
  const SentMark(this.words, {super.key, this.tick = false});
  final String words;
  final bool tick;
}
```

```dart
// app/lib/src/ui/kit/motion.dart

/// A row that has just come to the end of a conversation: it fades in and
/// rises by [rise] over `Motion.base`. It takes its full size from the first
/// frame, so nothing around it moves.
class Arrive extends StatefulWidget {
  const Arrive({
    super.key,
    required this.child,
    this.rise = Space.s8,
    this.onDone,
  });
  final Widget child;
  final double rise;

  /// Told once it is at rest; at once under Reduce Motion.
  final VoidCallback? onDone;
}
```

```dart
// app/lib/src/ui/thread/transcript.dart

/// What a conversation with a message box says about its agent. A transcript
/// without one passes null and draws no status line.
@immutable
class TranscriptProgress {
  const TranscriptProgress({
    this.connected = true,
    this.external = false,
    this.agentName = 'Marshal',
  });
  final bool connected;
  final bool external;

  /// Who reads a message added to running work.
  final String agentName;
}

// on Transcript
final TranscriptProgress? progress;
```

`readingLayout` gains `bool runningBelow = false`: when true, no entry stands for the current step's running calls, and the current entry's `ids` leave them out. A call `neverFolded` answers true for keeps its row.

`PendingMessage` loses `slow` and its timer, and gains `final bool tick` (default false), which draws the tick before `status`.

## Task 1: What the agent is doing, as data

**Goal:** a pure function says what the status line says.

**Files:** `app/lib/src/model/turn_progress.dart` (new), `app/test/model/turn_progress_test.dart` (new)

**Steps:**

1. Write `turnProgress`. The order is the contract; the first that holds answers:

   1. `asking` → null.
   2. Not `running`, and no `outgoing` that is `sending`, `sent` or `queued` and not a steer → null. A message still `sending` → null too: its own words say it.
   3. Not `connected` → `reconnecting`, "Reconnecting. Marshal keeps working" ("The agent keeps working" when `external`).
   4. `store` is null, or `store.status` is `StackStatus.loading` with no roots → `starting`, "Starting the agent", begun at the newest outgoing message's `at`.
   5. A running call in the last turn → `running`. The words are the call's verb, else its display name, then its subject, else its target, as the `LiveRow` in `transcript.dart` joins them today, with " and N more" when others run. Key: its call ID. Start: its `startedAt`. Detail: the last non-empty line of its output.
   6. The node `think:live` with text → `thinking`, "Thinking", begun at its `startedAt`.
   7. The last turn's last step is live, has non-blank narration and no children → `writing`, "Writing", keyed by the step.
   8. Otherwise `waiting`, "Waiting for the model", or `working`, "Working", when `external`.

   Read "the last turn" from `store.roots.last`, over its whole subtree, and ignore a subagent's own calls: only children of the turn's steps count.
2. Write `ProgressClock`. `take` compares kind and key with what it holds. The same thing keeps its start. A different one starts at `startedAt` when given, else at `at` when the clock held something before, else unknown. A null progress forgets everything. A change of `rev` or of the thing resets the time of the last news.

**Tests** in `turn_progress_test.dart`, with the store fixtures `transcript_reading_test.dart` uses:

- `nothing is said when no turn runs`
- `nothing is said while a question waits`
- `a message still being sent says nothing here`
- `a message that was taken starts the agent`: null store; the start is the message's time.
- `a lost connection never says thinking`: not connected, with a live thinking node.
- `the running call is named with its latest line`
- `several running calls are counted`: three calls give "and 2 more".
- `a subagent's call is not this agent's`
- `live thinking says thinking`
- `a step with words and no calls is writing`
- `between steps Marshal waits for the model and an outside agent works`
- `the clock keeps a start across news of the same thing`
- `a page opened in the middle knows no start until something changes`
- `thirty seconds without news is slow, and news ends it`
- `only waiting for the model is slow`: a call running for five minutes is not.

**Verify:** `cd app && flutter test test/model/turn_progress_test.dart` passes.

## Task 2: The kit's pieces

**Goal:** the design system has the status line, the sent mark and the arrival.

**Files:** `docs/studio-flutter/design-system.md`, `app/lib/src/ui/kit/status_line.dart` (new), `app/lib/src/ui/kit/motion.dart`, `app/lib/src/ui/kit/turn_prompt.dart`, `app/lib/src/ui/kit/kit.dart`, `app/lib/src/ui/gallery/gallery.dart`, `app/test/kit/status_line_test.dart` (new), `app/test/kit/motion_test.dart`, `app/test/kit/turn_prompt_test.dart`, `app/test/goldens/`

**Steps:**

1. In the design system's component table (§5) add `StatusLine` and `SentMark` from the comments above, and rewrite `PendingMessage`'s row: "Sending" from the first frame, "Sent" with a tick once it was taken, "Marshal will read this after the current step" for one added to running work. In the Motion table add two rows: "A row arrives at the end of a conversation | Fades in and rises a little, `base`; it takes its height at once | `Arrive`" and "The status line's words change | Crossfade, `fast` | `StatusLine`".
2. Where the document says row motion must not be used for a transcript, add: "A conversation uses `Arrive`, which moves no other row."
3. `StatusLine`: `Dot` for the mark (`Status.running`, `Status.idle` or `Status.failed`; pulsing except when `off`), the words in `small` tinted `muted` inside `FadeOnChange(on: words)`, then the time in `monoSmall` tinted `muted`. The words wrap; the time never shrinks or wraps. The time reads `12s`, then `1m 5s`, then `1h 5m`, from one public function `elapsedWords(Duration)` in this file. The timer runs only while `now` is null and `since` is set. The words are a live region for assistive technology; the time is excluded from semantics, so it is not read out every second.
4. `SentMark`: `small`, `muted`, `Glyphs`' check at `Sizes.iconInline` when `tick`.
5. `PendingMessage`: remove `slow`, `_timer` and `_late`. Draw a status that did not fail with `SentMark`; a failure keeps its present look.
6. `Arrive` in `motion.dart`, built as `Appear` is there: an opacity and a `Transform.translate`, never a size. Under Reduce Motion it is at rest from the first frame.
7. Show `StatusLine` in each tone, with a detail and without a time, and `SentMark` with and without its tick, in the gallery beside `LiveRow` and `PendingMessage`. Regenerate the gallery's goldens on Linux and look at them.

**Tests:**

- `status_line_test.dart`: `says its words and the time that passed`; `without a start there is no time`; `the time counts by itself`; `the time is not read out`; `long words wrap and the time stays whole at 320 wide`; `a lost connection's dot is still`.
- `status_line_test.dart`: `elapsed words`: 0, 59, 65 and 3,900 seconds.
- `motion_test.dart`: `an arriving row has its full height at once`; `under Reduce Motion an arriving row is at rest`.
- `turn_prompt_test.dart`: `sending is said from the first frame`; `a taken message says sent with a tick`. Remove the test of the one-second wait.

**Verify:** `cd app && flutter test test/kit test/gallery_test.dart test/design_rules_test.dart test/contrast_test.dart` passes.

## Task 3: The transcript draws it

**Goal:** every conversation with a message box shows the sent mark, the status line and arriving rows.

**Files:** `app/lib/src/model/transcript_reading.dart`, `app/lib/src/ui/thread/transcript.dart`, `app/test/model/transcript_reading_test.dart`, `app/test/ui/thread/progress_test.dart` (new), `app/test/ui/thread/transcript_test.dart`, `app/test/ui/thread/feel_test.dart`

**Steps:**

1. Add `runningBelow` to `readingLayout`, and pass it as `widget.progress != null` from both calls in `_layout`.
2. Add `Transcript.progress`. Keep one `ProgressClock` in the state, fed in `_recompute` and `didUpdateWidget` with `turnProgress(...)`: `running` is `widget.running ?? false`, `asking` is whether `widget.asks` is not empty, `outgoing` is `view.outgoing`.
3. Draw the line with one method, `Widget? _statusLine()`, null without `progress` or with nothing to say. It goes last, **after** `widget.tail`: in the last row's column, and as the last item of `_asksAlone`, whose `itemCount` gains one. Tone: `off` when reconnecting, `quiet` when slow, else `busy`. Slow uses `slowModelWords`. Give it a constant key, so its words fade rather than the line being built again. A timer set for the moment the wait becomes slow redraws it; cancel it in `dispose`.
4. `_pending()`: `sending` says "Sending"; `sent` says "Sent" with a tick; `queued` keeps its words. A steer that is `sent`, and each of `_waitingAlone` while the session is not idle, say "`<agentName>` will read this after the current step". Without `progress` the name is "The agent".
5. In `_settleOutgoing`, keep the node ID of each message that arrived with its last words ("Sent", or "Read" for a steer). Under that prompt's row draw `Disclose(open: false)` over the `SentMark`, so it closes at `Motion.base`, and forget the ID when it has closed.
6. Wrap a new pending message in `Arrive(rise: Space.s24)`. Wrap an entry in `Arrive` when all of these hold: its ID was not among the entries of the last layout; the view was following; the store's generation is the one of the last layout; it is not the first layout; at most three entries are new. Keep the arriving IDs in a set until `onDone`, so a row the list builds again does not arrive twice. The entry that takes the place of a pending message does not arrive.
7. `_liveHeadline` answers the status line's words when there are any.

Do not touch `_followSoon`, `_onScrollNotification`, `_endHold` or `_splitOf`.

**Tests:**

- `transcript_reading_test.dart`: `the running call has no row when it is said below`, for the chat and for the log; `a call that is never folded keeps its row`.
- `progress_test.dart`: `sending is said at once and sent once it was taken`; `the mark closes when the message arrives, and the prompt does not move`: compare the prompt's top before and after; `there is a status line from sent until the answer`: step a fixture through taken, starting, waiting, thinking, a call and the answer, and expect exactly one `StatusLine` each time and none at the end; `the status line comes after the cards`; `a question hides it`; `a steer says who will read it, then read`; `a wait of thirty seconds says so`; `rows present at the first load do not arrive`; `a row that comes while reading earlier ones does not arrive`; `a transcript without a message box draws no status line`; `under Reduce Motion nothing animates`.
- Update the three expectations of "Waiting for the current step" in `feel_test.dart` and `transcript_test.dart`.

**Verify:** `cd app && flutter test test/model/transcript_reading_test.dart test/ui/thread` passes.

## Task 4: The pages pass what they know, and Send waits for words

**Goal:** threads, Factory watch and agent conversations use it.

**Files:** `app/lib/src/ui/marshal/talk_page.dart`, `app/lib/src/ui/marshal/marshal_place.dart`, `app/lib/src/ui/thread/thread_screen.dart`, `app/lib/src/ui/thread/thread_composer.dart`, `app/test/ui/talk/unsent_test.dart`, `app/test/ui/marshal_place_test.dart`, `app/test/ui/thread/composer_test.dart`

**Steps:**

1. `talk_page.dart`: pass `TranscriptProgress(connected: _live(host), external: (thread.runner ?? '').isNotEmpty, agentName: the runner's name or 'Marshal')`. In `_FirstMessage`, and where the store is still null while the thread works, draw a `StatusLine` from `turnProgress(null, …)` under the message.
2. `marshal_place.dart`: pass it for Factory watch, with the host's liveness and `running` as the watch reports its turn. `earlier_conversation.dart` passes nothing.
3. `thread_screen.dart`: pass it when `widget.child == null`, with the host's liveness and the agent's title.
4. `thread_composer.dart`: `onSend` is null unless the field has non-blank text, the model has attachments or mentions, or there are `quotes`. Listen to the text controller for it. Enter with nothing to send does nothing, as now.

**Tests:**

- `unsent_test.dart`: `a new thread says it is starting under the first message`; `a thread whose host is away says reconnecting`.
- `marshal_place_test.dart`: `Factory watch says what it is doing while it works`.
- `composer_test.dart`: `Send is off with nothing to send`; `an attachment alone can be sent`; `Send turns on with the first letter`.

**Verify:** `cd app && flutter test test/ui/talk test/ui/marshal_place_test.dart test/ui/thread test/states_test.dart test/tooltips_test.dart` passes.

## Final verification

Run these separately, since each is slow:

- `cd app && dart format --output=none --set-exit-if-changed lib test`
- `cd app && flutter analyze`
- `cd app && flutter test --exclude-tags browser`
- `scripts/ui-shots.sh` for the thread's working, first message, failed and phone cases, in light and dark. Look at each: exactly one status line, last on the page, and nothing cut.

**Integration:** only the Studio's build changes. `thread-thinking` builds on `StatusLine.child` and `ProgressKind.thinking`.
