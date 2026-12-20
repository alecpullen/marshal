import 'dart:async';

import '../../model/fleet_store.dart' show describeFailure;
import '../../model/recipes_model.dart';
import '../../model/schedules_model.dart';
import '../kit/kit.dart';
import '../sections/section_page.dart';
import 'automations_place.dart' show AutomationsTabs;
import 'confirm_action.dart';

/// The Schedules tab of Automations (F7 decision 4): the list, a new schedule,
/// an edit, a run now, and a delete behind a confirmation.
class SchedulesTab extends StatelessWidget {
  const SchedulesTab({
    super.key,
    required this.model,
    this.tabs,
    this.state,
    this.projects = const [],
    this.recipes,
    this.onOpenAgent,
  });

  final SchedulesModel model;

  /// The tab bar the section page draws; null when the tab is shown alone.
  final AutomationsTabs? tabs;

  /// The state the shell knows.
  final StateKind? state;

  /// The host's projects, the one this window last used first: a new schedule
  /// starts on the first, and the picker offers every one of them.
  final List<String> projects;

  /// The recipes a schedule can pick, when the shell holds them. Null leaves
  /// the recipe a text field, as a test or a fixture without recipes has it.
  final RecipesModel? recipes;

  /// Opens the agent a schedule's last run started, when the shell offers a
  /// way to open one.
  final void Function(String agentId)? onOpenAgent;

  @override
  Widget build(BuildContext context) {
    return SectionPage<Schedule>(
      title: 'Schedules',
      subtitle: 'Cron entries that start a recipe without you',
      model: model,
      tabs: tabs?.items,
      tabIndex: tabs?.index ?? 0,
      onTab: tabs?.onChanged,
      trailing: tabs?.trailing,
      state: state,
      createLabel: 'New schedule',
      blank: () => SchedulesModel.blank(
        project: projects.isEmpty ? null : projects.first,
      ),
      detailTitle: (schedule) =>
          schedule.name.isEmpty ? 'New schedule' : schedule.name,
      emptyMessage: 'A schedule you add runs a recipe here, on its cron.',
      row: (schedule, onTap) => RowItem(
        name: schedule.name.isEmpty ? schedule.recipe : schedule.name,
        description: _about(schedule),
        value: _state(schedule),
        onTap: onTap,
      ),
      detail: (context, schedule) => _ScheduleForm(
        model: model,
        schedule: schedule,
        projects: projects,
        recipes: recipes,
        onOpenAgent: onOpenAgent,
      ),
    );
  }

  /// Opens a new schedule's form — the one the section page's own New opens.
  static void create(
    BuildContext context,
    SchedulesModel model, {
    List<String> projects = const [],
    RecipesModel? recipes,
    void Function(String agentId)? onOpenAgent,
  }) {
    openSectionDetail<Schedule>(
      context,
      model: model,
      detail: (context, schedule) => _ScheduleForm(
        model: model,
        schedule: schedule,
        projects: projects,
        recipes: recipes,
        onOpenAgent: onOpenAgent,
      ),
      item: SchedulesModel.blank(
        project: projects.isEmpty ? null : projects.first,
      ),
      title: 'New schedule',
    );
  }

  /// What the schedule does, in one line: its recipe, its cron and timezone,
  /// and the project or repo it runs on. A schedule with a diagnostic says
  /// so first, so a broken one is visible before it fails.
  static String _about(Schedule schedule) {
    final parts = <String>[];
    final diagnostic = (schedule.diagnostic ?? '').trim();
    if (diagnostic.isNotEmpty) parts.add('Needs attention');
    parts.add(schedule.recipe.isEmpty ? 'No recipe yet' : schedule.recipe);
    final cron = schedule.cron.isEmpty ? 'No cron yet' : schedule.cron;
    final timezone = (schedule.timezone ?? '').trim();
    parts.add(timezone.isEmpty || timezone == 'UTC' ? cron : '$cron $timezone');
    final target = _target(schedule);
    if (target.isNotEmpty) parts.add(target);
    return parts.join(' · ');
  }

  /// Where it runs: the project's last path part, or the repo and its ref.
  static String _target(Schedule schedule) {
    final repo = (schedule.repoID ?? '').trim();
    if (repo.isNotEmpty) {
      final ref = (schedule.ref ?? '').trim();
      return ref.isEmpty ? repo : '$repo@$ref';
    }
    final project = (schedule.project ?? '').trim();
    if (project.isEmpty) return '';
    final parts = project.split('/').where((part) => part.isNotEmpty).toList();
    return parts.isEmpty ? project : parts.last;
  }

