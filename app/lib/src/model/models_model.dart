import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import 'model_choices.dart';
import 'section_model.dart';

// A row's tuning is the contract's own type, and a row carries it, so a
// screen reads it from here rather than reaching into client/ (which ui/
// never does — test/boundary_test.dart).
export '../client/contract.g.dart' show ModelOverride;

/// What one row of Models and routing sets.
enum ModelRowKind {
  /// One of the four flat slots: default, fast, reviewer or embedding.
  slot,

  /// Sparse per-model tuning, keyed by `"<provider>/<model>"`.
  override,

  /// A provider's key, which is written and never read back.
  key,

  /// A cap, in dollars.
  capAmount,

  /// What happens when a cap is reached.
  capBehaviour,
}

/// How a row is edited: by choosing a model, by tuning that model, by
/// choosing one of a few answers, by typing an amount, by typing a secret
/// that is never shown again, or not at all.
enum ModelEditor {
  modelPicker,
  overrideEditor,
  choices,
  amount,
  secret,
  readOnly,
}

/// A failure the person made, in words: a cap that is not a number.
@immutable
class ModelValueError implements Exception {
  const ModelValueError(this.message);

  final String message;

  @override
  String toString() => message;
}

/// One row of Models and routing.
@immutable
class ModelRow {
  const ModelRow({
    required this.kind,
    required this.id,
    required this.subject,
    required this.name,
    required this.description,
    required this.value,
    this.editor = ModelEditor.readOnly,
    this.choices = const [],
    this.facts = const [],
    this.note,
    this.emptyLabel = '',
    this.override,
  });

  final ModelRowKind kind;

  /// The row's own key.
  final String id;

  /// What a save writes about: the slot, the model ref, the provider, or the
  /// cap.
  final String subject;

  final String name;
  final String description;

  /// What it is set to now, or what was typed into it.
  final String value;

  final ModelEditor editor;

  /// For a row edited by choosing: the values to choose from, and what each
  /// means.
  final List<(String, String)> choices;

  /// The detail's named facts, for a row that is read.
  final List<(String, String)> facts;

  final String? note;

  /// What an unset row says instead of an empty value: "Follows default" for
  /// the slots that fall back, "Not set" for the ones that do not.
  final String emptyLabel;

  /// An override row's tuning. Every field is optional, so an override says
  /// only what it changes.
  final ModelOverride? override;

  /// What is chosen now, in the design system's words.
  String get shownValue {
    if (value.isEmpty && emptyLabel.isNotEmpty) return emptyLabel;
    if (editor != ModelEditor.choices) return value;
    for (final (choice, about) in choices) {
      if (choice == value) return about;
    }
    return value;
  }

  /// This row with [value] chosen or typed, which is the edit a save writes.
  ModelRow withValue(String value) => _copy(value: value);

  /// This row with [override] tuned, which is the edit its save writes.
  ModelRow withOverride(ModelOverride override) => _copy(override: override);

  /// This row naming another model: creating an override names the model it
  /// tunes, and naming none again sends it back to the picker.
  ModelRow withSubject(String ref) => ModelRow(
    kind: kind,
    id: 'override/$ref',
    subject: ref,
    name: ref.isEmpty ? 'New override' : ref,
    description: description,
    value: ref,
    editor: editor,
    choices: choices,
    facts: facts,
    note: note,
    emptyLabel: emptyLabel,
    override: override,
  );

  ModelRow _copy({String? value, ModelOverride? override}) => ModelRow(
    kind: kind,
    id: id,
    subject: subject,
    name: name,
    description: description,
    value: value ?? this.value,
    editor: editor,
    choices: choices,
    facts: facts,
    note: note,
    emptyLabel: emptyLabel,
    override: override ?? this.override,
  );
}

/// Settings' Models and routing section: the four flat slots, the sparse
/// per-model overrides, the caps and what happens at them, and each
/// provider's key.
///
/// Everything a save writes goes to the user's global config: a project never
/// carries providers, slots or overrides, and the section says so. A
/// provider's key goes one way — it is written and never read back, so the
/// row reports whether one is stored and nothing else.
class ModelsModel extends SectionModel<ModelRow> {
  ModelsModel(this._client);

