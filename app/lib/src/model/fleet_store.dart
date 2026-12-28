import 'dart:async';
import 'dart:convert';

import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import '../client/event_stream.dart';
import '../client/host.dart';
import '../client/transport.dart';
import 'age.dart';
import 'agent_accounts.dart';
import 'setup_model.dart';

/// Where the fleet store keeps the one small fact it remembers between
/// launches: which hosts were once ready to start an agent.
///
/// It is the Studio's own preference store (browser storage on the web,
/// `studio.json` on a desktop), passed as a pair of calls so the model layer
/// names no client type. An omitted memory forgets, which is what a fixture
/// and a test want.
@immutable
class SetupMemory {
  const SetupMemory({this.read, this.write});

  /// What was written under [key], or null when nothing was.
  final String? Function(String key)? read;

  /// Keeps [value] under [key].
  final void Function(String key, String value)? write;
}

/// The one writer of the fleet's state (F2 decision 6).
///
/// Per host it holds what the bridge said: the agents, the projects, the
/// needs-you queue and the budget report, from the snapshot and then from the
/// host's fleet stream. Views read it here and nowhere else; the screens take
/// it as data and never fetch (design-system.md §5).
///
/// A host that is not live keeps its last data. The store exposes the host's
/// reach and its last contact beside it, so a view can mark the rows stale
/// with their age instead of presenting them as current (§7).
class FleetStore extends ChangeNotifier {
  FleetStore(this._registry, {DateTime Function()? now, this.setupMemory})
    : _now = now ?? DateTime.now {
    _registry.addListener(_hostsChanged);
    _hostsChanged();
  }

  final HostRegistry _registry;
  final DateTime Function() _now;

  /// Where the "this host was set up once" memory is kept, when the caller
  /// holds one: the same preference store the Studio keeps its own settings
  /// in. Null (a fixture, a test) is a store that forgets.
  final SetupMemory? setupMemory;

  /// The preference key that remembers [host] was once ready to start work.
  static String setupDoneKey(String host) => 'setup.done.$host';
  final _states = <String, _HostState>{};
  final _wiring = <String, _HostWiring>{};
  final _read = <String>{};
  final _identities =
      <String, ({Host owner, int generation, CallerIdentity value})>{};
  final _identityReads =
      <String, ({Host owner, int generation, Future<CallerIdentity?> read})>{};
  bool _sawDiscovery = false;
  bool _disposed = false;

  /// The clock a relative age is read against. Injected so a test (and
  /// `buildNavModel`'s "earlier" rule) can pin it.
  DateTime get now => _now();

  /// The hosts discovery found, in discovery order, with what the app can
  /// reach of each: what the host switcher lists.
  List<HostView> get hosts => List.unmodifiable([
    for (final owner in _registry.hosts)
      HostView(
        name: owner.name,
        kind: owner.kind,
        reach: owner.reach,
        lastContact: owner.lastContact,
        via: owner.via,
        destination: owner.destination,
        url: owner.url,
      ),
  ]);

  /// The agents every host reports, or one host's.
  List<AgentStatus> agents({String? host}) => List.unmodifiable([
    for (final name in _names(host)) ..._state(name).agents,
  ]);

  /// The projects every host knows, or one host's.
  List<ProjectStatus> projects({String? host}) => List.unmodifiable([
    for (final name in _names(host)) ..._state(name).projects,
  ]);

  /// The daemon's opaque id for one project on [host], or null when no listed
  /// project has that root or the host has not minted one yet.
  ///
  /// It is what the project-scoped routes that cannot take a path are keyed
  /// by — `GET /api/marshal/access` and `PUT /api/marshal/access/default`
  /// among them — so the Studio reads it here rather than parsing a root.
  String? projectId(String host, String root) {
    for (final project in _state(host).projects) {
      if (project.root != root) continue;
      final id = project.id;
      return id == null || id.isEmpty ? null : id;
    }
    return null;
  }

  /// The needs-you queue, oldest first, across every host or on one.
  ///
  /// It is the bridge's own order: the queue is what the bridge sorts, and a
  /// second sort here could disagree with the fleet screen.
  List<InboxItem> inbox({String? host}) => List.unmodifiable([
    for (final name in _names(host)) ..._state(name).queue,
  ]);

  /// Today's spend against the caps on [host], or null before it answered.
  BudgetReport? budgets(String host) => _state(host).budgets;

  /// The agents [host]'s budget report says are stopped at their own cap, and
  /// that nobody has let through yet (agent control, decision 4).
  ///
  /// An overridden agent is not paused any more: the bridge cleared the pause,
  /// and offering the override again would ask a question already answered.
  List<BudgetAgentSpend> pausedAgents(String host) {
    final report = budgets(host);
    if (report == null) return const [];
    return [
      for (final agent in report.agents)
        if (agent.paused && !agent.overridden) agent,
    ];
  }

  /// Who holds [agentID] on [host], and whether it is held at all (agent
  /// control, decision 6).
  ///
  /// A delta is the live answer. A page that has just loaded has none yet, so
  /// the agent listing answers instead: its own `held` is why the contract
  /// carries it — a hold that predates the load still shows, without waiting
  /// for the next hold delta. The listing names no holder, so `by` is empty
  /// then; the thread draws a hold its `by` cannot attribute.
  ({bool held, String by}) holdOf(String host, String agentID) {
    final known = _state(host).holds[agentID];
    if (known != null) return known;
    for (final agent in _state(host).agents) {
      if (agent.id == agentID) return (held: agent.held ?? false, by: '');
    }
    return (held: false, by: '');
  }

  /// Sets the person's hold on [agentID] and answers when the bridge has it.
  ///
  /// The fleet's own delta is what updates the screen: a hold the bridge
  /// combined with a terminal's says so, and a refused one leaves the state
  /// as it was.
  Future<void> setHold(String host, String agentID, {required bool on}) async {
    final owner = _ownerOf(host);
    if (owner == null) return;
    await owner.client.hold(agentID, on: on);
  }

  /// The per-agent cap [host]'s budget report names, or 0 when it named none.
  double agentCap(String host) => budgets(host)?.budgets.perAgentUSD ?? 0;

  /// Lets one paused agent continue past its cap on [host], then reads the
  /// report again (agent control, decision 4).
  ///
  /// The override is the bridge's own: per agent, and lasting until it
  /// restarts. Nothing here raises the cap for the future — that is Settings ›
  /// Models and routing.
  Future<void> overrideBudget(String host, String agentID) async {
    final owner = _ownerOf(host);
    if (owner == null) return;
    await owner.client.overrideBudget(agentID);
    await _refreshBudgets(host);
  }

  /// [host]'s providers, model slots and overrides, or null when no read has
  /// answered: GET /api/models as the host last gave it. It is read with the
  /// snapshot, once per refresh, and a failed read keeps the last answer.
  ModelsConfig? models(String host) => _state(host).models;

  /// Whether [host]'s model config was read on the last refresh. False means
  /// the answer held is the last one that arrived, not what the host says now.
  bool modelsAnswered(String host) => _state(host).modelsAnswered;

