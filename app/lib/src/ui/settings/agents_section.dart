import 'dart:async';

import '../../model/agent_accounts_model.dart';
import '../../model/agents_model.dart';
import '../../model/agent_registry_model.dart';
import '../../model/fleet_store.dart' show describeFailure;
import '../../model/section_model.dart' show SaveState;
import '../automations/confirm_action.dart';
import '../kit/kit.dart';
import '../sections/detail_host.dart' show openDetail;
import '../sections/section_page.dart';
import 'agent_accounts_page.dart';
import 'agent_registry_sheet.dart' show showAgentRegistrySheet;

/// Settings' Agents section (docs/external-agents/design.md, plan 2 task 10):
/// the agents Marshal holds, the ones this machine was found to have, and the
/// projects allowed to start one.
///
/// Every row leads with what is wrong when something is: an agent whose turn
/// would be refused says why in its row, not after it is opened. A test is the
/// one way to learn an agent's own modes and whether it is signed in, so the
/// two mode menus are pills until it has been run.
class AgentsSection extends StatelessWidget {
  const AgentsSection({
    super.key,
    required this.model,
    this.registry,
    this.state,
    this.machine = 'this machine',
    this.accounts,
  });

  final AgentsModel model;

  /// The accounts of this host's agents. With it, an agent that signs in opens
  /// its own page; without it, every agent opens its settings alone.
  final AgentAccountsModel? accounts;

  /// The ACP registry this host can install from (plan 3 Task 9). Without one
  /// there is nothing to browse, and the section offers no such action.
  final AgentRegistryModel? registry;

  /// The state the shell knows, when it knows more than the model does.
  final StateKind? state;

  /// The machine the agents run on, as this section says it: `this machine`
  /// when the daemon is this one, else the host's name. A person signs in
  /// there, so the words follow the host the section is open on.
  final String machine;

  @override
  Widget build(BuildContext context) {
    // Listening here, not only in the page, so the empty words follow a daemon
    // that turns out to be too old to run an external agent at all.
    return AnimatedBuilder(
      animation: Listenable.merge([model, ?accounts]),
      builder: (context, _) {
        final accounts = this.accounts;
        final open = accounts?.openAgent;
        if (accounts == null || open == null) return _page(context);
        final row = model.items
            .where((r) => r.kind == AgentRowKind.configured && r.id == open)
            .firstOrNull;
        return AgentAccountsPage(
          model: accounts,
          agent: row,
          machine: machine,
          state: state,
          onSettings: row == null ? null : () => _settings(context, row),
        );
      },
    );
  }

  Widget _page(BuildContext context) {
    // A 501 is not a silence: this daemon answers, and its marshal is older
    // than the feature. Nothing here can work, and a retry cannot change it,
    // so the section says so where its rows would be instead of pretending
    // that no agent was found (design-system.md §7).
    final away = model.unavailable;
    return SectionPage<AgentRow>(
      title: 'External agents',
      subtitle: 'Other coding agents Marshal can run',
      model: model,
      state: state,
      emptyMessage: away
          ? AgentsModel.unavailableMessage
          : 'No agent was found on this machine. Add one by its command.',
      createLabel: away ? null : 'Custom agent',
      blank: away ? null : AgentsModel.blank,
      actions: [
        if (!away && registry != null)
          Btn('Browse agents', onTap: () => unawaited(_browse(context))),
      ],
      detailTitle: (row) => row.title.isEmpty ? 'Custom agent' : row.title,
      header: [_AgentsNote(machine: machine)],
      group: (row) => switch (row.kind) {
        AgentRowKind.configured => 'Configured',
        AgentRowKind.detected => 'On this machine',
        AgentRowKind.project => 'Allowed projects',
      },
      row: (row, onTap) => RowItem(
        name: row.title,
        description: row.description,
        value: row.value,
        onTap: switch (row.kind) {
          AgentRowKind.configured =>
            _hasAccounts(row)
                ? () {
                    accounts!.open(row.id);
                  }
                : onTap,
          // A found agent is added as what the catalog knows it to be, so its
          // row opens that detail unsaved; one that is not installed has
          // nothing to add and says what is missing and where to install it.
          AgentRowKind.detected =>
            row.installed
                ? () => _add(context, row)
                : () => _show(context, row),
          AgentRowKind.project => () => _show(context, row),
        },
      ),
      detail: (context, row) => _AgentDetail(
        model: model,
        row: row,
        machine: machine,
        registry: registry,
      ),
    );
  }

