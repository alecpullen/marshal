# Threads, first use 2: the thread's page

**Goal.** A person can tap a thread's offered answers, see what it found while it waits, and learn why a thread did not
open.

**Spec.** `docs/thread-first-use/feature-spec.md` (F1 to F4).

**Base commit.** `eccc04bc9` on `main`.

**Non-goals.** The Overview and the triage deck, which keep buttons for one question; the Overview still sends several
questions to Needs you. An outside agent's permission request, which is an approval and not a question. Any daemon or contract change. The model control and the wording of step summaries.

**Assumptions.**

- `AnswerableAsk` in `app/lib/src/ui/inbox/answerable_ask.dart` draws several questions as text fields, with the options as
  the field's hint, because the kit had no control for choosing one.
- One question's options are `AskAction`s of kind `option`, drawn as the card's buttons beside Reply, and its options'
  descriptions are the card's body. A tap posts that one option, also when the question takes several answers, so a
  person cannot give more than one.
- `InboxModel` maps an answer's label to its option's value in `_wireValue`, and leaves text it does not know as typed.
  It splits the answer to a question that takes several at commas.
- `readingLayout` in `app/lib/src/model/transcript_reading.dart` adds "Ended without an answer" to any turn that is not
  running and has no answer. A waiting thread is not running.
- `talk_page.dart` never looks at `StackStore.status`, so a store in `StackStatus.error` with no nodes draws an empty
  transcript. `thread_screen.dart` already draws that error.

## Contracts

```dart
// app/lib/src/ui/kit/option_list.dart, exported from kit.dart

/// One answer of an [OptionList].
@immutable
class OptionItem {
  const OptionItem(this.label, {this.description});

  final String label;

  /// What choosing it means. Null or blank draws no second line.
  final String? description;
}

/// Answers a person chooses from, one row each, with the label and its
/// description in full (design-system.md §10). Nothing is sent by choosing:
/// the caller has its own action.
class OptionList extends StatelessWidget {
  const OptionList({
    super.key,
    required this.options,
    required this.chosen,
    this.several = false,
    this.onChoose,
  });

  final List<OptionItem> options;

  /// The indexes of the chosen rows.
  final Set<int> chosen;

  /// Whether more than one row may be chosen. It changes the mark and what a
  /// screen reader says; the caller keeps [chosen].
  final bool several;

  /// Called with the row that was pressed. Null draws every row disabled.
  final ValueChanged<int>? onChoose;
}
```

```dart
// app/lib/src/model/transcript_reading.dart

/// readingLayout gains [waiting]: whether the last turn is waiting for the
/// person. Such a turn has not ended. Its last step is drawn as the current
/// one, with its text, and it is not the running turn.
({List<ReadingEntry> entries, String? runningTurn}) readingLayout(
  StackStore store,
  ThreadViewState view, {
  bool? running,
  bool waiting = false,
})
```

## Task 1 — `OptionList` in the kit

**Goal.** The kit has a list of answers to choose from.

**Files.** `docs/studio-flutter/design-system.md`, `app/lib/src/ui/kit/option_list.dart` (new),
`app/lib/src/ui/kit/kit.dart`, `app/lib/src/ui/gallery/gallery.dart`, `app/test/kit/option_list_test.dart` (new), the
gallery goldens.

**Steps.**

1. Read §10 of the design system first, and add an `OptionList` section after `ChoiceRow`: what it is, when to use it
   (an agent's question with offered answers), and what it must not be used for (settings, navigation, and actions that
   happen at once, which are buttons).
2. Build it from tokens and existing kit parts. Each row is a pressable box with a mark, the label in the body role, and
   the description under it in the small role, muted. Labels and descriptions wrap and are never cut. A chosen row has the
   selected surface and border that `RowItem` uses, and its mark is filled. One choice has a round mark, several a square
   one, so colour is not the only sign.
3. The whole row is the target, at least the kit's touch height on a phone. Each row can be reached with the keyboard, and
   Space and Enter press it.
4. For a screen reader a row is one button that says its label, its description and whether it is chosen. Rows of a single
   choice are also marked as exclusive.
5. Add it to the gallery with one choice, several choices, long text and disabled, in light and dark.

**Tests.** `option_list_test.dart`: `draws each label and description in full` at 320 wide, `pressing a row reports its index`,
`space chooses the focused row`, `a chosen row says it is chosen`, `without onChoose no row can be pressed`.

**Verify.** The kit, gallery, contrast, design rules and overflow tests pass. Regenerate the gallery goldens on Linux, and
look at the new pictures.

**Commit.** `Studio kit: OptionList, answers a person chooses from`, ending with the line `Plan-step: 1`.

## Task 2 — Questions are answered by choosing

**Goal.** F1 and F2, in Needs you, its detail pane and a thread, for one question and for several.

**Files.** `app/lib/src/ui/inbox/answerable_ask.dart`, `app/lib/src/model/inbox_model.dart`,
`app/test/ui/inbox/answerable_ask_test.dart`, `app/test/model/inbox_model_test.dart`.

**Steps.**

1. In `_questionFields`, draw each question's words once, then an `OptionList` of its options with a last row, "Something
   else". A question with no options keeps its text field.
2. Choosing "Something else" shows a `Field` under the list with the label "Your answer" and gives it focus. For a single
   choice it clears the other row. Going back to an offered row keeps what was typed, but does not send it.