  /// What [host] still needs before its first agent can run, read from the
  /// reach, the models document and the projects the store already holds.
  ///
  /// "Answered" is the last snapshot read coming back, not the fleet stream
  /// being live: a stream that has not connected yet is about events, while a
  /// snapshot that answered is the host saying what it holds. The models read
  /// has to have answered too — a start is decided by it — so a host whose
  /// model config could not be read is reported as not answering rather than
  /// sent to Connections to fix something that is not wrong.
  ///
  /// [externalAgent] says whether a person's own start on this host runs on a
  /// configured external agent, which makes the provider and model steps done.
  /// It is read per refresh (see [_startsOnAnAgent]) and only overridden by a
  /// caller that knows better — nothing in production does, so the Overview's
  /// card and the composer's Start cannot disagree about one host.
  HostSetup setup(String host, {bool? externalAgent}) {
    final state = _state(host);
    final answered = state.failure == null && state.modelsAnswered;
    return HostSetup.of(
      host: host,
      reachable: answered,
      models: answered ? state.models : null,
      hasProject: state.projects.isNotEmpty,
      externalAgent: externalAgent ?? state.externalAgent,
    );
  }

  /// Whether [host] was ever complete, as the preference store remembered it.
  ///
  /// The Overview's "Getting set up" card is for a first run, not for every
  /// later moment a model slot happens to be empty: a host that was ready once
  /// has its missing steps said where they occur (Start, Models and routing),
  /// and this card does not come back for it.
  bool setupWasDone(String host) =>
      setupMemory?.read?.call(setupDoneKey(host)) == '1';

  /// The hosts whose setup is neither complete nor remembered, in discovery
  /// order: what the Overview's card lists.
  List<HostSetup> get setups {
    final out = <HostSetup>[];
    for (final owner in _registry.hosts) {
      final one = setup(owner.name);
      if (one.complete || setupWasDone(owner.name)) continue;
      out.add(one);
    }
    return List.unmodifiable(out);
  }

  /// Remembers that [host] reached a complete setup, so the card does not
  /// return for it. Called by a refresh that sees it complete; a store with no
  /// preference store keeps nothing.
  void _rememberSetupDone(String host) {
    if (setupWasDone(host)) return;
    setupMemory?.write?.call(setupDoneKey(host), '1');
  }

  /// The sessions every host's index lists, or one host's: each row with the
  /// host it came from and the root it lives under, as the bridge sorted
  /// them.
  List<HostedSession> sessions({String? host}) => List.unmodifiable([
    for (final name in _names(host))
      for (final group in _state(name).sessions)
        for (final row in group.sessions) HostedSession(name, group.root, row),
  ]);

  /// Finds one session by its host and id, or null when no index holds one.
  HostedSession? session(String host, String sessionId) {
    for (final hosted in sessions(host: host)) {
      if (hosted.row.sessionID == sessionId) return hosted;
    }
    return null;
  }

  /// Drops one session from what [host] lists, after the bridge removed it
  /// (agent control, decision 5).
  ///
  /// The next index read is authoritative again: this only stops a screen
  /// that has just deleted a conversation from offering it once more before
  /// the fleet's own list catches up.
  void forgetSession(String host, String sessionID) {
    final state = _states[host];
    if (state == null) return;
    state.sessions = [
      for (final group in state.sessions)
        ProjectSessions(
          root: group.root,
          error: group.error,
          sessions: [
            for (final row in group.sessions)
              if (row.sessionID != sessionID) row,
          ],
        ),
    ];
    notifyListeners();
  }

  /// Why [host]'s listing of [root] failed, or null when it listed or the
  /// index holds no group for [root] yet.
  String? sessionsError(String host, String root) {
    for (final group in _state(host).sessions) {
      if (group.root == root) return group.error;
    }
    return null;
  }

  /// Who [host]'s daemon attributes this caller to (`GET /api/identity`), read
  /// once for the whole app and shared by every picker that suggests an
  /// account. A failed read is not remembered, so a later ask tries again;
  /// an older daemon answers null.
  Future<CallerIdentity?> identity(String host) {
    final owner = _ownerOf(host);
    if (owner == null) return Future.value(null);
    final generation = owner.identityGeneration;
    final known = _identities[host];
    if (known != null &&
        identical(known.owner, owner) &&
        known.generation == generation) {
      return Future.value(known.value);
    }
    final pending = _identityReads[host];
    if (pending != null &&
        identical(pending.owner, owner) &&
        pending.generation == generation) {
      return pending.read;
    }
    late final Future<CallerIdentity?> read;
    read = Future.sync(owner.client.identity)
        .then<CallerIdentity?>((value) {
          if (!_isCurrentOwner(owner)) return null;
          // The host changed reach while the read was in flight: the answer
          // was for the endpoint that answered then, so read again.
          if (owner.identityGeneration != generation) return identity(host);
          _identities[host] = (
            owner: owner,
            generation: generation,
            value: value,
          );
          return value;
        }, onError: (Object _) => null)
        .whenComplete(() {
          final held = _identityReads[host];
          if (held != null && identical(held.read, read)) {
            _identityReads.remove(host);
          }
        });
    _identityReads[host] = (owner: owner, generation: generation, read: read);
    return read;
  }

  /// The login of the person asking on [host], for suggesting their account:
  /// the identity's trusted name, or null when it names nobody, is not trusted
  /// or the caller is the daemon's owner.
  Future<String?> person(String host) async =>
      callerPerson(await identity(host));

  /// What the app can reach of [host] now. A host nothing discovered is
  /// still connecting: nothing has been heard from it yet.
  HostReach reach(String host) => _ownerOf(host)?.reach ?? HostReach.connecting;

  /// Whether [host] answers now, for a conversation's status line: a host
  /// that is live, still being found (connecting) or merely quiet (stale —
  /// its connection stands) counts, as does a host whose proxy refused it
  /// (signed out: a refusal is an answer, and its own screen says so) and one
  /// the Studio has not listed yet. Only a host that has stopped answering —
  /// unreachable — does not.
  bool hostAnswers(String host) {
    final view = hosts.where((each) => each.name == host).firstOrNull;
    if (view != null) return view.answers;
    return reach(host) != HostReach.unreachable;
  }

  /// When [host] last said anything, or null when it never has.
  DateTime? lastContact(String host) => _ownerOf(host)?.lastContact;

  /// What went wrong the last time [host]'s snapshot was read, or null when
  /// it was read. The rows are kept either way: a failed read is not a reason
  /// to empty them, and it is not a claim that the host is gone.
  String? failure(String host) => _state(host).failure;

  /// Whether a snapshot read of [host] has come back since this store started,
  /// answered or failed. It never goes back to false, even for a host the
  /// fleet later forgets or discovers again. False means nothing is known of
  /// the host yet, which is loading and not a host that is silent.
  bool hasRead(String host) => _read.contains(host);

  /// Whether [host]'s project list has been read at least once, so an empty
  /// [projects] means the host has none rather than that none has arrived.
  bool projectsKnown(String host) => _state(host).projectsRead;

  /// Whether [host]'s first snapshot is still worth waiting for: none has come
  /// back yet, and the fleet either names [host] or has not finished
  /// discovering its hosts. A host the fleet has listed and does not name is
  /// never read, so a page waiting on it would wait forever.
  bool awaitsRead(String host) =>
      !hasRead(host) && (!_registry.discovered || _ownerOf(host) != null);

  /// The newest coordinator delta [host] sent, or null when it has sent none:
  /// one coordinated task's assignments and the result it reported back
  /// (agent-first Studio, task 7).
  CoordinatorDelta? coordinator(String host) => _state(host).coordinator;

