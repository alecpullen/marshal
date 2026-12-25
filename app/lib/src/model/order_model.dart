import 'dart:async';

import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import '../client/transport.dart';
import 'agent_accounts.dart' show callerPerson;
import 'fleet_store.dart' show describeFailure;
import 'inference_model.dart';

/// The priorities a list on the Order tab is kept for. An urgent turn follows
/// high's list, so it has none of its own here.
const orderTiers = ['high', 'normal', 'low'];

/// The share of a window past which normal and low work leaves a metered
/// provider, when the host settings name none (`providerSpillPercent`).
const defaultSpillPercent = 50;

/// The order [pool] is tried in for [tier]: the one it states, else the one the
/// bridge follows — its routes whose provider takes the tier, and for normal
/// and low the providers with no quota first.
List<String> effectiveOrder(
  FactoryProviderPool pool,
  Map<String, FactoryProviderBudget> budgets,
  String tier,
) {
  final listed = {for (final route in pool.routes) route.model};
  final stated = [
    for (final model in pool.orders?[tier] ?? const <String>[])
      if (listed.contains(model)) model,
  ];
  if (stated.isNotEmpty) return stated;
  bool takes(String model) {
    final tiers = budgets[providerOfModel(model)]?.priorities ?? const [];
    return tiers.isEmpty || tiers.contains(tier);
  }

  var kept = [
    for (final route in pool.routes)
      if (takes(route.model)) route.model,
  ];
  if (kept.isEmpty) kept = [for (final route in pool.routes) route.model];
  if (tier == 'high' || tier == 'urgent') return kept;
  bool unlimited(String model) =>
      budgets[providerOfModel(model)]?.kind == 'unlimited';
  return [
    for (final model in kept)
      if (unlimited(model)) model,
    for (final model in kept)
      if (!unlimited(model)) model,
  ];
}

/// [wanted], written in another pool's terms: its route for each provider the
/// order names, then those of [current] whose provider [from] does not have.
List<String> orderForPool(
  List<String> wanted,
  FactoryProviderPool pool,
  FactoryProviderPool from,
  List<String> current,
) {
  final byProvider = {
    for (final route in pool.routes) providerOfModel(route.model): route.model,
  };
  final shared = {
    for (final route in from.routes) providerOfModel(route.model),
  };
  return [
    for (final model in wanted) ?byProvider[providerOfModel(model)],
    for (final model in current)
      if (!shared.contains(providerOfModel(model))) model,
  ];
}

Map<String, FactoryProviderPool> _byName(List<FactoryProviderPool> pools) => {
  for (final pool in pools) pool.name: pool,
};

/// [pool] with [orders] for its own, and none at all when there are none.
FactoryProviderPool _pool(
  FactoryProviderPool pool, {
  List<FactoryProviderPoolRoute>? routes,
  required Map<String, List<String>> orders,
}) => FactoryProviderPool(
  name: pool.name,
  routes: routes ?? pool.routes,
  orders: orders.isEmpty ? null : orders,
);

/// Which pools one host's Order tab writes.
@immutable
class OrderPools {
  const OrderPools({
    this.implementer = const [],
    this.reviewer = const [],
    this.choices = const [],
  });

  /// The pools builders are taken from, and the ones reviewers are.
  final List<FactoryProviderPool> implementer;
  final List<FactoryProviderPool> reviewer;

  /// The pools to choose between, when no project names one and the host has
  /// several.
  final List<String> choices;

  /// The pool the lists show.
  FactoryProviderPool? get shown => implementer.firstOrNull;

  static OrderPools of(InferenceRouting routing, String chosen) {
    final pools =
        routing.settings?.settings.providerPools ??
        const <FactoryProviderPool>[];
    final byName = _byName(pools);
    List<FactoryProviderPool> named(String field) => [
      for (final name in routing.namedPools(field)) ?byName[name],
    ];
    var implementer = named('implementerPool');
    final reviewer = named('reviewerPool');
    var choices = const <String>[];
    if (implementer.isEmpty && pools.isNotEmpty) {
      if (pools.length > 1) choices = [for (final p in pools) p.name];
      implementer = [byName[chosen] ?? pools.first];
    }
    return OrderPools(
      implementer: implementer,
      reviewer: reviewer,
      choices: choices,
    );
  }
}

