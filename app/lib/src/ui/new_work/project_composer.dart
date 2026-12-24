import 'dart:async';

import '../../model/age.dart';
import '../../model/drafts_model.dart';
import '../../model/nav_model.dart' show projectName;
import '../../model/new_work_model.dart';
import '../kit/kit.dart';
import '../shared/start_frame.dart';

/// The project composer (agent-first Studio, task 2): the one entry a person
/// starts ordinary work from.
///
/// The sidebar's project row, New beside the search field, the narrow app
/// bar's plus and `⌘N` all open this screen for one project: the project's
/// identity above the input, the prompt prominent, and everything that is not
/// the prompt — the overrides, Issues, Recipes, Recent prompts, Drafts and the
/// explicit **Plan first** and **Work item** paths — behind [optionsLabel].
///
/// Nothing is created before Send: the screen reads the lists that fill the
/// prompt and posts nothing until a person presses it, and a failed spawn
/// keeps the prompt and says what the bridge said.
class ProjectComposer extends StatefulWidget {
  const ProjectComposer({
    super.key,
    required this.model,
    required this.project,
    required this.host,
    this.drafts = const [],
    this.onOpenDraft,
    this.now,
    this.onStarted,
    this.onWorkItem,
    this.onSetUpModel,
    this.inSheet = false,
    this.state,
    this.initialOptionsOpen = false,
  });

  final NewWorkModel model;

  /// The root the composer opens on. The Project chip may move it, and the
  /// identity above the input follows the chip.
  final String project;

  final String host;

  /// The project's unfinished drafts (F6 decision 10): a draft is reopened
  /// from Options rather than retyped.
  final List<DraftVersion> drafts;
  final void Function(DraftVersion draft)? onOpenDraft;

  /// The clock a draft's saved time is read against. Null reads the device
  /// clock, which is what the app does outside a test.
  final DateTime? now;

  /// What Send started: the agent — a planning thread included, which is an
  /// agent that plans — or, for a work item, the prompt the handoff review is
  /// opened with.
  final void Function(String agentId)? onStarted;
  final void Function(String prompt)? onWorkItem;

  /// Opens the place that finishes what the host still needs — Connections,
  /// for a model. Null leaves the link off, so a host without a way there
  /// still names the missing step in the button's tooltip.
  final VoidCallback? onSetUpModel;

  /// Whether this composer is hosted inside a `Sheet` whose header already
  /// supplies the title. When true, the composer omits its own `PageBody`
  /// heading so the modal does not show two headers.
  final bool inSheet;

  /// The data state a fixture pumps this screen in (§7). Null is the composer
  /// a person opened, which says what its model says.
  final StateKind? state;

  /// Whether the non-prompt controls start open. False for a person, who opens
  /// them with the Options button; a fixture that shows the chips opens them.
  final bool initialOptionsOpen;

  /// The label the non-prompt controls sit behind (design-system.md §5: at
  /// most one primary action, and the prompt is what a person came to write).
  static const optionsLabel = 'Options';

  @override
  State<ProjectComposer> createState() => _ProjectComposerState();
}

class _ProjectComposerState extends State<ProjectComposer> {
  late final TextEditingController _prompt = TextEditingController(
    text: widget.model.prompt,
  );

  /// Whether the controls that are not the prompt are open. They start
  /// closed: the composer is a conversation, not a settings form.
  bool _options = false;

  @override
  void initState() {
    super.initState();
    _options = widget.initialOptionsOpen;
    widget.model.addListener(_syncPrompt);
    _prompt.addListener(_syncToModel);
    unawaited(widget.model.load());
  }

  @override
  void dispose() {
    widget.model.removeListener(_syncPrompt);
    _prompt
      ..removeListener(_syncToModel)
      ..dispose();
    super.dispose();
  }

  /// A list that fills the prompt writes the model; the field follows it.
  void _syncPrompt() {
    if (_prompt.text == widget.model.prompt) return;
    _prompt.text = widget.model.prompt;
  }

  void _syncToModel() {
    if (widget.model.prompt == _prompt.text) return;
    widget.model.prefill(_prompt.text);
  }

