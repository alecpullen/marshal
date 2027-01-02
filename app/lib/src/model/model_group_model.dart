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

/// The variant words Go's `modelVariantWords` recognises, so a match's own
/// variant word is read from its name rather than from the symmetric diff.
const _modelVariantWords = {
  'fast',
  'free',
  'turbo',
  'abliterated',
  'uncensored',
  'preview',
  'thinking',
  'fp8',
  'fp16',
  'q4',
  'q8',
};

List<String> _candidateParts(String model) {
  const sep = ['-', '_', ':', ' ', '\t'];
  var id = model;
  final slash = id.lastIndexOf('/');
  if (slash >= 0) id = id.substring(slash + 1);
  id = id.toLowerCase();
  final fields = <String>[];
  var start = 0;
  for (var i = 0; i <= id.length; i++) {
    if (i == id.length || sep.contains(id[i])) {
      if (i > start) fields.add(id.substring(start, i));
      start = i + 1;
    }
  }
  return fields;
}

bool _isBuildPart(String part) => RegExp(r'^(\d{4}|\d{6,8})$').hasMatch(part);

/// The candidate's own build word: the provider's word when it names one, else
/// the release number in the model's own id or display name.
String _candidateBuild(ModelMatch match) {
  final named = (match.build ?? '').trim();
  if (named.isNotEmpty) {
    final fields = _candidateParts(named).where(_isBuildPart).toList();
    if (fields.isNotEmpty) return fields.last;
    return named;
  }
  for (final source in [match.model, match.name ?? '']) {
    final builds = _candidateParts(source).where(_isBuildPart).toList();
    if (builds.isNotEmpty) return builds.last;
  }
  return '';
}

List<String> _candidateVariants(ModelMatch match) {
  final out = <String>[];
  for (final source in [match.model, match.name ?? '']) {
    for (final part in _candidateParts(source)) {
      if (_modelVariantWords.contains(part) && !out.contains(part)) {
        out.add(part);
      }
    }
  }
  return out;
}

/// Why [match] may be the same model as [asked], in one line.
String matchWords(ModelMatch match, String asked) {
  final model = match.model;
  final name = (match.name ?? '').trim().isNotEmpty
      ? match.name!.trim()
      : modelDisplayName(modelName(model));
  final build = _candidateBuild(match);
  switch (match.match) {
    case 'build':
      return 'Same build: the provider calls it '
          '${[name, if (build.isNotEmpty) build].join(' ')}';
    case 'name':
      return 'Same name. The provider does not say which build it is';
    case 'other':
      return build.isEmpty ? 'Another build' : 'Another build, $build';
    case 'variant':
      final variants = _candidateVariants(match);
      if (variants.isEmpty) {
        return build.isEmpty ? 'A similar name' : 'Another build, $build';
      }
      final word = variants.join(' ');
      return build.isEmpty
          ? 'The $word version'
          : 'Build $build, the $word version';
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
  final ranked = <({int rank, int order, MatchRow row})>[];
  for (final (index, match) in matches.matches.indexed) {
    final provider = providerOfModel(match.model);
    if (provider.isEmpty || held.contains(provider)) continue;
    ranked.add((
      rank: _matchRank(match.match),
      order: index,
      row: (
        model: match.model,
        provider: inferenceProviderName(provider, models),
        why: matchWords(match, matches.model),
        likely: match.match == 'build' || match.match == 'name',
        build: (match.build ?? '').trim(),
      ),
    ));
  }
  ranked.sort((a, b) {
    final rank = a.rank.compareTo(b.rank);
    return rank != 0 ? rank : a.order.compareTo(b.order);
  });
  return [for (final entry in ranked) entry.row];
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
