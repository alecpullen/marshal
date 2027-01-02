# Marshal page 3: the Factory watch box

**Goal:** the box above the threads shows Factory watch's news and question, and takes a message.
**Spec:** `docs/marshal-page/feature-spec.md`, P6 to P8
**Factory key:** `marshal-page-3`
**Needs:** `marshal-page-1`, `marshal-page-2`
**Base commit:** `7deb48668b4c18d0255c7199e4d7c23ce2f33b33`
**Non-goals:** the threads' own rows; Factory watch's page; files, models or modes in the box's message field.

**Approved pictures:** `watch-open-wide`, `watch-answered-wide`, `watch-open-dark`, `watch-open-phone`, `list-phone`. Build the box as they show it, with the kit's colours and sizes. The top bar and the names in them are examples.

**From the items it needs:** `MarshalUpdate.text` is what Marshal wrote about an update, `""` while its turn runs. `MarshalWatching.reply` is `MarshalReply{requestID, text, at}`, the answer to the person's newest message.

**Assumptions, verified at the base:**

- `TalkList` (`app/lib/src/ui/marshal/talk_list.dart`) draws the box as a `TalkRow` with `card: true`, and `_watchLine` words it.
- `MarshalWatchModel` (`app/lib/src/model/marshal_watch_model.dart`) reads the watch, serves each decision as a `MarshalDecisionView`, and answers one with `answer(decisionId, optionId)`. `MarshalWatchRoutes.forClient` builds its routes.
- `ThreadsModel.watchAsk(host)` is a request Factory watch's own session waits on, such as a permission.
- `BridgeClient.prompt` starts a turn, and `steer` adds to a running one. A prompt to a session that runs a turn is refused with status 409.

Commit each task with the subject `marshal-page-3: task N — <title>` and the trailer `Plan-step: N`.

## Contracts

```dart
// app/lib/src/model/watch_box_model.dart (new)

/// One update as the box lists it.
typedef WatchUpdateLine = ({DateTime at, String text});

/// The Factory watch box of one host: its news, its question and one message.
class WatchBoxModel extends ChangeNotifier {
  WatchBoxModel({
    required MarshalWatchModel watch,
    required Future<void> Function(String sessionId, PromptRequest request) prompt,
    required Future<void> Function(String sessionId, SteerRequest request) steer,
    String? Function(String key)? read,
    void Function(String key, String value)? write,
  });

  /// Whether the box is open. Kept on this device for each host.
  bool get open;
  void toggle();

  /// The newest three updates that have words, newest first.
  List<WatchUpdateLine> get updates;

  /// The oldest open decision, or null.
  MarshalDecisionView? get question;
  Future<void> answer(String optionId);

  /// The unsent message. It outlives the page.
  String draft;

  /// The message on its way or answered last, or null, and its answer once
  /// there is one.
  String? get sent;
  String? get reply;

  /// Whether a send is out, and why the last one failed.
  bool get sending;
  String? get failure;
  Future<void> send();
}

// app/lib/src/ui/kit/watch_box.dart (new, exported by kit.dart)

/// The box above a list that opens in place: a mark, a title, up to two lines,
/// and an arrow. [child] is drawn under them while [open].
class WatchBox extends StatelessWidget {
  const WatchBox({
    super.key,
    required this.title,
    required this.line,
    this.question,
    required this.open,
    required this.onToggle,
    required this.onTap,
    this.selected = false,
    this.child,
  });
}
```

`TalkDesk` gains `WatchBoxModel watchBox(String host)`, one for each host, disposed with the desk.

## Task 1: The model

**Goal:** the box's state and its message live outside the page.
**Files:** `app/lib/src/model/watch_box_model.dart`, `app/lib/src/model/talk_desk.dart`, `app/test/model/watch_box_model_test.dart`.

**Steps:**

