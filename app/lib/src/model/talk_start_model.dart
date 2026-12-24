// The routes stay private and are named for what they do, so they cannot be
// initializing formals: Dart has no private named parameter.
// ignore_for_file: prefer_initializing_formals

import 'dart:async';
import 'dart:convert';

import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';
import 'model_choices.dart';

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

/// Something that fills the box of a thread not started: a recipe, an issue,
/// a backlog entry.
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
    this.externalAgents,
    this.recipes,
    this.issues,
    this.backlog,
  });

  final Future<ModelsConfig> Function()? models;
  final Future<List<TalkFill>> Function()? recipes;

  /// A project's open issues and its backlog, by root.
  final Future<List<TalkFill>> Function(String root)? issues;
  final Future<List<TalkFill>> Function(String root)? backlog;
  final Future<ExternalAgents> Function()? externalAgents;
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
  Map<String, ExternalAgent> _agents = const {};
  List<TalkFill> _recipes = const [];
  List<TalkFill> _issues = const [];
  List<TalkFill> _backlog = const [];
  int _seq = 0;
  int _fillSeq = 0;
  bool _disposed = false;

  List<TalkFill> get recipes => _recipes;
  List<TalkFill> get issues => _issues;

  /// The chosen project's backlog; empty for any project.
  List<TalkFill> get backlog => _backlog;

  Future<void> _loadFills() async {
    final place = _place;
    final seq = ++_fillSeq;
    if (place == null) return;
    final routes = _routes(place.host);
    Future<List<TalkFill>> read(Future<List<TalkFill>>? Function() call) async {
      try {
        return await call() ?? const [];
      } catch (_) {
        return const [];
      }
    }

    final root = place.root;
    final answers = await Future.wait([
      read(() => routes.recipes?.call()),
      if (root.isNotEmpty) read(() => routes.issues?.call(root)),
      if (root.isNotEmpty) read(() => routes.backlog?.call(root)),
    ]);
    if (seq != _fillSeq || _disposed) return;
    _recipes = answers[0];
    _issues = root.isEmpty ? const [] : answers[1];
    _backlog = root.isEmpty ? const [] : answers[2];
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
    try {
      final config = await routes.models?.call();
      if (seq != _seq || _disposed) return;
      if (config != null) {
        _models = modelChoicesOf(config);
        // A thread runs the Marshal slot where one is set (T8). A daemon older
        // than the field sends none.
        final slot = config.models.marshal ?? '';
        _defaultModel = slot.isNotEmpty ? slot : config.models.default_ ?? '';
      }
    } catch (_) {
      if (seq != _seq || _disposed) return;
      _models = const [];
      _defaultModel = '';
    }
    try {
      final agents = await routes.externalAgents?.call();
      if (seq != _seq || _disposed) return;
      _agents = agents?.agents ?? const {};
    } catch (_) {
      if (seq != _seq || _disposed) return;
      _agents = const {};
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
  static TalkPick _agentPick(String name, ExternalAgent agent) => TalkPick(
    name,
    agent.title.isEmpty ? name : agent.title,
    explanation: agent.plans
        ? 'An external agent'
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

  String get _effectiveModel => _model.isEmpty ? _defaultModel : _model;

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

  void choosePlace(TalkPlace place) {
    final moved = place.host != _place?.host;
    _place = place;
    _write?.call(_placeKey, place.key);
    _issues = const [];
    _backlog = const [];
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
    final out = <String, String>{
      if (_model.isNotEmpty && modelId != null) modelId: _model,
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
