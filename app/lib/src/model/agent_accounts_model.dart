import 'dart:async';

import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import '../client/transport.dart' show BridgeFailure;
import 'agent_accounts.dart';
import 'fleet_store.dart' show describeFailure;

/// Who alone may send on [agent] over [client], when that is not the caller.
///
/// A daemon that cannot say locks nobody: it refuses what it has to itself.
Future<String?> readSendingLimit(
  BridgeClient client,
  String agent,
  Future<CallerIdentity?> Function() identity,
) async {
  if (agent.isEmpty) return null;
  try {
    final agents = (await client.externalAgents()).agents;
    return sendingLimitedTo(agents, agent, await identity());
  } catch (_) {
    return null;
  }
}

/// Whether an account is signed in, as far as anything has said.
enum SignInState { unknown, checking, signedIn, signedOut }

/// One row of an agent's *Accounts* card: the agent's own sign-in, or one of
/// its accounts. Only words and numbers a screen draws.
@immutable
class AccountView {
  const AccountView({
    required this.name,
    required this.own,
    required this.label,
    required this.person,
    required this.mine,
    required this.ownerOnly,
    required this.signIn,
    required this.canSignIn,
    this.used,
    this.initial = '',
  });

  /// The entry's name: `claude`, or `claude@sam`.
  final String name;

  /// The sign-in this machine already had.
  final bool own;

  /// What the row is called.
  final String label;

  /// The login of the person it belongs to, `''` when nobody is recorded.
  final String person;

  /// Whether it belongs to the person asking.
  final bool mine;
  final bool ownerOnly;
  final SignInState signIn;

  /// Whether Marshal knows a sign-in program for it.
  final bool canSignIn;

  /// The share of the week it has used, when known.
  final double? used;

  /// The login the row's initial comes from, `''` for its label's.
  final String initial;
}

/// The accounts of one agent at a time (docs/team-accounts/feature-spec.md):
/// who each belongs to, what it has used of its week, whether it is signed in,
/// and the writes that change them.
///
/// Nothing here turns a limit on: [setOwnerOnly] runs only when a person asks.
class AgentAccountsModel extends ChangeNotifier {
  AgentAccountsModel(
    BridgeClient client, {
    ProviderUsageAnswer? Function()? usage,
    Listenable? usageChanges,
  }) : // Dart has no private named parameter.
       // ignore: prefer_initializing_formals
       _client = client,
       // ignore: prefer_initializing_formals
       _usage = usage,
       // ignore: prefer_initializing_formals
       _usageChanges = usageChanges {
    _usageChanges?.addListener(_notify);
  }

  /// A model holding what a test or a screen fixture gives it.
  AgentAccountsModel.fixture({
    Map<String, ExternalAgent> agents = const {},
    CallerIdentity? identity,
    ProviderUsageAnswer? usage,
    Map<String, SignInState> signIns = const {},
    List<String> people = const [],
    String? open,
    String? selected,
    this.loading = false,
    this.error,
    this.unavailable = false,
    this.stale = false,
  }) : _client = null,
       _usage = (() => usage),
       _usageChanges = null {
    _agents = agents;
    _identity = identity;
    _signIns.addAll(signIns);
    _extraPeople = people;
    _open = open;
    _selected = selected;
  }

  final BridgeClient? _client;
  final ProviderUsageAnswer? Function()? _usage;
  final Listenable? _usageChanges;

  Map<String, ExternalAgent> _agents = const {};
  CallerIdentity? _identity;
  List<String> _extraPeople = const [];
  final _signIns = <String, SignInState>{};
  final _checkFailures = <String, String>{};
  String? _open;
  String? _selected;
  bool _disposed = false;
  int _generation = 0;

  bool loading = false;
  String? error;

  /// Why the last change was not made, in the daemon's words.
  String? refusal;

  /// This daemon cannot say anything about agents.
  bool unavailable = false;
  bool stale = false;
  bool saving = false;

  /// The agent whose page is open, or null.
  String? get openAgent => _open;

  /// The agent's title, `''` before it has been read.
  String get title => _agents[_open]?.title ?? '';

  bool get loaded => _agents.containsKey(_open);

  /// The name of the sign-in program's maker, for the sheet's words.
  String get programName {
    final program = (_agents[_open]?.signIn ?? '').split(' ').first;
    return program.isEmpty
        ? title
        : '${program[0].toUpperCase()}${program.substring(1)}';
  }

  bool get canAdd {
    final base = _agents[_open];
    return base != null && supportsAccounts(base);
  }