  /// Posts what the composer is set to, and hands back what it started.
  ///
  /// A work item opens the handoff review with the prompt as its plan (F6
  /// decision 9), which is the behaviour the new-work dialog had and this entry
  /// keeps. An agent and a planning thread are both spawned: a planning thread
  /// is an agent that plans (external agents plan 5), so its thread opens the
  /// way a spawned agent's does.
  ///
  /// The returned thread is bound here, not prompted again (agent-first
  /// Studio, task 3): the first send carried the prompt, so opening the thread
  /// is a binding — a second turn would be the same instruction twice.
  Future<void> _send() async {
    final model = widget.model;
    // A second press while the first request is in flight would be a second
    // ask; the model refuses it too, and the button is disabled for the same
    // reason.
    if (model.starting) return;
    if (model.kind == NewWorkKind.workItem) {
      if (!model.canStart) {
        await model.start();
        return;
      }
      widget.onWorkItem?.call(model.prompt.trim());
      return;
    }
    await model.start();
    final started = model.started;
    if (started != null) widget.onStarted?.call(started.agentID);
  }

  @override
  Widget build(BuildContext context) {
    return AnimatedBuilder(
      animation: widget.model,
      builder: (context, _) {
        final model = widget.model;
        final e = Ember.of(context);
        final state = widget.state;
        if (state != null && state != StateKind.stale) {
          return _stateMessage(state);
        }
        final root = model.choices['Project'] ?? widget.project;
        final activeHost = model.choices['Host'] ?? widget.host;
        final failure = model.failure;
        final isWorkOrder = model.kind == NewWorkKind.workItem;
        final submitLabel = model.starting
            ? 'Starting…'
            : (isWorkOrder ? 'Review plan' : 'Send');
        final promptLabel = isWorkOrder
            ? 'Work item brief'
            : (model.promptOptional
                  ? 'What should it do? (optional)'
                  : 'What should it do?');
        final promptHint = isWorkOrder
            ? 'Describe the goal, scope, and acceptance criteria'
            : 'Describe the work in a sentence or two';
        // Outside a sheet an agent not started is a blank transcript, its box
        // and chips and nothing else (marshal-threads T10).
        if (!isWorkOrder && !widget.inSheet) return _blank(e, model);
        final children = <Widget>[
          if (state == StateKind.stale) ...[
            _staleNote(),
            const SizedBox(height: Space.s16),
          ],
          _identity(e, root, host: widget.inSheet ? activeHost : null),
          const SizedBox(height: Space.s12),
          Field.multiline(
            label: promptLabel,
            controller: _prompt,
            hint: promptHint,
            error: model.promptError,
            onChanged: model.prefill,
          ),
          if (failure != null) ...[
            const SizedBox(height: Space.s8),
            Text(failure, style: e.small.tint(e.err)),
          ],
          // Uncertainty is said out loud: the bridge may have started the
          // agent even though its answer never arrived, and pressing Send
          // again resolves that same request rather than starting a second
          // one. The draft stays, which is what makes that possible.
          if (model.outcomeUnknown) ...[
            const SizedBox(height: Space.s8),
            Text(
              'The bridge did not confirm this request. Send it again. The '
              'same request is resolved first, so it will not start a second '
              'agent.',
              style: e.small.tint(e.muted),
            ),
          ],
          // D5's permission is a question, not a failure, and it is asked
          // where the work starts: in place, above the button that asked.
          if (model.needsPermission != null) ...[
            const SizedBox(height: Space.s12),
            AgentPermissionBox(model: model),
          ],
          const SizedBox(height: Space.s12),
          // A host that cannot run an agent yet is not a host to press Start
          // on: the bridge would answer 201, the first prompt would be
          // refused with no runner, and the thread would sit there silent.
          // The button says what is missing, and the link beside it opens the
          // place that fixes it.
          if (model.startBlocker case final blocker?)
            Padding(
              padding: const EdgeInsets.only(bottom: Space.s8),
              child: Text(blocker, style: e.small.tint(e.muted)),
            ),
          Wrap(
            spacing: Space.s8,
            runSpacing: Space.s8,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              // A request in flight is not asked twice: the button goes
              // quiet until the bridge answers.
              if (model.startBlocked)
                Tip(
                  message: model.startBlocker!,
                  child: Btn.primary(submitLabel, onTap: null),
                )
              else
                Btn.primary(
                  submitLabel,
                  onTap: model.starting ? null : () => unawaited(_send()),
                ),
              if (model.startBlocked && widget.onSetUpModel != null)
                Btn('Set up a model', onTap: widget.onSetUpModel),
              Btn(
                ProjectComposer.optionsLabel,
                icon: _options ? Glyphs.chevron_down : Glyphs.chevron_right,
                onTap: () => setState(() => _options = !_options),
              ),
            ],
          ),
          if (_options) ...[
            const SizedBox(height: Space.s16),
            _optionsBody(e, model),
          ],
        ];
        if (widget.inSheet) {
          return Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            mainAxisSize: MainAxisSize.min,
            children: children,
          );
        }
        return PageBody(
          // The page's own name is what it does; the project it does it in
          // sits above the input, where a person checks it before typing.
          title: _heading,
          subtitle: '${projectName(root)} on $activeHost',
          children: children,
        );
      },
    );
  }

  /// The chips the box carries; the rest stay under [ProjectComposer.
  /// optionsLabel].
  static const _boxChips = [
    'Project',
    NewWorkModel.agentChip,
    'Model',
    'Effort',
    'Permission mode',
  ];

  List<ComposerPick> _picks(NewWorkModel model) => [
    for (final name in _boxChips)
      for (final chip in model.chips)
        if (chip.name == name)
          ComposerPick(
            label: switch (name) {
              'Project' => projectName(chip.value),
              // "The agent's own" alone does not say what it is.
              'Model' || 'Effort' when chip.value.startsWith('The agent') =>
                '$name: ${chip.value}',
              _ => chip.value,
            },
            // The whole root, so two projects of one name read as two.
            tooltip: name == 'Project' ? chip.value : chip.note ?? chip.name,
            choices: [
              if (chip.chooseable)
                for (final option in chip.options)
                  MenuChoice(
                    name == 'Project' ? projectName(option) : option,
                    chip.details[option] ?? (name == 'Project' ? option : ''),
                    selected: option == chip.value,
                    onSelect: () => model.setChoice(chip.name, option),
                  ),
            ],
          ),
  ];

  /// What the paperclip offers: everything that fills the box.
  List<MenuChoice> _fillChoices(NewWorkModel model) => [
    for (final issue in model.issues)
      MenuChoice(
        issue.title,
        'Issue',
        onSelect: () => model.prefill(issue.title),
      ),
    for (final recipe in model.recipes)
      MenuChoice(
        recipe.title ?? recipe.name,
        'Recipe',
        onSelect: () => model.prefill(recipe.prompt),
      ),
    for (final prompt in model.recentPrompts)
      MenuChoice(prompt, 'Used before', onSelect: () => model.prefill(prompt)),
  ];

  Widget _blank(Ember e, NewWorkModel model) {
    final state = widget.state;
    final failure = model.failure;
    final host = model.choices['Host'] ?? widget.host;
    final blocked = model.startBlocked;
    return StartFrame(
      title: 'New agent',
      heading: 'Start a coding agent',
      text:
          'It works in the project itself, in a folder of its own, and can '
          'edit files and run commands.',
      notes: [
        if (state == StateKind.stale) _staleNote(),
        if (model.promptError case final error?)
          Text(error, style: e.small.tint(e.err)),
        if (failure != null) Text(failure, style: e.small.tint(e.err)),
        if (model.outcomeUnknown)
          Text(
            'The bridge did not confirm this request. Send it again. The same '
            'request is resolved first, so it will not start a second agent.',
            style: e.small.tint(e.muted),
          ),
        if (model.needsPermission != null) AgentPermissionBox(model: model),
        if (model.startBlocker case final blocker?)
          Text(blocker, style: e.small.tint(e.muted)),
        if (model.starting) Text('Starting…', style: e.small.tint(e.muted)),
      ],
      composer: Composer(
        controller: _prompt,
        hint: model.promptOptional
            ? 'What should it do? (optional)'
            : 'What should it do?',
        talk: true,
        autofocus: true,
        mode: null,
        sendBlocked: blocked ? model.startBlocker : null,
        picks: _picks(model),
        attachChoices: _fillChoices(model),
        onSend: blocked || model.starting ? null : () => unawaited(_send()),
      ),
      below: [
        if (blocked && widget.onSetUpModel != null)
          Btn('Set up a model', onTap: widget.onSetUpModel),
        Btn(
          ProjectComposer.optionsLabel,
          icon: _options ? Glyphs.chevron_down : Glyphs.chevron_right,
          onTap: () => setState(() => _options = !_options),
        ),
        if (_options) ...[
          Text(
            '${model.choices['Project'] ?? widget.project} on $host',
            style: e.small.tint(e.muted),
          ),
          _optionsBody(e, model, blank: true),
        ],
      ],
    );
  }

  /// The project this conversation is in, above the input: its name, its root
  /// and the host that serves it, so two projects with the same name read as
  /// two projects.
  Widget _identity(Ember e, String root, {String? host}) => Wrap(
    spacing: Space.s8,
    runSpacing: Space.s4,
    crossAxisAlignment: WrapCrossAlignment.center,
    children: [
      Text(projectName(root), style: e.bodyStrong),
      Text(root, style: e.small.tint(e.muted)),
      if (host != null) Text('on $host', style: e.small.tint(e.muted)),
    ],
  );

  /// Everything the prompt is not: the kind (with the explicit Plan first and
  /// Work item paths), the overrides, and the lists that fill the prompt.
  Widget _optionsBody(
    Ember e,
    NewWorkModel model, {
    bool blank = false,
  }) => Column(
    crossAxisAlignment: CrossAxisAlignment.stretch,
    mainAxisSize: MainAxisSize.min,
    children: [
      Label('This run'),
      const SizedBox(height: Space.s8),
      Wrap(
        spacing: Space.s8,
        runSpacing: Space.s4,
        crossAxisAlignment: WrapCrossAlignment.center,
        children: [
          for (final kind in NewWorkKind.values)
            kind.planned
                ? Tip(
                    message: 'Planned for F6',
                    child: Btn(kind.word, onTap: null),
                  )
                : model.kind == kind
                ? Btn.primary(kind.word, onTap: () => model.selectKind(kind))
                : Btn(kind.word, onTap: () => model.selectKind(kind)),
        ],
      ),
      const SizedBox(height: Space.s16),
      Label('Overrides'),
      const SizedBox(height: Space.s8),
      Wrap(
        spacing: Space.s8,
        runSpacing: Space.s8,
        crossAxisAlignment: WrapCrossAlignment.center,
        children: [
          for (final chip in model.chips)
            if (blank && _boxChips.contains(chip.name))
              const SizedBox.shrink()
            else
              chip.chooseable
                  ? Menu(
                      choices: [
                        for (final option in chip.options)
                          MenuChoice(
                            option,
                            chip.details[option] ??
                                (option == chip.value
                                    ? 'The ${chip.name.toLowerCase()} this agent '
                                          'starts with'
                                    : 'Change the '
                                          '${chip.name.toLowerCase()} to '
                                          '$option'),
                            selected: option == chip.value,
                            onSelect: () => model.setChoice(chip.name, option),
                          ),
                      ],
                      anchor: (context, toggle) => _chipAnchor(
                        '${chip.name}: ${chip.value}',
                        chip.note,
                        toggle,
                      ),
                    )
                  : Pill('${chip.name}: ${chip.value}', tooltip: chip.note),
        ],
      ),
      if (blank && widget.onOpenDraft != null) ...[
        const SizedBox(height: Space.s16),
        Align(alignment: Alignment.centerLeft, child: _draftsMenu()),
      ],
      if (!blank) ...[
        const SizedBox(height: Space.s16),
        Label('Fill the prompt'),
        const SizedBox(height: Space.s8),
        Wrap(
          spacing: Space.s8,
          runSpacing: Space.s8,
          children: [
            _fillMenu(
              'Issues',
              [
                for (final issue in model.issues)
                  MenuChoice(
                    issue.title,
                    'Fill the prompt from this issue',
                    onSelect: () => model.prefill(issue.title),
                  ),
              ],
              empty: model.issuesFromRepo
                  ? 'No issues for this project'
                  : 'No registered repo for this project',
            ),
            _fillMenu('Recent prompts', [
              for (final prompt in model.recentPrompts)
                MenuChoice(
                  prompt,
                  'Use this prompt again',
                  onSelect: () => model.prefill(prompt),
                ),
            ], empty: 'No recent prompts'),
            if (widget.onOpenDraft != null) _draftsMenu(),
            _fillMenu('Recipes', [
              for (final recipe in model.recipes)
                MenuChoice(
                  recipe.title ?? recipe.name,
                  'Fill the prompt from this recipe',
                  onSelect: () => model.prefill(recipe.prompt),
                ),
            ], empty: 'No recipes yet'),
          ],
        ),
      ],
    ],
  );

  /// Only drawn where a host keeps drafts: without `onOpenDraft` the
  /// entries would do nothing.
  Widget _draftsMenu() => _fillMenu('Drafts', [
                for (final draft in widget.drafts)
                  MenuChoice(
                    draft.title.trim().isEmpty
                        ? 'Untitled work'
                        : draft.title.trim(),
                    // Where the draft stands, in the same words the sheet uses: a
                    // draft whose conversion the bridge has not finished says so
                    // rather than offering the time it was last saved.
                    draft.state == 'converting'
                        ? 'Converting'
                        : _savedWords(draft),
                    onSelect: () => widget.onOpenDraft?.call(draft),
                  ),
              ], empty: 'No unfinished drafts');

  /// A chip's menu anchor: its value, and — where the chip has something to
  /// say before Start is pressed — the words as its tooltip.
  Widget _chipAnchor(String label, String? note, VoidCallback toggle) {
    final button = Btn(label, icon: Glyphs.chevron_down, onTap: toggle);
    return note == null ? button : Tip(message: note, child: button);
  }

  /// One of the lists that fill the prompt, as a button that opens it. A list
  /// with nothing in it opens one line saying which kind of empty it is.
  Widget _fillMenu(
    String label,
    List<MenuChoice> choices, {
    required String empty,
  }) => Menu(
    choices: choices.isEmpty
        ? [
            MenuChoice(
              empty,
              'Nothing to fill the prompt with yet',
              onSelect: () {},
            ),
          ]
        : choices,
    anchor: (context, toggle) =>
        Btn(label, icon: Glyphs.chevron_down, onTap: toggle),
  );

  /// "Saved 4m", from the draft's own timestamp: a menu entry says how long
  /// ago the bridge wrote it. A stamp this build cannot read says only that it
  /// was saved, never a time it made up.
  String _savedWords(DraftVersion draft) {
    final at = DateTime.tryParse(draft.updatedAt);
    if (at == null) return 'Saved';
    return 'Saved ${relativeAge(at, widget.now ?? DateTime.now())}';
  }

  /// The note a stale composer draws above what it can still start, or the
  /// whole message when a fixture asks for that state.
  ///
  /// One description, drawn from both places: a stale composer is usable and a
  /// stale state is that same note, so there is no second wording to drift.
  Widget _staleNote() => const StateMessage.stale(
    age: '4m',
    detail: 'The lists that fill the prompt may have moved',
  );

  String get _heading =>
      widget.model.kind == NewWorkKind.workItem ? 'New work item' : 'New agent';

  /// One §7 state, shown where the composer would be: a project that could not
  /// be read has nothing to start in, and a fixture pumps it here rather than
  /// inventing a prompt.
  Widget _stateMessage(StateKind state) {
    final back = StateAction(
      'Back',
      onTap: () => Navigator.of(context).maybePop(),
    );
    return PageBody(
      title: _heading,
      subtitle: projectName(widget.project),
      children: [
        switch (state) {
          StateKind.loading => const StateMessage.loading(lines: 4),
          StateKind.empty => StateMessage.empty(
            message: 'This project has nothing to start from yet.',
            action: back,
          ),
          StateKind.stale => _staleNote(),
          StateKind.error => StateMessage.error(
            message: widget.model.failure ?? 'The project could not be read.',
            retry: StateAction(
              'Try again',
              onTap: () => unawaited(widget.model.load()),
            ),
          ),
          StateKind.unauthorized => const StateMessage.unauthorized(),
          StateKind.unavailable => StateMessage.unavailable(
            host: widget.host,
            lastSeen: '4m',
            action: back,
          ),
          StateKind.planned => StateMessage.planned(
            name: _heading,
            note: 'Not built yet',
          ),
        },
      ],
    );
  }
}