  /// Where it stands: needs attention with a diagnostic, paused, or what the
  /// last run answered.
  static String _state(Schedule schedule) {
    if ((schedule.diagnostic ?? '').trim().isNotEmpty) {
      return 'Needs attention';
    }
    if (!schedule.enabled) return 'Paused';
    final result = schedule.lastResult ?? '';
    return result.isEmpty ? 'Never run' : result;
  }
}

/// A schedule's detail: its target, recipe, declared inputs, cron and
/// timezone, then its run status and the two things a schedule does beyond
/// being edited — it runs now, and it is deleted.
///
/// The controllers hold what is typed; every keystroke is an edit of the
/// model's open item, so Save is the shared one and leaving asks about it.
class _ScheduleForm extends StatefulWidget {
  const _ScheduleForm({
    required this.model,
    required this.schedule,
    this.projects = const [],
    this.recipes,
    this.onOpenAgent,
  });

  final SchedulesModel model;
  final Schedule schedule;
  final List<String> projects;
  final RecipesModel? recipes;
  final void Function(String agentId)? onOpenAgent;

  @override
  State<_ScheduleForm> createState() => _ScheduleFormState();
}

class _ScheduleFormState extends State<_ScheduleForm> {
  late final _name = TextEditingController(text: widget.schedule.name);
  late final _cron = TextEditingController(text: widget.schedule.cron);
  late final _timezone = TextEditingController(
    text: widget.schedule.timezone ?? '',
  );
  late final _project = TextEditingController(
    text: widget.schedule.project ?? '',
  );
  late final _ref = TextEditingController(text: widget.schedule.ref ?? '');
  late final _recipeField = TextEditingController(
    text: widget.schedule.recipe,
  );

  /// The declared inputs' values, one controller per input of the picked
  /// recipe. A key the new recipe does not declare is dropped.
  final _inputs = <String, TextEditingController>{};

  late String _recipeName = widget.schedule.recipe;

  /// Whether the schedule targets a registered repo rather than a local
  /// project. A repo the bridge keeps is one with a repo id.
  late bool _registered = (widget.schedule.repoID ?? '').isNotEmpty;

  late String _repoID = widget.schedule.repoID ?? '';

  /// The registered repos, read the first time a person picks one.
  List<Repo>? _repos;
  var _loadingRepos = false;

  var _confirming = false;
  var _running = false;
  String? _note;
  String? _error;

  /// Whether a person has changed anything in this form since it opened. An
  /// untouched form follows a refreshed row; a touched one keeps what was
  /// typed even through a stale save's reload, which is briefly clean.
  var _touched = false;

  @override
  void initState() {
    super.initState();
    _askRecipes();
    widget.recipes?.addListener(_recipesChanged);
    _syncInputs();
    if (_registered) unawaited(_loadRepos());
  }

  @override
  void didUpdateWidget(_ScheduleForm oldWidget) {
    super.didUpdateWidget(oldWidget);
    var recipesChanged = false;
    if (oldWidget.recipes != widget.recipes) {
      oldWidget.recipes?.removeListener(_recipesChanged);
      _askRecipes();
      widget.recipes?.addListener(_recipesChanged);
      recipesChanged = true;
    }
    // A live refresh follows the row while nothing is being edited
    // ([SchedulesModel.followsRows]), so the item handed to the form changes
    // but its State — and so its controllers — is reused. Re-seed them from
    // the refreshed row, or the next edit would save the stale values over
    // what another surface changed. An untouched form is the only one that
    // follows: a stale save's reload is briefly clean, and must keep what was
    // typed.
    if (!_touched &&
        !widget.model.hasUnsavedEdits &&
        !identical(widget.schedule, oldWidget.schedule)) {
      _reseed(widget.schedule);
    } else if (recipesChanged) {
      _syncInputs();
    }
  }

  /// Re-seeds the controllers and picker state from [schedule], so a form
  /// that followed a refreshed row shows (and saves) what that row holds now.
  void _reseed(Schedule schedule) {
    void set(TextEditingController controller, String value) {
      if (controller.text != value) controller.text = value;
    }

    set(_name, schedule.name);
    set(_cron, schedule.cron);
    set(_timezone, schedule.timezone ?? '');
    set(_project, schedule.project ?? '');
    set(_ref, schedule.ref ?? '');
    set(_recipeField, schedule.recipe);
    _recipeName = schedule.recipe;
    _registered = (schedule.repoID ?? '').isNotEmpty;
    _repoID = schedule.repoID ?? '';
    final held = schedule.inputs ?? const <String, String>{};
    final declared = _declaredInputs;
    final names = {for (final input in declared) input.name};
    for (final input in declared) {
      final controller = _inputs.putIfAbsent(
        input.name,
        () => TextEditingController(),
      );
      set(controller, held[input.name] ?? '');
    }
    for (final key in _inputs.keys.toList(growable: false)) {
      if (names.contains(key)) continue;
      _inputs.remove(key)?.dispose();
    }
    if (_registered) unawaited(_loadRepos());
  }