  /// A model already holding its rows, for a test or the gallery.
  ModelsModel.fixture(ModelsConfig config) : _client = null {
    _load(config);
    replaceItems(_rows());
  }

  final BridgeClient? _client;

  /// Whether this model can write: one without a bridge is a fixture, and the
  /// section offers no write action on it.
  bool get canWrite => _client != null;

  /// Whether the config names a provider at all. The slot rows are drawn even
  /// when it names none, so the first-run offer is this and not an empty list.
  bool get hasProvider => _config?.providers.isNotEmpty ?? false;

  ModelsConfig? _config;
  final _slots = <String, String>{};
  final _overrides = <String, ModelOverride>{};
  Budgets? _budgets;

  /// The providers a key was written for in this window. What a key is cannot
  /// be read back, so this is the only way the row knows one was stored.
  final _keysWritten = <String>{};

  /// Every model a picker may offer: the discovery cache unioned with the
  /// slots and the override keys.
  List<ModelChoice> get choices {
    final config = _config;
    if (config == null) return const [];
    return modelChoicesOf(config);
  }

  @override
  Future<List<ModelRow>> fetch() async {
    final client = _client;
    if (client == null) return _rows();
    _load(await client.models());
    return _rows();
  }

  @override
  Object keyOf(ModelRow item) => item.id;

  /// A sparse override the config does not carry yet is one a save creates:
  /// every model may be tuned, and only an override that says something is
  /// stored.
  @override
  bool isNew(ModelRow item) =>
      item.kind == ModelRowKind.override &&
      !_overrides.containsKey(item.subject);

  /// Probes every provider the config names, then rereads the models so the
  /// pickers offer what the probes found. A provider that cannot answer keeps
  /// its cached list rather than emptying the picker.
  Future<List<ModelChoice>> probeAllProviders() async {
    final client = _client;
    final config = _config;
    if (client == null || config == null) return choices;
    for (final name in config.providers.keys.toList()) {
      try {
        await client.probeProvider(name);
      } catch (_) {
        // A provider that cannot answer keeps its cached list: one bad
        // provider must not empty a picker that is otherwise useful.
      }
    }
    _load(await client.models());
    replaceItems(_rows());
    return choices;
  }

  /// Drops an override, which the bridge stores as a null entry.
  Future<void> removeOverride(ModelRow item) async {
    final ref = item.subject.trim();
    if (ref.isEmpty) return;
    final client = _client;
    if (client != null) {
      await client.setModelOverrides(
        ModelOverridesUpdate(overrides: {ref: null}),
      );
    }
    _overrides.remove(ref);
    replaceItems(_rows());
    cancel();
  }

