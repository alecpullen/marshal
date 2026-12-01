import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';

/// Whether a repository's credential can do what the factory needs.
enum RepositoryCredential { ready, none, missing, pushOnly }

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
  /// credential it cannot use. A repository it can use says nothing.
  String? get problem {
    if (forge != 'github') {
      return 'The factory works on GitHub repositories only.';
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

/// What a host offers a handoff: its repositories and its model profiles.
@immutable
class HandoffChoices {
  const HandoffChoices({
    this.repositories = const [],
    this.profiles = const [],
    this.defaultProfile = '',
    this.failure,
  });

  /// The host's choices, read from the repositories and credentials it
  /// registers and the models it serves.
  ///
  /// A repository is joined to its credential by the reference it names, and
  /// the credential's kind decides whether the factory can open a pull request
  /// with it. A profile whose name is not stored is still a real default when
  /// the host implies it — an active preset, or one preset — because the
  /// bridge resolves that name itself; anything else it lists is stored.
  factory HandoffChoices.of({
    required List<Repo> repos,
    required List<Credential> credentials,
    required ModelsConfig models,
  }) {
    final credentialsByID = {
      for (final credential in credentials) credential.id: credential,
    };
    final declared = models.defaultProfile.trim();
    final stored = models.profiles.keys.toList()..sort();
    final implicit =
        declared.isNotEmpty &&
        !stored.contains(declared) &&
        (models.activePreset.trim().isNotEmpty || models.presets.length == 1);
    final profiles = [
      if (declared.isNotEmpty && (stored.contains(declared) || implicit))
        declared,
      for (final name in stored)
        if (name != declared) name,
    ];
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
      profiles: List.unmodifiable(profiles),
      defaultProfile: profiles.isEmpty ? '' : profiles.first,
    );
  }

  final List<HandoffRepository> repositories;

  /// The profiles a route may name, the default first.
  final List<String> profiles;
  final String defaultProfile;

  /// Why the host's choices could not be read, or null.
  final String? failure;

  /// The repository registered as [id], or null when the host has none.
  HandoffRepository? repository(String id) {
    for (final repo in repositories) {
      if (repo.id == id) return repo;
    }
    return null;
  }

  /// Whether [name] is a profile the host can route to.
  bool hasProfile(String name) => profiles.contains(name);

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
