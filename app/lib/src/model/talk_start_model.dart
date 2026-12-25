// The routes stay private and are named for what they do, so they cannot be
// initializing formals: Dart has no private named parameter.
// ignore_for_file: prefer_initializing_formals

import 'dart:async';
import 'dart:convert';

import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';
import 'agent_accounts.dart';
import 'model_choices.dart';
import 'provider_usage_model.dart' show planResetAtWords;
import 'provider_words.dart' show providerDisplayName;

/// Marshal's own agent, as a thread's runner names it.
const marshalRunner = '';

/// One thing a chip on a new thread offers.
@immutable
class TalkPick {
  const TalkPick(
    this.value,
    this.name, {
    this.explanation = '',
    this.enabled = true,
  });

  final String value;
  final String name;

  /// One line under the name; for a disabled choice, why it is disabled.
  final String explanation;
  final bool enabled;
}

/// Where a thread may be started: a host, and a project on it or any project.
@immutable
class TalkPlace {
  const TalkPlace({
    required this.host,
    this.root = '',
    this.projectId = '',
    required this.name,
  });

  final String host;

  /// Empty for any project.
  final String root;
  final String projectId;
  final String name;

  String get key => '$host\n$root';
}

/// Something that fills the box of a thread not started: a recipe or an
/// issue.
@immutable
class TalkFill {
  const TalkFill(this.name, this.text);

  final String name;
  final String text;
}

/// What a host answers that a new thread's chips are filled from.
@immutable
class TalkRoutes {
  const TalkRoutes({
    this.models,
    this.usage,
    this.externalAgents,
    this.recipes,
    this.issues,
    this.backlog,
    this.identity,
  });

  final Future<ModelsConfig> Function()? models;

  /// How much of each provider's plan is used. Null when the host does not
  /// say.
  final Future<ProviderUsageAnswer> Function()? usage;
  final Future<List<TalkFill>> Function()? recipes;

  /// A project's open issues, by root.
  final Future<List<TalkFill>> Function(String root)? issues;

  /// How many open entries people and agents wrote in a project's backlog.
  final Future<int> Function(String root)? backlog;
  final Future<ExternalAgents> Function()? externalAgents;

  /// Who is asking, so a runner can say which sign-in is theirs.
  final Future<CallerIdentity?> Function()? identity;
}

/// Whether [provider] is at its limit in [usage]: a window the provider
/// marked limited, or one at least 98% used, that has not reset by [now].
bool providerAtLimit(
  ProviderUsageAnswer? usage,
  String provider,
  DateTime now,
) {
  if (usage == null || provider.isEmpty) return false;
  for (final entry in usage.providers) {
    if (entry.provider != provider) continue;
    for (final window in entry.windows ?? const <UsageWindow>[]) {
      if (windowAtLimit(window, now)) return true;
    }
  }
  return false;
}

/// Whether one usage [window] is at its limit at [now].
bool windowAtLimit(UsageWindow window, DateTime now) {
  final full = (window.limited ?? false) || window.used >= 0.98;
  if (!full) return false;
  final reset = windowReset(window);
  if (reset != null && !reset.isAfter(now)) return false;
  return true;
}

/// When a window resets, or null when it names no parseable time.
DateTime? windowReset(UsageWindow window) {
  final text = window.resetAt;
  if (text == null || text.isEmpty) return null;
  return DateTime.tryParse(text)?.toUtc();
}

/// The chips of a thread that has not started: the project, who runs it, and
/// their model and effort (marshal-threads T8). The last choice for each
/// runner is remembered on this device.
class TalkStartModel extends ChangeNotifier {
  TalkStartModel({
    required List<TalkPlace> places,
    required TalkRoutes Function(String host) routes,
    String? host,
    String? root,
    String? Function(String key)? read,
    void Function(String key, String value)? write,
  }) : _places = places,
       _routes = routes,
       _read = read,
       _write = write {
    _place = _initial(host, root);
    _restore();
  }

  static const _placeKey = 'talk-place';
  static const _runnerKey = 'talk-runner';
  static String _choiceKey(String runner) => 'talk-choice/$runner';

  List<TalkPlace> _places;
  final TalkRoutes Function(String host) _routes;
  final String? Function(String key)? _read;
  final void Function(String key, String value)? _write;