/// The question a start refused for D5's permission asks (external agents,
/// EA-2 task 11), drawn where the work starts rather than in a sheet of its
/// own: what the permission means, and `Allow and start` as the one primary
/// action.
///
/// `Not now` closes it and changes nothing else — the draft is exactly as it
/// was, so the person can start Marshal's own instead.
class AgentPermissionBox extends StatelessWidget {
  const AgentPermissionBox({super.key, required this.model});

  final NewWorkModel model;

  @override
  Widget build(BuildContext context) {
    final needed = model.needsPermission;
    if (needed == null) return const SizedBox.shrink();
    final e = Ember.of(context);
    return Box(
      tone: BoxTone.attention,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        mainAxisSize: MainAxisSize.min,
        children: [
          Text(
            'Allow external agents in ${projectName(needed.project)}?',
            style: e.bodyStrong,
          ),
          const SizedBox(height: Space.s4),
          Text(
            '${needed.agent} reads this project\'s own agent settings and '
            'hooks, and runs on this machine as you. Allow it only in a '
            'project you trust.',
            style: e.small.tint(e.muted),
          ),
          const SizedBox(height: Space.s12),
          Wrap(
            spacing: Space.s8,
            runSpacing: Space.s8,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              Btn.primary(
                'Allow and start',
                onTap: model.starting
                    ? null
                    : () => unawaited(model.allowAndStart()),
              ),
              Btn('Not now', onTap: model.declinePermission),
            ],
          ),
        ],
      ),
    );
  }
}