3. When a question takes several, its rows toggle, and its typed words are one more answer.
4. A question is answered when a row is chosen or its field has words. "Something else" with an empty field is not an
   answer, so Answer stays disabled.
5. Send the chosen options' values, not their labels, so a comma in a label cannot split it. Several are joined with
   `, ` in the options' order, with typed words last. Add a test that `_wireValue` passes such an answer through whole.
6. While the answer is being sent, the lists are disabled and keep their choice. After a failure, Try again sends the same
   answers.
7. When the fields are drawn, the `AskCard` over them is titled `2 questions` with the real number, and has no body. The
   Overview and the lists that name the ask keep the first question's words.
8. A request with one question that offers options is drawn the same way, in the inbox, detail and thread placements: the
   card keeps the question as its title, has no body and no buttons, and the `OptionList` follows with "Something else".
   The question's words are not repeated over the list.
9. When that lone question takes one answer, pressing an offered row sends it at once through the existing option action,
   as its button did. "Something else" opens the field with Send, which posts the existing reply action. While it is being
   sent the pressed row is shown as chosen and the list is disabled, so a second tap cannot send another answer.
10. When a lone question takes several answers, its rows toggle and an Answer button sends them, joined as in step 5,
    through the reply action. A test proves the text posted is whole.
11. A lone question with no options keeps today's Reply. Overview and deck placements are unchanged.
12. Update the doc comments that say the kit has no single-select control.

**Tests.**

- `each question is written once`.
- `choosing an option for every question sends their values in order`.
- `Answer waits until every question has an answer`.
- `Something else sends the typed words`, and `Something else with no words is not an answer`.
- `several answers are joined in the options' order`.
- `an option's description is shown`.
- `a question without options keeps its field`.
- `a failed answer keeps the choices`.
- `a typed draft survives choosing an option and coming back`.
- `one question draws its options as rows with their descriptions`, once each.
- `choosing the answer of a lone question sends its value at once`, and `a second tap while it is sent does nothing`.
- `Something else on a lone question sends the typed words`.
- `a lone question that takes several answers sends them all with Answer`.
- `the Overview keeps buttons for one question`.

**Verify.** The inbox, now and talk tests pass, with the overflow and tooltip tests.

**Commit.** `Studio: an agent's questions are answered by choosing`, ending with the line `Plan-step: 2`.

## Task 3 — A waiting turn shows what it found

**Goal.** F3.

**Files.** `app/lib/src/model/transcript_reading.dart`, `app/lib/src/ui/thread/transcript.dart`,
`app/test/model/transcript_reading_test.dart`, `app/test/ui/thread/transcript_test.dart`.

**Steps.**

1. Add `waiting` to `readingLayout`. The last turn is waiting when `waiting` is true, it has no answer and no end, and it
   is not running. Lay it out with the branch a running turn uses, so nothing moves when the question arrives or is
   answered. Do not set `runningTurn` for it.
2. The words "Ended without an answer" are never added for a waiting turn.
3. `Transcript` passes `waiting: widget.asks.isNotEmpty` at both of its calls.
4. The last step of a waiting turn carries no running mark: `_step` already ties that to the node being live.

**Tests.** In the model: `a waiting turn opens its last step and does not end`, `only the last turn can wait`, `a turn that
was interrupted has ended even when asked to wait`, `a waiting turn is not the running turn`, `once answered, the finished
turn folds as before`. In the widget: `the last step's words are read above the question`.

**Verify.** The transcript and thread tests pass.

**Commit.** `Studio: a waiting turn shows what the agent found`, ending with the line `Plan-step: 3`.

## Task 4 — A thread that did not open says why

**Goal.** F4.

**Files.** `app/lib/src/ui/marshal/talk_page.dart`, `app/test/support/talk_screens.dart`,
`app/test/ui/talk/items_test.dart` or a new file beside it.

**Steps.**

1. When the store's status is `StackStatus.error` and it holds no nodes, draw the error `StateMessage` in the transcript's
   place, as `thread_screen.dart` does, with `store.failure ?? 'This thread could not be opened.'` and Try again, which
   calls `reopen`. The page must rebuild when the store's status changes.
2. When it already holds nodes, keep the transcript and draw the reason above the composer, beside the other notes, with
   Try again.
3. While the first open is running and nothing is held, draw `StateMessage.loading()`.
4. Do not say the same words twice when the thread itself also reports that failure.
5. Register the states in `talk_screens.dart`: a thread that waits with one question, one that waits with two, one
   that could not be opened, and one that is opening.

**Tests.** `a thread that cannot be opened says why and offers Try again`, `Try again opens it and draws the transcript`,
`losing the connection keeps the transcript and says so`, `the reason is written once`.

**Verify.** The talk, states and overflow tests pass.

**Commit.** `Studio: a thread that did not open says why`, ending with the line `Plan-step: 4`.

## Final verification

- `cd app`, then the analyzer reports nothing and the whole Flutter suite passes.
- Look at the pictures of a thread waiting on one question and on two, at 1280 and at 390 wide, in light and dark: every
  option can be read in full, each question appears once, and the two look alike.

**Integration note.** Stands alone. If the combined "studio polish" pull request merges first, its motion on rows applies
to `OptionList` too; take the kit's shared piece rather than writing another.
