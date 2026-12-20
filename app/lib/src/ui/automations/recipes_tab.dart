import '../../model/fleet_store.dart' show describeFailure;
import '../../model/recipes_model.dart';
import '../kit/kit.dart';
import '../sections/section_page.dart';
import 'automations_place.dart' show AutomationsTabs;
import 'confirm_action.dart';

/// The Recipes tab of Automations (F7 decision 4): the bridge's built-in
/// recipes and the user's own, each with copy, edit and run.
///
/// A built-in recipe cannot be edited or deleted — the bridge refuses both —
/// so its detail is read only and offers copying it under a new name.
class RecipesTab extends StatelessWidget {
  const RecipesTab({
    super.key,
    required this.model,
    this.tabs,
    this.state,
    this.onOpenAgent,
  });

  final RecipesModel model;

  /// The tab bar the section page draws; null when the tab is shown alone.
  final AutomationsTabs? tabs;

  /// The state the shell knows.
  final StateKind? state;

  /// Opens the agent a run started, when the shell offers a way there.
  final ValueChanged<String>? onOpenAgent;

  @override
  Widget build(BuildContext context) {
    return SectionPage<Recipe>(
      title: 'Recipes',
      subtitle: 'A saved prompt, with its inputs and limits',
      model: model,
      tabs: tabs?.items,
      tabIndex: tabs?.index ?? 0,
      onTab: tabs?.onChanged,
      trailing: tabs?.trailing,
      state: state,
      createLabel: 'New recipe',
      blank: RecipesModel.blank,
      detailTitle: (recipe) =>
          recipe.name.isEmpty ? 'New recipe' : _name(recipe),
      emptyMessage:
          'A recipe appears here once the bridge has one; write one of your '
          'own, or copy a built-in.',
      row: (recipe, onTap) => RowItem(
        name: _name(recipe),
        description: _about(recipe),
        value: (recipe.builtin ?? false) ? 'Built-in' : 'Yours',
        onTap: onTap,
      ),
      detail: (context, recipe) => _RecipeForm(
        model: model,
        recipe: recipe,
        onOpenAgent: onOpenAgent,
      ),
    );
  }

  /// Opens a new recipe's form — the one the section page's own New opens.
  static void create(
    BuildContext context,
    RecipesModel model, {
    ValueChanged<String>? onOpenAgent,
  }) {
    openSectionDetail<Recipe>(
      context,
      model: model,
      detail: (context, recipe) => _RecipeForm(
        model: model,
        recipe: recipe,
        onOpenAgent: onOpenAgent,
      ),
      item: RecipesModel.blank(),
      title: 'New recipe',
    );
  }

  /// What the recipe is called: its title when it has one, else its name.
  static String _name(Recipe recipe) {
    final title = recipe.title ?? '';
    return title.isEmpty ? recipe.name : title;
  }

  /// Its name and kind, in one line.
  static String _about(Recipe recipe) {
    final diagnostic = recipe.diagnostic ?? '';
    if (diagnostic.isNotEmpty) return '$diagnostic · ${recipe.name}';
    return '${recipe.name} · ${recipe.kind}';
  }
}

/// One declared input's edit: its name, its label, and whether it is required.
class _InputDraft {
  _InputDraft([RecipeInput? input])
    : name = TextEditingController(text: input?.name ?? ''),
      label = TextEditingController(text: input?.label ?? ''),
      required = input?.required ?? false;

  final TextEditingController name;
  final TextEditingController label;
  bool required;

  String get nameValue => name.text.trim();
  String get labelValue => label.text.trim();

  void dispose() {
    name.dispose();
    label.dispose();
  }
}

/// A recipe's detail. The fields are the edit, so the shared Save stores it;
/// running and copying are the section's own actions, and deleting confirms.
class _RecipeForm extends StatefulWidget {
  const _RecipeForm({
    required this.model,
    required this.recipe,
    this.onOpenAgent,
  });

  final RecipesModel model;
  final Recipe recipe;
  final ValueChanged<String>? onOpenAgent;