  /// Why a limit cannot be turned on here, or null when it can.
  String? get limitBlocked {
    final id = _identity;
    if (id == null || id.trusted || id.actor.kind == 'owner') return null;
    final reason = (id.reason ?? '').trim();
    return 'Marshal cannot tell who is asking here, so nobody could send '
        'messages${reason.isEmpty ? '.' : ': $reason'}';
  }

  /// The logins Marshal has heard of: the caller's, every account's owner and
  /// the people the provider budgets name. Nothing is made up.
  List<String> get people {
    final seen = <String, String>{};
    for (final login in [
      ?callerPerson(_identity),
      for (final entry in _agents.values) entry.person ?? '',
      ..._extraPeople,
    ]) {
      final trimmed = login.trim();
      if (trimmed.isNotEmpty) {
        seen.putIfAbsent(trimmed.toLowerCase(), () => trimmed);
      }
    }
    return [...seen.values]..sort();
  }

  /// The agent's own sign-in first, then its accounts by name.
  List<AccountView> get accounts {
    final base = _open;
    if (base == null || !_agents.containsKey(base)) return const [];
    final names = [
      for (final MapEntry(:key, :value) in _agents.entries)
        if (value.accountOf == base) key,
    ]..sort();
    return [_view(base), for (final name in names) _view(name)];
  }

  /// The account whose card is drawn under the list: the one chosen, else the
  /// first that is not the caller's, else the first.
  AccountView? get selected {
    final all = accounts;
    if (all.isEmpty) return null;
    for (final account in all) {
      if (account.name == _selected) return account;
    }
    for (final account in all) {
      if (!account.own && !account.mine) return account;
    }
    return all.first;
  }

  /// Whether a person has picked an account, rather than the default.
  bool get chosen => _selected != null;

  /// What the sign-in of [name] is called in a sentence: the account's name,
  /// or whose the agent's own one is. Null when nobody is recorded.
  String? ownerName(String name) => accountOwnerName(_agents, name);

  /// Why the last check of [name] could not say, or null.
  String? checkFailure(String name) => _checkFailures[name];

  AccountView _view(String name) {
    final entry = _agents[name]!;
    final own = !name.contains('@');
    final person = (entry.person ?? '').trim();
    final mine = isCaller(_identity, person);
    final used = weekUsed(_usage?.call(), name);
    final checked = _signIns[name];
    final signIn = (entry.signIn ?? '').trim();
    return AccountView(
      name: name,
      own: own,
      label: !own
          ? accountLabel(_agents, name)
          : mine || (person.isEmpty && _identity?.actor.kind == 'owner')
          ? 'You'
          : person.isEmpty
          ? 'This machine'
          : accountOwnerName(_agents, name) ?? person,
      person: person,
      mine: mine,
      ownerOnly: entry.ownerOnly ?? false,
      signIn:
          checked ??
          (used != null ? SignInState.signedIn : SignInState.unknown),
      canSignIn: (entry.ownSignIn ?? false) || (signIn != entry.command),
      used: used,
      initial: own && mine ? person : '',
    );
  }

  /// The command that signs [name] in, run on the daemon's machine.
  String loginCommand(String name) =>
      'marshal agents login ${name.replaceFirst('@', ' ')}';

  void open(String agent) {
    _open = agent;
    _selected = null;
    refusal = null;
    _signIns.clear();
    _checkFailures.clear();
    _notify();
    unawaited(load());
  }

  void close() {
    _open = null;
    _generation++;
    _notify();
  }

  void select(String name) {
    _selected = name;
    refusal = null;
    _notify();
  }

  /// Reads the agents and who is asking, then checks the sign-ins that have
  /// no usage reading to vouch for them.
  Future<void> load() async {
    final client = _client;
    if (client == null) return;
    final generation = ++_generation;
    loading = _agents.isEmpty;
    error = null;
    _notify();
    try {
      final answer = await client.externalAgents();
      if (_disposed || generation != _generation) return;
      _agents = answer.agents;
      unavailable = false;
      stale = false;
    } on BridgeFailure catch (failure) {
      if (_disposed || generation != _generation) return;
      if (failure.status == 501) {
        unavailable = true;
      } else {
        error = describeFailure(failure);
        stale = _agents.isNotEmpty;
      }
    } catch (failure) {
      if (_disposed || generation != _generation) return;
      error = describeFailure(failure);
      stale = _agents.isNotEmpty;
    }
    // Both are extras: an older daemon answers neither.
    try {
      final identity = await client.identity();
      if (_disposed || generation != _generation) return;
      _identity = identity;
    } catch (_) {}
    try {
      final host = await client.factoryHostSettings();
      if (_disposed || generation != _generation) return;
      _extraPeople = [
        for (final budget
            in host.settings.providerBudgets?.values ??
                const <FactoryProviderBudget>[])
          ...?budget.people,
      ];
    } catch (_) {}
    loading = false;
    _notify();
    // One at a time: the daemon tests one agent at once.
    for (final account in accounts) {
      if (_disposed || generation != _generation) return;
      if (account.signIn == SignInState.unknown && account.canSignIn) {
        await check(account.name);
      }
    }
  }