  /// Whether a configured agent has a page of its own: one that signs in with
  /// its own program, or can keep accounts.
  bool _hasAccounts(AgentRow row) =>
      accounts != null && (row.ownSignIn || _program(row) == 'claude');

  static String _program(AgentRow row) {
    final line = row.program.isNotEmpty
        ? row.program
        : row.commandLine.split(' ').first;
    return line.split(RegExp(r'[/\\]')).last;
  }

  /// The settings for how an agent runs, as its row always opened them.
  void _settings(BuildContext context, AgentRow row) =>
      openSectionDetail<AgentRow>(
        context,
        model: model,
        item: row,
        title: row.title,
        detail: (context, row) => _AgentDetail(
          model: model,
          row: row,
          machine: machine,
          registry: registry,
        ),
      );

  /// Opens the ACP registry, where an agent that is not on this machine comes
  /// from (plan 3 Task 9).
  Future<void> _browse(BuildContext context) async {
    final registry = this.registry;
    if (registry == null) return;
    await showAgentRegistrySheet(context, model: registry, host: machine);
  }

  /// Opens a detected or project row: a fact to read, with no fields to save.
  void _show(BuildContext context, AgentRow row) => openSectionDetail<AgentRow>(
    context,
    model: model,
    item: row,
    title: row.title,
    readOnly: true,
    detail: (context, row) => _AgentDetail(
      model: model,
      row: row,
      machine: machine,
      registry: registry,
    ),
  );

  /// Opens a found agent as what the catalog knows it to be, unsaved, with
  /// Add as the one primary action.
  ///
  /// It is a detail of its own rather than the page's because a save that
  /// creates reads `Add`, and the page's own save is `Save`.
  Future<void> _add(BuildContext context, AgentRow detected) async {
    model.edit(model.adding(detected));
    await openDetail(
      context,
      title: detected.title,
      body: _AddingBody(model: model, machine: machine, registry: registry),
      actions: [_AddActions(model: model)],
    );
    // Closed without saving, or never saved: the edit is not held.
    model.cancel();
  }
}

/// Opens one agent's detail as its row does: a configured agent's settings,
/// or a found or project row read-only. It exists for a screen fixture that
/// renders the detail on its first frame.
void openAgentDetail(
  BuildContext context,
  AgentsModel model,
  AgentRow row, {
  String machine = 'this machine',
  AgentRegistryModel? registry,
  bool readOnly = false,
}) => openSectionDetail<AgentRow>(
  context,
  model: model,
  item: row,
  title: row.title,
  readOnly: readOnly,
  detail: (context, row) => _AgentDetail(
    model: model,
    row: row,
    machine: machine,
    registry: registry,
  ),
);

/// The words every agent's page opens with (plan 2 task 10): how signing in
/// works, and how far Marshal's rules go.
class _AgentsNote extends StatelessWidget {
  const _AgentsNote({required this.machine});

  final String machine;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Box(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text('Each agent signs in with its own program.', style: e.body),
          const SizedBox(height: Space.s8),
          Text(
            'Marshal never sees your login. Sign in by running the agent’s own '
            'command on $machine, then come back and test it.',
            style: e.small.tint(e.muted),
          ),
          const SizedBox(height: Space.s8),
          Text(
            'Marshal answers an agent’s permission requests with your rules. '
            'It is not a sandbox: an agent acts without asking wherever its '
            'own settings allow it.',
            style: e.small.tint(e.muted),
          ),
        ],
      ),
    );
  }
}

/// The detail the `Add` sheet draws: the agent as the catalog has it, and the
/// bridge's refusal, when there is one, above its fields.
class _AddingBody extends StatelessWidget {
  const _AddingBody({
    required this.model,
    required this.machine,
    required this.registry,
  });