  @override
  void dispose() {
    widget.recipes?.removeListener(_recipesChanged);
    for (final controller in [
      _name,
      _cron,
      _timezone,
      _project,
      _ref,
      _recipeField,
      ..._inputs.values,
    ]) {
      controller.dispose();
    }
    super.dispose();
  }

  /// The recipe the picked name declares, or null when no listed recipe has
  /// it — a typed name, or a section with no recipes to read.
  Recipe? get _selected {
    final recipes = widget.recipes;
    if (recipes == null) return null;
    for (final recipe in recipes.items) {
      if (recipe.name == _recipeName) return recipe;
    }
    return null;
  }

  /// The inputs the picked recipe declares, in the recipe's own order.
  List<RecipeInput> get _declaredInputs => _selected?.inputs ?? const [];

  /// Reads the recipes when the form opens and none were read yet.
  void _askRecipes() {
    final recipes = widget.recipes;
    if (recipes == null) return;
    if (recipes.items.isNotEmpty || recipes.loading) return;
    unawaited(recipes.load());
  }

  void _recipesChanged() {
    if (!mounted) return;
    setState(_syncInputs);
  }

  /// Keeps one controller per input the picked recipe declares, and drops
  /// every key the recipe does not.
  void _syncInputs() {
    final declared = _declaredInputs;
    final names = {for (final input in declared) input.name};
    final held = widget.schedule.inputs ?? const <String, String>{};
    for (final input in declared) {
      _inputs.putIfAbsent(
        input.name,
        () => TextEditingController(text: held[input.name] ?? ''),
      );
    }
    for (final key in _inputs.keys.toList(growable: false)) {
      if (names.contains(key)) continue;
      _inputs.remove(key)?.dispose();
    }
  }

  /// The open item with what the fields hold now.
  Schedule _edited({bool? enabled}) {
    final held = widget.schedule;
    final project = _project.text.trim();
    final recipe = _recipeName.trim();
    final ref = _ref.text.trim();
    final timezone = _timezone.text.trim();
    final inputs = <String, String>{};
    if (_selected != null) {
      for (final input in _declaredInputs) {
        final value = _inputs[input.name]?.text.trim() ?? '';
        if (value.isNotEmpty) inputs[input.name] = value;
      }
    } else if (held.inputs != null) {
      inputs.addAll(held.inputs!);
    }
    return Schedule(
      id: held.id,
      name: _name.text,
      recipe: recipe,
      project: _registered ? null : (project.isEmpty ? null : project),
      repoID: _registered && _repoID.isNotEmpty ? _repoID : null,
      ref: _registered && ref.isNotEmpty ? ref : null,
      inputs: inputs.isEmpty ? null : inputs,
      cron: _cron.text,
      timezone: timezone.isEmpty ? null : timezone,
      enabled: enabled ?? held.enabled,
      lastRun: held.lastRun,
      lastRunAgent: held.lastRunAgent,
      lastResult: held.lastResult,
      ownerID: held.ownerID,
    );
  }

  void _changed({bool? enabled}) {
    _touched = true;
    setState(() {
      _note = null;
      _error = null;
    });
    widget.model.change(_edited(enabled: enabled));
  }

  /// Switches between a local project and a registered repo, clearing what
  /// the other target holds.
  void _chooseTarget({required bool registered}) {
    if (_registered == registered) return;
    _touched = true;
    setState(() {
      _registered = registered;
      if (registered) {
        _project.clear();
      } else {
        _repoID = '';
        _ref.clear();
      }
      _note = null;
      _error = null;
    });
    if (registered) unawaited(_loadRepos());
    widget.model.change(_edited());
  }

  void _selectProject(String path) {
    _project.text = path;
    _changed();
  }

  void _selectRepo(String id) {
    _touched = true;
    setState(() {
      _repoID = id;
      _note = null;
      _error = null;
    });
    widget.model.change(_edited());
  }