/// The Order tab for one host: the high, normal and low lists, the rules for a
/// busy provider, and saving them through the host's factory settings with
/// their ETag.
class OrderModel extends ChangeNotifier {
  OrderModel({
    required BridgeClient client,
    required this.host,
    List<String>? Function()? projects,
    String? Function()? projectsError,
    Listenable? changes,
    this.onStored,
  }) : // Dart has no private named parameter.
       // ignore: prefer_initializing_formals
       _client = client,
       // ignore: prefer_initializing_formals
       _projects = projects,
       // ignore: prefer_initializing_formals
       _projectsError = projectsError,
       // ignore: prefer_initializing_formals
       _changes = changes,
       fixed = false {
    _changes?.addListener(_factsChanged);
  }

  /// A model that only holds what a test or a screen fixture gives it.
  OrderModel.fixture({
    this.host = '',
    InferenceRouting? routing,
    this.loading = false,
    this.error,
    this.note,
    this.refusal,
    this.stale = false,
    this.identity,
    this.accountOwners = const [],
  }) : _client = null,
       _projects = null,
       _projectsError = null,
       _changes = null,
       // Dart has no private named parameter.
       // ignore: prefer_initializing_formals
       _routing = routing,
       onStored = null,
       fixed = true;

  final BridgeClient? _client;
  final String host;

  /// The host's projects now, whose defaults name the pools, or null while
  /// the list has not been read.
  final List<String>? Function()? _projects;

  /// Why the project list could not be read, when it could not.
  final String? Function()? _projectsError;

  /// Notifies when the project list may have changed.
  final Listenable? _changes;

  /// The projects the newest read covered, and whether one was ever asked for.
  String? _readKey;
  bool _asked = false;
  int _generation = 0;
  final void Function(InferenceRouting routing)? onStored;
  final bool fixed;

  InferenceRouting? _routing;
  String _chosen = '';

  /// Who is asking, and the owners of the agents' accounts: names to offer.
  CallerIdentity? identity;
  List<String> accountOwners = const [];

  bool loading = false;
  String? error;

  /// What happened to the last change, when it was not stored as made.
  String? note;

  /// The bridge's own words for refusing the last change.
  String? refusal;

  /// Whether what is shown was read before the newest read failed.
  bool stale = false;
  bool saving = false;
  bool _disposed = false;

  InferenceRouting? get routing => _routing;
  ModelsConfig? get models => _routing?.models;
  FactoryHostSettings? get settings => _routing?.settings?.settings;

  Map<String, FactoryProviderBudget> get budgets =>
      settings?.providerBudgets ?? const {};

  OrderPools get pools =>
      _routing == null ? const OrderPools() : OrderPools.of(_routing!, _chosen);

  void choosePool(String name) {
    _chosen = name;
    _notify();
  }

  void _notify() {
    if (!_disposed) notifyListeners();
  }

  List<String>? _projectsNow() =>
      _projects == null ? const [] : _projects.call();

  void _factsChanged() {
    if (!_asked || _disposed) return;
    final now = _projectsNow();
    if (now == null || now.join('\n') != _readKey) {
      // Only a list that differs from the one read, or a failure to be told.
      if (now != null || _projectsError?.call() != error) unawaited(load());
    }
  }