  final AgentsModel model;
  final String machine;
  final AgentRegistryModel? registry;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return AnimatedBuilder(
      animation: model,
      builder: (context, _) {
        final row = model.editing;
        final refusal = model.saveError;
        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            if (refusal != null) ...[
              Text(refusal, style: e.body.tint(e.err)),
              const SizedBox(height: Space.s16),
            ],
            if (row != null)
              _AgentDetail(
                model: model,
                row: row,
                machine: machine,
                registry: registry,
              ),
          ],
        );
      },
    );
  }
}

/// The `Add` sheet's one primary action, and its way out. It saves the agent
/// the catalog describes and closes; a refusal keeps the sheet open.
class _AddActions extends StatelessWidget {
  const _AddActions({required this.model});

  final AgentsModel model;

  @override
  Widget build(BuildContext context) {
    return AnimatedBuilder(
      animation: model,
      builder: (context, _) {
        final saving = model.saveState == SaveState.saving;
        return Wrap(
          spacing: Space.s8,
          runSpacing: Space.s8,
          children: [
            Btn.primary(
              saving ? 'Adding' : 'Add',
              onTap: saving ? null : () => unawaited(_add(context)),
            ),
            Btn(
              'Cancel',
              onTap: saving ? null : () => Navigator.maybePop(context),
            ),
          ],
        );
      },
    );
  }

  Future<void> _add(BuildContext context) async {
    await model.save();
    if (model.saveState != SaveState.clean) return;
    if (context.mounted) Navigator.of(context).maybePop();
  }
}

/// One row's detail, by what the row is: an agent to edit, an agent that is
/// not installed, or a project that may start one.
class _AgentDetail extends StatelessWidget {
  const _AgentDetail({
    required this.model,
    required this.row,
    required this.machine,
    required this.registry,
  });

  final AgentsModel model;
  final AgentRow row;
  final String machine;

  /// The registry whose already-read rows say which version a rollback goes
  /// back to (plan 3, task 9); null when this host can install nothing.
  final AgentRegistryModel? registry;

  @override
  Widget build(BuildContext context) => switch (row.kind) {
    AgentRowKind.configured => _ConfiguredForm(
      model: model,
      row: row,
      machine: machine,
      registry: registry,
    ),
    AgentRowKind.detected => _DetectedDetail(row: row),
    AgentRowKind.project => _ProjectDetail(model: model, row: row),
  };
}

/// A configured agent: its label and command, the modes it answers and acts
/// in, the variables it is given, its keys, a test, and removing it.
class _ConfiguredForm extends StatefulWidget {
  const _ConfiguredForm({
    required this.model,
    required this.row,
    required this.machine,
    required this.registry,
  });

  final AgentsModel model;
  final AgentRow row;
  final String machine;

  /// The registry whose already-read rows say which version a rollback goes
  /// back to (plan 3, task 9).
  final AgentRegistryModel? registry;

  @override
  State<_ConfiguredForm> createState() => _ConfiguredFormState();
}

class _ConfiguredFormState extends State<_ConfiguredForm> {
  late final _label = TextEditingController(text: widget.row.title);
  late final _command = TextEditingController(text: widget.row.commandLine);
  late final _envPass = TextEditingController(text: widget.row.envPass);

  /// The key whose value is being written, or null. `''` names one Marshal
  /// does not know: the person types its name first.
  String? _key;
  var _confirmingRemoval = false;
  String? _failure;

  @override
  void dispose() {
    _label.dispose();
    _command.dispose();
    _envPass.dispose();
    super.dispose();
  }

  AgentRow get _row => widget.row;

  void _changed({String? askMode, String? actMode}) {
    final next = _row.copyWith(
      title: _label.text,
      commandLine: _command.text,
      envPass: _envPass.text,
      askMode: askMode,
      actMode: actMode,
    );
    widget.model.change(next);
  }

  Future<void> _run(Future<void> Function() action) async {
    setState(() => _failure = null);
    try {
      await action();
    } catch (error) {
      if (mounted) setState(() => _failure = describeFailure(error));
    }
  }

