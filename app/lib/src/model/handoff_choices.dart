import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';
import 'model_choices.dart';

/// Whether a repository's credential can do what the factory needs.
enum RepositoryCredential { ready, none, missing, pushOnly }

/// One pool route's model and, when it names one, its thinking effort: the
/// canonical ref, and the effort the route starts the turn at.
String poolRouteWords(FactoryProviderPoolRoute route) {
  final thinking = (route.thinking ?? '').trim();
  return thinking.isEmpty ? route.model : '${route.model} · $thinking';
}

/// A pool's ordered routes in one line, the primary first and the overflow
/// after it, so a person reads what the pool will try in order.
String poolRoutesWords(List<FactoryProviderPoolRoute> routes) => [
  for (final route in routes) poolRouteWords(route),
].join(', ');

/// One registered repository, as a handoff may choose it.
@immutable
class HandoffRepository {
  const HandoffRepository({
    required this.id,
    required this.url,
    required this.branch,
    required this.forge,
    required this.credential,
  });

  final String id;
  final String url;

  /// The branch it was registered with, or empty.
  final String branch;
  final String forge;
  final RepositoryCredential credential;

  /// Why the factory cannot use it, in the sheet's words, or null.
  ///
  /// The order is the bridge's own preflight: a forge it cannot drive, then a
  /// credential it cannot use. A repository it can use says nothing. Which
  /// forge a repository declares decides nothing beyond whether the factory
  /// has an implementation for it; the forge's own capability report (Settings
  /// › Connections) is what says whether this repository can run the
  /// lifecycle.
  String? get problem {
    if (!factoryForges.contains(forge)) {
      return forge.isEmpty
          ? 'This repository declares no forge, so the factory cannot drive it.'
          : 'The factory cannot drive a $forge repository yet. It works on '
                'GitHub, Gitea and Forgejo repositories.';
    }
    return switch (credential) {
      RepositoryCredential.ready => null,
      RepositoryCredential.none =>
        '$id has no credential. Add one in Settings, under Connections.',
      RepositoryCredential.missing =>
        "$id's credential holds no secret. Set it in Settings, under Connections.",
      RepositoryCredential.pushOnly =>
        "$id's credential can push but cannot open pull requests. Use a token.",
    };
  }
}

/// The forge kinds the factory can drive. A repository declaring any other is
/// refused here, before a handoff is sent; whether it can run the whole
/// lifecycle is its forge's capability report to answer.
const factoryForges = {'github', 'gitea', 'forgejo'};

/// What a host offers a handoff: its repositories and the models it serves.
@immutable
class HandoffChoices {
  const HandoffChoices({
    this.repositories = const [],
    this.models = const [],
    this.defaultModel = '',
    this.reviewerModel = '',
    this.configuredProviders = const {},
    this.providerPools = const [],
    this.verificationProfiles = const [],
    this.failure,
  });

  /// The host's choices, read from the repositories and credentials it
  /// registers and the models it serves.
  ///
  /// A repository is joined to its credential by the reference it names, and
  /// the credential's kind decides whether the factory can open a pull request
  /// with it. A model ref needs no registration: `[models] default` names what
  /// runs when nothing says otherwise, and the reviewer slot (or the default,
  /// when it states none) is what a review pass starts on.
  factory HandoffChoices.of({
    required List<Repo> repos,
    required List<Credential> credentials,
    required ModelsConfig models,
    List<FactoryProviderPool> pools = const [],
    List<FactoryVerificationProfileView> verificationProfiles = const [],
  }) {
    final credentialsByID = {
      for (final credential in credentials) credential.id: credential,
    };
    final defaultModel = (models.models.default_ ?? '').trim();
    final reviewer = (models.models.reviewer ?? '').trim();
    return HandoffChoices(
      repositories: List.unmodifiable([
        for (final repo in repos)
          HandoffRepository(
            id: repo.id,
            url: repo.url,
            branch: (repo.branch ?? '').trim(),
            forge: (repo.forge ?? '').trim(),
            credential: _credential(repo.credRef, credentialsByID),
          ),
      ]),
      models: modelChoicesOf(models),
      defaultModel: defaultModel,
      reviewerModel: reviewer.isNotEmpty ? reviewer : defaultModel,
      configuredProviders: Set.unmodifiable(models.providers.keys),
      providerPools: List.unmodifiable(pools),
      verificationProfiles: List.unmodifiable(verificationProfiles),
    );
  }

  final List<HandoffRepository> repositories;

  /// Every model a pass may name: the host's discovery cache unioned with the
  /// refs its config already holds.
  final List<ModelChoice> models;

  /// What runs when a pass names nothing: `[models] default`.
  final String defaultModel;

  /// What a review pass starts on: the reviewer slot, else the default.
  final String reviewerModel;

  /// The providers a model ref must belong to. A ref naming any other
  /// provider could never resolve, so the sheet refuses it before sending.
  final Set<String> configuredProviders;

  /// The host's provider pools (factory provider pools design): each is a
  /// named, ordered list of inference routes an implementer turn may draw
  /// from. Empty when the host defines none, and when its bridge omits pool
  /// support — and then the sheet offers the model alone.
  final List<FactoryProviderPool> providerPools;

  /// The host-advertised verification profiles a draft's acceptance criterion
  /// may select: each name, its stable case IDs and whether it can run here.
  final List<FactoryVerificationProfileView> verificationProfiles;

  /// Why the host's choices could not be read, or null.
  final String? failure;

  /// The host pool named [name], or null when the host defines none under
  /// that name.
  FactoryProviderPool? pool(String name) {
    final wanted = name.trim();
    for (final pool in providerPools) {
      if (pool.name == wanted) return pool;
    }
    return null;
  }

  /// Whether the host defines a pool named [name].
  bool hasPool(String name) => pool(name) != null;

  /// The repository registered as [id], or null when the host has none.
  HandoffRepository? repository(String id) {
    for (final repo in repositories) {
      if (repo.id == id) return repo;
    }
    return null;
  }

  /// The host-advertised verification profile named [name], or null when the
  /// host serves none by that name.
  FactoryVerificationProfileView? verificationProfile(String name) {
    for (final profile in verificationProfiles) {
      if (profile.name == name) return profile;
    }
    return null;
  }

  /// Whether [model] is a `provider/model` whose provider this host
  /// configures.
  bool hasProviderFor(String model) {
    final (provider, name) = ModelChoice.split(model.trim());
    if (provider.isEmpty || name.isEmpty) return false;
    return configuredProviders.contains(provider);
  }

  /// The credential [credRef] names, as the factory may use it.
  static RepositoryCredential _credential(
    String? credRef,
    Map<String, Credential> credentials,
  ) {
    final ref = (credRef ?? '').trim();
    if (ref.isEmpty) return RepositoryCredential.none;
    final credential = credentials[ref];
    if (credential == null) return RepositoryCredential.none;
    if (!credential.set) return RepositoryCredential.missing;
    return switch (credential.kind) {
      'ssh' => RepositoryCredential.pushOnly,
      'pat' || 'vault' => RepositoryCredential.ready,
      _ => RepositoryCredential.none,
    };
  }
}
