/// Model groups: one model sold by several providers, the models a person may
/// add to a group, and the words the pages show them in (model groups G1-G4).
library;

import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';
import 'inference_model.dart';
import 'model_words.dart';

export '../client/contract.g.dart'
    show
        FactoryGroupModel,
        FactoryModelGroup,
        FactoryPoolGroup,
        ModelMatch,
        ModelMatches;

/// One provider's place in a group, as the page shows it.
@immutable
class GroupMember {
  const GroupMember({
    required this.model,
    required this.provider,
    this.left,
    this.unlimited = false,
    this.lanes = 0,
    this.busy = 0,
    this.next = false,
    this.movedTo = '',
    this.madeWith = '',
  });

  /// The canonical `provider/model` reference.
  final String model;

  /// The provider as a person reads it.
  final String provider;

  /// How much of today's share is left, 0 to 1; null when nothing is reported.
  final double? left;
  final bool unlimited;

  /// Its full-speed lanes, 0 when it has no such limit.
  final int lanes;

  /// Turns running there now.
  final int busy;

  /// Whether the next piece of normal work goes here.
  final bool next;

  /// The build it serves now and the one the group was made with, when they
  /// differ (G3). Both "" otherwise.
  final String movedTo;
  final String madeWith;
}

/// Who does a role by default.
@immutable
class DefaultRole {
  const DefaultRole({
    this.pool = '',
    this.group = '',
    this.model = '',
    this.thinking = '',
  });

  /// The pool's name, "" when the host has no default for the role.
  final String pool;

  /// The group it draws from, "" when it names one exact model or a plain list.
  final String group;
  final String model;

  /// "" is each model's own default.
  final String thinking;
}

/// A match a person may add, in words (G2).
typedef MatchRow = ({
  String model,
  String provider,
  String why,
  bool likely,
  String build,
});

/// Why [match] may be the same model as [asked], in one line.
String matchWords(ModelMatch match, String asked) {
  final model = match.model;
  final name = (match.name ?? '').trim().isNotEmpty
      ? match.name!.trim()
      : modelDisplayName(modelName(model));
  final build = (match.build ?? '').trim();
  final differs = match.differs ?? const <String>[];
  final shownBuild = build.isNotEmpty
      ? build
      : differs.where((part) => RegExp(r'^\d').hasMatch(part)).firstOrNull ??
            '';
  switch (match.match) {
    case 'build':
      return 'Same build: the provider calls it '
          '${[name, if (build.isNotEmpty) build].join(' ')}';
    case 'name':
      return 'Same name. The provider does not say which build it is';
    case 'other':
      return shownBuild.isEmpty
          ? 'Another build'
          : 'Another build, $shownBuild';
    case 'variant':
      final word = differs
          .where((part) => !RegExp(r'^\d').hasMatch(part))
          .join(' ')
          .trim();
      final version = word.isEmpty ? 'fast' : word;
      return build.isEmpty
          ? 'The $version version'
          : 'Build $build, the $version version';
    case 'near':
      return 'A similar name';
    default:
      return 'A similar name';
  }
}

int _matchRank(String kind) => switch (kind) {
  'build' => 0,
  'name' => 1,
  'variant' => 2,
  'other' => 3,
  _ => 4,
};

/// [matches] as rows, best first. A provider the group already has is left out.
List<MatchRow> matchRows(
  ModelMatches matches,
  FactoryModelGroup group,
  ModelsConfig? models,
) {
  final held = {
    for (final model in group.models) providerOfModel(model.model.trim()),
  };
  final rows = <MatchRow>[];
  for (final match in matches.matches) {
    final provider = providerOfModel(match.model);
    if (provider.isEmpty || held.contains(provider)) continue;
    rows.add((
      model: match.model,
      provider: inferenceProviderName(provider, models),
      why: matchWords(match, matches.model),
      likely: match.match == 'build' || match.match == 'name',
      build: (match.build ?? '').trim(),
    ));
  }
  final indexed = rows.indexed.toList()
    ..sort((a, b) {
      final rank =
          _matchRank(
            matches.matches.firstWhere((m) => m.model == a.$2.model).match,
          ).compareTo(
            _matchRank(
              matches.matches.firstWhere((m) => m.model == b.$2.model).match,
            ),
          );
      return rank != 0 ? rank : a.$1.compareTo(b.$1);
    });
  return [for (final (_, row) in indexed) row];
}

/// A pool's name when it draws from one group, or has one model: the group's or
/// the model's display name. Otherwise the pool's own name.
String poolWords(FactoryProviderPool pool) {
  final groups = pool.groups ?? const <FactoryPoolGroup>[];
  if (groups.length == 1) return groups.first.name;
  if (groups.isEmpty && pool.routes.length == 1) {
    return modelDisplayName(modelName(pool.routes.first.model));
  }
  return pool.name;
}