  Future<void> _remove() async {
    await _run(() => widget.model.remove(_row));
    if (!mounted || _failure != null) return;
    Navigator.of(context).maybePop();
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final row = _row;
    final failure = _failure;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (row.personal) ...[
          Text(
            "Google's terms do not let people share one account, so only its "
            'owner can use it.',
            style: e.small.tint(e.muted),
          ),
          if (row.ownerOnly && row.person.isNotEmpty) ...[
            const SizedBox(height: Space.s4),
            Text(
              'Only ${row.person} can use it.',
              style: e.small.tint(e.muted),
            ),
          ],
          if (isAntigravityAgent(row)) ...[
            const SizedBox(height: Space.s12),
            Text(
              'It runs from a folder of its own, with none of your own '
              'Antigravity rules. Sign in once with:',
              style: e.small.tint(e.muted),
            ),
            const SizedBox(height: Space.s4),
            Text('marshal agents login antigravity', style: e.mono),
          ],
          const SizedBox(height: Space.s16),
        ],
        Field(
          label: 'Label',
          hint: 'What you call it',
          controller: _label,
          onChanged: (_) => _changed(),
        ),
        const SizedBox(height: Space.s16),
        Field(
          label: 'Command',
          hint: 'agent-acp --flag',
          controller: _command,
          onChanged: (_) => _changed(),
        ),
        const SizedBox(height: Space.s8),
        Text(
          'A program and its arguments. It is not run by a shell.',
          style: e.small.tint(e.muted),
        ),
        if (row.changed) ...[
          const SizedBox(height: Space.s12),
          Text(
            'This program has changed since Marshal installed it. Some agents '
            'update themselves; reinstall it if you did not expect that.',
            style: e.small.tint(e.warn),
          ),
        ],
        const SizedBox(height: Space.s20),
        _ModeField(
          label: 'While asking first',
          mode: row.askMode,
          result: widget.model.result,
          onSelect: (mode) => _changed(askMode: mode),
        ),
        const SizedBox(height: Space.s16),
        _ModeField(
          label: 'While acting',
          mode: row.actMode,
          result: widget.model.result,
          onSelect: (mode) => _changed(actMode: mode),
        ),
        const SizedBox(height: Space.s20),
        Field(
          label: 'Variables to pass',
          hint: 'GEMINI_API_KEY',
          controller: _envPass,
          onChanged: (_) => _changed(),
        ),
        const SizedBox(height: Space.s8),
        Text(
          'Only a short list of ordinary variables is passed otherwise. Values '
          'are set in your config file, and the Studio cannot read them.',
          style: e.small.tint(e.muted),
        ),
        if (row.envNames.isNotEmpty) ...[
          const SizedBox(height: Space.s4),
          Text(
            'Set in your config: ${row.envNames.join(', ')}',
            style: e.small.tint(e.muted),
          ),
        ],
        const SizedBox(height: Space.s20),
        ..._keys(context, row),
        const SizedBox(height: Space.s20),
        _TestRow(model: widget.model, row: row, machine: widget.machine),
        _RollbackAction(registry: widget.registry, agent: row.id),
        if (failure != null) ...[
          const SizedBox(height: Space.s12),
          Text(failure, style: e.small.tint(e.err)),
        ],
        if (!widget.model.isNew(row)) ...[
          const SizedBox(height: Space.s20),
          if (_confirmingRemoval)
            ConfirmAction(
              question: 'Remove ${row.title}?',
              // An agent Marshal installed is Marshal's files: removing the
              // entry deletes them, and that is the loss the person confirms.
              loss: row.version.isEmpty
                  ? 'Agents that ran on it can still be read. They cannot '
                        'run another turn.'
                  : 'Its files are deleted. Agents that ran on it can still '
                        'be read. They cannot run another turn.',
              confirmLabel: 'Remove the agent',
              onConfirm: () => unawaited(_remove()),
              onCancel: () => setState(() => _confirmingRemoval = false),
            )
          else
            Align(
              alignment: Alignment.centerLeft,
              child: Btn(
                'Remove',
                onTap: () => setState(() => _confirmingRemoval = true),
              ),
            ),
        ],
      ],
    );
  }

  /// The keys an agent takes. One that signs in with its own program takes
  /// none: Marshal holds nothing for it, and the section says so rather than
  /// drawing an empty list.
  List<Widget> _keys(BuildContext context, AgentRow row) {
    final e = Ember.of(context);
    if (row.ownSignIn) {
      final program = (row.signIn ?? '').trim();
      return [
        Text(
          program.isEmpty
              ? '${row.title} signs in with its own program. Marshal keeps '
                    'nothing for it.'
              : '${row.title} signs in with $program itself. Marshal keeps '
                    'nothing for it.',
          style: e.body.tint(e.muted),
        ),
      ];
    }
    // A key is set on an agent that is saved: one being added has no name on
    // the daemon yet, so its key rows arrive after Add.
    if (widget.model.isNew(row)) return const [];
    final names = <String>{...row.keys, ...row.secrets}.toList()..sort();
    final field = _key;
    return [
      Text('Keys', style: e.small.tint(e.muted)),
      const SizedBox(height: Space.s8),
      Rows([
        for (final name in names)
          RowItem(
            name: name,
            description: row.secrets.contains(name) ? 'Set' : 'Not set',
            mono: true,
            onTap: () => setState(() => _key = name),
          ),
        RowItem(
          name: 'Another variable',
          description: 'A name Marshal does not offer',
          onTap: () => setState(() => _key = ''),
        ),
      ]),
      const SizedBox(height: Space.s8),
      Text(
        widget.model.keyStore == 'file'
            ? 'Kept in a file only you can read, given only to this agent, '
                  'and never shown again.'
            : 'Kept in this machine’s keychain, given only to this agent, and '
                  'never shown again.',
        style: e.small.tint(e.muted),
      ),
      if (field != null) ...[
        const SizedBox(height: Space.s12),
        _KeyField(
          key: ValueKey('key:$field'),
          model: widget.model,
          row: row,
          variable: field,
          isSet: field.isNotEmpty && row.secrets.contains(field),
          onDone: () => setState(() => _key = null),
        ),
      ],
    ];
  }
}

