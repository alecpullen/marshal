import 'dart:async';

import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import '../client/transport.dart';
import 'agent_accounts.dart' show callerPerson;
import 'fleet_store.dart' show describeFailure;
import 'inference_model.dart';
import 'model_choices.dart';
import 'model_words.dart';
import 'provider_words.dart';

/// The priorities a list on the Order tab is kept for. An urgent turn follows
/// high's list, so it has none of its own here.
const orderTiers = ['high', 'normal', 'low'];

/// The share of a window past which normal and low work leaves a metered
/// provider, when the host settings name none (`providerSpillPercent`).
const defaultSpillPercent = 50;

/// Which of a host's two sets of lists the Order tab shows.
enum OrderSide { builds, reviews }

/// One row of a list: a route, and what it is doing now.
@immutable
class OrderRow {
  const OrderRow({
    required this.model,
    required this.provider,
    required this.detail,
    this.state = '',
    this.tight = false,
    this.next = false,
  });

  /// The route's reference.
  final String model;

  /// The provider as a person reads it.
  final String provider;

  /// "DeepSeek V4.1 Flash, low effort".
  final String detail;

  /// "65% of the week used", "Full until 3:20 am", or "" when nothing is known.
  final String state;

  /// Whether [state] is drawn as a warning.
  final bool tight;
  final bool next;
}

/// One provider or agent the add sheet offers.
@immutable
class OrderAddition {
  const OrderAddition({
    required this.id,
    required this.name,
    required this.fact,
    required this.models,
    this.agent = false,
    this.listed = false,
    this.model = '',
    this.thinking = '',
    this.problem = '',
  });

  /// The provider profile, or "agent:claude".
  final String id;
  final String name;

  /// How full it is, or "".
  final String fact;

  /// What it can run, each with the efforts it offers.
  final List<ModelChoice> models;
  final bool agent;

  /// Already in the list being added to, so it cannot be chosen.
  final bool listed;

  /// The model and effort another list of this side already gives it.
  final String model;
  final String thinking;