  /// Bumped by each schedules delta [host] sent: a schedule was saved or
  /// deleted, or a scheduled run's result changed. A surface that shows the
  /// schedules watches this to tell a newer delta from one already handled.
  int schedulesVersion(String host) => _state(host).schedulesSeq;

  /// Bumped by each `marshal_watch` delta [host] sent: what Marshal watches,
  /// asks or has done changed. The delta carries no rows, so the Marshal page
  /// reads the watch again when this moves.
  int marshalWatchVersion(String host) => _state(host).marshalWatchSeq;

  /// Bumped by each `threads` delta [host] sent. The delta carries no rows,
  /// so whoever lists threads reads them again when this moves.
  int threadsVersion(String host) => _state(host).threadsSeq;

  /// The listeners told which host sent a schedules delta, so a section that
  /// has shown its schedules reads them again instead of watching every
  /// fleet change for one.
  final _schedulesListeners = <void Function(String host)>[];

  /// Adds [listener], called with the host a schedules delta arrived for.
  void addSchedulesListener(void Function(String host) listener) =>
      _schedulesListeners.add(listener);

  /// Removes [listener].
  void removeSchedulesListener(void Function(String host) listener) =>
      _schedulesListeners.remove(listener);

  /// Reads one host's snapshot: its agents, projects, inbox and budgets,
  /// and, beside the budgets, the session index.
  ///
  /// The routes are read concurrently and applied together. An older bridge's
  /// refusal of the budget or session routes does not fail the snapshot.
  ///
  /// A snapshot takes time to arrive and the stream does not wait for it: a
  /// delta that landed while the read was in flight is newer than any answer
  /// to it, so what it changed is kept (see [_agentsFrom]).
  Future<void> refresh(String host) async {
    final owner = _ownerOf(host);
    if (owner == null) return;
    _wiring[host]?.bootstrap?.cancel();
    final state = _state(host);
    final generation = ++state.generation;
    final agentsRead = ++state.agentsReads;
    final sessionsRead = ++state.sessionsReads;
    final budgetRead = ++state.budgetReads;
    final since = state.deltaSeq;
    try {
      final (agents, projects, inbox, budgets, models, sessions) = await (
        owner.client.agents(),
        owner.client.projects(),
        owner.client.inbox(),
        _budgets(owner.client, state),
        _models(owner.client, state),
        _sessions(owner.client, state),
      ).wait;
      if (_disposed || generation != state.generation) return;
      state
        ..projects = _projectsFrom(projects, state, since)
        ..projectsRead = true
        ..queue = _queueFrom(inbox.queue, state, since)
        ..models = models.document
        ..modelsAnswered = models.answered
        ..failure = null;
      if (budgetRead == state.budgetReads) {
        state.budgets = budgets;
      }
      // A host that cannot start on Marshal's own may still run a first agent
      // on an external agent it has configured (first-run Decision 1's second
      // rule). It is read here, from the projects this snapshot just brought,
      // and only where it can change the answer: a host with a working
      // provider and default pays nothing for it.
      if (!setup(host, externalAgent: false).canStart) {
        final onAgent = await _startsOnAnAgent(host, state);
        if (_disposed || generation != state.generation) return;
        state.externalAgent = onAgent;
      }
      // A host that has everything a first start needs is remembered as set
      // up, so the Overview's "Getting set up" card does not come back for it
      // the next time a slot is emptied: the memory is written once, here,
      // where the fact is seen. Only a complete setup counts — a host with a
      // provider and no default is still being set up.
      if (setup(host).complete) _rememberSetupDone(host);
      // The rows only while no read of them was asked for after this one: a
      // delta that names an unknown agent re-reads them itself (see
      // [_applyInbox]), and that later answer is the newer list. This
      // snapshot, asked for before the delta, must not put the older one back
      // over it — every other route here still applies, since it answers for
      // a different list.
      if (agentsRead == state.agentsReads) {
        state.agents = _agentsFrom(agents, state, since);
      }
      // The same rule for the index: a root read again by a delta while this
      // snapshot was in flight answers for its group afterwards, so this
      // answer — asked for before that read — must not put the older groups
      // back over it.
      if (sessionsRead == state.sessionsReads) {
        state.sessions = _sessionsFrom(sessions, state, null);
      }
      _read.add(host);
      notifyListeners();
    } catch (error) {
      if (_disposed || generation != state.generation) return;
      Object cause = error;
      if (error case ParallelWaitError<
        Object?,
        (
          AsyncError?,
          AsyncError?,
          AsyncError?,
          AsyncError?,
          AsyncError?,
          AsyncError?,
        )
      >(
        :final errors,
      )) {
        cause = (errors.$1 ?? errors.$2 ?? errors.$3)?.error ?? error;
      }
      state.failure = describeFailure(cause);
      _read.add(host);
      notifyListeners();
    }
  }

  /// The agents a snapshot leaves in place: every row it carried, except the
  /// ones a delta has changed since the read was asked for, and the ones in a
  /// project that was removed after it.
  static List<AgentStatus> _agentsFrom(
    List<AgentStatus> snapshot,
    _HostState state,
    int since,
  ) {
    final current = {for (final agent in state.agents) agent.id: agent};
    final removed = state.removedAfter(since);
    return List.unmodifiable([
      for (final agent in snapshot)
        if ((state.agentSeq[agent.id] ?? 0) > since &&
            current[agent.id] != null)
          current[agent.id]!
        else if (!removed.contains(agent.project))
          agent,
    ]);
  }

  /// The projects a snapshot leaves in place: its own, unless one was removed
  /// while the read was in flight.
  static List<ProjectStatus> _projectsFrom(
    List<ProjectStatus> snapshot,
    _HostState state,
    int since,
  ) => state.removedSeq > since ? state.projects : List.unmodifiable(snapshot);

  /// The queue a snapshot leaves in place, unless the bridge sent a newer one
  /// while the read was in flight.
  static List<InboxItem> _queueFrom(
    List<InboxItem> snapshot,
    _HostState state,
    int since,
  ) => state.queueSeq > since ? state.queue : List.unmodifiable(snapshot);

  /// The budget report, or the one already held: a bridge that does not know
  /// the route (a server profile of an older build) must not fail the whole
  /// snapshot, and an older reading is better than none.
  Future<BudgetReport?> _budgets(BridgeClient client, _HostState state) async {
    try {
      return await client.budgets();
    } catch (_) {
      return state.budgets;
    }
  }

  /// The models document, or the one already held: a bridge that does not
  /// serve the route leaves the held answer (none, first time), so a failed
  /// read never fails the snapshot and never makes a host look ready.
  /// The models document, or the one already held, and whether the read
  /// answered.
  ///
  /// A failed read keeps the held answer for display but is *not* an answer:
  /// [setup] reads [HostSetup] from a read that succeeded, so a host whose
  /// model config cannot be read any more stops being promised as ready
  /// instead of being judged on a document that may no longer be true. On a
  /// first-time failure there is no document at all, and the setup says the
  /// host did not answer rather than naming a provider it cannot know is
  /// missing.
  Future<({ModelsConfig? document, bool answered})> _models(
    BridgeClient client,
    _HostState state,
  ) async {
    try {
      return (document: await client.models(), answered: true);
    } catch (_) {
      return (document: state.models, answered: false);
    }
  }