/// `Go back to <version>`, when Marshal kept the version before this one
/// (plan 3, task 9).
///
/// The registry model is the only thing that knows a previous version, and it
/// knows it only once its list has been read — by `Browse agents`. Nothing is
/// fetched from here: an agent whose previous version nothing has said has no
/// line at all, which is not an error.
class _RollbackAction extends StatefulWidget {
  const _RollbackAction({required this.registry, required this.agent});

  final AgentRegistryModel? registry;

  /// The configured entry's name, which is what a rollback is asked for.
  final String agent;

  @override
  State<_RollbackAction> createState() => _RollbackActionState();
}

class _RollbackActionState extends State<_RollbackAction> {
  var _confirming = false;

  Future<void> _go(String version) async {
    final registry = widget.registry;
    if (registry == null || registry.rollingBack) return;
    await registry.rollback(widget.agent);
    if (!mounted) return;
    // A refusal keeps the question open, with the bridge's words under it.
    if (registry.rollbackError.isEmpty) setState(() => _confirming = false);
  }

  @override
  Widget build(BuildContext context) {
    final registry = widget.registry;
    if (registry == null) return const SizedBox.shrink();
    return AnimatedBuilder(
      animation: registry,
      builder: (context, _) {
        final previous = registry.previousFor(widget.agent);
        if (previous.isEmpty) return const SizedBox.shrink();
        final e = Ember.of(context);
        final busy = registry.rollingBack;
        final failure = registry.rollbackError;
        return Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            const SizedBox(height: Space.s16),
            if (_confirming)
              ConfirmAction(
                question: 'Go back to $previous?',
                loss:
                    'The version installed now is replaced by the one before '
                    'it. Agents already running keep the version they '
                    'started with.',
                confirmLabel: busy ? 'Going back' : 'Go back',
                onConfirm: () => unawaited(_go(previous)),
                onCancel: () => setState(() => _confirming = false),
              )
            else
              Align(
                alignment: Alignment.centerLeft,
                child: Btn(
                  'Go back to $previous',
                  onTap: () => setState(() => _confirming = true),
                ),
              ),
            if (failure.isNotEmpty) ...[
              const SizedBox(height: Space.s8),
              Text(failure, style: e.small.tint(e.err)),
            ],
          ],
        );
      },
    );
  }
}

