import 'dart:async';

import '../../model/model_choices.dart';
import '../../model/models_model.dart';
import '../kit/kit.dart';
import '../sections/section_page.dart';
import '../shared/model_picker_sheet.dart';
import 'connection_forms.dart' show providerSetupWritable;

/// Settings' Models and routing section: the four flat slots, the sparse
/// per-model overrides, the caps and what happens at them, and each provider's
/// write-only key.
///
/// The note above the rows says where a save goes, because it is the rule
/// people are most surprised by: providers, slots and overrides are the user's
/// global config, never a project's.
///
/// **Add provider** sits beside the heading and opens the one setup sheet
/// Settings → Connections opens, on the selected host's shared Connections
/// model. Keeping **Add override** beside it when a provider is configured
/// leaves the old edit where it was.
class ModelsSection extends StatelessWidget {
  const ModelsSection({
    super.key,
    required this.model,
    this.state,
    this.host,
    this.onAddProvider,
  });

  final ModelsModel model;

  /// The state the shell knows, when it knows more than the model does.
  final StateKind? state;

  /// The host this section is open on, named to whoever sets up a provider.
  final String? host;

  /// Opens the one setup sheet the Connections section opens too, on this
  /// host's shared Connections model. Null when the build has no flow (a
  /// fixture, the gallery), which draws no setup action.
  final Future<void> Function(BuildContext context)? onAddProvider;

  /// Whether this host can be written now: a model without a bridge is
  /// read-only, and a stale, unauthorized or unavailable host has no
  /// confirmed write. The rows stay visible; the add is disabled.
  bool get _canAddProvider =>
      providerSetupWritable(canWrite: model.canWrite, state: state);

  @override
  Widget build(BuildContext context) {
    final add = onAddProvider;
    final configured = model.hasProvider;
    return SectionPage<ModelRow>(
      title: 'Models and routing',
      subtitle:
          'What each slot runs, how a model is tuned, and what it may spend',
      model: model,
      state: state,
      emptyMessage: 'No provider is configured yet.',
      actions: [
        if (add != null)
          Btn(
            'Add provider',
            onTap: _canAddProvider ? () => unawaited(add(context)) : null,
            reason: _canAddProvider
                ? null
                : model.canWrite
                ? 'Connect to this host before adding a provider'
                : 'This host is read-only',
          ),
      ],
      emptyAction: add == null || !_canAddProvider
          ? null
          : StateAction('Add provider', onTap: () => unawaited(add(context))),
      header: [
        // The first-run state: the slot rows are drawn even when no provider
        // exists, so the page says why they are empty. Only the state the
        // shell has not replaced keeps the note.
        if (add != null && state == null && !configured) ...[
          _FirstRunNote(host: host ?? ''),
          const SizedBox(height: Space.s20),
        ],
        const _GlobalConfigNote(),
      ],
      createLabel: configured ? 'Add override' : null,
      blank: configured ? _newOverride : null,
      detailTitle: (row) => row.name,
      group: (row) => switch (row.kind) {
        ModelRowKind.slot => 'Models',
        ModelRowKind.override => 'Overrides',
        ModelRowKind.key => 'Keys',
        ModelRowKind.capAmount || ModelRowKind.capBehaviour => 'Spending',
      },
      row: (row, onTap) => RowItem(
        name: row.name,
        description: row.description,
        value: row.shownValue,
        mono: row.kind == ModelRowKind.override,
        onTap: onTap,
      ),
      detail: (context, row) => _ModelDetail(model: model, row: row),
    );
  }

  /// The override a create starts from: it names no model yet, so its first
  /// edit is which model to tune.
  static ModelRow _newOverride() => const ModelRow(
    kind: ModelRowKind.override,
    id: 'override/',
    subject: '',
    name: 'New override',
    description: 'Sparse tuning for one model',
    value: '',
    editor: ModelEditor.overrideEditor,
    override: ModelOverride(),
    emptyLabel: 'No tuning',
  );
}

/// The first-run note above Models' rows: the slot rows are drawn even when
/// no provider exists, so the page says why they are empty and where setup is.
///
/// **Add provider** is the page action beside the heading, which this note
/// points at rather than drawing a second one.
class _FirstRunNote extends StatelessWidget {
  const _FirstRunNote({required this.host});