  /// The session index's groups, or what the store already holds: a bridge
  /// that does not serve the route at all — its 404 and 501, an older build
  /// (a server profile behind this one) — leaves the groups empty, and any
  /// other failure keeps the ones held, as [_budgets] keeps its report.
  /// Neither fails the snapshot.
  Future<List<ProjectSessions>> _sessions(
    BridgeClient client,
    _HostState state,
  ) async {
    try {
      return (await client.sessionIndex()).projects;
    } on BridgeFailure catch (failure) {
      if (failure.status == 404 || failure.status == 501) return const [];
      return state.sessions;
    } catch (_) {
      return state.sessions;
    }
  }

  /// The name the wire uses for Marshal's own agent, where a project settings
  /// document means it ([NewWorkModel.marshalWire], repeated here so the model
  /// layer keeps one dependency direction).
  static const _marshalWire = 'marshal';

  /// Whether a person's own start on [host] would run on an external agent the
  /// host has configured: first-run Decision 1's second rule, which lets a
  /// host with no provider and no model still run a first agent.
  ///
  /// It is read the way the composer picks the agent the person starts with —
  /// a project on the host that may run on one, whose own settings name a
  /// configured entry, and that entry with no [ExternalAgent.problem] — so
  /// the Overview's card and the composer's Start cannot disagree.
  ///
  /// A host that can already start on Marshal's own never asks: the rule can
  /// only turn a "no" into a "yes", so the reads are only paid for where they
  /// can change the answer.
  Future<bool> _startsOnAnAgent(String host, _HostState state) async {
    final owner = _ownerOf(host);
    if (owner == null || state.projects.isEmpty) return false;
    final ExternalAgents agents;
    try {
      agents = await owner.client.externalAgents();
    } catch (_) {
      return false;
    }
    final runnable = {
      for (final entry in agents.agents.entries)
        if ((entry.value.problem ?? '').trim().isEmpty) entry.key,
    };
    if (runnable.isEmpty) return false;
    final permitted = agents.projects.toSet();
    for (final project in state.projects) {
      // A project no one permitted to run on an agent is not one a start uses
      // one in (D5): the permission is the project's, not the host's.
      if (!permitted.contains(project.root)) continue;
      final String? named;
      try {
        named = (await owner.client.projectSettings(project.root))
            .settings
            .agent;
      } catch (_) {
        continue;
      }
      final name = (named ?? '').trim();
      if (name.isEmpty || name == _marshalWire) continue;
      if (runnable.contains(name)) return true;
    }
    return false;
  }

  /// The host's state, created empty on first use.
  _HostState _state(String host) => _states.putIfAbsent(host, _HostState.new);

  /// The host discovery found, or null for a name nothing reports.
  Host? _ownerOf(String host) {
    for (final owner in _registry.hosts) {
      if (owner.name == host) return owner;
    }
    return null;
  }

  /// Whether [owner] is still the host behind its name. A bridge callback
  /// queued before a host was forgotten must not write into the one later
  /// discovered under the same name.
  bool _isCurrentOwner(Host owner) => identical(_ownerOf(owner.name), owner);

  /// The hosts a read covers, in discovery order.
  Iterable<String> _names(String? host) =>
      host != null ? [host] : [for (final owner in _registry.hosts) owner.name];

  /// The registry changed: a host it discovered has its state held and its
  /// stream followed, and a host it has forgotten — its profile removed, its
  /// daemon uninstalled — takes everything held for it with it, exactly as the
  /// registry drops the host itself (spec D9).
  void _hostsChanged() {
    if (_disposed) return;
    var changed = false;
    // Discovery coming back changes what a page waits for even when the list
    // of hosts does not change, so that flip is a change of its own.
    if (_registry.discovered != _sawDiscovery) {
      _sawDiscovery = _registry.discovered;
      changed = true;
    }
    final listed = {for (final owner in _registry.hosts) owner.name};
    for (final name in _states.keys.toList(growable: false)) {
      if (listed.contains(name)) continue;
      // The wiring goes first: a delta the bridge still sends for a host that
      // is gone must not reach the store, or it would re-create the state this
      // drops, and rows nothing can update again would come back.
      _wiring.remove(name)?.dispose();
      final removed = _states.remove(name);
      removed?.invalidate();
      // The cached caller identity belonged to the host that just left: a
      // host later discovered under the same name is a fresh one.
      _identities.remove(name);
      _identityReads.remove(name);
      changed = true;
    }
    for (final owner in _registry.hosts) {
      if (!_states.containsKey(owner.name)) {
        _states[owner.name] = _HostState();
        changed = true;
      }
      _follow(owner);
    }
    if (changed) notifyListeners();
  }

  /// Follows one host's fleet stream: its deltas, its replay gaps, and the
  /// moment its connection comes back.
  ///
  /// The snapshot is read when the store starts following the host, and again
  /// whenever the stream reaches it after a break: a client that has just
  /// reconnected cannot know what it missed, and the replay gap says outright
  /// that it cannot be replayed (F1 decision 7).
  void _follow(Host owner) {
    if (_wiring.containsKey(owner.name)) return;
    final stream = owner.fleet;
    final wiring = _HostWiring(
      events: stream.events.listen((event) {
        if (_disposed || !_isCurrentOwner(owner)) return;
        _applyDelta(owner.name, event);
      }),
      gaps: stream.gaps.listen((_) {
        if (_disposed || !_isCurrentOwner(owner)) return;
        _missed(owner.name);
        unawaited(refresh(owner.name));
      }),
      state: stream.state,
    );
    wiring.listen = () {
      if (_disposed || !_isCurrentOwner(owner)) return;
      _followState(owner.name, stream.state.value);
    };
    // A host's reach is part of what this store exposes to the pages that
    // read it (a thread's status line, a watch's reconnecting words), so a
    // reach transition is a change of what the store holds.
    void reachChanged() {
      if (_disposed || !_isCurrentOwner(owner)) return;
      notifyListeners();
    }

    owner.addListener(reachChanged);
    wiring.unlistenReach = () => owner.removeListener(reachChanged);
    _wiring[owner.name] = wiring;
    wiring.state.addListener(wiring.listen!);
    if (wiring.streamState != StreamState.connecting) {
      unawaited(refresh(owner.name));
    } else {
      // The bridge subscribes before sending its first line. Give that
      // handshake a head start so the first snapshot has live delta coverage.
      // HTTP reads still work when a proxy delays or refuses the stream.
      wiring.bootstrap = Timer(const Duration(milliseconds: 250), () {
        if (_disposed || !_isCurrentOwner(owner)) return;
        unawaited(refresh(owner.name));
      });
    }
  }

  /// A host's stream moved: a live stream the store was not following is a
  /// host that has just come back, so its rows are read again.
  void _followState(String host, StreamState now) {
    final wiring = _wiring[host];
    if (wiring == null) return;
    final before = wiring.streamState;
    wiring.streamState = now;
    if ((now == StreamState.live && before != StreamState.live) ||
        (now == StreamState.stopped && (wiring.bootstrap?.isActive ?? false))) {
      if (now == StreamState.live) {
        if (wiring.wasLive) _missed(host);
        wiring.wasLive = true;
      }
      unawaited(refresh(host));
    }
  }

  /// The stream may have lost deltas that only say to read something again.
  /// The snapshot does not carry what those name, so each is treated as having
  /// moved.
  void _missed(String host) {
    _state(host)
      ..threadsSeq += 1
      ..marshalWatchSeq += 1
      ..schedulesSeq += 1;
    for (final listener in [..._schedulesListeners]) {
      listener(host);
    }
    notifyListeners();
  }