/// One of the two mode menus: the modes the last test found, and the stored
/// mode among them. Before a test there is nothing to list, so the stored mode
/// — or the agent's own — is a pill that says how to fill the menu.
class _ModeField extends StatelessWidget {
  const _ModeField({
    required this.label,
    required this.mode,
    required this.result,
    required this.onSelect,
  });

  final String label;

  /// The mode the entry stores, `''` for the agent's own.
  final String mode;

  final AgentTest? result;
  final ValueChanged<String> onSelect;

  /// The stored mode's name, as the test gave it, or the agent's own.
  static String _nameOf(String id, List<(String, String)> modes) {
    if (id.isEmpty) return 'The agent’s own';
    for (final (modeID, name) in modes) {
      if (modeID == id) return name.isEmpty ? id : name;
    }
    return id;
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final answer = result;
    final modes = answer?.modes ?? const <(String, String)>[];
    final shown = _nameOf(mode, modes);
    // A mode the test did not list is still what the entry stores: it is
    // shown, and said to be one this version does not offer.
    final unlisted =
        answer != null &&
        mode.isNotEmpty &&
        !modes.any((found) => found.$1 == mode);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(label, style: e.small.tint(e.muted)),
        const SizedBox(height: Space.s6),
        if (answer == null)
          // Nothing lists the modes yet: the stored mode is a fact, and the
          // test is what fills the menu.
          Pill(shown, tooltip: 'Test the agent to see its modes')
        else
          Menu(
            choices: [
              MenuChoice(
                'The agent’s own',
                'Whatever the agent does when nothing is asked',
                onSelect: () => onSelect(''),
              ),
              for (final (id, name) in modes)
                MenuChoice(
                  name.isEmpty ? id : name,
                  id == mode ? 'Stored now' : 'Marshal asks in this mode',
                  onSelect: () => onSelect(id),
                ),
              if (unlisted)
                MenuChoice(
                  mode,
                  'not offered by this version',
                  onSelect: () => onSelect(mode),
                ),
            ],
            anchor: (context, toggle) => Btn(shown, onTap: toggle),
          ),
        if (unlisted) ...[
          const SizedBox(height: Space.s4),
          Text(
            '$shown is not offered by this version.',
            style: e.small.tint(e.muted),
          ),
        ],
      ],
    );
  }
}

/// The write-only value of one variable, or of one the person names first.
///
/// It goes one way, as a provider's key does: nothing here reads a value back,
/// so the field starts empty every time it is opened and is empty again once
/// the value is stored.
class _KeyField extends StatefulWidget {
  const _KeyField({
    super.key,
    required this.model,
    required this.row,
    required this.variable,
    required this.isSet,
    required this.onDone,
  });

  final AgentsModel model;
  final AgentRow row;

  /// The variable this field writes, or `''` for one the person names.
  final String variable;

  /// Whether a value is already stored for it, which is what offers Remove.
  final bool isSet;

  final VoidCallback onDone;

  @override
  State<_KeyField> createState() => _KeyFieldState();
}

class _KeyFieldState extends State<_KeyField> {
  late final _name = TextEditingController(text: widget.variable);
  final _value = TextEditingController();
  var _busy = false;
  String? _error;

  @override
  void dispose() {
    _name.dispose();
    _value.dispose();
    super.dispose();
  }

  String get _variable => _name.text.trim();

  Future<void> _set() async {
    if (_variable.isEmpty || _value.text.isEmpty) return;
    setState(() {
      _busy = true;
      _error = null;
    });
    try {
      await widget.model.setSecret(widget.row, _variable, _value.text);
    } catch (error) {
      if (mounted) setState(() => _error = describeFailure(error));
      return;
    } finally {
      if (mounted) setState(() => _busy = false);
    }
    // The value is nowhere now: not in the field, not in the model.
    _value.clear();
    if (mounted) widget.onDone();
  }