  TalkPlace? _place;
  String _runner = marshalRunner;
  String _model = '';
  String _effort = '';
  List<ModelChoice> _models = const [];
  String _defaultModel = '';
  String _hostDefault = '';
  ProviderUsageAnswer? _usage;
  Map<String, ExternalAgent> _agents = const {};
  CallerIdentity? _identity;
  List<TalkFill> _recipes = const [];
  List<TalkFill> _issues = const [];
  int _backlog = 0;
  int _seq = 0;
  int _fillSeq = 0;
  bool _disposed = false;

  List<TalkFill> get recipes => _recipes;
  List<TalkFill> get issues => _issues;

  /// What people and agents wrote in the chosen project's backlog and is
  /// open; zero for any project.
  int get backlogCount => _backlog;

  Future<void> _loadFills() async {
    final place = _place;
    final seq = ++_fillSeq;
    if (place == null) return;
    final routes = _routes(place.host);
    Future<T> read<T>(Future<T>? Function() call, T none) async {
      try {
        return await call() ?? none;
      } catch (_) {
        return none;
      }
    }

    final root = place.root;
    const none = <TalkFill>[];
    final (recipes, issues, backlog) = await (
      read(() => routes.recipes?.call(), none),
      read(() => root.isEmpty ? null : routes.issues?.call(root), none),
      read(() => root.isEmpty ? null : routes.backlog?.call(root), 0),
    ).wait;
    if (seq != _fillSeq || _disposed) return;
    _recipes = recipes;
    _issues = issues;
    _backlog = backlog;
    notifyListeners();
  }

  List<TalkPlace> get places => _places;
  TalkPlace? get place => _place;
  String get runner => _runner;

  TalkPlace? _named(String? host, String? root) {
    for (final each in _places) {
      if (each.root == root && (host == null || each.host == host)) {
        return each;
      }
    }
    return null;
  }

  /// The project being looked at, then the one used last, then any project.
  TalkPlace? _initial(String? host, String? root) {
    if (root != null && root.isNotEmpty) {
      final viewed = _named(host, root);
      if (viewed != null) return viewed;
    }
    final last = _read?.call(_placeKey)?.split('\n');
    if (last != null && last.length == 2) {
      final found = _named(last[0], last[1]);
      if (found != null) return found;
    }
    return _named(host, '') ?? _places.firstOrNull;
  }

  void _restore() {
    final runner = _read?.call(_runnerKey);
    if (runner != null) _runner = runner;
    _restoreChoice();
  }

  void _restoreChoice() {
    _model = '';
    _effort = '';
    final raw = _read?.call(_choiceKey(_runner));
    if (raw == null || raw.isEmpty) return;
    try {
      final value = jsonDecode(raw);
      if (value is Map) {
        _model = value['model'] as String? ?? '';
        _effort = value['effort'] as String? ?? '';
      }
    } on FormatException {
      // A choice this build cannot read is no choice.
    }
  }

  void _remember() {
    _write?.call(
      _choiceKey(_runner),
      jsonEncode({'model': _model, 'effort': _effort}),
    );
  }

  /// Takes the places the fleet lists now, keeping the chosen one.
  void setPlaces(List<TalkPlace> places) {
    final before = _place;
    _places = places;
    _place = before == null
        ? _initial(null, null)
        : _named(before.host, before.root) ?? _initial(null, null);
    if (before?.host != _place?.host) unawaited(load());
    notifyListeners();
  }

  /// Reads what the chosen host offers. A read that fails leaves its chip on
  /// the default.
  Future<void> load() async {
    final host = _place?.host;
    if (host == null) return;
    final seq = ++_seq;
    unawaited(_loadFills());
    final routes = _routes(host);
    // Read the usage beside the models, not after them: the thread slot's
    // chip needs both to say whether it can be used now.
    Future<ProviderUsageAnswer?> readUsage() async {
      try {
        return await routes.usage?.call();
      } catch (_) {
        return null;
      }
    }

    final usageFuture = readUsage();
    try {
      final config = await routes.models?.call();
      if (seq != _seq || _disposed) return;
      if (config != null) {
        _models = modelChoicesOf(config);
        _hostDefault = config.models.default_ ?? '';
        // A thread runs the thread slot where one is set, then the Marshal
        // slot, then the default. A daemon older than a field sends none.
        _defaultModel = _callModelOf(config.models);
      }
    } catch (_) {
      if (seq != _seq || _disposed) return;
      _models = const [];
      _hostDefault = '';
      _defaultModel = '';
    }
    final usage = await usageFuture;
    if (seq != _seq || _disposed) return;
    _usage = usage;
    try {
      final agents = await routes.externalAgents?.call();
      if (seq != _seq || _disposed) return;
      _agents = agents?.agents ?? const {};
    } catch (_) {
      if (seq != _seq || _disposed) return;
      _agents = const {};
    }
    try {
      final identity = await routes.identity?.call();
      if (seq != _seq || _disposed) return;
      _identity = identity;
    } catch (_) {
      if (seq != _seq || _disposed) return;
      _identity = null;
    }
    // A remembered runner this host no longer offers is Marshal's own.
    if (!_runnerPicks.any((pick) => pick.value == _runner && pick.enabled)) {
      _runner = marshalRunner;
      _restoreChoice();
    }
    notifyListeners();
  }

