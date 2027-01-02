# Marshal page 4: a thread's row can be answered

**Goal:** a thread that needs the person can be answered in the list.
**Spec:** `docs/marshal-page/feature-spec.md`, P10 to P12
**Factory key:** `marshal-page-4`
**Needs:** `marshal-page-3`
**Base commit:** `7deb48668b4c18d0255c7199e4d7c23ce2f33b33`
**Non-goals:** approving plans or commands from the list; any change to the daemon; the Now page's asks.

**Approved pictures:** `rows-question-wide`, `rows-question-dark`, `rows-question-phone`, `rows-failed-wide`, `rows-plans-wide`. Build the rows as they show them, with the kit's colours and sizes. The names in them are examples.

**Assumptions, verified at the base:**

- `TalkRow` (`app/lib/src/ui/kit/talk_row.dart`) draws a row: a dot, a title, one line and an age. A thread and an agent not started use it.
- `TalkPage` finds a thread's asks in `services.attention.inbox.asks` by host and session, and answers one through `AnswerAsk` (`app/lib/src/ui/inbox/answerable_ask.dart`). The inbox marks an ask as sending or failed until the daemon settles it.
- `TalkDesk.resend` sends a failed message again and words a refusal as a `TalkRefusal`. `Thread.unsent` is that message.
- `Thread.line` is already the question while a thread asks.

Commit each task with the subject `marshal-page-4: task N — <title>` and the trailer `Plan-step: N`.

## Contracts

```dart
// app/lib/src/model/talk_answer.dart (new)

/// What a row that needs the person can do in the list.
sealed class TalkAnswer {
  const TalkAnswer();
}

/// One question: its choices, and an answer in the person's own words.
class TalkQuestion extends TalkAnswer {
  const TalkQuestion(this.ask);
  final Ask ask;
}

/// The last message failed.
class TalkFailed extends TalkAnswer {
  const TalkFailed(this.unsent);
  final ThreadUnsent unsent;
}

/// Plans wait on their card, in the thread.
class TalkPlansWait extends TalkAnswer {
  const TalkPlansWait();
}

/// Something that has to be read in the thread first: a command to allow, or
/// several questions at once.
class TalkOpenOnly extends TalkAnswer {
  const TalkOpenOnly();
}

/// What [entry] can do in the list, or null when it needs nobody.
TalkAnswer? talkAnswerOf(TalkEntry entry, List<Ask> asks);

// app/lib/src/ui/kit/talk_row.dart: TalkRow gains
  /// Whether the row is open, or null for one that cannot open.
  final bool? open;
  final VoidCallback? onToggle;
  /// The line in `attention`, on up to two lines: a question that waits.
  final bool asks;
  /// What an open row shows under its line.
  final Widget? detail;
```

## Task 1: The row that opens

**Goal:** the design system's row has an arrow, a question and room under it.
**Files:** `docs/studio-flutter/design-system.md`, `app/lib/src/ui/kit/talk_row.dart`, `app/lib/src/ui/gallery/gallery.dart`, `app/test/kit/talk_row_test.dart`, `app/test/goldens/gallery_light.png`, `app/test/goldens/gallery_dark.png`.

**Steps:**

1. Extend `TalkRow`'s entry in the kit table with the arrow, the question's line and the open row.
2. Draw the arrow after the age, as a control of its own, 44 high on a phone, with the tooltip "Answer here" or "Close". The row's menu keeps its place. `detail` starts at the title's left edge.
3. A row without `open` draws exactly as it does now.
4. Draw an open row and a closed one with a question in the gallery, and regenerate its goldens on Linux.

**Tests:** the arrow does not open the thread; a press on the row does; pressing inside `detail` does neither; the arrow tells a screen reader whether the row is open.

**Verify:** `cd app && flutter test test/kit/talk_row_test.dart test/gallery_test.dart test/contrast_test.dart`

## Task 2: Answering

**Goal:** the list knows what each row can do, and does it.
**Files:** `app/lib/src/model/talk_answer.dart`, `app/lib/src/ui/marshal/talk_answer_view.dart` (new), `app/lib/src/ui/marshal/talk_list.dart`, `app/lib/src/ui/places/talk_place.dart`, `app/test/model/talk_answer_test.dart`, `app/test/ui/talk/talk_answer_test.dart`, `app/test/support/talk_screens.dart`.

**Steps:**

1. `talkAnswerOf` answers a failed message for `threadFailed` with an `unsent`, plans for `threadPlansReady`, and for `threadAsking` a question when the thread has exactly one question ask with one question in it. Any other ask is `TalkOpenOnly`. It answers null for the rest, a closed thread included.
2. Hand `TalkList` the inbox's asks and its answer, as `TalkPage` gets them. Rebuild it when they change.
3. `TalkAnswerView` draws the open part:
   - A question: one full-width button for each choice, then the field *Your own answer* and *Send*. While the ask is sending, the buttons are disabled and the chosen one reads "Sending…". A failure is drawn in `err`, and the choices stay.
   - A failed message: its words on at most two lines, *Send again* and *Open the thread*. A refusal is drawn under them.
   - Plans: *Read the plans*, which opens the thread.
   - Open only: *Open the thread*.
4. Keep the open row in the list's state. Opening one closes the other. A row whose need is gone closes by itself, and its arrow leaves. Text typed as an answer is kept while the list lives.
5. Set `asks` for a thread that asks. Its line keeps the question while the row is open.
6. The row does not move or take the keyboard when a thread starts to ask.

**Tests:**

- `talk_answer_test.dart` of the model, one test for each line of step 1.
- `talk_answer_test.dart` of the screen: a choice is sent to the right ask; an answer in own words; a failed answer; *Send again* and its refusal; *Read the plans* opens the thread and approves nothing; one row at a time; a row closes when the ask is answered elsewhere; two hosts with the same thread id.

**Verify:** `cd app && flutter test test/model/talk_answer_test.dart test/ui/talk test/states_test.dart test/tooltips_test.dart`

## Task 3: The documents

**Goal:** the threads spec names what a row can do.
**Files:** `docs/marshal-threads/feature-spec.md`.

**Steps:**

1. Add to T12: "A row that needs the person opens in place: a question to its answers, a failed message to *Send again*, plans to a way to read them. One row is open at a time."

**Verify:** `cd app && flutter test test/design_rules_test.dart`

## Final verification

```bash
cd app && flutter analyze && flutter test --exclude-tags browser
```

Render the list with a question, a failed message and plans open, on a wide window and a phone, in light and dark. Compare them with the approved pictures.

**Integration note:** the thread's page still shows the same ask. An answer given in one place settles both.
