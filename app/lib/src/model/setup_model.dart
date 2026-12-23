import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';

/// One step a host has to finish before its first agent can run.
///
/// The order is the order a person has to take them in: nothing can be read
/// from a host that does not answer, no model can be chosen before a provider
/// is connected, and no agent can run before a model is chosen. A project is
/// last because it is chosen per start, not per host.
enum SetupStep {
  /// The host has to answer at all.
  reachable,

  /// At least one provider has to be configured.
  provider,

  /// The default model slot has to name a model of a configured provider.
  model,

  /// A project has to exist to work in.
  project,
}

/// What [host] still needs before a start can run, and what is already done.
///
/// It is read from what the Studio already holds — the host's reach and the
/// `models()` document — so it costs no extra read of the host. The
/// "can a start run" rule is the first three steps only: a project is chosen
/// per start, and the composer's own project picker settles it.
@immutable
class HostSetup {
  const HostSetup({
    required this.host,
    required this.reachable,
    this.providers = const <String>{},
    this.defaultModel = '',
    this.hasProject = false,
    this.externalAgent = false,
  });

  /// Reads a host's setup. A null [models] is a read that failed: nothing it
  /// would have said is known, so the step it answers — provider, and the
  /// model that depends on it — stays undone. That keeps a host whose model
  /// config could not be read from being called ready.
  factory HostSetup.of({
    required String host,
    required bool reachable,
    ModelsConfig? models,
    required bool hasProject,
    bool externalAgent = false,
  }) => HostSetup(
    host: host,
    reachable: reachable,
    providers: Set.unmodifiable(models?.providers.keys ?? const <String>[]),
    defaultModel: (models?.models.default_ ?? '').trim(),
    hasProject: hasProject,
    externalAgent: externalAgent,
  );

  /// The host this setup describes.
  final String host;

  /// Whether the host answered.
  final bool reachable;

  /// The providers it has configured.
  final Set<String> providers;

  /// The `provider/model` reference the default slot names, or empty.
  final String defaultModel;

  /// Whether the host has at least one project.
  final bool hasProject;

  /// Whether a person's own start on this host runs on a configured external
  /// agent (Settings › External agents). When it does, this host can run an agent with
  /// no provider and no model slot, so those two steps are done.
  final bool externalAgent;

  /// The provider the default slot's reference names, or empty when the slot
  /// is empty or holds no `/`.
  String get defaultProvider {
    final at = defaultModel.indexOf('/');
    if (at <= 0) return '';
    return defaultModel.substring(0, at);
  }

  /// The model the default slot names, or empty.
  String get defaultModelName {
    final at = defaultModel.indexOf('/');
    if (at < 0 || at == defaultModel.length - 1) return '';
    return defaultModel.substring(at + 1);
  }

  bool get hasProvider => providers.isNotEmpty;

  /// Whether the default slot names a model whose provider is configured. A
  /// slot naming a provider that is gone does not count: the reference could
  /// never resolve, which is what a start would fail on.
  bool get hasRunnableModel =>
      externalAgent ||
      (hasProvider &&
          defaultProvider.isNotEmpty &&
          defaultModelName.isNotEmpty &&
          providers.contains(defaultProvider));

  bool get hasProjectStep => hasProject;

  /// Whether a start can run on this host: reachable, and either an external
  /// agent a person's start runs on, or a provider with a default model of
  /// that provider.
  bool get canStart =>
      reachable && (externalAgent || (hasProvider && hasRunnableModel));

  /// The steps still to take, in order. A host that does not answer is only
  /// that step: what it holds cannot be read until it does.
  List<SetupStep> get missing {
    if (!reachable) return const [SetupStep.reachable];
    final steps = <SetupStep>[];
    if (!externalAgent && !hasProvider) steps.add(SetupStep.provider);
    if (!hasRunnableModel) steps.add(SetupStep.model);
    if (!hasProject) steps.add(SetupStep.project);
    return List.unmodifiable(steps);
  }

  /// Whether everything is done, the project included.
  bool get complete => missing.isEmpty;

  /// What [step] is waiting for, in the person's words. The host's name is in
  /// the reachable words: with several hosts, which one is silent is the
  /// first thing to say.
  String wordsFor(SetupStep step) => switch (step) {
    SetupStep.reachable => '$host did not answer.',
    SetupStep.provider => 'Connect a model provider.',
    SetupStep.model => 'Choose the model agents run.',
    SetupStep.project => 'Add a project to work in.',
  };

  /// The first thing the host is waiting for, as a Start button would name
  /// it, or null when a start can run.
  String? get startBlocker {
    for (final step in missing) {
      if (step == SetupStep.project) continue;
      return wordsFor(step);
    }
    return null;
  }
}