  final String host;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final where = host.isEmpty ? 'this host' : host;
    return Box(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text('No provider is configured yet', style: e.bodyStrong),
          const SizedBox(height: Space.s4),
          Text(
            'Add a local server or a hosted API on $where with Add provider, '
            'and the models it answers with become the ones the slots below '
            'can run.',
            style: e.small.tint(e.muted),
          ),
        ],
      ),
    );
  }
}

/// Where these settings are stored: the user's global config, never a
/// project's.
class _GlobalConfigNote extends StatelessWidget {
  const _GlobalConfigNote();

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Box(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text('Saved to your global config', style: e.body),
          const SizedBox(height: Space.s4),
          Text(
            'Providers, model slots, overrides and caps are the user’s, not a '
            'project’s: a change here applies to every project, and a project '
            'config never carries them. A provider’s key is write-only. It is '
            'written and never read back.',
            style: e.small.tint(e.muted),
          ),
        ],
      ),
    );
  }
}

/// One row's detail, by how it is edited.
class _ModelDetail extends StatelessWidget {
  const _ModelDetail({required this.model, required this.row});

  final ModelsModel model;
  final ModelRow row;

  @override
  Widget build(BuildContext context) {
    switch (row.editor) {
      case ModelEditor.modelPicker:
        return _ModelPicker(key: ValueKey(row.id), model: model, row: row);
      case ModelEditor.overrideEditor:
        return _OverrideEditor(key: ValueKey(row.id), model: model, row: row);
      case ModelEditor.choices:
        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Rows([
              for (final (choice, about) in row.choices)
                RowItem(
                  name: choice,
                  description: about,
                  value: choice == row.value ? 'Current' : null,
                  selected: choice == row.value,
                  onTap: () => model.change(row.withValue(choice)),
                ),
            ]),
            if (row.note != null) ...[
              const SizedBox(height: Space.s12),
              Text(
                row.note!,
                style: Ember.of(context).small.tint(Ember.of(context).muted),
              ),
            ],
          ],
        );
      case ModelEditor.amount:
        return _EditField(
          key: ValueKey(row.id),
          label: 'Dollars',
          hint: '0.00',
          initial: row.value,
          onChanged: (text) => model.change(row.withValue(text)),
          note: row.note,
        );
      case ModelEditor.secret:
        return _EditField(
          key: ValueKey(row.id),
          label: 'New key',
          hint: 'Paste the key; it is never shown again',
          initial: '',
          onChanged: (text) => model.change(row.withValue(text)),
          note: row.note,
        );
      case ModelEditor.readOnly:
        return Text(row.note ?? row.shownValue, style: Ember.of(context).body);
    }
  }
}

/// A slot's detail: the filter, the probe, and every model the host offers.
///
/// Picking one is the edit; the section's Save writes it. The list is the
/// host's discovery cache unioned with what the config already names, so a
/// model that is no longer reported is still visible.
class _ModelPicker extends StatefulWidget {
  const _ModelPicker({super.key, required this.model, required this.row});

  final ModelsModel model;
  final ModelRow row;

  @override
  State<_ModelPicker> createState() => _ModelPickerState();
}

class _ModelPickerState extends State<_ModelPicker> {
  final _filter = TextEditingController();
  bool _probing = false;

  @override
  void dispose() {
    _filter.dispose();
    super.dispose();
  }

  List<ModelChoice> get _visible {
    final needle = _filter.text.trim().toLowerCase();
    final choices = widget.model.choices;
    if (needle.isEmpty) return choices;
    return [
      for (final choice in choices)
        if (choice.ref.toLowerCase().contains(needle)) choice,
    ];
  }

  Future<void> _probe() async {
    if (_probing) return;
    setState(() => _probing = true);
    try {
      await widget.model.probeAllProviders();
    } finally {
      if (mounted) setState(() => _probing = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final visible = _visible;
    final note = widget.row.note;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Field(
          label: 'Filter',
          hint: 'provider/model',
          controller: _filter,
          onChanged: (_) => setState(() {}),
        ),
        const SizedBox(height: Space.s12),
        Wrap(
          spacing: Space.s8,
          runSpacing: Space.s8,
          children: [
            Btn(
              _probing ? 'Probing' : 'Probe providers',
              onTap: _probing ? null : _probe,
            ),
            if (widget.row.value.isNotEmpty)
              Btn(
                'Clear the slot',
                onTap: () => widget.model.change(widget.row.withValue('')),
              ),
          ],
        ),
        const SizedBox(height: Space.s16),
        if (visible.isEmpty)
          StateMessage.empty(
            message:
                'No model matches. Probe the providers, or name one as '
                'provider/model.',
            action: StateAction(
              'Clear the filter',
              onTap: () {
                _filter.clear();
                setState(() {});
              },
            ),
          )
        else
          Rows([
            for (final choice in visible)
              RowItem(
                name: choice.ref,
                description: _describe(choice),
                value: choice.ref == widget.row.value ? 'Current' : null,
                mono: true,
                selected: choice.ref == widget.row.value,
                onTap: () =>
                    widget.model.change(widget.row.withValue(choice.ref)),
              ),
          ]),
        if (note != null) ...[
          const SizedBox(height: Space.s12),
          Text(note, style: e.small.tint(e.muted)),
        ],
      ],
    );
  }

