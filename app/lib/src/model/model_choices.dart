import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';

/// One selectable `<provider>/<model>` choice, as a host's discovery cache or
/// its current config names it, with the thinking levels that model
/// advertises.
///
/// A choice is built from `GET /api/models`: `discovered` carries the models a
/// provider reported (and the thinking levels Marshal would offer them), and
/// `models`/`overrides` name refs a person has already chosen. Unioning the
/// three is what makes a picker show a stale cache rather than an empty one
/// (models.go, `ModelsConfig.Discovered`).
@immutable
class ModelChoice {
  const ModelChoice({
    required this.ref,
    required this.provider,
    required this.model,
    this.contextWindow = 0,
    this.maxOutputTokens = 0,
    this.thinkingLevels = const [],
  });

  /// The canonical `"<provider>/<model>"` a slot, an override key or a pass
  /// stores.
  final String ref;

  final String provider;
  final String model;

  /// What the provider reported, or 0 when nothing is known.
  final int contextWindow;
  final int maxOutputTokens;

  /// The thinking levels the model advertises, empty when it advertises none:
  /// [thinkingLevelsFor] answers the levels to offer in that case.
  final List<String> thinkingLevels;

  /// The provider and model a canonical ref names, split at the first `/`:
  /// only the provider is a bare name, so a model id may itself contain one.
  static (String, String) split(String ref) {
    final at = ref.indexOf('/');
    if (at <= 0 || at == ref.length - 1) return ('', ref);
    return (ref.substring(0, at), ref.substring(at + 1));
  }
}

/// The canonical `{model, thinking}` a session or a Factory pass runs on. It
/// is what `[projects.<id>] routing` and a factory draft's
/// `implementerRouting` hold, and what a pass inherits.
@immutable
class RouteSpec {
  const RouteSpec({this.model = '', this.thinking = ''});

  /// The canonical `"<provider>/<model>"`, or empty to inherit.
  final String model;

  /// The thinking level, or empty for the model's own default.
  final String thinking;

  bool get isEmpty => model.isEmpty && thinking.isEmpty;

  /// The spec a stored routing value holds. A routing value is a JSON object
  /// (`{"model": …, "thinking": …}`); a bare string is the model alone, which
  /// is how an older draft may have written it.
  factory RouteSpec.of(Object? raw) {
    if (raw is Map) {
      final model = raw['model'];
      final thinking = raw['thinking'];
      return RouteSpec(
        model: model is String ? model : '',
        thinking: thinking is String ? thinking : '',
      );
    }
    if (raw is String) return RouteSpec(model: raw);
    return const RouteSpec();
  }

  /// The value to store: the keys it has, and none it does not, so an empty
  /// spec writes `{}` and inherits everything.
  Map<String, Object?> toJson() => {
    if (model.isNotEmpty) 'model': model,
    if (thinking.isNotEmpty) 'thinking': thinking,
  };

  /// The spec with [model] or [thinking] replaced, for an edit that changes
  /// one of them.
  RouteSpec copyWith({String? model, String? thinking}) => RouteSpec(
    model: model ?? this.model,
    thinking: thinking ?? this.thinking,
  );

  /// What to show a person, as `provider/model (high)` or `provider/model`;
  /// empty when the spec inherits.
  String get label {
    if (model.isEmpty) return '';
    if (thinking.isEmpty) return model;
    return '$model ($thinking)';
  }

  @override
  bool operator ==(Object other) =>
      other is RouteSpec && other.model == model && other.thinking == thinking;

  @override
  int get hashCode => Object.hash(model, thinking);

  @override
  String toString() => 'RouteSpec($label)';
}

/// The three factory roles whose model route one change can name
/// (factory-model-routes). Each is a pass the factory runs on an item, in the
/// order the bridge reports them.
enum RouteRole {
  implementer('implementer', 'Implementer'),
  reviewer('reviewer', 'Reviewer'),
  followUpReviewer('followUpReviewer', 'Follow-up reviewer');

  const RouteRole(this.wire, this.label);

  /// The name the bridge's request and its per-item answer use.
  final String wire;

  /// The role as a person reads it (design-system.md §8: sentence case).
  final String label;

  /// The role [wire] names, or null for a name this build does not know.
  static RouteRole? ofWire(String wire) {
    for (final role in RouteRole.values) {
      if (role.wire == wire) return role;
    }
    return null;
  }
}

/// The thinking levels offered for a model that advertises none of its own:
/// the whole ladder, so a person can still ask for what the model may honour.
const defaultThinkingLevels = [
  'off',
  'minimal',
  'low',
  'medium',
  'high',
  'xhigh',
  'max',
];

/// Every `<provider>/<model>` a host can offer: its discovery cache unioned
/// with the four slots and the override keys, sorted by ref and deduplicated.
///
/// The discovery cache supplies the facts (context window, output limit,
/// thinking levels) of a model it knows; a ref only the config names is still
/// offered, because a person chose it and a picker that hid it would look as
/// though the choice had been lost.
List<ModelChoice> modelChoicesOf(ModelsConfig config) {
  final byRef = <String, ModelChoice>{};

  void add(
    String ref, {
    int contextWindow = 0,
    int maxOutputTokens = 0,
    List<String> thinkingLevels = const [],
  }) {
    final (provider, model) = ModelChoice.split(ref);
    if (provider.isEmpty || model.isEmpty) return;
    final held = byRef[ref];
    byRef[ref] = ModelChoice(
      ref: ref,
      provider: provider,
      model: model,
      // A discovered entry knows the facts; a config ref only names the model.
      contextWindow: contextWindow != 0
          ? contextWindow
          : (held?.contextWindow ?? 0),
      maxOutputTokens: maxOutputTokens != 0
          ? maxOutputTokens
          : (held?.maxOutputTokens ?? 0),
      thinkingLevels: thinkingLevels.isNotEmpty
          ? List.unmodifiable(thinkingLevels)
          : (held?.thinkingLevels ?? const []),
    );
  }

  for (final entry in config.discovered.entries) {
    for (final model in entry.value) {
      add(
        '${entry.key}/${model.id}',
        contextWindow: model.contextWindow ?? 0,
        maxOutputTokens: model.maxOutputTokens ?? 0,
        thinkingLevels: model.thinkingLevels ?? const [],
      );
    }
  }

  final slots = config.models;
  for (final ref in [
    slots.default_,
    slots.fast,
    slots.reviewer,
    slots.embedding,
  ]) {
    if (ref != null) {
      add(ref, contextWindow: config.overrides[ref]?.contextWindow ?? 0);
    }
  }

  for (final ref in config.overrides.keys) {
    final override = config.overrides[ref]!;
    add(
      ref,
      contextWindow: override.contextWindow ?? 0,
      maxOutputTokens: override.maxOutputTokens ?? 0,
    );
  }

  final refs = byRef.keys.toList()..sort();
  return List.unmodifiable([for (final ref in refs) byRef[ref]!]);
}

/// The thinking levels to offer for [modelRef]: the ones the model advertises,
/// or [defaultThinkingLevels] when it advertises none — or when the list has
/// never seen the model at all.
List<String> thinkingLevelsFor(List<ModelChoice> choices, String modelRef) {
  for (final choice in choices) {
    if (choice.ref == modelRef && choice.thinkingLevels.isNotEmpty) {
      return choice.thinkingLevels;
    }
  }
  return defaultThinkingLevels;
}