  @override
  State<_RecipeForm> createState() => _RecipeFormState();
}

class _RecipeFormState extends State<_RecipeForm> {
  late final _name = TextEditingController(text: widget.recipe.name);
  late final _title = TextEditingController(text: widget.recipe.title ?? '');
  late final _description = TextEditingController(
    text: widget.recipe.description ?? '',
  );
  late final _prompt = TextEditingController(text: widget.recipe.prompt);
  late final _minutes = TextEditingController(
    text: widget.recipe.limits?.maxMinutes?.toString() ?? '',
  );
  late final _usd = TextEditingController(
    text: widget.recipe.limits?.maxUSD?.toString() ?? '',
  );
  final _project = TextEditingController();
  final _ref = TextEditingController();
  final _copyAs = TextEditingController();
  final _drafts = <_InputDraft>[];
  final _retired = <_InputDraft>[];
  final _runInputs = <String, TextEditingController>{};
  var _confirming = false;
  var _running = false;
  var _copying = false;

  /// The open detail started as a new recipe. Snapshot at open so typing a
  /// name an existing recipe holds never flips the form out of create mode
  /// mid-keystroke.
  late final bool _creating;

  /// The open recipe is a built-in: its authoring fields are read only.
  late final bool _builtin;

  late String _kind;
  late String _mode;
  late bool _auto;
  late String _output;
  var _byRepo = false;
  var _repoID = '';
  String? _note;
  String? _error;
  String? _lastAgentId;

  @override
  void initState() {
    super.initState();
    final recipe = widget.recipe;
    _creating = widget.model.isCreating;
    _builtin = recipe.builtin ?? false;
    _kind = const ['prompt', 'sdd', 'swarm'].contains(recipe.kind)
        ? recipe.kind
        : 'prompt';
    final mode = recipe.mode ?? 'act';
    _mode = mode == 'ask' || mode == 'plan' ? mode : 'act';
    _auto = recipe.auto ?? false;
    final output = recipe.output ?? '';
    _output = const ['none', 'review-findings', 'ci-result'].contains(output)
        ? output
        : 'none';
    for (final input in recipe.inputs ?? const <RecipeInput>[]) {
      _drafts.add(_InputDraft(input));
    }
    _syncRunInputs();
  }

  @override
  void didUpdateWidget(_RecipeForm oldWidget) {
    super.didUpdateWidget(oldWidget);
    _syncRunInputs();
  }

  @override
  void dispose() {
    for (final controller in [
      _name,
      _title,
      _description,
      _prompt,
      _minutes,
      _usd,
      _project,
      _ref,
      _copyAs,
    ]) {
      controller.dispose();
    }
    for (final draft in [..._drafts, ..._retired]) {
      draft.dispose();
    }
    for (final controller in _runInputs.values) {
      controller.dispose();
    }
    super.dispose();
  }

  /// Keeps one controller per declared input's value, dropping the ones the
  /// recipe no longer declares and disposing them at the form's end rather than
  /// while a field may still read them.
  void _syncRunInputs() {
    final names = {
      for (final input in widget.recipe.inputs ?? const <RecipeInput>[])
        input.name,
    };
    for (final name in _runInputs.keys.toList(growable: false)) {
      if (names.contains(name)) continue;
      final controller = _runInputs.remove(name);
      if (controller != null) _retiredControllers.add(controller);
    }
    for (final name in names) {
      _runInputs.putIfAbsent(name, TextEditingController.new);
    }
  }

  /// Run values of inputs the recipe stopped declaring: disposed with the form
  /// so no field still reading one sees it gone.
  final _retiredControllers = <TextEditingController>[];

  /// The inline error when the typed name is one the section already holds.
  String? get _nameError {
    final text = _name.text.trim();
    if (text.isEmpty) return null;
    if (!widget.model.items.any((held) => held.name == text)) return null;
    return 'A recipe named "$text" already exists.';
  }