  /// The rows as the model holds them now, after a save: the caller reads the
  /// same row back with what the bridge stored.
  @override
  Future<ModelRow> persist(ModelRow item) async {
    final client = _client;
    switch (item.kind) {
      case ModelRowKind.slot:
        final value = item.value.trim();
        if (value.isNotEmpty && !value.contains('/')) {
          throw const ModelValueError('A model is named as provider/model');
        }
        if (item.subject == 'default' && value.isEmpty) {
          throw const ModelValueError('The default slot names a model');
        }
        if (client != null) {
          await client.setRouting(switch (item.subject) {
            'fast' => RoutingUpdate(fast: value),
            'reviewer' => RoutingUpdate(reviewer: value),
            'embedding' => RoutingUpdate(embedding: value),
            _ => RoutingUpdate(default_: value),
          });
        }
        _slots[item.subject] = value;
      case ModelRowKind.override:
        final ref = item.subject.trim();
        if (ref.isEmpty) {
          throw const ModelValueError(
            'Choose the model this override applies to',
          );
        }
        if (!ref.contains('/')) {
          throw const ModelValueError('A model is named as provider/model');
        }
        final tuned = item.override ?? const ModelOverride();
        if (client != null) {
          await client.setModelOverrides(
            ModelOverridesUpdate(overrides: {ref: tuned}),
          );
        }
        _overrides[ref] = tuned;
      case ModelRowKind.key:
        if (client != null && item.value.isNotEmpty) {
          await client.setProviderKey(item.subject, item.value);
        }
        _keysWritten.add(item.subject);
      case ModelRowKind.capAmount:
        final amount = double.tryParse(item.value.trim());
        if (amount == null || amount < 0) {
          throw const ModelValueError('A cap is a number of dollars, or 0');
        }
        final next = switch (item.subject) {
          'daily' => _budgetCopyWith(dailyUSD: amount),
          _ => _budgetCopyWith(perAgentUSD: amount),
        };
        await _writeBudgets(next);
      case ModelRowKind.capBehaviour:
        final next = switch (item.subject) {
          'daily' => _budgetCopyWith(onDailyCap: item.value),
          _ => _budgetCopyWith(onAgentCap: item.value),
        };
        await _writeBudgets(next);
    }
    final rows = _rows();
    final key = item.kind == ModelRowKind.override
        ? 'override/${item.subject.trim()}'
        : item.id;
    replaceItems(rows);
    // A key row never answers what was typed: the row reports that one is
    // stored, which is all any route says.
    return rows.firstWhere((row) => row.id == key, orElse: () => rows.first);
  }

  Budgets _budgetCopyWith({
    double? dailyUSD,
    double? perAgentUSD,
    String? onDailyCap,
    String? onAgentCap,
  }) {
    final held =
        _budgets ??
        (_config?.budgets ??
            const Budgets(
              dailyUSD: 0,
              perAgentUSD: 0,
              onDailyCap: 'warn',
              onAgentCap: 'warn',
            ));
    return Budgets(
      dailyUSD: dailyUSD ?? held.dailyUSD,
      perAgentUSD: perAgentUSD ?? held.perAgentUSD,
      onDailyCap: onDailyCap ?? held.onDailyCap,
      onAgentCap: onAgentCap ?? held.onAgentCap,
    );
  }

  /// Writes the caps and adopts the report the engine stored: it may clamp a
  /// value, and what it answered is what holds.
  Future<void> _writeBudgets(Budgets next) async {
    final client = _client;
    if (client == null) {
      _budgets = next;
      return;
    }
    final report = await client.saveBudgets(next);
    _budgets = report.budgets;
  }

  void _load(ModelsConfig config) {
    _config = config;
    _slots
      ..clear()
      ..['default'] = config.models.default_ ?? ''
      ..['fast'] = config.models.fast ?? ''
      ..['reviewer'] = config.models.reviewer ?? ''
      ..['embedding'] = config.models.embedding ?? '';
    _overrides
      ..clear()
      ..addAll(config.overrides);
    _budgets = config.budgets;
  }

  /// A cap in dollars, as the row says it.
  static String _money(double value) => '\$${value.toStringAsFixed(2)}';

  /// The four slots, in the order a person thinks about them: what runs by
  /// default, then what the cheaper and the reviewing passes fall back to,
  /// then what embeds.
  static const _slotRows = <(String, String, String, String)>[
    (
      'default',
      'Default model',
      'What every agent runs unless a slot or a pass names another',
      'Not set',
    ),
    (
      'fast',
      'Fast model',
      'The cheap model for short, mechanical work',
      'Follows default',
    ),
    (
      'reviewer',
      'Reviewer model',
      'The model a review pass runs on',
      'Follows default',
    ),
    (
      'embedding',
      'Embedding model',
      'The model the code index embeds with',
      'Not set',
    ),
  ];

