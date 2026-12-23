# Agent options 2: model and effort in the Studio

**Goal.** A person chooses an external agent's model and effort when they start a
conversation and while they are in it, and the Studio names the model it answers on.

**Spec.** `docs/external-agent-options/feature-spec.md`, decisions O7, O9 and O10.

**Base.** `main` at `9dd1052d0`, with part 1 merged: this plan uses its contract types.

**Non-goals.** No Go change, no change to how Marshal's own model is chosen, no setting
for a default model.

**Assumption.** "Studio: an external agent can start in an isolated worktree" and the new
transcript screens may have merged first. The first changes the *Workspace* rule in
`new_work_model.dart`, the second the transcript above the composer. Neither changes what
this plan adds.

## Contracts

`app/lib/src/model/agent_options_model.dart`:

```dart
/// One choice an external agent offers, as a screen draws it.
class AgentOptionView {
  /// The option's id, and whether it is the model or the effort.
  final String id;
  final bool isModel;

  /// The agent's name for the option, and for the value in use. The value's name
  /// is null when none is known.
  final String name;
  final String? currentName;

  /// The values, in the agent's order: each value, its name and its description.
  final List<({String value, String name, String? description})> values;
}

/// The options of one session on an external agent: read once when the
/// conversation opens, again when a turn ends, and after a change.
class AgentOptionsModel extends ChangeNotifier {
  /// What is offered now; empty when the agent has not said or cannot be asked.
  List<AgentOptionView> get options;

  /// The change in flight, or null.
  String? get changing;

  /// Why the last change was refused, in the daemon's words.
  String? get failure;

  /// Chooses a value. What was shown before comes back when it is refused.
  Future<void> choose(String id, String value);
}
```

`NewWorkModel` gains `List<AgentOptionView> get agentOptions` and
`void chooseAgentOption(String id, String value)`.

## Task 1: The client and the model

**Goal.** The app reads and changes a session's options.

**Files.** `app/lib/src/client/bridge_client.dart`,
`app/lib/src/model/agent_options_model.dart`,
`app/test/model/agent_options_model_test.dart`, the client's route tests and
`web/bridge/testdata/studio_requests.json` as those tests require.

**Steps.**

1. Add `agentOptions(sessionId)` and `setAgentOption(sessionId, request)` beside
   `setMode`.
2. Write the model over two functions, a read and a set, so that a test needs no socket.
   A read that fails or is unsupported leaves `options` empty with no failure. An answer
   that arrives after a newer request, or after `dispose`, is dropped.
3. Tests: the read; a change shown at once and confirmed; a refused change restored with
   the daemon's words; an unsupported daemon; a late answer dropped.

**Verify.** `cd app && flutter test test/model/agent_options_model_test.dart test/client`

## Task 2: In the conversation

**Goal.** Model and Effort menus stand beside the message box (O9).

**Files.** `app/lib/src/ui/kit/composer.dart`, `app/lib/src/ui/thread/thread_composer.dart`,
`app/lib/src/ui/places/thread_place.dart`, `docs/studio-flutter/design-system.md`, the
gallery, `app/test/support/screens.dart`, their tests.

**Steps.**

1. The kit's `Composer` already draws a model chip and takes `onModel`. Add the same for
   effort: `effort`, a label, and `onEffort`. Describe it in the design system's composer
   entry and show it in the gallery.
2. For a thread on an external agent, the place builds an `AgentOptionsModel` for its
   session. The model chip shows the current model's name and the effort chip the current
   effort's. Each opens the kit's `Menu` with the values, their descriptions as the
   second line, and the current one marked. The tooltips are "<agent>'s model" and
   "<agent>'s effort".
3. With no options yet, neither chip is drawn. A thread on Marshal's own agent is
   unchanged.
4. While a turn runs, a menu still opens, and its footer line says "Applies from your
   next message".
5. A refused change is shown under the field in the place the mode's refusal uses.
6. On a phone the chips wrap under the field, and the menus open as the mode's does.
7. Register a thread on an external agent in `screens.dart`: with options, without them,
   and with a refused change.

**Verify.** `cd app && flutter test test/ui/thread test/ui/kit test/gallery_test.dart test/overflow_test.dart test/states_test.dart`

## Task 3: When a conversation starts

**Goal.** The first turn runs on the chosen model (O9).

**Files.** `app/lib/src/model/new_work_model.dart`,
`app/lib/src/ui/new_work/project_composer.dart`,
`app/lib/src/ui/new_work/new_work_dialog.dart`, their tests.

**Steps.**

1. When the Agent chip holds an external agent whose entry has `options`, the *Model*
   chip opens a menu of its models, and an *Effort* chip follows it. Both open on "The
   agent's own", which sends nothing.
2. When the entry has no options yet, the *Model* chip keeps today's "The agent's own",
   and its note becomes "Its models appear here after its first conversation or a test in
   Settings › Agents".
3. Start sends the choices as `agentOptions`, only for the options a person set, and the
   request's id changes with them. Choosing another agent, or Marshal, drops them.
4. An effort that the chosen model may not have is not checked here: the daemon drops it
   and says so in the conversation.
5. Tests: the chips for an entry with and without options; what a start sends with none,
   one and both chosen; a change of agent clears them; Marshal's own start is unchanged.

**Verify.** `cd app && flutter test test/model/new_work_model_test.dart test/ui/new_work`

## Task 4: The name of the model

**Goal.** The side panel and the lists name the agent and its own model (O7).

**Files.** `app/lib/src/model/thread_ref.dart`, `app/lib/src/model/session_overview.dart`,
`app/lib/src/ui/inspector/session_overview.dart`, `app/lib/src/model/fleet_store.dart`,
their tests.

**Steps.**

1. Carry `AgentStatus.effort` and the agent's title into the thread and the session
   overview.
2. For a session on an external agent, the panel's *Route* row becomes *Agent*, with the
   description "The agent that answers, and its model", and the value "Claude Agent ·
   Opus 5.6 · High", leaving out what is not known. A Marshal session keeps its *Route*
   row.
3. Find every other place that draws a thread's model, provider or preset. For an
   external session each draws the agent's title with the model, never a provider or a
   preset.
4. Tests: the row for model and effort known, for the model alone, and for neither; no
   text of a Marshal route in a rendered external thread whose fixture carries one from
   an older daemon.

**Verify.** `cd app && flutter test test/model test/ui/inspector`

## Final verification

- `cd app && dart format --set-exit-if-changed lib test && flutter analyze && flutter test`
- Render the thread and the start composer at 1440 and 390, light and dark, and look at
  them: the chips are in one row with the mode's, nothing wraps badly at 390, and the
  menus list the descriptions.

**Integration.** Against a daemon without part 1 the chips do not appear and nothing else
changes.