  /// Applies one event from [host]'s stream.
  ///
  /// A delta whose kind this build does not know, and a frame that does not
  /// parse, are ignored: a newer bridge may send more than this build
  /// understands, and that is not a reason to empty the screen.
  void _applyDelta(String host, StreamEvent event) {
    final Object? decoded;
    try {
      decoded = jsonDecode(event.data);
    } catch (_) {
      return;
    }
    if (decoded is! Map<String, dynamic>) return;
    final kind = decoded['kind'];
    if (kind is! String) return;
    // A factory item names no agent row. FactoryStore follows this same
    // stream for it; parsing it as a FleetDelta would wake every listener
    // here for a change that cannot change the fleet.
    if (kind == DeltaKind.deltaFactoryItem.wire) return;
    final state = _state(host);
    var schedules = false;
    try {
      switch (kind) {
        case 'inbox':
          _applyInbox(host, state, InboxDelta.fromJson(decoded));
        case 'budget':
          // A budget delta says which way the spend moved, not the day's
          // whole report: read the report again, as the Svelte store's views
          // do, rather than inventing the caps from one delta.
          unawaited(_refreshBudgets(host));
        case 'project_removed':
          _applyProjectRemoved(state, ProjectRemovedDelta.fromJson(decoded));
        case 'project_added':
          // The host registered a project — one the Studio made, say
          // (new-project decision 7). The delta names only its root, and a
          // project's row is the bridge's to describe, so the host's snapshot
          // is read again rather than a row invented from the name.
          unawaited(refresh(host));
        case 'coordinator':
          // A coordinated task's assignments and the result it reported back
          // (agent-first Studio, task 7). They are not agent rows: the newest
          // delta is kept for the surfaces that draw a handoff, which read the
          // task's snapshot and follow this for live changes.
          state
            ..coordinator = CoordinatorDelta.fromJson(decoded)
            ..coordinatorSeq += 1;
        case 'sessions':
          // A project's sessions changed and the delta carries no rows: the
          // index is the account of them, so its root is read again rather
          // than patched from a frame that names only that.
          unawaited(
            refreshSessions(
              host,
              root: SessionsDelta.fromJson(decoded).project,
            ),
          );
        case 'schedules':
          // A schedule was saved or deleted, or a scheduled run's result
          // changed. The delta carries no rows, so the schedules are read
          // again; the version says a newer delta arrived while a surface
          // was deciding what to refresh.
          state.schedulesSeq += 1;
          schedules = true;
        case 'marshal_watch':
          // What Marshal watches, asks or has done changed. No rows travel
          // with it: the Marshal page reads the watch again.
          state.marshalWatchSeq += 1;
        case 'threads':
          // A thread changed. No rows travel with it: the threads are read
          // again.
          state.threadsSeq += 1;
        default:
          _applyFleetDelta(host, state, FleetDelta.fromJson(decoded));
      }
    } catch (_) {
      // A frame this build cannot read is not a state change.
      return;
    }
    if (schedules) {
      for (final listener in List.of(_schedulesListeners)) {
        listener(host);
      }
    }
    notifyListeners();
  }

  /// The todo summary a delta carries, as the fields of an agent row. The three
  /// travel together, so a cleared list (a zero total, no current todo)
  /// replaces what was shown rather than leaving it; a delta that names no
  /// summary changes nothing.
  static Map<String, Object?> _todoPatch(FleetDelta delta) {
    final done = delta.todosDone;
    final total = delta.todosTotal;
    if (done == null || total == null) return const {};
    return {
      'todosDone': done,
      'todosTotal': total,
      'todoCurrent': delta.todoCurrent ?? '',
    };
  }

  /// The route a delta carries, as the fields of an agent row. A delta that
  /// names a model replaces the whole route, so a preset the new route lacks is
  /// cleared rather than left beside the new model; one that names none
  /// changes nothing.
  static Map<String, Object?> _routePatch(FleetDelta delta) {
    final model = delta.model ?? '';
    if (model.isEmpty) return const {};
    return {
      'model': model,
      'provider': delta.provider ?? '',
      'preset': delta.preset ?? '',
      'effort': delta.effort ?? '',
    };
  }

  /// The in-turn deltas: what one agent's session reports as it works.
  void _applyFleetDelta(String host, _HostState state, FleetDelta delta) {
    // A hold delta names who holds the agent now — the person, a terminal,
    // both, or nobody — and is kept even for a session this build does not
    // list as an agent (agent control, decision 6).
    if (delta.kind == DeltaKind.deltaHold) {
      state.holds[delta.sessionID] = (
        held: delta.held ?? false,
        by: delta.by ?? '',
      );
    }
    final index = state.agents.indexWhere(
      (agent) => agent.id == delta.sessionID,
    );
    if (index < 0) return;
    final agent = state.agents[index];
    final AgentStatus next;
    switch (delta.kind) {
      case DeltaKind.deltaActivity:
        next = _patched(agent, {'activity': delta.activity});
      case DeltaKind.deltaMode:
        final access = delta.access;
        if (access == null) return;
        next = _patched(agent, {'access': access.toJson()});
      case DeltaKind.deltaTelemetry:
        next = _patched(agent, {
          if (delta.contextPct != null) 'contextPct': delta.contextPct,
          if (delta.changedFiles != null) 'changedFiles': delta.changedFiles,
          ..._todoPatch(delta),
          ..._routePatch(delta),
        });
      case DeltaKind.deltaRoute:
        final patch = _routePatch(delta);
        if (patch.isEmpty) return;
        next = _patched(agent, patch);
      case DeltaKind.deltaTodos:
        final patch = _todoPatch(delta);
        if (patch.isEmpty) return;
        next = _patched(agent, patch);
      case DeltaKind.deltaSubagents:
        // The agent's children, whole. The delta always carries the whole
        // list, and its kind is itself the news: a missing list on a
        // "subagents" delta is the session reporting it has none, so the row
        // drops the children it showed rather than keeping them.
        next = _patched(agent, {
          'subagents': [
            for (final child in delta.subagents ?? const <WorkerSubagent>[])
              child.toJson(),
          ],
        });
      case DeltaKind.deltaHold:
        next = _patched(agent, {'held': delta.held ?? false});
      case DeltaKind.deltaPending:
        final kind = delta.pendingKind;
        if (kind == null) return;
        next = _patched(agent, {
          'status': kind == PendingKind.pendingApproval
              ? AgentState.agentAwaitingApproval.wire
              : AgentState.agentAwaitingQuestion.wire,
        });
        // The delta carries only the kind: the request itself — the command
        // or the question — is the snapshot's to give (F1's contract, F2
        // decision 7), so read the rows again and let the snapshot answer.
        unawaited(_refreshAgents(host, from: {agent.id}));
      case DeltaKind.deltaGate:
      case DeltaKind.deltaRun:
        // The gate record and the run detail have no place in `AgentStatus`
        // yet: the thread's gate and run screens arrive in F3. Accepted and
        // set aside, never guessed at.
        return;
      case DeltaKind.deltaWatch:
      case DeltaKind.deltaBudget:
      case DeltaKind.deltaProjectRemoved:
      case DeltaKind.deltaProjectAdded:
      case DeltaKind.deltaInbox:
      case DeltaKind.deltaSessions:
      case DeltaKind.deltaSchedules:
      case DeltaKind.deltaCoordinator:
      case DeltaKind.deltaFactoryItem:
      case DeltaKind.deltaMarshalWatch:
      case DeltaKind.deltaThreads:
        // Handled elsewhere, or a kind this build does not know. A project's
        // sessions changed (P7 D9): its index is read in `_applyDelta`, and
        // no agent row changes here. A coordinator delta is recorded in
        // `_applyDelta` for the handoff surfaces, never in this agent list.
        // A factory item change names no agent row; FactoryStore follows it.
        return;
      case DeltaKind.deltaPull:
        // Pull requests are not agent rows: `PullsStore` follows the same
        // stream for them, and this store has nothing to say about one.
        return;
      case DeltaKind.unknown:
        return;
    }
    state
      ..deltaSeq += 1
      ..agents = List.unmodifiable([
        for (var i = 0; i < state.agents.length; i++)
          i == index ? next : state.agents[i],
      ]);
    state.agentSeq[agent.id] = state.deltaSeq;
  }