  /// Who can run a thread. An external agent that cannot is listed disabled,
  /// with why.
  List<TalkPick> get _runnerPicks => [
    const TalkPick(
      marshalRunner,
      'Marshal',
      explanation: 'Marshal\'s own agent',
    ),
    for (final MapEntry(key: name, value: agent) in _agents.entries)
      _agentPick(name, agent),
  ];

  List<TalkPick> get runnerPicks => _runnerPicks;

  /// The daemon says which external agents it has proved it can limit to
  /// planning, and why not for the rest.
  TalkPick _agentPick(String name, ExternalAgent agent) => TalkPick(
    name,
    agent.title.isEmpty ? name : agent.title,
    explanation: agent.plans
        // Whose sign-in it is and its week, where anything says.
        ? accountWords(_agents, name, identity: _identity, usage: _usage) ??
              'An external agent'
        : agent.plansProblem ?? agent.problem ?? 'Cannot run threads',
    enabled: agent.plans,
  );

  String get runnerName => _runnerPicks
      .firstWhere(
        (pick) => pick.value == _runner,
        orElse: () => const TalkPick(marshalRunner, 'Marshal'),
      )
      .name;

  AgentOption? _option(String category) => _agents[_runner]?.options
      ?.where((option) => option.category == category)
      .firstOrNull;

  /// The slot a new thread runs when the person has chosen no model: the
  /// thread slot, then the marshal slot, then the default.
  static String _callModelOf(ModelSlots slots) {
    final thread = slots.thread ?? '';
    if (thread.isNotEmpty) return thread;
    final marshal = slots.marshal ?? '';
    if (marshal.isNotEmpty) return marshal;
    return slots.default_ ?? '';
  }

  String get _effectiveModel =>
      _model.isNotEmpty ? _model : (_fallbackModel ?? _defaultModel);

  /// The host's default model to start on instead, when the model the thread
  /// would start on has a provider at its limit and the default's provider is
  /// another one that is not at its limit too.
  String? get _fallbackModel {
    if (_runner != marshalRunner || _model.isNotEmpty) return null;
    final first = _defaultModel;
    final usage = _usage;
    if (first.isEmpty || usage == null) return null;
    final now = DateTime.now();
    final (provider, _) = ModelChoice.split(first);
    if (provider.isEmpty || !providerAtLimit(usage, provider, now)) return null;
    final fallback = _hostDefault;
    if (fallback.isEmpty || fallback == first) return null;
    final (other, _) = ModelChoice.split(fallback);
    if (other.isEmpty || other == provider) return null;
    if (providerAtLimit(usage, other, now)) return null;
    return fallback;
  }

  /// The model's own name as its chip shows it.
  String? _nameOf(String ref) {
    if (ref.isEmpty) return null;
    for (final pick in modelPicks) {
      if (pick.value == ref) return pick.name;
    }
    final (_, model) = ModelChoice.split(ref);
    return model.isEmpty ? null : model;
  }

  /// Why the thread is not offered the model it would start on, in words, or
  /// null when it is. Cleared once the person chooses a model.
  String? get modelNote {
    if (_runner != marshalRunner) return null;
    final usage = _usage;
    if (usage == null) return null;
    final now = DateTime.now();
    final unchosen = _model.isEmpty;
    final ref = unchosen ? _defaultModel : _model;
    if (ref.isEmpty) return null;
    final (provider, _) = ModelChoice.split(ref);
    if (provider.isEmpty || !providerAtLimit(usage, provider, now)) {
      return null;
    }
    final fallback = unchosen ? _fallbackModel : null;
    if (fallback != null) {
      final name = _nameOf(fallback) ?? fallback;
      return '${providerDisplayName(provider)} is at its limit, '
          'so this thread starts on $name.';
    }
    final until = _resetWords(usage, provider, now);
    final base = '${providerDisplayName(provider)} is at its limit';
    return until == null ? '$base.' : '$base until $until.';
  }