  /// The time limit as typed, or null when blank or not a whole number of
  /// minutes at least zero.
  int? get _maxMinutes {
    final text = _minutes.text.trim();
    if (text.isEmpty) return null;
    final value = int.tryParse(text);
    return value != null && value >= 0 ? value : null;
  }

  /// Why the time limit is not a usable number, when something was typed.
  String? get _minutesError {
    final text = _minutes.text.trim();
    if (text.isEmpty) return null;
    return _maxMinutes == null
        ? 'A whole number of minutes, or blank for no limit.'
        : null;
  }

  /// The spend limit as typed, or null when blank or not a non-negative
  /// amount.
  double? get _maxUSD {
    final text = _usd.text.trim();
    if (text.isEmpty) return null;
    final value = double.tryParse(text);
    return value != null && value.isFinite && value >= 0 ? value : null;
  }

  /// Why the spend limit is not a usable amount, when something was typed.
  String? get _usdError {
    final text = _usd.text.trim();
    if (text.isEmpty) return null;
    return _maxUSD == null
        ? 'A dollar amount, like 2.5, or blank for no limit.'
        : null;
  }

  /// The open item with what the fields hold now. A new title that is empty
  /// is no title at all, which is what the wire means by an absent one.
  Recipe _edited() {
    final held = widget.recipe;
    final title = _title.text.trim();
    final description = _description.text.trim();
    final maxMinutes = _maxMinutes;
    final maxUSD = _maxUSD;
    final limits = maxMinutes == null && maxUSD == null
        ? null
        : RecipeLimits(maxMinutes: maxMinutes, maxUSD: maxUSD);
    final inputs = [
      for (final draft in _drafts)
        if (draft.nameValue.isNotEmpty)
          RecipeInput(
            name: draft.nameValue,
            label: draft.labelValue.isEmpty ? null : draft.labelValue,
            required: draft.required ? true : null,
          ),
    ];
    return Recipe(
      name: _creating ? _name.text.trim() : held.name,
      title: title.isEmpty ? null : title,
      description: description.isEmpty ? null : description,
      kind: _kind,
      mode: _mode,
      auto: _mode == 'act' ? _auto : null,
      workspace: held.workspace,
      routing: held.routing,
      inputs: inputs.isEmpty ? null : inputs,
      prompt: _prompt.text,
      limits: limits,
      output: _output,
      builtin: held.builtin,
      diagnostic: held.diagnostic,
    );
  }

  void _changed() {
    setState(() {
      _note = null;
      _error = null;
    });
    widget.model.change(_edited());
  }

  void _addInput() {
    setState(() => _drafts.add(_InputDraft()));
    _changed();
  }

  void _removeInput(_InputDraft draft) {
    setState(() {
      _drafts.remove(draft);
      _retired.add(draft);
    });
    _changed();
  }

  void _toggleRequired(_InputDraft draft) {
    setState(() => draft.required = !draft.required);
    _changed();
  }

  /// The words a declared input's field is labelled with: its label when it
  /// has one, else its name, marked when the recipe requires it.
  static String _inputLabel(RecipeInput input) {
    final label = (input.label?.isNotEmpty ?? false) ? input.label! : input.name;
    return (input.required ?? false) ? '$label (required)' : label;
  }