  /// The bridge's whole queue, which it recomputes and re-sends as it moves.
  ///
  /// An inbox that names an agent the rows do not have is newer than the
  /// snapshot behind them — the bridge spawned it mid-session — so the agents
  /// are read again. Without that the ask's row never arrives, and
  /// `InboxModel` cannot render a queue entry whose agent it does not know:
  /// the work waits invisibly. It is `web/ui/src/lib/fleet.ts`'s
  /// `refetchAgentsFor`, kept to one read at a time here (see
  /// [_refreshAgents]), which coalesces a burst of deltas rather than
  /// throttling by the clock.
  void _applyInbox(String host, _HostState state, InboxDelta delta) {
    state
      ..deltaSeq += 1
      ..queueSeq = state.deltaSeq
      ..queue = List.unmodifiable(delta.inbox.queue);
    final known = {for (final agent in state.agents) agent.id};
    final named = [
      ...delta.inbox.groups.needsYou,
      ...delta.inbox.groups.running,
      ...delta.inbox.groups.ready,
      ...delta.inbox.groups.earlier,
      for (final item in delta.inbox.queue)
        if (item.kind == InboxItemKind.inboxItemAgent) item.agentID,
    ];
    if (named.any((id) => !known.contains(id))) {
      unawaited(_refreshAgents(host));
    }
  }

  /// A project left the daemon: it and every agent in it are gone from the
  /// view, rather than left behind as rows that can never update again.
  void _applyProjectRemoved(_HostState state, ProjectRemovedDelta delta) {
    state
      ..deltaSeq += 1
      ..removedSeq = state.deltaSeq
      ..removedProjects.add(delta.project)
      ..projects = List.unmodifiable([
        for (final project in state.projects)
          if (project.root != delta.project) project,
      ])
      ..agents = List.unmodifiable([
        for (final agent in state.agents)
          if (agent.project != delta.project) agent,
      ]);
  }

  /// One agent, with some of its fields replaced. The generated contract
  /// round-trips through JSON, so a field this build does not know survives
  /// the patch (an unknown enum keeps its wire text). A null in [changes]
  /// means "nothing new said", so the field keeps its value.
  static AgentStatus _patched(
    AgentStatus agent,
    Map<String, Object?> changes,
  ) => AgentStatus.fromJson({
    ...agent.toJson(),
    for (final MapEntry(:key, :value) in changes.entries) key: ?value,
  });

  /// Reads one host's agents again, without touching the projects or the
  /// queue.
  ///
  /// [from] names the agents the snapshot must answer for whatever the stream
  /// said meanwhile: a pending delta carries only the kind, so the snapshot is
  /// the authority for the request itself.
  ///
  /// One read runs at a time per host. A request that arrives while one is in
  /// flight is not dropped: its [from] ids are carried into a follow-up read
  /// when the first finishes, so an agent that parks during a read still gets
  /// its request, and a burst of deltas costs at most two reads.
  Future<void> _refreshAgents(
    String host, {
    Set<String> from = const {},
  }) async {
    final owner = _ownerOf(host);
    if (owner == null) return;
    final state = _state(host);
    if (state.agentsRefetching) {
      state
        ..agentsRefetchFrom.addAll(from)
        ..agentsRefetchPending = true;
      return;
    }
    state.agentsRefetching = true;
    // What this read must answer for, plus whatever a coalesced request adds
    // before the next pass.
    var answerFor = from;
    try {
      do {
        state.agentsRefetchPending = false;
        answerFor = {...answerFor, ...state.agentsRefetchFrom};
        state.agentsRefetchFrom.clear();
        await _readAgents(owner, state, answerFor);
        if (_disposed) return;
      } while (state.agentsRefetchPending);
    } finally {
      state
        ..agentsRefetching = false
        ..agentsRefetchPending = false
        ..agentsRefetchFrom.clear();
    }
  }

  /// One pass of [_refreshAgents]: the snapshot, with the rows a delta has
  /// changed since the read was asked for kept in place.
  Future<void> _readAgents(
    Host owner,
    _HostState state,
    Set<String> from,
  ) async {
    final since = state.deltaSeq;
    final read = ++state.agentsReads;
    try {
      final agents = await owner.client.agents();
      if (_disposed) return;
      // A read of the rows asked for after this one owns the list: this
      // answer is the older one, so it is dropped rather than put back over
      // it (a snapshot refresh can be in flight while the delta re-reads).
      if (read != state.agentsReads) return;
      final current = {for (final agent in state.agents) agent.id: agent};
      final removed = state.removedAfter(since);
      state.agents = List.unmodifiable([
        for (final agent in agents)
          if (!from.contains(agent.id) &&
              (state.agentSeq[agent.id] ?? 0) > since &&
              current[agent.id] != null)
            current[agent.id]!
          else if (!removed.contains(agent.project))
            agent,
      ]);
      notifyListeners();
    } catch (_) {
      // A failed re-read leaves the rows as they were; the next delta or the
      // next reconnect reads them again.
    }
  }

  /// Reads one host's session index again, without touching the other rows.
  ///
  /// [root] narrows the read to one project's group — what a `sessions` delta
  /// names — and a read with no root replaces them all.
  ///
  /// One read runs at a time per host. A request that arrives while one is in
  /// flight is not dropped: its root is carried into a follow-up read when
  /// the first finishes, so a burst of deltas costs at most two reads. The
  /// follow-up accumulates roots, not ids, and a null among them — a read of
  /// them all — means it reads them all.
  Future<void> refreshSessions(String host, {String? root}) async {
    final owner = _ownerOf(host);
    if (owner == null) return;
    final state = _state(host);
    if (state.sessionsRefetching) {
      state
        ..sessionsRefetchRoots.add(root)
        ..sessionsRefetchPending = true;
      return;
    }
    state.sessionsRefetching = true;
    // What this read must answer for, plus whatever a coalesced request adds
    // before the next pass.
    var answerFor = <String?>{root};
    try {
      do {
        state.sessionsRefetchPending = false;
        answerFor = {...answerFor, ...state.sessionsRefetchRoots};
        state.sessionsRefetchRoots.clear();
        await _readSessions(owner, state, answerFor);
        if (_disposed) return;
      } while (state.sessionsRefetchPending);
    } finally {
      state
        ..sessionsRefetching = false
        ..sessionsRefetchPending = false
        ..sessionsRefetchRoots.clear();
    }
  }