  /// When a limiting window of [provider] lifts, as the design system writes
  /// times; null when no reset time is known.
  static String? _resetWords(
    ProviderUsageAnswer usage,
    String provider,
    DateTime now,
  ) {
    DateTime? earliest;
    for (final entry in usage.providers) {
      if (entry.provider != provider) continue;
      for (final window in entry.windows ?? const <UsageWindow>[]) {
        if (!windowAtLimit(window, now)) continue;
        final reset = windowReset(window);
        if (reset == null || !reset.isAfter(now)) continue;
        if (earliest == null || reset.isBefore(earliest)) earliest = reset;
      }
    }
    if (earliest == null) return null;
    return planResetAtWords(earliest.toIso8601String(), now);
  }

  List<TalkPick> get modelPicks {
    if (_runner == marshalRunner) {
      return [
        for (final choice in _models)
          TalkPick(choice.ref, choice.model, explanation: choice.provider),
      ];
    }
    return [
      for (final value in _option('model')?.values ?? const [])
        TalkPick(value.value, value.name, explanation: value.description ?? ''),
    ];
  }

  List<TalkPick> get effortPicks {
    final levels = _runner == marshalRunner
        ? [
            for (final level in thinkingLevelsFor(_models, _effectiveModel))
              TalkPick(level, _title(level)),
          ]
        : [
            for (final value in _option('thought_level')?.values ?? const [])
              TalkPick(value.value, value.name),
          ];
    if (levels.isEmpty) return const [];
    return [const TalkPick('', 'Default effort'), ...levels];
  }

  static String _title(String level) =>
      level.isEmpty ? level : level[0].toUpperCase() + level.substring(1);

  String get model => _model;
  String get effort => _effort;

  /// The model chip's words, or null when the host named no model.
  String? get modelName {
    final ref = _runner == marshalRunner ? _effectiveModel : _model;
    for (final pick in modelPicks) {
      if (pick.value == ref) return pick.name;
    }
    if (_runner == marshalRunner && ref.isNotEmpty) {
      return ref.substring(ref.indexOf('/') + 1);
    }
    return modelPicks.isEmpty ? null : 'Model';
  }

  String? get effortName {
    final picks = effortPicks;
    if (picks.isEmpty) return null;
    for (final pick in picks) {
      if (pick.value == _effort) return pick.name;
    }
    return picks.first.name;
  }

  /// Reads the recipes, issues and the backlog's count again.
  Future<void> reloadFills() => _loadFills();

  void choosePlace(TalkPlace place) {
    final moved = place.host != _place?.host;
    _place = place;
    _write?.call(_placeKey, place.key);
    _issues = const [];
    _backlog = 0;
    unawaited(moved ? load() : _loadFills());
    notifyListeners();
  }

  void chooseRunner(String runner) {
    if (runner == _runner) return;
    _runner = runner;
    _write?.call(_runnerKey, runner);
    _restoreChoice();
    notifyListeners();
  }

  void chooseModel(String model) {
    _model = model;
    if (_effort.isNotEmpty &&
        !effortPicks.any((pick) => pick.value == _effort)) {
      _effort = '';
    }
    _remember();
    notifyListeners();
  }

  void chooseEffort(String effort) {
    _effort = effort;
    _remember();
    notifyListeners();
  }

  /// The options a thread is created with, by the agent's own option ids.
  Map<String, String>? get options {
    final modelId = _runner == marshalRunner ? 'model' : _option('model')?.id;
    final effortId = _runner == marshalRunner
        ? 'effort'
        : _option('thought_level')?.id;
    // A model the person chose is sent, and so is one a full provider moved
    // the thread to: the thread really starts on it. The ordinary slot model
    // needs no option, the host resolves it.
    final moved = _model.isEmpty && _fallbackModel != null;
    final sendModel = moved ? _effectiveModel : _model;
    final out = <String, String>{
      if (sendModel.isNotEmpty && modelId != null) modelId: sendModel,
      if (_effort.isNotEmpty && effortId != null) effortId: _effort,
    };
    return out.isEmpty ? null : out;
  }

  /// The request a first message starts the thread with.
  ThreadCreateRequest request(PromptRequest message) {
    final place = _place;
    if (place != null) _write?.call(_placeKey, place.key);
    return ThreadCreateRequest(
      projectID: place == null || place.projectId.isEmpty
          ? null
          : place.projectId,
      runner: _runner == marshalRunner ? null : _runner,
      options: options,
      message: message,
    );
  }

  @override
  void notifyListeners() {
    if (!_disposed) super.notifyListeners();
  }

  @override
  void dispose() {
    _disposed = true;
    super.dispose();
  }
}
