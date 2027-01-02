# Thinking worth looking at: plan

**Goal:** thinking can be watched while it happens and read afterwards, and stays quieter than a reply.
**Spec:** `docs/thread-thinking/feature-spec.md`
**Factory key:** `thread-thinking`
**Needs:** `thread-progress` (it adds `StatusLine`, `elapsedWords` and `Transcript.progress`)
**Base commit:** `788d434059963886323be1f7bdbf199576a44de0`, plus the pull requests of `thread-unsent-text` and `thread-progress`
**Non-goals:** no daemon or wire change; no change to which agents share thinking; no change to the scrolling and following rules.

**Assumptions, verified at the base:**

- The live thinking arrives as the node `think:live`, kind `thinking`, with `WireThinking.text` and `startedAt`. It is drawn as `Notice(text: 'Thinking\n…')` in `app/lib/src/ui/thread/transcript.dart`.
- Finished thinking arrives in `WireStep.thoughts`, each a `WireThought` with `text` and an optional `durationMs`. No widget draws it: its only reader is `StackStore.plainText`. A thought outside any step can arrive as a node of kind `thinking` with a `durationMs`.
- `readingLayout` (`app/lib/src/model/transcript_reading.dart`) builds the rows of the Reading view; the *Everything* view draws each node by its kind through `_Row`.
- `ThreadViewState.openChoice` and `setOpen` hold a disclosure's state by key, and `Transcript._disclose` stops following when one opens.

Read `docs/studio-flutter/design-system.md` before any file under `app/lib/src/ui/`. Commit each task with the subject `thread-thinking: task N — <title>` and the trailer `Plan-step: N`.

## Contracts

```dart
// app/lib/src/model/transcript_reading.dart

/// ReadingKind gains one value, before `current`:

  /// Everything the turn has finished thinking, as one line.
  thoughts,

/// The key of the line for a turn's finished thinking.
String thoughtsKey(String turnId) => 'thoughts:$turnId';

/// The key that opens the thinking still going on.
const liveThoughtKey = 'thoughts:live';

/// One finished thought.
typedef Thought = ({String text, int durationMs});

/// What [turnId] has finished thinking, in order: the thoughts of its steps,
/// and those outside any step. Blank ones are left out, and so is the live
/// one. A missing duration is 0.
List<Thought> thoughtsOf(StackStore store, String turnId);

/// What the line for [thoughts] says: "Thought for 12s" for one, "Thought 4
/// times · 1m 10s" for several. A total of zero is not said: "Thought", or
/// "Thought 4 times".
String thoughtWords(List<Thought> thoughts);
```

```dart
// app/lib/src/model/age.dart

/// How long something took: "12s", "1m 5s", "1h 5m". It says the same as the
/// kit's own [elapsedWords] in `status_line.dart`: the kit imports nothing
/// from `model/`, and `model/` nothing from `ui/`, so each has its own and a
/// test holds them together.
String spanOf(Duration elapsed);
```

```dart
// app/lib/src/ui/kit/thinking.dart

/// The word of a [StatusLine] while an agent thinks: a soft light moves
/// through it. Still under Reduce Motion.
class ThinkingWords extends StatefulWidget {
  const ThinkingWords(this.words, {super.key});
  final String words;
}

/// The latest lines of thinking that is going on (design-system.md §5):
/// [lines] of them in a box of a fixed height, fading out at the top. Open, it
/// is the whole text at its own height.
class ThinkingPeek extends StatelessWidget {
  const ThinkingPeek(
    this.text, {
    super.key,
    required this.open,
    required this.onToggle,
  });

  /// How many lines show while it is closed.
  static const lines = 3;

  final String text;
  final bool open;
  final VoidCallback onToggle;
}

/// Finished thinking: one line that opens.
class ThoughtLine extends StatelessWidget {
  const ThoughtLine({
    super.key,
    required this.words,
    required this.thoughts,
    required this.open,
    required this.onToggle,
  });

  /// "Thought for 12s".
  final String words;

  /// Each thought, with its own time or null.
  final List<({String text, String? time})> thoughts;
  final bool open;
  final VoidCallback onToggle;
}
```

`StatusLine` gains `final bool thinking` (default false), which draws its words with `ThinkingWords`.

## Task 1: Finished thinking has a row

**Goal:** the Reading view holds one line for each turn's thinking.

**Files:** `app/lib/src/model/transcript_reading.dart`, `app/lib/src/model/age.dart`, `app/test/model/transcript_reading_test.dart`

**Steps:**

1. Write `spanOf`, `thoughtsOf` and `thoughtWords`.
2. In `readingLayout`, add one `ReadingKind.thoughts` entry when `thoughtsOf` is not empty: `id` is `thoughtsKey(turnId)`, `ids` are the steps and thinking nodes the thoughts came from, `words` is `thoughtWords`, `open` is the person's choice, closed by default.
   - A turn that is live, held or waiting: directly before the `ReadingKind.current` entry. With no current step yet, after the turn's other rows.
   - A finished turn: the first row under its open work line, and none while the work line is closed.
   - A finished turn with no work line: before the answer.
3. A `thinking` node whose words are in that entry has no row of its own. The live node never enters the Reading rows when `runningBelow` is true: the status line draws it. When it is false the live node keeps its row, last.
4. A step that has only thoughts, with no title and no calls, still has no row: the line for thoughts holds them.

**Tests** in `transcript_reading_test.dart`:

- `one thought says how long and how it began`
- `several thoughts share one line and add up`
- `a thought without a duration names no time`
- `blank thoughts are left out`
- `the line stands directly above the current step`
- `in a finished turn it is the first row of the work, and closed with it`
- `the live thought is not among the finished ones`
- `without a status line the live thought keeps its row`
- `the model and the kit say a span the same way`: `spanOf` against `elapsedWords` for 0, 59, 65, 600 and 3,900 seconds.

**Verify:** `cd app && flutter test test/model/transcript_reading_test.dart` passes.

## Task 2: The kit's thinking

**Goal:** the design system has the moving word, the passing lines and the line that opens.

**Files:** `docs/studio-flutter/design-system.md`, `app/lib/src/ui/kit/thinking.dart` (new), `app/lib/src/ui/kit/status_line.dart`, `app/lib/src/ui/kit/kit.dart`, `app/lib/src/ui/gallery/gallery.dart`, `app/test/kit/thinking_test.dart` (new), `app/test/goldens/`

**Steps:**

1. Design system: add `ThinkingPeek` and `ThoughtLine` to the component table (§5); take "the agent's thinking" out of `Notice`'s row and out of the paragraph on notices, and say there that thinking has its own line and is drawn in both views. In **Motion**, "three subtle, functional cues" becomes four, with "the light that passes through *Thinking*" added; the sentence on Reduce Motion covers it too. In the Motion table add: "A thought opens or closes | Size and fade, `base` | `Disclose`".
2. `ThinkingWords`: a `ShaderMask` over the text with a gradient from `muted` through `fg` and back, moving once in 2.2 seconds and repeating. Add that duration to `tokens.dart` as `Motion.thinking`. It draws plain `muted` text under Reduce Motion, and stops its controller when its ticker is muted.
3. `ThinkingPeek`, closed: a box exactly three lines of `small` tall, the text laid at the bottom and clipped, with a `ShaderMask` fading the top line. Lay out only the last 600 characters, cut at a line or a word, so a long thought costs nothing to draw. Open: the whole text, selectable. Either way a one-pixel `border` line on the left, `Space.s12` from the text. The whole box is a `Press` with the semantic label "Show all of the thinking" or "Fold the thinking", and the text itself is excluded from the live region, so it is not read out as it grows.
4. `ThoughtLine`, closed: a chevron, the words, then the first line of the first thought tinted `faint`, cut to the room there is; a `Press` at least `Sizes.touch` tall on a phone. Several thoughts show no first line. Open, through `Disclose`: each thought's text in `small` `muted` behind the same left line, under its time when there is more than one.
5. `StatusLine.thinking` draws the words with `ThinkingWords`.
6. Show the live row closed and open, one thought closed and open, and four thoughts, in the gallery. Regenerate the goldens on Linux with the controllers at rest, and look at them.

**Tests** in `thinking_test.dart`:

- `three lines have the same height as one`
- `the latest words are the ones shown`
- `opening shows all of it`
- `a thought of 50,000 characters lays out only its end while closed`
- `one thought shows how it began`
- `four thoughts show their own times when open`
- `under Reduce Motion the word is still`
- `the chevron line is a full touch target on a phone`

**Verify:** `cd app && flutter test test/kit test/gallery_test.dart test/design_rules_test.dart test/contrast_test.dart test/tokens_test.dart` passes.

## Task 3: The transcript draws it

**Goal:** thinking looks this way in every transcript.

**Files:** `app/lib/src/ui/thread/transcript.dart`, `app/test/ui/thread/thinking_test.dart` (new), `app/test/ui/thread/transcript_test.dart`

**Steps:**

1. In `_statusLine()`, when the kind is `thinking`, set `thinking: true` and give the line a `ThinkingPeek` child over the text of `think:live`. Its `open` is `view.openChoice(liveThoughtKey) ?? false`, toggled through `_disclose`. When the live thought ends, clear that choice, so the next one starts folded.
2. Draw `ReadingKind.thoughts` with `ThoughtLine`, toggled through `_disclose(thoughtsKey(turnId), …)`.
3. In `_Row`, replace the `Notice` of the `thinking` case: the live node is a `StatusLine` with a `ThinkingPeek`, a finished one is a `ThoughtLine`. In the *Everything* view a step's own `thoughts` are drawn as one `ThoughtLine` directly under its header, keyed `thoughts:<step id>`.
4. Find: `StackStore.plainText` holds the thoughts' words already. Moving to a match inside a thought opens the line that holds it with `view.revealOpen`, and in a finished turn its work line too.
5. `Copy` and selection: an open thought's text is copied; a folded one's is not. Follow `_publishShown`.

**Tests** in `thinking_test.dart`:

- `thinking shows its latest lines and its time`
- `nothing above moves as lines pass`: the prompt's top is the same through ten patches.
- `opening it stops following and keeps what arrives`
- `when it ends, one line says how long`
- `the next thought starts folded`
- `a finished turn keeps its thoughts inside its work`
- `everything shows each step its own thoughts`
- `a worker's transcript shows live thinking as its last row`
- `find opens the thought that holds the word`
- `an agent that shares no thinking has no line for it`

Update the expectations of a "Thinking" `Notice` in `transcript_test.dart`.

**Verify:** `cd app && flutter test test/ui/thread test/ui/talk test/model/transcript_reading_test.dart` passes.

## Final verification

Run these separately, since each is slow:

- `cd app && dart format --output=none --set-exit-if-changed lib test`
- `cd app && flutter analyze`
- `cd app && flutter test --exclude-tags browser`
- `scripts/ui-shots.sh` for a thread that is thinking, one that has finished, and a factory worker's transcript, on desktop and phone, in light and dark. Look at each: thinking is quieter than the reply, and nothing is cut.

**Integration:** only the Studio's build changes.