  /// One pass of [refreshSessions]: one read, one root — or all of them —
  /// applied at once.
  Future<void> _readSessions(
    Host owner,
    _HostState state,
    Set<String?> roots,
  ) async {
    final read = ++state.sessionsReads;
    try {
      // A single root is the rooted read a delta asked for; several
      // coalesced roots, or a read of them all in the set, answer for every
      // project, which is this route's other mode.
      final root = roots.contains(null) || roots.length > 1
          ? null
          : roots.single;
      final index = await owner.client.sessionIndex(root: root);
      if (_disposed || read != state.sessionsReads) return;
      state.sessions = _sessionsFrom(index.projects, state, root);
      notifyListeners();
    } catch (_) {
      // A failed re-read leaves the groups as they were; the next delta or
      // the next reconnect reads them again.
    }
  }

  /// The groups one index answer leaves in place. A rooted read answers for
  /// its root only: that root's group is replaced — or added when the store
  /// holds none yet, or removed when the answer has none for it — and the
  /// other roots' groups are kept as they were. A read with no root replaces
  /// them all.
  static List<ProjectSessions> _sessionsFrom(
    List<ProjectSessions> answer,
    _HostState state,
    String? root,
  ) {
    if (root == null) return List.unmodifiable(answer);
    ProjectSessions? answered;
    for (final group in answer) {
      if (group.root == root) answered = group;
    }
    return List.unmodifiable([
      for (final held in state.sessions)
        if (held.root != root) held else ?answered,
      if (answered != null && !state.sessions.any((held) => held.root == root))
        answered,
    ]);
  }

  /// Reads one host's budget report again.
  ///
  /// A delta says which way the spend moved, and the report is read rather
  /// than invented from it. The answer is only the current spend if nothing
  /// newer was read while it was in flight: a slow `GET /api/budgets` that
  /// lands after a snapshot (or after a later budget read) would put older
  /// numbers back, so it is discarded.
  Future<void> _refreshBudgets(String host) async {
    final owner = _ownerOf(host);
    if (owner == null) return;
    final state = _state(host);
    final generation = state.generation;
    final read = ++state.budgetReads;
    final report = await _budgets(owner.client, state);
    if (_disposed || generation != state.generation) return;
    if (read != state.budgetReads) return;
    if (identical(report, state.budgets)) return;
    state.budgets = report;
    notifyListeners();
  }

  @override
  void dispose() {
    _disposed = true;
    _schedulesListeners.clear();
    _registry.removeListener(_hostsChanged);
    for (final wiring in _wiring.values) {
      wiring.dispose();
    }
    _wiring.clear();
    for (final state in _states.values) {
      state.invalidate();
    }
    _states.clear();
    _identities.clear();
    _identityReads.clear();
    super.dispose();
  }
}

/// What one host's bridge has said. Every field starts empty: a host known
/// but not yet read has no rows, which a view shows as loading rather than as
/// an empty fleet.
class _HostState {
  List<AgentStatus> agents = const [];
  List<ProjectStatus> projects = const [];
  bool projectsRead = false;
  List<InboxItem> queue = const [];

  /// The host's session groups, empty until read: every project's sessions
  /// as the index sorted them, held until a later read replaces them.
  List<ProjectSessions> sessions = const [];

  BudgetReport? budgets;

  /// GET /api/models as the host last answered it: the providers and slots a
  /// start's readiness is read from ([HostSetup]). A failed read keeps the
  /// last answer, and null means none has answered yet.
  ModelsConfig? models;

  /// Whether the last models read answered. A failed read leaves the document
  /// above as it was for display, but a host whose model config could not be
  /// read is not one a start can be promised on ([HostSetup]).
  bool modelsAnswered = false;

  /// Whether a person's own start on this host would run on an external agent
  /// it has configured (first-run Decision 1's second rule), as the last read
  /// of it answered. False until something asks, and false for a host that can
  /// start on Marshal's own: the rule only changes an answer that would
  /// otherwise be "no".
  bool externalAgent = false;

  String? failure;

  /// Who holds each agent, by agent id: what the host's last hold delta said
  /// (agent control, decision 6).
  final holds = <String, ({bool held, String by})>{};

  /// The newest coordinator delta [host] sent: one task's assignments and the
  /// result it reported back (agent-first Studio, task 7). Null until the host
  /// sends one, and kept as the last one seen — the handoff surfaces read the
  /// task's snapshot and follow this for live changes.
  CoordinatorDelta? coordinator;

  /// Bumped by each coordinator delta, so a surface can tell a newer one from
  /// the same one seen again.
  int coordinatorSeq = 0;

  /// Bumped by each schedules delta, so a surface showing the schedules can
  /// tell a newer one from the same one seen again.
  int schedulesSeq = 0;

  /// Bumped by each `marshal_watch` delta, so the Marshal page can tell a
  /// newer one from the same one seen again.
  int marshalWatchSeq = 0;

  /// Bumped by each `threads` delta.
  int threadsSeq = 0;

  /// Bumped by each read, so a slow answer cannot overwrite a newer one.
  int generation = 0;

  /// Bumped by each budget read, so a slower earlier read cannot overwrite a
  /// newer report.
  int budgetReads = 0;

  /// Bumped by each read of the agent rows. Two reads feed that one list — the
  /// snapshot refresh and a delta's re-read — so the answer asked for last is
  /// the one that stands, however late an earlier answer arrives.
  int agentsReads = 0;

  /// Bumped by each read of the session index. Two reads feed that one list —
  /// the snapshot's and a delta's rooted re-read — so the answer asked for
  /// last is the one that stands, however late an earlier answer arrives.
  int sessionsReads = 0;

  /// A pending delta's re-read is in flight.
  bool agentsRefetching = false;

  /// Another re-read was asked for while one was in flight, and runs when it
  /// finishes.
  bool agentsRefetchPending = false;

  /// The agents the next pass must answer for: a coalesced request's ids.
  final agentsRefetchFrom = <String>{};

  /// A sessions delta's re-read is in flight.
  bool sessionsRefetching = false;

  /// Another re-read was asked for while one was in flight, and runs when it
  /// finishes.
  bool sessionsRefetchPending = false;

  /// The roots the next pass must answer for: a coalesced request's, with a
  /// null among them naming all of them.
  final sessionsRefetchRoots = <String?>{};

  /// Bumped by every delta applied to this host: the clock a snapshot is
  /// compared against, so an answer asked for before a delta cannot put back
  /// what the delta changed.
  int deltaSeq = 0;

  /// When each agent last changed by a delta.
  final agentSeq = <String, int>{};

  /// When the queue last changed by a delta.
  int queueSeq = 0;

  /// The projects removed by a delta, and when the last one was.
  final removedProjects = <String>{};
  int removedSeq = 0;

  /// The projects a delta removed after [since].
  Set<String> removedAfter(int since) =>
      removedSeq > since ? removedProjects : const {};

  /// Discards work still pending for a host that is gone or a store that is
  /// disposed. A read already in flight carries one of these counters and
  /// drops its answer rather than writing back to state no one can see.
  void invalidate() {
    generation++;
    agentsReads++;
    sessionsReads++;
    budgetReads++;
    agentsRefetching = false;
    agentsRefetchPending = false;
    agentsRefetchFrom.clear();
    sessionsRefetching = false;
    sessionsRefetchPending = false;
    sessionsRefetchRoots.clear();
  }
}