  Future<void> _run() async {
    final recipe = widget.recipe;
    final inputs = recipe.inputs ?? const <RecipeInput>[];
    final values = <String, String>{};
    final missing = <String>[];
    for (final input in inputs) {
      final value = _runInputs[input.name]?.text.trim() ?? '';
      values[input.name] = value;
      if ((input.required ?? false) && value.isEmpty) {
        missing.add(_inputLabel(input));
      }
    }
    if (missing.isNotEmpty) {
      setState(() {
        _note = null;
        _error = 'Answer ${missing.join(', ')} before running it.';
      });
      return;
    }
    final projects = widget.model.projects;
    final project = _byRepo
        ? ''
        : _project.text.trim().isEmpty && projects.isNotEmpty
        ? projects.first
        : _project.text.trim();
    final repoID = _byRepo ? _repoID : '';
    final ref = _byRepo ? _ref.text.trim() : '';
    if (!_byRepo && project.isEmpty) {
      setState(() {
        _note = null;
        _error = 'Give the project to run it in.';
      });
      return;
    }
    if (_byRepo && repoID.isEmpty) {
      setState(() {
        _note = null;
        _error = 'Choose a repository first.';
      });
      return;
    }
    setState(() {
      _running = true;
      _note = null;
      _error = null;
      _lastAgentId = null;
    });
    try {
      final agentId = await widget.model.run(
        recipe,
        project: project,
        repoID: repoID,
        ref: ref,
        inputs: values,
      );
      if (!mounted) return;
      setState(() {
        _running = false;
        _lastAgentId = agentId;
        _note = 'Started. Its agent is in the sidebar while it runs.';
      });
    } catch (error) {
      if (!mounted) return;
      setState(() {
        _running = false;
        _error = describeFailure(error);
      });
    }
  }

  Future<void> _copy() async {
    final as = _copyAs.text.trim();
    if (as.isEmpty) {
      setState(() => _error = 'Give the copy a name first.');
      return;
    }
    setState(() {
      _copying = true;
      _note = null;
      _error = null;
    });
    try {
      final copied = await widget.model.copy(widget.recipe, as);
      if (!mounted) return;
      _copyAs.clear();
      setState(() {
        _copying = false;
        _note = 'Copied to ${copied.name}. It can be edited now.';
      });
    } catch (error) {
      if (!mounted) return;
      setState(() {
        _copying = false;
        _error = describeFailure(error);
      });
    }
  }