  /// Picks [name] as the recipe and drops the keys it does not declare.
  void _selectRecipe(String name) {
    _touched = true;
    setState(() {
      _recipeName = name;
      _recipeField.text = name;
      _syncInputs();
      _note = null;
      _error = null;
    });
    widget.model.change(_edited());
  }

  Future<void> _loadRepos() async {
    if (_repos != null || _loadingRepos) return;
    setState(() => _loadingRepos = true);
    try {
      final repos = await widget.model.repos();
      if (!mounted) return;
      setState(() {
        _loadingRepos = false;
        _repos = repos;
      });
    } catch (error) {
      if (!mounted) return;
      setState(() {
        _loadingRepos = false;
        _error = describeFailure(error);
      });
    }
  }

  Future<void> _run() async {
    setState(() {
      _running = true;
      _note = null;
      _error = null;
    });
    try {
      // The run's own read updates the row with what the bridge started, so
      // the note and the status show it at once.
      await widget.model.runNow(widget.schedule);
      if (!mounted) return;
      setState(() {
        _running = false;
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

  Future<void> _delete() async {
    setState(() => _error = null);
    try {
      await widget.model.delete(widget.schedule);
    } catch (error) {
      if (!mounted) return;
      setState(() => _error = describeFailure(error));
      return;
    }
    if (!mounted) return;
    Navigator.of(context).maybePop();
  }

  /// The recipe's title, else its name.
  static String _recipeTitle(Recipe recipe) {
    final title = recipe.title ?? '';
    return title.isEmpty ? recipe.name : title;
  }

  /// The exact moment in UTC, so it reads the same wherever the window is.
  static String _when(String stamp) {
    final at = DateTime.tryParse(stamp);
    if (at == null) return stamp;
    final utc = at.toUtc();
    String two(int value) => value.toString().padLeft(2, '0');
    return '${utc.year}-${two(utc.month)}-${two(utc.day)} '
        '${two(utc.hour)}:${two(utc.minute)} UTC';
  }

  static String _nextRun(Schedule schedule) {
    if (!schedule.enabled) return 'Paused';
    final next = (schedule.nextRun ?? '').trim();
    if (next.isEmpty) return 'Not scheduled';
    return _when(next);
  }

  static String _lastRun(Schedule schedule) {
    final at = _when((schedule.lastRun ?? '').trim());
    final result = (schedule.lastResult ?? '').trim();
    if (at.isEmpty && result.isEmpty) return 'Never run';
    if (at.isEmpty) return result;
    if (result.isEmpty) return at;
    return '$at · $result';
  }

  Widget _recipePicker(Ember e) {
    final recipes = widget.recipes;
    final items = recipes?.items ?? const <Recipe>[];
    if (recipes == null || items.isEmpty) {
      return Field(
        label: 'Recipe',
        controller: _recipeField,
        hint: 'gate',
        onChanged: (value) {
          setState(() {
            _recipeName = value;
            _note = null;
            _error = null;
          });
          widget.model.change(_edited());
        },
      );
    }
    final selected = _selected;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text('Recipe', style: e.small.tint(e.muted)),
        const SizedBox(height: Space.s6),
        Menu(
          choices: [
            for (final recipe in items)
              MenuChoice(
                _recipeTitle(recipe),
                (recipe.description ?? '').isNotEmpty
                    ? recipe.description!
                    : recipe.name,
                onSelect: () => _selectRecipe(recipe.name),
              ),
          ],
          anchor: (context, toggle) => Btn(
            selected == null ? 'Choose a recipe' : _recipeTitle(selected),
            onTap: () {
              _askRecipes();
              toggle();
            },
          ),
        ),
      ],
    );
  }

  Widget _repoPicker(Ember e) {
    final repos = _repos;
    if (repos == null) {
      return Align(
        alignment: Alignment.centerLeft,
        child: Btn(
          'Choose a repository',
          onTap: _loadingRepos ? null : () => unawaited(_loadRepos()),
        ),
      );
    }
    if (repos.isEmpty) {
      return Text(
        'No registered repository names a forge on this host. Add one in '
        'Settings, under Connections.',
        style: e.small.tint(e.muted),
      );
    }
    return Menu(
      choices: [
        for (final repo in repos)
          MenuChoice(repo.id, repo.url, onSelect: () => _selectRepo(repo.id)),
      ],
      anchor: (context, toggle) => Btn(
        _repoID.isEmpty ? 'Choose a repository' : _repoID,
        onTap: toggle,
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final schedule = widget.schedule;
    final saved = schedule.id.isNotEmpty;
    final diagnostic = (schedule.diagnostic ?? '').trim();
    final declared = _declaredInputs;
    final lastRunAgent = (schedule.lastRunAgent ?? '').trim();
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (diagnostic.isNotEmpty) ...[
          Box(
            tone: BoxTone.failing,
            child: Text(diagnostic, style: e.body),
          ),
          const SizedBox(height: Space.s16),
        ],
        Field(
          label: 'Name',
          controller: _name,
          hint: 'Nightly gate',
          onChanged: (_) => _changed(),
        ),
        const SizedBox(height: Space.s16),
        Text('Target', style: e.small.tint(e.muted)),
        const SizedBox(height: Space.s6),
        Wrap(
          spacing: Space.s8,
          runSpacing: Space.s8,
          children: [
            Btn(
              'Local project',
              selected: !_registered,
              onTap: () => _chooseTarget(registered: false),
            ),
            Btn(
              'Registered repo',
              selected: _registered,
              onTap: () => _chooseTarget(registered: true),
            ),
          ],
        ),
        const SizedBox(height: Space.s12),
        if (_registered) ...[
          _repoPicker(e),
          const SizedBox(height: Space.s12),
          Field(
            label: 'Ref',
            controller: _ref,
            hint: 'main',
            onChanged: (_) => _changed(),
          ),
        ] else ...[
          if (widget.projects.isNotEmpty) ...[
            Menu(
              choices: [
                for (final path in widget.projects)
                  MenuChoice(
                    path,
                    'Run the schedule in this project',
                    onSelect: () => _selectProject(path),
                  ),
              ],
              anchor: (context, toggle) =>
                  Btn('Choose a project', onTap: toggle),
            ),
            const SizedBox(height: Space.s12),
          ],
          Field(
            label: 'Project',
            controller: _project,
            hint: '/home/you/marshal',
            onChanged: (_) => _changed(),
          ),
        ],
        const SizedBox(height: Space.s16),
        _recipePicker(e),
        for (final input in declared) ...[
          const SizedBox(height: Space.s12),
          Field(
            key: ValueKey('schedule-input-${input.name}'),
            label:
                '${input.label ?? input.name}'
                '${input.required == true ? ' (required)' : ''}',
            controller: _inputs[input.name],
            hint: input.label ?? input.name,
            onChanged: (_) => _changed(),
          ),
        ],
        const SizedBox(height: Space.s12),
        Field(
          label: 'Cron',
          controller: _cron,
          hint: '0 3 * * *',
          mono: true,
          onChanged: (_) => _changed(),
        ),
        const SizedBox(height: Space.s12),
        Field(
          label: 'Timezone',
          controller: _timezone,
          hint: 'UTC or Australia/Sydney',
          onChanged: (_) => _changed(),
        ),
        const SizedBox(height: Space.s16),
        Wrap(
          spacing: Space.s8,
          runSpacing: Space.s8,
          children: [
            Btn(
              schedule.enabled ? 'Pause it' : 'Enable it',
              onTap: () => _changed(enabled: !schedule.enabled),
            ),
            Btn('Run it now', onTap: !saved || _running ? null : _run),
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
        if (saved) ...[
          const SizedBox(height: Space.s20),
          const Label('Runs'),
          const SizedBox(height: Space.s8),
          Text('Next run: ${_nextRun(schedule)}', style: e.small),
          const SizedBox(height: Space.s4),
          Text('Last run: ${_lastRun(schedule)}', style: e.small),
          if (lastRunAgent.isNotEmpty && widget.onOpenAgent != null) ...[
            const SizedBox(height: Space.s8),
            Align(
              alignment: Alignment.centerLeft,
              child: Btn(
                'Open last run',
                onTap: () => widget.onOpenAgent!(lastRunAgent),
              ),
            ),
          ],
          const SizedBox(height: Space.s20),
          if (_confirming)
            ConfirmAction(
              question: 'Delete ${_label(schedule)}?',
              loss:
                  'The schedule and its record of the last run are deleted. '
                  'Work it already started keeps running.',
              confirmLabel: 'Delete it',
              onConfirm: _delete,
              onCancel: () => setState(() => _confirming = false),
            )
          else
            Align(
              alignment: Alignment.centerLeft,
              child: Btn(
                'Delete this schedule',
                onTap: () => setState(() => _confirming = true),
              ),
            ),
        ],
      ],
    );
  }

  static String _label(Schedule schedule) =>
      schedule.name.isEmpty ? schedule.recipe : schedule.name;
}