/// The listeners one host's stream has in the store.
class _HostWiring {
  _HostWiring({required this.events, required this.gaps, required this.state})
    : streamState = state.value,
      wasLive = state.value == StreamState.live;

  final StreamSubscription<StreamEvent> events;
  final StreamSubscription<void> gaps;
  final ValueListenable<StreamState> state;

  /// The store's listener on [state], kept so it can be taken off again.
  VoidCallback? listen;

  /// Takes the store's reach listener off its host again.
  VoidCallback? unlistenReach;

  /// The stream's state as of the last notification.
  StreamState streamState;

  /// Whether the stream has been live, so that the next time is a return.
  bool wasLive;

  /// Fallback for a fleet stream that has not sent its first line.
  Timer? bootstrap;

  void dispose() {
    bootstrap?.cancel();
    events.cancel();
    gaps.cancel();
    unlistenReach?.call();
    unlistenReach = null;
    final listen = this.listen;
    if (listen == null) return;
    state.removeListener(listen);
  }
}

/// What went wrong, in plain words (design-system.md §7).
///
/// The bridge answers `{"error": "…"}`; a screen says the words, not the JSON
/// they are wrapped in. A [BridgeFailure] keeps its own message, and any other
/// error its `toString()` — except the two a decode raises, [TypeError] and
/// [FormatException]: those say nothing a reader can act on, and usually mean
/// this Studio read the bridge's answer as a shape it does not have. They
/// become one sentence saying so.
String describeFailure(Object error) {
  if (error is BridgeUnreachable) {
    return 'The Studio could not reach the daemon.';
  }
  if (error is TypeError || error is FormatException) {
    return 'The bridge sent an answer this Studio cannot read. The bridge '
        'and the Studio may be different versions.';
  }
  if (error is! BridgeFailure) return error.toString();
  final message = error.message;
  try {
    final decoded = jsonDecode(message);
    if (decoded is Map<String, dynamic>) {
      final detail = decoded['error'];
      if (detail is String && detail.trim().isNotEmpty) return detail.trim();
    }
  } catch (_) {
    // Not JSON: the body is the message.
  }
  return message;
}

/// One session row and where it lives.
@immutable
class HostedSession {
  const HostedSession(this.host, this.root, this.row);
  final String host;
  final String root;
  final SessionRow row;
}

/// A host's tunnel as the local daemon last reported it.
@immutable
class HostTunnel {
  const HostTunnel({required this.state, this.lastError = '', this.since});

  /// `connecting`, `live` or `down`.
  final String state;

  /// What the ssh that carries the tunnel last said, or ''.
  final String lastError;

  /// When [state] last changed, or null when nothing reported one.
  final DateTime? since;
}

/// One host as a view lists it: its name, which kind of bridge it is, and
/// what the app can reach of it.
///
/// It copies the few fields a view draws rather than exposing the client's
/// [Host], so a widget never holds the object that owns the stream.
@immutable
class HostView {
  const HostView({
    required this.name,
    required this.kind,
    required this.reach,
    required this.lastContact,
    this.via,
    this.destination,
    this.url,
    this.tunnel,
  });

  final String name;

  /// A local daemon, or a server profile.
  final HostKind kind;

  /// The daemon this host is reached through, or null.
  final String? via;

  /// The SSH destination this host is reached over, or null.
  final String? destination;

  /// The address this host is reached at, when the person added it by one
  /// (`https://box.tailnet.ts.net`), or null for a host found through a
  /// daemon (native apps D1).
  final Uri? url;

  /// The SSH tunnel the local daemon keeps for this host, or null when
  /// nothing reported one.
  final HostTunnel? tunnel;

  /// Live, stale, unreachable or unauthorized.
  final HostReach reach;

  /// When it was last heard from, or null when it never has been.
  final DateTime? lastContact;

  /// This host with [tunnel] in place of the one it has, every other field
  /// unchanged.
  HostView withTunnel(HostTunnel? tunnel) => HostView(
    name: name,
    kind: kind,
    reach: reach,
    lastContact: lastContact,
    via: via,
    destination: destination,
    url: url,
    tunnel: tunnel,
  );

  /// Whether the host is answering now.
  bool get live => reach.name == 'live';

  /// Whether the host answers now for a conversation's status line: live,
  /// still being found (connecting), quiet (stale — its connection stands) or
  /// signed out (unauthorized — it answered, with a refusal).
  bool get answers => reach != HostReach.unreachable;

  /// Whether the operator's proxy refused the request for it. A refusal is not
  /// a silence: a screen names the host and says the page is signed out.
  bool get refused => reach.name == 'unauthorized';

  /// The reach in the design system's words, with its age when the host is
  /// not answering: "live", "stale 4m", "unreachable 4m", "signed out".
  /// A screen shows this rather than colouring a dot it cannot explain.
  ///
  /// A tunnel is checked first: it says what the ssh that carries this host
  /// is doing, which is why the host is unreachable when it is down, and the
  /// age is the tunnel's own since it changed state.
  String reachWords(DateTime now) => switch (tunnel) {
    HostTunnel(state: 'down') => 'down ${_tunnelAge(now)}',
    HostTunnel(state: 'connecting') => 'connecting',
    _ => _reachWords(now),
  };

  /// How long the tunnel has been in its state, measured from its `since`.
  String _tunnelAge(DateTime now) =>
      relativeAge(tunnel?.since ?? lastContact ?? now, now);

  String _reachWords(DateTime now) => switch (reach.name) {
    'live' => 'live',
    'stale' => 'stale ${relativeAge(lastContact ?? now, now)}',
    'unreachable' => 'unreachable ${relativeAge(lastContact ?? now, now)}',
    'unauthorized' => 'signed out',
    _ => 'connecting',
  };

  @override
  String toString() => 'HostView($name, ${reach.name})';
}

/// How a session's children stand, counted by status.
///
/// It is the summary a worker's row shows beside the children it nests, so a
/// count is always over the same list the row draws.
class WorkerSubagentCounts {
  const WorkerSubagentCounts({
    this.running = 0,
    this.done = 0,
    this.failed = 0,
    this.other = 0,
  });

  /// of counts one session's children. A status this build does not know is
  /// counted as [other], never as [done]: a newer agent may report a state
  /// this app has never seen, and counting that as done would hide work that
  /// is still going.
  factory WorkerSubagentCounts.of(List<WorkerSubagent>? list) {
    var running = 0;
    var done = 0;
    var failed = 0;
    var other = 0;
    for (final child in list ?? const <WorkerSubagent>[]) {
      switch (child.status) {
        case 'running':
          running++;
        case 'done':
          done++;
        case 'failed':
          failed++;
        default:
          other++;
      }
    }
    return WorkerSubagentCounts(
      running: running,
      done: done,
      failed: failed,
      other: other,
    );
  }

  final int running;
  final int done;
  final int failed;

  /// other is every child whose status this build does not know.
  final int other;

  /// total is how many children the session reported.
  int get total => running + done + failed + other;

  /// busy is true while any child is still running.
  bool get busy => running > 0;
}

/// An agent's children, summarised.
extension WorkerSubagentsOf on AgentStatus {
  /// subagentCounts counts this agent's children. A session that reported no
  /// children, or has not reported any, counts zero of everything: the two
  /// are the same to a count, and only a row that draws the children has to
  /// tell them apart.
  WorkerSubagentCounts get subagentCounts => WorkerSubagentCounts.of(subagents);
}