1. Build it on a `MarshalWatchModel`. It opens closed on a device that has no choice stored.
2. `send` posts the trimmed draft with a new request id to the session of the watch's own task. On a refusal with status 409 it sends the same words as a steer. An accepted message clears the draft and becomes `sent`. A failed one keeps the draft and sets `failure` in the words of `describeFailure`.
3. `reply` is the watch's reply when its request id is the sent one. For a steer it is the next update's text, because the running turn answers it.
4. With no session, `send` fails with "Factory watch is not running."

**Tests:** three updates out of five, with an update without words left out; answering a decision; a message and its reply; a reply to an older message is not shown; a busy session is steered; a failed send keeps the draft; open and closed are remembered.

**Verify:** `cd app && flutter test test/model/watch_box_model_test.dart test/boundary_test.dart`

## Task 2: The kit's box

**Goal:** the design system has the piece before a screen uses it.
**Files:** `docs/studio-flutter/design-system.md`, `app/lib/src/ui/kit/watch_box.dart`, `app/lib/src/ui/kit/kit.dart`, `app/lib/src/ui/gallery/gallery.dart`, `app/test/kit/watch_box_test.dart`, `app/test/goldens/gallery_light.png`, `app/test/goldens/gallery_dark.png`.

**Steps:**

1. Add a row for `WatchBox` to the kit table, and a section in §10 that says: the border is `attention` while there is a question and `border` otherwise; the title and the arrow are two controls, each 44 high on a phone; the arrow's tooltip is "Show updates" or "Hide updates"; it opens with the motion of `row_motion.dart`, and at once under reduced motion.
2. Build it on `Surface` and `Press`. Draw it in the gallery closed, closed with a question, and open.
3. Regenerate the gallery goldens on Linux.

**Tests:** the title and the arrow act apart from each other; the arrow says whether it is open to a screen reader; a long line is cut and a long title never pushes the arrow out.

**Verify:** `cd app && flutter test test/kit/watch_box_test.dart test/gallery_test.dart test/contrast_test.dart`

## Task 3: The box in the list

**Goal:** Factory watch can be read, answered and written to from the list.
**Files:** `app/lib/src/ui/marshal/watch_card.dart` (new), `app/lib/src/ui/marshal/talk_list.dart`, `app/test/ui/talk/watch_card_test.dart`, `app/test/support/talk_screens.dart`.

**Steps:**

1. Replace the `TalkRow` of Factory watch by a `WatchCard`, which draws a `WatchBox` from the model.
2. Closed: the line is the newest update of the last hour as its time and its text, else today's `_watchLine`. Under it stands the question, in `attention`. For a `watchAsk` it reads "Needs your permission".
3. Open, from top to bottom: the question, its reason and one button for each answer, full width, the recommended one marked by its order alone; a hairline; the updates, each with its time in `monoSmall`; the message sent and its reply; the field *Ask, or say what to do* and *Send*. Parts with nothing to show are left out. With nothing at all it says "Nothing new yet."
4. An answer that opens a work item opens it and leaves the question. While an answer is out its button reads "Sending…". A refusal is drawn under the answers in `err`. A `watchAsk` offers *Open*, which opens the conversation.
5. Enter sends, and Shift and Enter makes a new line. The field stays one line until it needs more.
6. While the host does not answer, the box keeps what it has and its controls are disabled with the reason.
7. The updates' own Markdown is already gone. Draw them as plain text.

**Tests:** each part of steps 2 to 6, and that the list keeps its scroll position when the box opens.

**Verify:** `cd app && flutter test test/ui/talk test/states_test.dart test/tooltips_test.dart test/design_rules_test.dart`

## Final verification

```bash
cd app && flutter analyze && flutter test --exclude-tags browser
```

Render the list closed, open with a question, and open after an answer, on a wide window and a phone, in light and dark. Compare them with the approved pictures.

**Integration note:** a daemon without the new fields serves updates without words. The box then shows its question, its line and the message field.