  /// What one choice is, in the fewest words: its limits, and the thinking
  /// levels it advertises.
  static String _describe(ModelChoice choice) {
    final parts = <String>[
      if (choice.contextWindow > 0) '${choice.contextWindow} context',
      if (choice.maxOutputTokens > 0) '${choice.maxOutputTokens} output',
      if (choice.thinkingLevels.isNotEmpty)
        'thinking ${choice.thinkingLevels.join(', ')}',
    ];
    return parts.isEmpty ? 'No limits reported' : parts.join(' · ');
  }
}

/// An override's detail: which model it tunes, and the sparse fields it sets.
///
/// Every field is optional, so an override says only what it changes and the
/// rest keeps following the provider probe and the model catalogue.
class _OverrideEditor extends StatelessWidget {
  const _OverrideEditor({super.key, required this.model, required this.row});

  final ModelsModel model;
  final ModelRow row;

  /// The tuning as it stands, so one field's edit keeps the others.
  ModelOverride get _held => row.override ?? const ModelOverride();

  /// Applies one field's edit, keeping every other field. A cleared field
  /// passes its flag, because `null` alone means "unchanged" for the fields a
  /// person cannot empty.
  void _apply({
    int? contextWindow,
    int? maxOutputTokens,
    String? thinking,
    String? toolCalling,
    String? vision,
    bool? verificationGate,
    double? temperature,
    bool clearContextWindow = false,
    bool clearMaxOutputTokens = false,
    bool clearTemperature = false,
    bool clearVerificationGate = false,
  }) {
    model.change(
      row.withOverride(
        ModelOverride(
          contextWindow: clearContextWindow
              ? null
              : (contextWindow ?? _held.contextWindow),
          maxOutputTokens: clearMaxOutputTokens
              ? null
              : (maxOutputTokens ?? _held.maxOutputTokens),
          thinking: thinking ?? _held.thinking,
          toolCalling: toolCalling ?? _held.toolCalling,
          vision: vision ?? _held.vision,
          verificationGate: clearVerificationGate
              ? null
              : (verificationGate ?? _held.verificationGate),
          temperature: clearTemperature
              ? null
              : (temperature ?? _held.temperature),
          reasoningHistory: _held.reasoningHistory,
        ),
      ),
    );
  }

  Future<void> _chooseModel(BuildContext context) async {
    final ref = await showModelPickerSheet(
      context,
      title: row.subject.isEmpty ? 'Override which model' : 'Change the model',
      current: row.subject,
      choices: model.choices,
      onProbe: model.probeAllProviders,
    );
    if (ref == null || ref.isEmpty || ref == row.subject) return;
    model.change(row.withSubject(ref));
  }