  /// Reads the pools and each project's defaults. Until the host's project
  /// list is known there is nothing to read them over, so it stays loading.
  Future<void> load() async {
    final client = _client;
    if (client == null) return;
    _asked = true;
    final generation = ++_generation;
    final projects = _projectsNow();
    if (projects == null) {
      _readKey = null;
      _routing = null;
      error = _projectsError?.call();
      loading = error == null;
      _notify();
      return;
    }
    final key = projects.join('\n');
    // What was read over other projects may name other pools.
    if (key != _readKey) _routing = null;
    _readKey = key;
    loading = _routing == null;
    error = null;
    _notify();
    unawaited(_readPeople(client));
    final read = await readInferenceRouting(client, projects);
    if (_disposed || generation != _generation) return;
    loading = false;
    if (read.settings == null) {
      error = read.error ?? 'The factory settings could not be read.';
      stale = _routing != null;
    } else {
      _routing = read;
      stale = false;
      if (read.unread.isEmpty) onStored?.call(read);
    }
    _notify();
  }

  /// Reads the names to offer. Both are extras an older daemon lacks.
  Future<void> _readPeople(BridgeClient client) async {
    try {
      identity = await client.identity();
    } catch (_) {}
    try {
      accountOwners = [
        for (final agent in (await client.externalAgents()).agents.values)
          if ((agent.person ?? '').isNotEmpty) agent.person!,
      ];
    } catch (_) {}
    _notify();
  }

  /// The projects whose defaults could not be read. While there are any, it is
  /// not known which pools are used, and nothing is saved.
  List<String> get unread => _routing?.unread ?? const [];

  // What the lists show.

  /// [tier]'s order, as the shown pool is tried.
  List<String> order(String tier) {
    final pool = pools.shown;
    return pool == null ? const [] : effectiveOrder(pool, budgets, tier);
  }

  /// The shown pool's models [tier]'s list does not have.
  List<String> addable(String tier) {
    final pool = pools.shown;
    if (pool == null) return const [];
    final have = order(tier).toSet();
    return [
      for (final route in pool.routes)
        if (!have.contains(route.model)) route.model,
    ];
  }

  String providerName(String reference) =>
      inferenceProviderName(providerOfModel(reference), models);

  bool _local(String reference) => isLocalAddress(
    models?.providers[providerOfModel(reference)]?.baseURL ?? '',
  );

  Iterable<String> _poolProviders(bool unlimited) {
    final out = <String>{};
    for (final pool in [...pools.implementer, ...pools.reviewer]) {
      for (final route in pool.routes) {
        final id = providerOfModel(route.model);
        // A provider with no budget entry is metered.
        if ((budgets[id]?.kind == 'unlimited') == unlimited) out.add(id);
      }
    }
    return out;
  }

  /// The pools' providers with a quota, and those with none.
  List<String> get metered => [..._poolProviders(false)];
  List<String> get unlimited => [..._poolProviders(true)];

  String profileName(String profile) => inferenceProviderName(profile, models);

  int get spillPercent {
    final held = settings?.providerSpillPercent ?? 0;
    return held == 0 ? defaultSpillPercent : held;
  }

  bool get waitForFullSpeed => settings?.waitForFullSpeed ?? false;

  /// How many of [profile]'s turns run at full speed; all of them when the
  /// settings name none.
  int fullSpeedTurns(String profile) {
    final budget = budgets[profile];
    final full = budget?.fullSpeedTurns ?? 0;
    return full > 0 ? full : budget?.turns ?? 0;
  }

  int turnLimit(String profile) => budgets[profile]?.turns ?? 0;

  /// Every provider a pool sends work to, quota or none.
  List<String> get providers => [...metered, ...unlimited];

  /// The logins whose approved work [profile] takes; empty is everyone's.
  List<String> peopleFor(String profile) =>
      budgets[profile]?.people ?? const [];

  /// The logins Marshal has heard of from the caller and the budgets.
  List<String> get knownPeople {
    final seen = <String, String>{};
    for (final login in [
      ?callerPerson(identity),
      for (final budget in budgets.values) ...?budget.people,
      ...accountOwners,
    ]) {
      seen.putIfAbsent(login.toLowerCase(), () => login);
    }
    return [...seen.values]..sort();
  }