  /// Why it cannot be used now, in the host's words, or "".
  final String problem;
}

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
    this.side = OrderSide.builds,
  });

  /// The pools builders are taken from, and the ones reviewers are.
  final List<FactoryProviderPool> implementer;
  final List<FactoryProviderPool> reviewer;

  /// The pools to choose between, when no project names one and the host has
  /// several.
  final List<String> choices;

  /// The side the lists show.
  final OrderSide side;

  /// The pool the lists show: the first of the shown side's.
  FactoryProviderPool? get shown =>
      (side == OrderSide.reviews ? reviewer : implementer).firstOrNull;

  static OrderPools of(
    InferenceRouting routing,
    String chosen, {
    OrderSide side = OrderSide.builds,
  }) {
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
      side: side,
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
    Map<String, ExternalAgent> agents = const {},
  }) : // Dart has no private named parameter.
       // ignore: prefer_initializing_formals
       _agents = agents,
       _client = null,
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

  /// The host's external agents, by their configured names.
  Map<String, ExternalAgent> _agents = const {};

  /// The side the user chose. Ignored while the two sides share a pool.
  OrderSide _side = OrderSide.builds;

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

  /// The decision model the host names for quick decisions, or null.
  FactoryQuickDecisions? get quickDecisions => settings?.quickDecisions;

  /// The models a person may choose for quick decisions: every discovered
  /// model named like a decision model, plus the stored ones, sorted.
  List<String> get decisionModels {
    final out = <String>{};
    final discovered = models?.discovered ?? const {};
    for (final entry in discovered.entries) {
      for (final model in entry.value) {
        final name = model.id.toLowerCase();
        if (name.startsWith('clef') ||
            name.startsWith('jev') ||
            name.contains('decision')) {
          out.add('${entry.key}/${model.id}');
        }
      }
    }
    final stored = quickDecisions;
    if (stored != null) {
      final chosen = stored.model.trim();
      if (chosen.isNotEmpty) out.add(chosen);
      final fallback = (stored.fallback ?? '').trim();
      if (fallback.isNotEmpty) out.add(fallback);
    }
    return out.toList()..sort();
  }

  /// Names the quick decisions model, and the one to try when it does not
  /// answer. An empty model clears both.
  Future<void> setQuickDecisions(String model, String fallback) {
    final chosen = model.trim();
    var next = fallback.trim();
    if (chosen.isEmpty) {
      return _save((_) => {'quickDecisions': null});
    }
    if (next == chosen) next = '';
    return _save(
      (_) => {
        'quickDecisions': {
          'model': chosen,
          if (next.isNotEmpty) 'fallback': next,
        },
      },
    );
  }

  OrderPools get _both =>
      _routing == null ? const OrderPools() : OrderPools.of(_routing!, _chosen);

  /// Whether each side has a pool of its own, so the switch is drawn: both
  /// sides have pools and share none.
  bool get hasSides {
    final both = _both;
    if (both.implementer.isEmpty || both.reviewer.isEmpty) return false;
    return !both.reviewer.any(
      (pool) => both.implementer.any((other) => other.name == pool.name),
    );
  }

  /// The side the lists show. Always builds when the two share a pool or no
  /// project names a reviewer pool.
  OrderSide get side => hasSides ? _side : OrderSide.builds;

  void chooseSide(OrderSide side) {
    _side = side;
    _notify();
  }

  /// The pools of the shown side.
  OrderPools get pools => _routing == null
      ? OrderPools(side: side)
      : OrderPools.of(_routing!, _chosen, side: side);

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
      final agents = (await client.externalAgents()).agents;
      _agents = agents;
      accountOwners = [
        for (final agent in agents.values)
          if ((agent.person ?? '').isNotEmpty) agent.person!,
      ];
    } catch (_) {
      // A failed read offers no agent: an earlier read's agents must not be
      // written into a route the host no longer has.
      _agents = const {};
      accountOwners = const [];
    }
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

  /// [tier]'s rows on the shown side, with each one's state from [usage].
  List<OrderRow> rows(String tier, InferenceModel usage) {
    final pool = pools.shown;
    if (pool == null) return const [];
    final choices = usage.healthFor(host)?.poolChoices ?? const [];
    // Urgent is drawn with high's rows, as order(tier) already reads it.
    final choiceTier = tier == 'urgent' ? 'high' : tier;
    final choice = choices
        .where((c) => c.pool == pool.name && c.tier == choiceTier)
        .firstOrNull;
    final byModel = {
      for (final row in choice?.rows ?? const []) row.model: row,
    };
    final providers = {for (final p in usage.providersOn(host)) p.id: p};
    return [
      for (final model in order(tier))
        _rowFor(
          model,
          pool,
          byModel[model],
          providers[providerOfModel(model)],
          usage.now,
        ),
    ];
  }

  OrderRow _rowFor(
    String model,
    FactoryProviderPool pool,
    FactoryPoolChoiceRow? row,
    InferenceProvider? provider,
    DateTime now,
  ) {
    final thinking =
        pool.routes
            .where((r) => r.model == model)
            .map((r) => r.thinking ?? '')
            .firstOrNull ??
        '';
    final detail = [
      modelDisplayName(modelName(model)),
      if (thinking.isNotEmpty) '$thinking effort',
    ].join(', ');
    final fullest = provider?.fullest;
    final warn = fullest?.nearLimit ?? false;
    final id = providerOfModel(model);
    final state = row?.state;
    final String words;
    var tight = false;
    switch (state) {
      case 'paused':
        final until = DateTime.tryParse(row?.until ?? '');
        words = until == null
            ? 'Paused'
            : 'Full until ${_whenWords(resetWhen(until, now))}';
        tight = true;
      case 'full':
        words = 'No lane free';
      case 'kept':
        tight = true;
        final used = fullest == null ? '' : '${_percent(fullest.used)}% used, ';
        words = '${used}kept for high priority';
      case 'slower':
        words = _slowerWords(fullSpeedTurns(id));
      case 'share':
        words = 'Today\u2019s share used';
        tight = true;
      default:
        words = _openWords(provider);
        tight = warn;
    }
    return OrderRow(
      model: model,
      provider: inferenceProviderName(id, models),
      detail: detail,
      state: words,
      tight: tight,
      next: row?.next ?? false,
    );
  }

  static int _percent(double used) => (used * 100).round();

  /// [when] without its preposition: resetWhen answers "at 18:12", "on Saturday"
  /// or "on 3 Jan", and "Full until" takes the bare part of each.
  static String _whenWords(String when) =>
      when.substring(when.indexOf(' ') + 1);

  String _openWords(InferenceProvider? provider) {
    final fullest = provider?.fullest;
    if (fullest != null) {
      return '${_percent(fullest.used)}% of the ${fullest.label.toLowerCase()} used';
    }
    if (provider != null && provider.lanes > 0 && provider.working > 0) {
      return '${provider.working} of ${provider.lanes} working';
    }
    return '';
  }

  static String _slowerWords(int lanes) => switch (lanes) {
    2 => 'Both full-speed lanes busy, runs slower',
    1 => 'Full-speed lane busy, runs slower',
    _ => 'All full-speed lanes busy, runs slower',
  };

  /// What can be added to [tier] on the shown side, the host's own order first.
  List<OrderAddition> additions(String tier, InferenceModel usage) {
    final config = models;
    if (config == null) return const [];
    final pool = pools.shown;
    final reviews = side == OrderSide.reviews;
    final listed = {for (final m in order(tier)) providerOfModel(m)};
    final onSide = {
      for (final r in pool?.routes ?? const <FactoryProviderPoolRoute>[])
        providerOfModel(r.model): r,
    };
    final providers = {for (final p in usage.providersOn(host)) p.id: p};
    final choices = <String, List<ModelChoice>>{};
    for (final choice in modelChoicesOf(config)) {
      choices.putIfAbsent(choice.provider, () => []).add(choice);
    }
    final ids = <String>[
      for (final r in pool?.routes ?? const <FactoryProviderPoolRoute>[])
        providerOfModel(r.model),
      ...([...choices.keys]..sort()),
    ];
    final out = <OrderAddition>[];
    final seen = <String>{};
    for (final id in ids) {
      if (id.isEmpty || id.startsWith('agent:') || !seen.add(id)) continue;
      final offered = choices[id] ?? const <ModelChoice>[];
      if (offered.isEmpty) continue;
      if (reviews && isLocalAddress(config.providers[id]?.baseURL ?? '')) {
        continue;
      }
      final fullest = providers[id]?.fullest;
      final route = onSide[id];
      out.add(
        OrderAddition(
          id: id,
          name: inferenceProviderName(id, config),
          fact: fullest == null
              ? ''
              : '${_percent(fullest.used)}% of the ${fullest.label.toLowerCase()} used',
          models: offered,
          listed: listed.contains(id),
          model: route?.model ?? '',
          thinking: route?.thinking ?? '',
        ),
      );
    }
    if (!reviews) {
      for (final entry in _agents.entries) {
        final id = 'agent:${entry.key}';
        final offered = _agentModels(id, entry.value);
        if (offered.isEmpty) continue;
        final route = onSide[id];
        out.add(
          OrderAddition(
            id: id,
            name: providerDisplayName(id),
            fact: '',
            models: offered,
            agent: true,
            listed: listed.contains(id),
            model: route?.model ?? '',
            thinking: route?.thinking ?? '',
            problem: entry.value.problem ?? '',
          ),
        );
      }
    }
    return out;
  }

  /// The models an agent offers, each with the efforts its option gives.
  static List<ModelChoice> _agentModels(String id, ExternalAgent agent) {
    final options = agent.options ?? const <AgentOption>[];
    return [
      for (final value in _optionValues(options, 'model'))
        ModelChoice(
          ref: '$id/$value',
          provider: id,
          model: value,
          thinkingLevels: _thinkingOptionValues(options),
        ),
    ];
  }

  /// The values of the agent's thinking-level option, found by its category
  /// so an agent calling the option thought_level or effort is read the same.
  static List<String> _thinkingOptionValues(List<AgentOption> options) {
    for (final option in options) {
      if (option.category == 'thought_level') {
        return [for (final value in option.values) value.value];
      }
    }
    return const [];
  }

  /// The addition a row's sheet edits: its provider with the models it offers,
  /// whatever the add list leaves out (a local provider on the reviews side, or
  /// an agent since removed). Never null, so a change always opens its sheet.
  OrderAddition changing(String reference) {
    final id = providerOfModel(reference);
    final route = pools.shown?.routes
        .where((r) => providerOfModel(r.model) == id)
        .firstOrNull;
    final model = route?.model ?? reference;
    final thinking = route?.thinking ?? '';
    if (id.startsWith('agent:')) {
      final agent = _agents[id.substring('agent:'.length)];
      return OrderAddition(
        id: id,
        name: providerDisplayName(id),
        fact: '',
        models: agent == null ? const [] : _agentModels(id, agent),
        agent: true,
        model: model,
        thinking: thinking,
        problem: agent?.problem ?? '',
      );
    }
    final config = models;
    final configured = config == null
        ? const <ModelChoice>[]
        : [
            for (final choice in modelChoicesOf(config))
              if (choice.provider == id) choice,
          ];
    // A provider the config offers no model for still keeps the one its row
    // runs, so the sheet can be saved as it stands.
    final offered = configured.isEmpty && route != null
        ? [ModelChoice(ref: model, provider: id, model: modelName(model))]
        : configured;
    return OrderAddition(
      id: id,
      name: inferenceProviderName(id, config),
      fact: '',
      models: offered,
      model: model,
      thinking: thinking,
    );
  }

  static List<String> _optionValues(List<AgentOption> options, String id) => [
    for (final option in options)
      if (option.id == id)
        for (final value in option.values) value.value,
  ];

  /// Puts [model] at the end of [tier], and gives its provider this model and
  /// effort in every list of the side.
  Future<void> addRoute(String tier, String model, String thinking) =>
      _writeRoute(providerOfModel(model), model, thinking, addTo: tier);

  /// Changes the model and effort of [from]'s provider in every list of the
  /// side, keeping its places.
  Future<void> changeRoute(String from, String model, String thinking) =>
      _writeRoute(providerOfModel(from), model, thinking);

  /// The side's pools, with [provider]'s route set to [model] and [thinking]
  /// and its reference renamed in every stated order. With [addTo], the tier
  /// gets [provider] at its end, its own order written first when it stated
  /// none; every other stated order gets it too.
  Future<void> _writeRoute(
    String provider,
    String model,
    String thinking, {
    String? addTo,
  }) {
    final from = pools.shown;
    if (from == null || provider.isEmpty) return Future.value();
    final names = {for (final pool in _writing) pool.name};
    return _save((held) {
      final budgets = held.providerBudgets ?? const {};
      final out = <FactoryProviderPool>[];
      for (final pool in held.providerPools ?? const <FactoryProviderPool>[]) {
        if (!names.contains(pool.name)) {
          out.add(pool);
          continue;
        }
        final routes = [...pool.routes];
        final at = routes.indexWhere(
          (r) => providerOfModel(r.model) == provider,
        );
        // A change rewrites a route that exists; only an add introduces a
        // provider, so another pool of the side is left as it is.
        if (addTo == null && at < 0) {
          out.add(pool);
          continue;
        }
        final route = FactoryProviderPoolRoute(
          model: model,
          thinking: thinking.isEmpty ? null : thinking,
        );
        if (at >= 0) {
          routes[at] = route;
        } else {
          routes.add(route);
        }
        final orders = {...?pool.orders};
        // A new provider goes into the one list it was added to. Every other
        // tier keeps the order it is tried in now, so it is written out before
        // the route changes.
        if (addTo != null) {
          for (final tier in orderTiers) {
            if ((orders[tier] ?? const []).isNotEmpty) continue;
            final current = effectiveOrder(pool, budgets, tier);
            if (current.isNotEmpty) orders[tier] = current;
          }
        }
        for (final tier in orderTiers) {
          final stated = orders[tier] ?? const <String>[];
          if (stated.isEmpty && tier != addTo) continue;
          final next = [
            for (final m in stated) providerOfModel(m) == provider ? model : m,
          ];
          if (tier == addTo && !next.contains(model)) next.add(model);
          orders[tier] = next;
        }
        out.add(_pool(pool, routes: routes, orders: orders));
      }
      return {
        'providerPools': [for (final p in out) p.toJson()],
      };
    });
  }

  /// The pools a write of the shown side changes: both sides when the two
  /// share a pool, which is the one list both show.
  List<FactoryProviderPool> get _writing {
    final both = _both;
    if (!hasSides) return [...both.implementer, ...both.reviewer];
    return side == OrderSide.reviews ? both.reviewer : both.implementer;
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

  /// Whether [profile] holds the factory to a day's share of its week or month.
  bool dailyShare(String profile) => budgets[profile]?.dailyShare ?? false;

  /// Whether urgent work may go over today's share, unless the host holds it
  /// too.
  bool get urgentMayGoOver => !(settings?.urgentKeepsShare ?? false);

  /// Turns [profile]'s daily share on or off. Turning it off removes the field,
  /// and a budget that is then empty.
  Future<void> setDailyShare(String profile, bool value) async {
    await _save((held) {
      final budgets = {
        for (final entry in (held.providerBudgets ?? const {}).entries)
          entry.key: entry.value.toJson(),
      };
      final budget = budgets.putIfAbsent(profile, () => <String, dynamic>{});
      if (value) {
        budget['dailyShare'] = true;
      } else {
        budget.remove('dailyShare');
        if (budget.isEmpty) budgets.remove(profile);
      }
      return {'providerBudgets': budgets};
    });
    // A daemon older than the field stores the rest and drops it.
    if (refusal == null && note == null && dailyShare(profile) != value) {
      refusal =
          'This daemon does not keep that yet. Update Marshal on '
          '${host.isEmpty ? 'this host' : host}.';
      _notify();
    }
  }

  /// Says whether urgent work may go over today's share.
  Future<void> setUrgentMayGoOver(bool value) async {
    final keeps = !value;
    await _save((_) => {'urgentKeepsShare': keeps});
    if (refusal == null &&
        note == null &&
        (settings?.urgentKeepsShare ?? false) != keeps) {
      refusal =
          'This daemon does not keep that yet. Update Marshal on '
          '${host.isEmpty ? 'this host' : host}.';
      _notify();
    }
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

  Future<void> _setOrder(String tier, List<String> wanted) {
    final chosen = pools;
    final from = chosen.shown;
    if (from == null) return Future.value();
    final writing = {for (final p in _writing) p.name};
    return _save((held) {
      final out = <FactoryProviderPool>[];
      for (final pool in held.providerPools ?? const <FactoryProviderPool>[]) {
        if (!writing.contains(pool.name)) {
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
    if (hasSides) {
      final agent = (p.shown?.routes ?? const <FactoryProviderPoolRoute>[]).any(
        (r) => providerOfModel(r.model).startsWith('agent:'),
      );
      return agent
          ? 'Work you approve from now on can use a provider you add. An item '
                'already on Claude stays there unless Claude runs out.'
          : 'Work you approve from now on can use a provider you add.';
    }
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