  Future<void> _remove(BuildContext context) async {
    final navigator = Navigator.of(context);
    await model.removeOverride(row);
    navigator.maybePop();
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final levels = thinkingLevelsFor(model.choices, row.subject);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Text('Model', style: e.small.tint(e.muted)),
        const SizedBox(height: Space.s6),
        Align(
          alignment: Alignment.centerLeft,
          child: Btn(
            row.subject.isEmpty ? 'Choose a model' : row.subject,
            icon: Glyphs.chevron_down,
            onTap: () => _chooseModel(context),
          ),
        ),
        const SizedBox(height: Space.s16),
        _EditField(
          key: ValueKey('${row.id}/context'),
          label: 'Context window',
          hint: 'Tokens; blank keeps the model’s own',
          initial: _held.contextWindow?.toString() ?? '',
          onChanged: (text) {
            final value = int.tryParse(text.trim());
            if (value == null) {
              _apply(clearContextWindow: true);
            } else {
              _apply(contextWindow: value);
            }
          },
        ),
        const SizedBox(height: Space.s12),
        _EditField(
          key: ValueKey('${row.id}/output'),
          label: 'Max output tokens',
          hint: 'Blank keeps the model’s own',
          initial: _held.maxOutputTokens?.toString() ?? '',
          onChanged: (text) {
            final value = int.tryParse(text.trim());
            if (value == null) {
              _apply(clearMaxOutputTokens: true);
            } else {
              _apply(maxOutputTokens: value);
            }
          },
        ),
        const SizedBox(height: Space.s12),
        _EditField(
          key: ValueKey('${row.id}/temperature'),
          label: 'Temperature',
          hint: 'Blank sends the provider default',
          initial: _held.temperature?.toString() ?? '',
          onChanged: (text) {
            final value = double.tryParse(text.trim());
            if (value == null) {
              _apply(clearTemperature: true);
            } else {
              _apply(temperature: value);
            }
          },
        ),
        const SizedBox(height: Space.s16),
        _OverrideMenu(
          label: 'Thinking',
          value: _held.thinking ?? '',
          fallback: 'Provider default',
          choices: levels,
          onSelect: (value) => _apply(thinking: value),
        ),
        const SizedBox(height: Space.s12),
        _OverrideMenu(
          label: 'Vision',
          value: _held.vision ?? '',
          fallback: 'Automatic',
          choices: const ['auto', 'on', 'off'],
          onSelect: (value) => _apply(vision: value),
        ),
        const SizedBox(height: Space.s12),
        _OverrideMenu(
          label: 'Tool calling',
          value: _held.toolCalling ?? '',
          fallback: 'Automatic',
          choices: const ['native', 'off'],
          onSelect: (value) => _apply(toolCalling: value),
        ),
        const SizedBox(height: Space.s12),
        _OverrideMenu(
          label: 'Verification gate',
          value: switch (_held.verificationGate) {
            true => 'on',
            false => 'off',
            null => '',
          },
          fallback: 'Follows the global setting',
          choices: const ['on', 'off'],
          onSelect: (value) => _apply(
            verificationGate: switch (value) {
              'on' => true,
              'off' => false,
              _ => null,
            },
            clearVerificationGate: value.isEmpty,
          ),
        ),
        const SizedBox(height: Space.s20),
        Align(
          alignment: Alignment.centerLeft,
          child: Btn(
            'Remove override',
            onTap: model.isNew(row) ? null : () => _remove(context),
          ),
        ),
      ],
    );
  }
}

/// One named choice of an override's string fields: a `Menu` whose anchor
/// says what is set now, with the fallback listed first.
class _OverrideMenu extends StatelessWidget {
  const _OverrideMenu({
    required this.label,
    required this.value,
    required this.fallback,
    required this.choices,
    required this.onSelect,
  });

  final String label;
  final String value;
  final String fallback;
  final List<String> choices;
  final ValueChanged<String> onSelect;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(label, style: e.small.tint(e.muted)),
        const SizedBox(height: Space.s6),
        Align(
          alignment: Alignment.centerLeft,
          child: Menu(
            choices: [
              MenuChoice(
                fallback,
                'Leave it to the model and the provider',
                onSelect: () => onSelect(''),
              ),
              for (final choice in choices)
                MenuChoice(
                  choice,
                  choice == value ? 'In force now' : 'Use $choice',
                  onSelect: () => onSelect(choice),
                ),
            ],
            anchor: (context, toggle) => Btn(
              value.isEmpty ? fallback : value,
              icon: Glyphs.chevron_down,
              onTap: toggle,
            ),
          ),
        ),
      ],
    );
  }
}

/// A row edited by typing: a cap in dollars, a limit, or a key that is never
/// shown again.
class _EditField extends StatefulWidget {
  const _EditField({
    super.key,
    required this.label,
    required this.hint,
    required this.initial,
    required this.onChanged,
    this.note,
  });

  final String label;
  final String hint;
  final String initial;
  final ValueChanged<String> onChanged;
  final String? note;

  @override
  State<_EditField> createState() => _EditFieldState();
}

class _EditFieldState extends State<_EditField> {
  late final _controller = TextEditingController(text: widget.initial);

  @override
  void dispose() {
    _controller.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final note = widget.note;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Field(
          label: widget.label,
          hint: widget.hint,
          controller: _controller,
          onChanged: widget.onChanged,
        ),
        if (note != null) ...[
          const SizedBox(height: Space.s12),
          Text(note, style: e.small.tint(e.muted)),
        ],
      ],
    );
  }
}