  /// Makes [profile] work for [people] alone; none for everyone.
  Future<void> setPeople(String profile, List<String> people) async {
    await _save((held) {
      final budgets = {
        for (final entry in (held.providerBudgets ?? const {}).entries)
          entry.key: entry.value.toJson(),
      };
      final budget = budgets.putIfAbsent(profile, () => <String, dynamic>{});
      if (people.isEmpty) {
        budget.remove('people');
        if (budget.isEmpty) budgets.remove(profile);
      } else {
        budget['people'] = people;
      }
      return {'providerBudgets': budgets};
    });
    // A daemon older than the field stores the rest and drops it.
    if (refusal == null &&
        note == null &&
        !listEquals(peopleFor(profile), people)) {
      refusal =
          'This daemon does not keep that yet. Update Marshal on '
          '${host.isEmpty ? 'this host' : host}.';
      _notify();
    }
  }

  /// The shown pool's models on this machine.
  List<String> get _localModels => [
    for (final route in pools.shown?.routes ?? const [])
      if (_local(route.model)) route.model,
  ];

  /// Whether any pool on the host holds a model on this machine.
  bool get hasLocalModel => [
    for (final pool in settings?.providerPools ?? const <FactoryProviderPool>[])
      ...pool.routes,
  ].any((r) => _local(r.model));

  /// Why "Never review on this machine" cannot be changed, or null when it
  /// can.
  String? get neverReviewBlocked {
    final p = pools;
    if (p.reviewer.isEmpty) {
      return 'No project names a reviewer pool, so each review uses its '
          'project\u2019s reviewer model';
    }
    if (_localModels.isEmpty) return 'No model on this machine is in the list';
    final builders = {for (final pool in p.implementer) pool.name};
    if (p.reviewer.any((pool) => builders.contains(pool.name))) {
      return 'Builds and reviews share one pool. Name a separate reviewer pool '
          'to set this';
    }
    return null;
  }

  /// Whether no reviewer pool has a model on this machine.
  bool get neverReviewsLocally =>
      pools.reviewer.isNotEmpty &&
      !pools.reviewer.any((p) => p.routes.any((r) => _local(r.model)));

  // Changes.

  Future<void> move(String tier, int from, int to) {
    final next = [...order(tier)];
    if (from < 0 || from >= next.length || to < 0 || to >= next.length) {
      return Future.value();
    }
    next.insert(to, next.removeAt(from));
    return _setOrder(tier, next);
  }

  Future<void> remove(String tier, int index) {
    final next = [...order(tier)];
    if (index < 0 || index >= next.length || next.length == 1) {
      return Future.value();
    }
    next.removeAt(index);
    return _setOrder(tier, next);
  }

  Future<void> add(String tier, String model) =>
      _setOrder(tier, [...order(tier), model]);

  Future<void> _setOrder(String tier, List<String> wanted) {
    final chosen = pools;
    final from = chosen.shown;
    if (from == null) return Future.value();
    return _save((held) {
      final building = {for (final p in chosen.implementer) p.name};
      final reviewing = {for (final p in chosen.reviewer) p.name};
      final out = <FactoryProviderPool>[];
      for (final pool in held.providerPools ?? const <FactoryProviderPool>[]) {
        if (!building.contains(pool.name) && !reviewing.contains(pool.name)) {
          out.add(pool);
          continue;
        }
        final List<String> next;
        if (pool.name == from.name) {
          next = wanted;
        } else {
          next = orderForPool(
            wanted,
            pool,
            from,
            effectiveOrder(pool, held.providerBudgets ?? const {}, tier),
          );
        }
        final orders = {...?pool.orders};
        if (next.isEmpty) {
          orders.remove(tier);
        } else {
          orders[tier] = next;
        }
        out.add(_pool(pool, orders: orders));
      }
      return {
        'providerPools': [for (final p in out) p.toJson()],
      };
    });
  }

