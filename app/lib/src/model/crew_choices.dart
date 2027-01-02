/// Who can build and review a plan, and how a role reads to a person
/// (issue drafts I4).
library;

import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import 'model_choices.dart';
import 'model_group_model.dart';

export '../client/contract.g.dart'
    show
        ExternalAgent,
        FactoryCrewCommand,
        FactoryCrewPick,
        FactoryOverviewCrew,
        FactoryOverviewRole;
export 'model_choices.dart';

/// One provider list as a choice.
@immutable
class CrewPool {
  const CrewPool(this.name, this.routes, {this.words = ''});

  final String name;

  /// Its models in the order it tries them.
  final List<String> routes;

  /// Its name as a person reads it: the group's or the one model's display
  /// name when it draws from one group or has one model, else its own name.
  final String words;

  /// Why it cannot be chosen, or null.
  String? problem(Set<String> providers) {
    if (routes.isEmpty) return 'This list has no models.';
    final known = routes.any(
      (ref) => providers.contains(ModelChoice.split(ref).$1),
    );
    return known || providers.isEmpty
        ? null
        : 'This host has none of its providers.';
  }
}

/// What a host offers as a builder or a reviewer.
@immutable
class CrewChoices {
  const CrewChoices({
    this.pools = const [],
    this.models = const [],
    this.providers = const {},
    this.agents = const {},
  });

  final List<CrewPool> pools;
  final List<ModelChoice> models;
  final Set<String> providers;
  final Map<String, ExternalAgent> agents;
}

/// Reads the choices. A host whose agents cannot be read offers none; the
/// models and the lists are needed, so a failure to read them is thrown.
Future<CrewChoices> loadCrewChoices(BridgeClient client, {String? root}) async {
  final (models, settings) = await (
    client.models(),
    client.factoryHostSettings(),
  ).wait;
  var agents = const <String, ExternalAgent>{};
  try {
    agents = (await client.externalAgents(root: root)).agents;
  } catch (_) {
    agents = const {};
  }
  return CrewChoices(
    pools: [
      for (final pool in settings.settings.providerPools ?? const [])
        CrewPool(pool.name, [
          for (final route in pool.routes ?? const []) route.model,
        ], words: poolWords(pool)),
    ],
    models: modelChoicesOf(models),
    providers: models.providers.keys.toSet(),
    agents: agents,
  );
}

/// A role's name as a person reads it. A pool shows its words when [pools]
/// knows them: the group's or the one model's display name.
String crewRoleName(
  FactoryOverviewRole role, {
  List<CrewPool> pools = const [],
}) {
  final name = (role.name ?? '').trim();
  if (role.kind == 'none' || name.isEmpty) return 'Not set';
  if (role.kind == 'pool') {
    for (final pool in pools) {
      if (pool.name == name) {
        final words = pool.words.trim();
        if (words.isNotEmpty) return words;
      }
    }
  }
  return name;
}

/// The providers of a list's models in order, each once: "openscale first,
/// then ollama".
String _order(List<String> routes) {
  final providers = <String>[];
  for (final ref in routes) {
    final (provider, _) = ModelChoice.split(ref);
    final name = provider.isEmpty ? ref : provider;
    if (!providers.contains(name)) providers.add(name);
  }
  if (providers.isEmpty) return '';
  if (providers.length == 1) return providers.first;
  return '${providers.first} first, then ${providers.skip(1).join(', then ')}';
}

/// The quieter line under a role: what it runs, and where the choice came
/// from.
String crewRoleDetail(FactoryOverviewRole role) {
  final thinking = (role.thinking ?? '').trim();
  return [
    ...switch (role.kind) {
      'pool' => [_order(role.routes ?? const [])],
      'model' => [thinking.isEmpty ? 'default effort' : '$thinking effort'],
      'agent' => [...(role.options ?? const {}).values],
      _ => const <String>[],
    },
    if (role.chosenByPerson ?? false)
      'chosen for this plan'
    else if (role.projectDefault ?? false)
      'project default',
  ].where((each) => each.isNotEmpty).join(' · ');
}