  Future<void> _delete() async {
    setState(() => _error = null);
    try {
      await widget.model.delete(widget.recipe);
    } catch (error) {
      if (!mounted) return;
      setState(() => _error = describeFailure(error));
      return;
    }
    if (!mounted) return;
    Navigator.of(context).maybePop();
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final recipe = widget.recipe;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (_builtin) ...[
          Text(
            'A built-in recipe cannot be changed or deleted. Copy it under a '
            'name of your own, then edit the copy.',
            style: e.small.tint(e.muted),
          ),
          const SizedBox(height: Space.s12),
        ],
        if (_creating) ...[
          Field(
            label: 'Name',
            controller: _name,
            enabled: !_builtin,
            mono: true,
            hint: 'nightly-gate',
            error: _nameError,
            onChanged: (_) => _changed(),
          ),
          const SizedBox(height: Space.s12),
        ],
        Field(
          label: 'Title',
          controller: _title,
          enabled: !_builtin,
          hint: 'Nightly gate',
          onChanged: (_) => _changed(),
        ),
        const SizedBox(height: Space.s12),
        Field(
          label: 'Description',
          controller: _description,
          enabled: !_builtin,
          hint: 'Run the gate on a pull request',
          onChanged: (_) => _changed(),
        ),
        const SizedBox(height: Space.s12),
        Field.multiline(
          label: 'Prompt',
          controller: _prompt,
          enabled: !_builtin,
          hint: 'Run the gate on {{ branch }}',
          onChanged: (_) => _changed(),
        ),
        const SizedBox(height: Space.s16),
        _Choices(
          label: 'Kind',
          options: const ['prompt', 'sdd', 'swarm'],
          selected: _kind,
          onSelected: _builtin
              ? null
              : (kind) {
                  setState(() => _kind = kind);
                  _changed();
                },
        ),
        const SizedBox(height: Space.s16),
        _Choices(
          label: 'Mode',
          options: const ['act', 'ask', 'plan'],
          selected: _mode,
          onSelected: _builtin
              ? null
              : (mode) {
                  setState(() => _mode = mode);
                  _changed();
                },
        ),
        if (_mode == 'act') ...[
          const SizedBox(height: Space.s16),
          _Choices(
            label: 'Auto',
            options: const ['On', 'Off'],
            selected: _auto ? 'On' : 'Off',
            onSelected: _builtin
                ? null
                : (choice) {
                    setState(() => _auto = choice == 'On');
                    _changed();
                  },
          ),
        ],
        const SizedBox(height: Space.s16),
        _Choices(
          label: 'Output',
          options: const ['none', 'review-findings', 'ci-result'],
          selected: _output,
          onSelected: _builtin
              ? null
              : (output) {
                  setState(() => _output = output);
                  _changed();
                },
        ),
        const SizedBox(height: Space.s16),
        Field(
          label: 'Time limit, in minutes',
          controller: _minutes,
          enabled: !_builtin,
          hint: '30',
          error: _minutesError,
          onChanged: (_) => _changed(),
        ),
        const SizedBox(height: Space.s12),
        Field(
          label: 'Spend limit, in dollars',
          controller: _usd,
          enabled: !_builtin,
          hint: '2.5',
          error: _usdError,
          onChanged: (_) => _changed(),
        ),
        const SizedBox(height: Space.s20),
        Text('Inputs', style: e.small.tint(e.muted)),
        const SizedBox(height: Space.s8),
        for (var i = 0; i < _drafts.length; i++) ...[
          if (i > 0) const SizedBox(height: Space.s12),
          _inputEditor(_drafts[i]),
        ],
        if (!_builtin) ...[
          const SizedBox(height: Space.s12),
          Align(
            alignment: Alignment.centerLeft,
            child: Btn('Add input', onTap: _addInput),
          ),
        ],
        if (!_creating) ...[
          const SizedBox(height: Space.s20),
          _runSection(context, recipe),
          const SizedBox(height: Space.s20),
          Field(
            label: 'Copy it as',
            controller: _copyAs,
            hint: 'nightly-gate',
          ),
          const SizedBox(height: Space.s12),
          Align(
            alignment: Alignment.centerLeft,
            child: Btn(
              _copying ? 'Copying' : 'Copy it',
              onTap: _copying ? null : _copy,
            ),
          ),
        ],
        if (!_builtin && !_creating) ...[
          const SizedBox(height: Space.s20),
          if (_confirming)
            ConfirmAction(
              question: 'Delete ${recipe.name}?',
              loss:
                  'The recipe is deleted. Schedules that name it keep running '
                  'nothing until they name another.',
              confirmLabel: 'Delete it',
              onConfirm: _delete,
              onCancel: () => setState(() => _confirming = false),
            )
          else
            Align(
              alignment: Alignment.centerLeft,
              child: Btn(
                'Delete this recipe',
                onTap: () => setState(() => _confirming = true),
              ),
            ),
        ],
      ],
    );
  }

  /// One declared input's editor: its name, its label, whether it is required,
  /// and the button that removes it.
  Widget _inputEditor(_InputDraft draft) {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Row(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Expanded(
              child: Field(
                label: 'Name',
                controller: draft.name,
                enabled: !_builtin,
                mono: true,
                hint: 'branch',
                onChanged: (_) => _changed(),
              ),
            ),
            const SizedBox(width: Space.s8),
            Expanded(
              child: Field(
                label: 'Label',
                controller: draft.label,
                enabled: !_builtin,
                hint: 'Branch',
                onChanged: (_) => _changed(),
              ),
            ),
          ],
        ),
        const SizedBox(height: Space.s8),
        Wrap(
          spacing: Space.s8,
          runSpacing: Space.s8,
          children: [
            Btn(
              'Required',
              selected: draft.required,
              onTap: _builtin ? null : () => _toggleRequired(draft),
            ),
            Btn(
              'Remove',
              onTap: _builtin ? null : () => _removeInput(draft),
            ),
          ],
        ),
      ],
    );
  }

  /// The run controls: one field a declared input, the target it runs on, and
  /// the button that starts it.
  Widget _runSection(BuildContext context, Recipe recipe) {
    final e = Ember.of(context);
    final inputs = recipe.inputs ?? const <RecipeInput>[];
    final repos = widget.model.repos;
    final projects = widget.model.projects;
    final project = _project.text.trim().isEmpty && projects.isNotEmpty
        ? projects.first
        : _project.text.trim();
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Text('Run', style: e.small.tint(e.muted)),
        const SizedBox(height: Space.s8),
        for (var i = 0; i < inputs.length; i++) ...[
          if (i > 0) const SizedBox(height: Space.s12),
          Field(
            label: _inputLabel(inputs[i]),
            controller: _runInputs[inputs[i].name],
            onChanged: (_) => setState(() => _error = null),
          ),
        ],
        if (repos.isNotEmpty) ...[
          const SizedBox(height: Space.s16),
          _Choices(
            label: 'Run it in',
            options: const ['Project', 'Repository'],
            selected: _byRepo ? 'Repository' : 'Project',
            onSelected: (choice) => setState(() {
              _byRepo = choice == 'Repository';
              _error = null;
            }),
          ),
        ],
        const SizedBox(height: Space.s12),
        if (_byRepo) ...[
          Menu(
            choices: [
              for (final repo in repos)
                MenuChoice(
                  repo.id,
                  repo.url,
                  onSelect: () => setState(() {
                    _repoID = repo.id;
                    _error = null;
                  }),
                ),
            ],
            anchor: (context, toggle) => Btn(
              _repoID.isEmpty ? 'Choose a repository' : _repoID,
              icon: Glyphs.chevron_down,
              onTap: toggle,
            ),
          ),
          const SizedBox(height: Space.s12),
          Field(
            label: 'Ref',
            controller: _ref,
            mono: true,
            hint: 'main',
            onChanged: (_) => setState(() => _error = null),
          ),
        ] else ...[
          if (projects.isNotEmpty) ...[
            Menu(
              choices: [
                for (final root in projects)
                  MenuChoice(
                    root,
                    'Run it in this project',
                    onSelect: () => setState(() {
                      _project.text = root;
                      _error = null;
                    }),
                  ),
              ],
              anchor: (context, toggle) => Btn(
                project.isEmpty ? 'Choose a project' : project,
                icon: Glyphs.chevron_down,
                onTap: toggle,
              ),
            ),
            const SizedBox(height: Space.s12),
          ],
          Field(
            label: 'Project to run it in',
            controller: _project,
            hint: '/home/you/marshal',
            onChanged: (_) => setState(() => _error = null),
          ),
        ],
        const SizedBox(height: Space.s16),
        Wrap(
          spacing: Space.s8,
          runSpacing: Space.s8,
          children: [
            Btn('Run it', onTap: _running ? null : _run),
            if (_lastAgentId != null &&
                _lastAgentId!.isNotEmpty &&
                widget.onOpenAgent != null)
              Btn(
                'Open agent',
                onTap: () => widget.onOpenAgent!(_lastAgentId!),
              ),
          ],
        ),
        if (_note != null) ...[
          const SizedBox(height: Space.s12),
          Text(_note!, style: e.small.tint(e.muted)),
        ],
        if (_error != null) ...[
          const SizedBox(height: Space.s12),
          Text(_error!, style: e.small.tint(e.err)),
        ],
      ],
    );
  }
}

/// A labelled row of choices, drawn as buttons: the selected one is primary,
/// so the choice is never colour alone. A null [onSelected] leaves the buttons
/// drawn but disabled.
class _Choices extends StatelessWidget {
  const _Choices({
    required this.label,
    required this.options,
    required this.selected,
    required this.onSelected,
  });

  final String label;
  final List<String> options;
  final String selected;
  final ValueChanged<String>? onSelected;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final onSelected = this.onSelected;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(label, style: e.small.tint(e.muted)),
        const SizedBox(height: Space.s6),
        Wrap(
          spacing: Space.s8,
          runSpacing: Space.s8,
          children: [
            for (final option in options)
              option == selected
                  ? Btn.primary(
                      option,
                      onTap: onSelected == null
                          ? null
                          : () => onSelected(option),
                    )
                  : Btn(
                      option,
                      onTap: onSelected == null
                          ? null
                          : () => onSelected(option),
                    ),
          ],
        ),
      ],
    );
  }
}
