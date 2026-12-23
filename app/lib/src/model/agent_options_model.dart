// The routes are named for what they do and their fields stay private, so the
// parameters cannot be initializing formals: Dart has no private named
// parameter.
// ignore_for_file: prefer_initializing_formals

import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import 'fleet_store.dart' show describeFailure;

/// One choice an external agent offers, as a screen draws it.
@immutable
class AgentOptionView {
  const AgentOptionView({
    required this.id,
    required this.isModel,
    required this.name,
    required this.currentName,
    required this.values,
  });

  /// The option's id, and whether it is the model or the effort.
  final String id;
  final bool isModel;

  /// The agent's name for the option, and for the value in use. The value's
  /// name is null when none is known.
  final String name;
  final String? currentName;

  /// The values, in the agent's order: each value, its name and its description.
  final List<({String value, String name, String? description})> values;

  /// What the option's chip says: the value in use, or the option's own name
  /// when the value is not known. It never guesses a value.
  String get chipLabel => currentName ?? name;

  /// The view of one wire option: the current value's name is looked up in
  /// the values the agent offered, and is null when it is not one of them.
  factory AgentOptionView.fromWire(AgentOption option) {
    final current = option.current ?? '';
    String? currentName;
    if (current.isNotEmpty) {
      for (final value in option.values) {
        if (value.value == current) {
          currentName = value.name;
          break;
        }
      }
    }
    return AgentOptionView(
      id: option.id,
      isModel: option.category == 'model',
      name: option.name,
      currentName: currentName,
      values: List.unmodifiable([
        for (final value in option.values)
          (
            value: value.value,
            name: value.name,
            description: (value.description ?? '').trim().isEmpty
                ? null
                : value.description,
          ),
      ]),
    );
  }

  @override
  bool operator ==(Object other) =>
      other is AgentOptionView &&
      other.id == id &&
      other.isModel == isModel &&
      other.name == name &&
      other.currentName == currentName &&
      listEquals(other.values, values);

  @override
  int get hashCode =>
      Object.hash(id, isModel, name, currentName, Object.hashAll(values));
}

/// The options of one session on an external agent: read once when the
/// conversation opens, again when a turn ends, and after a change.
///
/// The two routes are functions, so a test drives every outcome with no socket
/// (model/README.md). A read that fails or is unsupported leaves [options]
/// empty and [failure] null: an agent that offers no options and a daemon too
/// old to say look the same, and neither draws a chip. A change shows at once
/// and is restored with the daemon's words when it is refused.
class AgentOptionsModel extends ChangeNotifier {
  AgentOptionsModel({
    required Future<AgentOptions> Function() read,
    required Future<AgentOptions> Function(String id, String value) set,
  }) : _read = read,
       _set = set;

  /// The options of one session through its client's routes.
  factory AgentOptionsModel.forSession(BridgeClient client, String sessionId) =>
      AgentOptionsModel(
        read: () => client.agentOptions(sessionId),
        set: (id, value) => client.setAgentOption(
          sessionId,
          AgentOptionRequest(id: id, value: value),
        ),
      );

  final Future<AgentOptions> Function() _read;
  final Future<AgentOptions> Function(String id, String value) _set;

  List<AgentOptionView> _options = const [];
  String? _changing;
  String? _failure;

  /// Counts every request this model started. An answer that arrives after a
  /// newer request, or after dispose, is dropped rather than landed on top.
  int _seq = 0;

  bool _disposed = false;

  /// What is offered now; empty when the agent has not said or cannot be asked.
  List<AgentOptionView> get options => _options;

  /// The change in flight, or null.
  String? get changing => _changing;

  /// Why the last change was refused, in the daemon's words.
  String? get failure => _failure;

  /// Reads the options again. A read that fails or is unsupported leaves the
  /// list empty with no failure, as a daemon too old to answer looks the same
  /// as an agent that has not said what it offers.
  Future<void> refresh() async {
    final seq = ++_seq;
    _changing = null;
    _failure = null;
    List<AgentOptionView> options;
    try {
      options = _views(await _read());
    } catch (_) {
      options = const [];
    }
    if (_disposed || seq != _seq) return;
    _options = options;
    notifyListeners();
  }

  /// Chooses a value. What was shown before comes back when it is refused,
  /// and the refusal's words are kept in [failure].
  Future<void> choose(String id, String value) async {
    final before = _options;
    var picked = false;
    final shown = [
      for (final option in _options)
        if (option.id == id)
          if (option.values.any((v) => v.value == value))
            (() {
              picked = true;
              return AgentOptionView(
                id: option.id,
                isModel: option.isModel,
                name: option.name,
                currentName: option.values
                    .firstWhere((v) => v.value == value)
                    .name,
                values: option.values,
              );
            })()
          else
            option
        else
          option,
    ];
    if (!picked) return;
    final seq = ++_seq;
    _changing = id;
    _failure = null;
    _options = List.unmodifiable(shown);
    notifyListeners();
    try {
      final answer = await _set(id, value);
      if (_disposed || seq != _seq) return;
      _options = _views(answer);
    } catch (error) {
      if (_disposed || seq != _seq) return;
      _options = before;
      _failure = describeFailure(error);
    }
    _changing = null;
    notifyListeners();
  }

  static List<AgentOptionView> _views(AgentOptions answer) => List.unmodifiable(
    [for (final option in answer.options) AgentOptionView.fromWire(option)],
  );

  @override
  void notifyListeners() {
    if (_disposed) return;
    super.notifyListeners();
  }

  @override
  void dispose() {
    _disposed = true;
    super.dispose();
  }
}