  /// Asks the daemon to start [name] and say whether it is signed in.
  Future<SignInState> check(String name) async {
    final client = _client;
    if (client == null) return _signIns[name] ?? SignInState.unknown;
    _signIns[name] = SignInState.checking;
    _checkFailures.remove(name);
    _notify();
    SignInState state;
    try {
      final probe = await client.probeExternalAgent(
        AgentProbeRequest(name: name),
      );
      if (probe.needsSignIn) {
        state = SignInState.signedOut;
      } else if ((probe.error ?? '').isNotEmpty) {
        state = SignInState.unknown;
        _checkFailures[name] = probe.error!;
      } else {
        state = SignInState.signedIn;
      }
    } catch (failure) {
      state = SignInState.unknown;
      _checkFailures[name] = describeFailure(failure);
    }
    if (_disposed) return state;
    _signIns[name] = state;
    _notify();
    return state;
  }

  /// Adds an account called [label], belonging to [person] when one is named.
  Future<bool> add(String label, String person) {
    final base = _open;
    final key = accountKey(label);
    if (base == null) return Future.value(false);
    if (key.isEmpty) {
      return _refuse('Give the account a name with a letter or a digit.');
    }
    if (_agents.containsKey('$base@$key')) {
      return _refuse('There is already an account called ${label.trim()}.');
    }
    return _write((client) async {
      await client.setExternalAgentAccount(
        base,
        key,
        ExternalAgentAccountUpdate(
          label: label.trim(),
          person: person.trim().isEmpty ? null : person.trim(),
        ),
      );
      _selected = '$base@$key';
    });
  }

  Future<bool> rename(String name, String label) {
    if (label.trim().isEmpty) return _refuse('Give the account a name.');
    return _account(name, label: label.trim());
  }

  /// Records whose [name] is; `''` for nobody, which also lifts its limit.
  Future<bool> setPerson(String name, String person) =>
      _account(name, person: person, ownerOnly: person.isEmpty ? false : null);

  Future<bool> setOwnerOnly(String name, bool value) =>
      _account(name, ownerOnly: value);

  Future<bool> remove(String name) {
    final (base, key) = _split(name);
    if (key == null) return Future.value(false);
    return _write((client) async {
      await client.removeExternalAgentAccount(base, key);
      _selected = null;
      _signIns.remove(name);
    });
  }

  (String, String?) _split(String name) {
    final at = name.indexOf('@');
    return at < 0
        ? (name, null)
        : (name.substring(0, at), name.substring(at + 1));
  }

  Future<bool> _account(
    String name, {
    String? label,
    String? person,
    bool? ownerOnly,
  }) {
    final (base, key) = _split(name);
    return _write(
      (client) => key == null
          ? client.setExternalAgentOwner(
              base,
              ExternalAgentOwnerUpdate(person: person, ownerOnly: ownerOnly),
            )
          : client.setExternalAgentAccount(
              base,
              key,
              ExternalAgentAccountUpdate(
                label: label,
                person: person,
                ownerOnly: ownerOnly,
              ),
            ),
    );
  }

  Future<bool> _refuse(String words) {
    refusal = words;
    _notify();
    return Future.value(false);
  }

  Future<bool> _write(Future<void> Function(BridgeClient client) write) async {
    final client = _client;
    if (client == null || saving) return false;
    saving = true;
    refusal = null;
    _notify();
    var done = false;
    try {
      await write(client);
      done = true;
    } on BridgeFailure catch (failure) {
      refusal = failure.status == 404 || failure.status == 405
          ? 'This daemon cannot manage accounts yet. Update Marshal there.'
          : describeFailure(failure);
    } catch (failure) {
      refusal = describeFailure(failure);
    }
    saving = false;
    if (done) await load();
    _notify();
    return done;
  }

  void _notify() {
    if (!_disposed) notifyListeners();
  }

  @override
  void dispose() {
    _disposed = true;
    _usageChanges?.removeListener(_notify);
    super.dispose();
  }
}