  Future<void> setSpillPercent(int percent) =>
      _save((_) => {'providerSpillPercent': percent});

  Future<void> setWaitForFullSpeed(bool value) =>
      _save((_) => {'waitForFullSpeed': value});

  Future<void> setFullSpeedTurns(String profile, int turns) => _save((held) {
    final budgets = {
      for (final entry in (held.providerBudgets ?? const {}).entries)
        entry.key: entry.value.toJson(),
    };
    budgets[profile]?['fullSpeedTurns'] = turns;
    return {'providerBudgets': budgets};
  });

  /// Takes this machine's models out of the reviewer pools, or puts the
  /// builders' ones back.
  Future<void> setNeverReviewLocally(bool never) {
    if (neverReviewBlocked != null) return Future.value();
    final chosen = pools;
    final from = chosen.shown!;
    return _save((held) {
      final reviewing = {for (final p in chosen.reviewer) p.name};
      final out = <FactoryProviderPool>[];
      for (final pool in held.providerPools ?? const <FactoryProviderPool>[]) {
        if (!reviewing.contains(pool.name)) {
          out.add(pool);
          continue;
        }
        var routes = pool.routes;
        var orders = {...?pool.orders};
        if (never) {
          routes = [
            for (final r in routes)
              if (!_local(r.model)) r,
          ];
          orders = {
            for (final entry in orders.entries)
              if (entry.value.any((m) => !_local(m)))
                entry.key: [
                  for (final m in entry.value)
                    if (!_local(m)) m,
                ],
          };
        } else {
          final providers = {for (final r in routes) providerOfModel(r.model)};
          final back = [
            for (final r in from.routes)
              if (_local(r.model) &&
                  !providers.contains(providerOfModel(r.model)))
                r,
          ];
          routes = [...routes, ...back];
          orders = {
            for (final entry in orders.entries)
              entry.key: [...entry.value, for (final r in back) r.model],
          };
        }
        out.add(_pool(pool, routes: routes, orders: orders));
      }
      return {
        'providerPools': [for (final p in out) p.toJson()],
      };
    });
  }

  /// Stores the settings with [change]'s fields over them, every other field
  /// as it was read. A change made against settings someone else has stored
  /// since is not written: they are read again, and [note] says so.
  Future<void> _save(
    Map<String, Object?> Function(FactoryHostSettings held) change,
  ) async {
    final client = _client;
    final held = _routing;
    final state = held?.settings;
    if (client == null || held == null || state == null || saving) return;
    if (held.unread.isNotEmpty) return;
    saving = true;
    note = null;
    refusal = null;
    _notify();
    try {
      final next = FactoryHostSettings.fromJson({
        ...state.settings.toJson(),
        ...change(state.settings),
      });
      final stored = await client.putFactoryHostSettings(next, state.eTag);
      if (_disposed) return;
      _routing = InferenceRouting(
        settings: stored,
        models: held.models,
        defaults: held.defaults,
      );
      onStored?.call(_routing!);
    } on BridgeFailure catch (failure) {
      if (failure.status == 412) {
        await load();
        note =
            'The settings changed on ${host.isEmpty ? 'this host' : host} '
            'while you were editing, so your change was not saved. This is '
            'what is stored now.';
      } else {
        refusal = describeFailure(failure);
      }
    } catch (failure) {
      refusal = describeFailure(failure);
    }
    saving = false;
    _notify();
  }

  /// What uses the lists, in words.
  String get poolWords {
    final p = pools;
    if (p.reviewer.isNotEmpty) {
      return 'Builds and reviews both use this order.';
    }
    if (_routing?.namedPools('implementerPool').isEmpty ?? true) {
      return 'No project names a pool yet, so nothing uses this order until '
          'one does.';
    }
    return 'Only builds use this order. Reviews use each project\u2019s own '
        'reviewer.';
  }

  @override
  void dispose() {
    _changes?.removeListener(_factsChanged);
    _disposed = true;
    super.dispose();
  }
}