  List<ModelRow> _rows() {
    final config = _config;
    if (config == null) return const [];
    final providers = config.providers.keys.toList()..sort();
    final overrides = _overrides.keys.toList()..sort();
    final budgets = _budgets ?? config.budgets;
    final rows = <ModelRow>[
      for (final (slot, name, description, empty) in _slotRows)
        ModelRow(
          kind: ModelRowKind.slot,
          id: 'slot/$slot',
          subject: slot,
          name: name,
          description: description,
          value: _slots[slot] ?? '',
          editor: ModelEditor.modelPicker,
          emptyLabel: empty,
          note: slot == 'default'
              ? 'Fast, reviewer and a project’s passes fall back to this '
                    'model when they name none of their own.'
              : null,
        ),
      for (final ref in overrides)
        ModelRow(
          kind: ModelRowKind.override,
          id: 'override/$ref',
          subject: ref,
          name: ref,
          description: _overrideWords(_overrides[ref]!),
          value: ref,
          editor: ModelEditor.overrideEditor,
          override: _overrides[ref],
          emptyLabel: 'No tuning',
        ),
      for (final name in providers)
        ModelRow(
          kind: ModelRowKind.key,
          id: 'key/$name',
          subject: name,
          name: '$name key',
          description: 'Write-only: a key is stored and never read back',
          value: _keyWords(name, config.providers[name]!),
          editor: ModelEditor.secret,
          note:
              'The bridge stores the key in the user config and nothing on '
              'any route answers it back. Writing a new one replaces it.',
        ),
      ModelRow(
        kind: ModelRowKind.capAmount,
        id: 'cap/daily',
        subject: 'daily',
        name: 'Daily cap',
        description: 'Dollars a day across every project',
        value: _money(budgets.dailyUSD),
        editor: ModelEditor.amount,
      ),
      ModelRow(
        kind: ModelRowKind.capAmount,
        id: 'cap/agent',
        subject: 'agent',
        name: 'Per-agent cap',
        description: 'Dollars one agent may spend',
        value: _money(budgets.perAgentUSD),
        editor: ModelEditor.amount,
      ),
      ModelRow(
        kind: ModelRowKind.capBehaviour,
        id: 'cap/on-daily',
        subject: 'daily',
        name: 'At the daily cap',
        description: 'What happens when the day’s spend reaches its cap',
        value: budgets.onDailyCap,
        editor: ModelEditor.choices,
        choices: _capChoices,
      ),
      ModelRow(
        kind: ModelRowKind.capBehaviour,
        id: 'cap/on-agent',
        subject: 'agent',
        name: 'At an agent’s cap',
        description: 'What happens when an agent reaches its own cap',
        value: budgets.onAgentCap,
        editor: ModelEditor.choices,
        choices: _capChoices,
      ),
    ];
    return rows;
  }

  /// What an override changes, in the fewest words: the fields it sets.
  static String _overrideWords(ModelOverride override) {
    final parts = <String>[
      if (override.contextWindow != null) '${override.contextWindow} context',
      if (override.maxOutputTokens != null)
        '${override.maxOutputTokens} output',
      if (override.thinking != null && override.thinking!.isNotEmpty)
        'thinking ${override.thinking}',
      if (override.toolCalling != null && override.toolCalling!.isNotEmpty)
        'tools ${override.toolCalling}',
      if (override.vision != null && override.vision!.isNotEmpty)
        'vision ${override.vision}',
      if (override.temperature != null) 'temperature ${override.temperature}',
      if (override.verificationGate != null)
        'gate ${override.verificationGate! ? 'on' : 'off'}',
    ];
    return parts.isEmpty ? 'No tuning' : parts.join(' · ');
  }

  /// The three answers to a cap, and what each does.
  static const _capChoices = <(String, String)>[
    ('warn', 'Warn and carry on'),
    ('block', 'Block new turns'),
    ('pause', 'Pause the agent'),
  ];

  String _keyWords(String name, ProviderView provider) {
    if (_keysWritten.contains(name)) return 'A key is stored';
    return switch (provider.keySource) {
      'config' => 'A key is stored',
      'env' => 'Read from ${provider.apiKeyEnv ?? 'the environment'}',
      _ => 'No key',
    };
  }
}