  Future<void> _remove() async {
    setState(() {
      _busy = true;
      _error = null;
    });
    try {
      await widget.model.removeSecret(widget.row, _variable);
    } catch (error) {
      if (mounted) setState(() => _error = describeFailure(error));
      return;
    } finally {
      if (mounted) setState(() => _busy = false);
    }
    if (mounted) widget.onDone();
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final naming = widget.variable.isEmpty;
    return Box(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          if (naming) ...[
            Field(
              label: 'Variable',
              hint: 'GEMINI_API_KEY',
              controller: _name,
              enabled: !_busy,
              onChanged: (_) => setState(() => _error = null),
            ),
            const SizedBox(height: Space.s12),
          ],
          Field(
            label: naming ? 'New value' : 'New value for $_variable',
            hint: 'Paste the value; it is never shown again',
            controller: _value,
            enabled: !_busy,
            onChanged: (_) => setState(() => _error = null),
          ),
          if (_error case final message?) ...[
            const SizedBox(height: Space.s8),
            Text(message, style: e.small.tint(e.err)),
          ],
          const SizedBox(height: Space.s12),
          Wrap(
            spacing: Space.s8,
            runSpacing: Space.s8,
            children: [
              Btn.primary(
                _busy ? 'Saving' : 'Save key',
                onTap: _busy || _value.text.isEmpty || _variable.isEmpty
                    ? null
                    : () => unawaited(_set()),
              ),
              Btn('Cancel', onTap: _busy ? null : widget.onDone),
              if (widget.isSet)
                Btn('Remove', onTap: _busy ? null : () => unawaited(_remove())),
            ],
          ),
        ],
      ),
    );
  }
}

/// The test of an agent (plan 2 task 10): while it runs it reads `Testing`,
/// and its answer is the agent's own name, version and program, whether it is
/// signed in, and what it said when it failed.
class _TestRow extends StatelessWidget {
  const _TestRow({
    required this.model,
    required this.row,
    required this.machine,
  });

  final AgentsModel model;
  final AgentRow row;
  final String machine;

  @override
  Widget build(BuildContext context) {
    final answer = model.result;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Align(
          alignment: Alignment.centerLeft,
          child: Btn(
            model.testing ? 'Testing' : 'Test',
            onTap: model.testing ? null : () => unawaited(model.test()),
          ),
        ),
        if (answer != null) ...[
          const SizedBox(height: Space.s12),
          _TestAnswer(answer: answer, row: row, machine: machine),
        ],
      ],
    );
  }
}

/// What a test found, in the words a person needs: the agent's own, and what
/// to do about it.
class _TestAnswer extends StatelessWidget {
  const _TestAnswer({
    required this.answer,
    required this.row,
    required this.machine,
  });

  final AgentTest answer;
  final AgentRow row;
  final String machine;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final error = answer.error;
    final failed = error != null && !answer.needsSignIn;
    final name = [
      answer.name,
      answer.version,
    ].where((word) => word.trim().isNotEmpty).join(' ');
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        if (name.isNotEmpty)
          Text(name, style: e.bodyStrong)
        else if (!failed)
          Text(row.title, style: e.bodyStrong),
        if (answer.programPath.isNotEmpty) ...[
          const SizedBox(height: Space.s2),
          Text(answer.programPath, style: e.mono),
        ],
        if (!failed) ...[
          const SizedBox(height: Space.s4),
          Text(
            answer.needsSignIn ? 'Needs signing in' : 'Signed in',
            style: e.small.tint(e.muted),
          ),
        ],
        if (failed) ...[
          const SizedBox(height: Space.s4),
          Text(error, style: e.body.tint(e.err)),
        ],
        if (answer.needsSignIn) ...[
          if (error != null) ...[
            const SizedBox(height: Space.s4),
            Text(error, style: e.small.tint(e.muted)),
          ],
          const SizedBox(height: Space.s4),
          Text(
            'Run ${(row.signIn ?? '').trim()} in a terminal on $machine, then '
            'test again.',
            style: e.small.tint(e.muted),
          ),
        ],
        for (final missing in answer.missingEnv) ...[
          const SizedBox(height: Space.s4),
          Text(
            '$missing is not set for the daemon. A project’s own shell may set '
            'it; a key kept here always reaches the agent.',
            style: e.small.tint(e.warn),
          ),
        ],
      ],
    );
  }
}

/// A found agent this machine does not have: what is missing, and where to
/// install it from — as text, so the command can be copied.
class _DetectedDetail extends StatelessWidget {
  const _DetectedDetail({required this.row});

  final AgentRow row;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final docs = row.docs ?? '';
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        if (row.personal) ...[
          Text(
            "Google's terms do not let people share one account, so only its "
            'owner can use it.',
            style: e.small.tint(e.muted),
          ),
          const SizedBox(height: Space.s8),
        ],
        Text(row.description, style: e.body),
        if (row.personal && isAntigravityAgent(row)) ...[
          const SizedBox(height: Space.s12),
          Text(
            'It runs from a folder of its own, with none of your own '
            'Antigravity rules. Sign in once with:',
            style: e.small.tint(e.muted),
          ),
          const SizedBox(height: Space.s4),
          Text('marshal agents login antigravity', style: e.mono),
        ],
        if (docs.isNotEmpty) ...[
          const SizedBox(height: Space.s12),
          Text('Installs from', style: e.small.tint(e.muted)),
          const SizedBox(height: Space.s4),
          // As text to copy: this is a person's next step in a terminal, not
          // an action the Studio takes.
          Text(docs, style: e.mono),
        ],
        if (_isClaude(row)) ...[
          const SizedBox(height: Space.s12),
          Text(
            'Claude Code is yours: Marshal runs the copy you installed, and '
            'never changes it.',
            style: e.small.tint(e.muted),
          ),
        ],
      ],
    );
  }
}

/// Whether a row is the catalog's Claude, which runs a program the person
/// installed and keeps for itself.
bool _isClaude(AgentRow row) =>
    row.id == 'claude' || row.title == 'Claude Agent';

/// A project that may start an external agent (design.md D5): what the
/// permission does, and taking it back.
class _ProjectDetail extends StatefulWidget {
  const _ProjectDetail({required this.model, required this.row});

  final AgentsModel model;
  final AgentRow row;

  @override
  State<_ProjectDetail> createState() => _ProjectDetailState();
}

class _ProjectDetailState extends State<_ProjectDetail> {
  var _confirming = false;
  String? _error;

  Future<void> _revoke() async {
    setState(() => _error = null);
    try {
      await widget.model.revoke(widget.row);
    } catch (error) {
      if (mounted) setState(() => _error = describeFailure(error));
      return;
    }
    if (mounted) Navigator.of(context).maybePop();
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Text(widget.row.description, style: e.mono),
        const SizedBox(height: Space.s12),
        Text(
          'An external agent loads this project’s own settings and hooks, and '
          'one driven by a program does not ask its own “do you trust this '
          'folder?” question first, so Marshal asks here. Allowing it lets an '
          'agent run in this project. The permission is one per project root, '
          'for every external agent: it does not apply the project’s Marshal '
          'config, hooks or plugins, and trust still does not come from the '
          'Studio.',
          style: e.body.tint(e.muted),
        ),
        if (widget.model.hasAntigravity) ...[
          const SizedBox(height: Space.s12),
          Text(
            'Antigravity also starts the servers this project lists in '
            '.agents/mcp_config.json.',
            style: e.small.tint(e.muted),
          ),
        ],
        if (_error case final message?) ...[
          const SizedBox(height: Space.s12),
          Text(message, style: e.small.tint(e.err)),
        ],
        const SizedBox(height: Space.s20),
        if (_confirming)
          ConfirmAction(
            question: 'Stop allowing agents in ${widget.row.title}?',
            loss:
                'A turn started there is refused until you allow it again. '
                'Agents that ran there can still be read.',
            confirmLabel: 'Stop allowing',
            onConfirm: () => unawaited(_revoke()),
            onCancel: () => setState(() => _confirming = false),
          )
        else
          Align(
            alignment: Alignment.centerLeft,
            child: Btn(
              'Stop allowing',
              onTap: () => setState(() => _confirming = true),
            ),
          ),
      ],
    );
  }
}
