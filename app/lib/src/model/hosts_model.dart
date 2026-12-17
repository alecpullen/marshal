import 'dart:async';

import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart' as contract;
import '../client/fleet_profiles.dart';
import '../client/transport.dart' show BridgeFailure;
import '../client/url_hosts.dart';
import 'fleet_store.dart' show HostTunnel, HostView, describeFailure;
import 'per_host.dart';
import 'section_model.dart';

// A host's own wire types reach its screens through the model, so `ui/` reads
// `model/` and never `client/` (test/boundary_test.dart).
export '../client/url_hosts.dart' show UrlHostAnswer;
export '../client/contract.g.dart'
    show
        DaemonRestart,
        DaemonRolling,
        DrainBlocker,
        DrainPair,
        DrainPhase,
        DrainStatus,
        HostProblem,
        HostProblemKind,
        PreviewCapability;

/// What a host lets this Studio do about its daemon update, from the
/// capabilities it advertised (durable-restart-drain § Marshal Studio).
///
/// It is a fact about the host, not a preference of the screen: a host that
/// advertises nothing gets no action, and one that drains durably without
/// Studio control is shown read-only.
enum HostDrainControl {
  /// The host advertises neither capability: it reports no operation and
  /// takes no request, so nothing here is offered.
  unavailable,

  /// It drains durably but does not let Studio act: the operator runs the
  /// socket command on that host instead.
  readOnly,

  /// It drains durably and lets Studio start and withdraw a drain.
  permitted,
}

/// What this Studio last asked of a host, until a read says what happened.
///
/// A status the host did not report is never inferred: a lost answer leaves
/// [unknown], which no further action is accepted under until a read settles
/// it (durable-restart-drain: "Never infer safety from silence").
enum HostDrainAction { none, starting, withdrawing, yielding, unknown }

/// One host's daemon update, as the last confirmed read of that host described
/// it (durable-restart-drain § Marshal Studio).
///
/// The facts are the host's: the daemon instance they belong to, its newest
/// operation, when the host observed it, what it advertises this Studio may do,
/// and what still holds activation. [action] is what this app asked and has not
/// yet seen confirmed, and [conflict] says why the host refused one.
@immutable
class HostDrain {
  const HostDrain({
    required this.host,
    this.instanceId,
    this.status,
    this.confirmedAt,
    this.legacy,
    this.control = HostDrainControl.unavailable,
    this.action = HostDrainAction.none,
    this.targetId,
    this.conflict,
    this.error,
    this.reachable = false,
    this.reading = false,
    this.yieldAsked = false,
    this.version,
    this.rolling = const [],
  });

  /// The host this is about: the name the Studio's switcher uses.
  final String host;

  /// The daemon instance these facts belong to (contract.DaemonInfo.InstanceID),
  /// or null on a daemon too old to name one. A replacement daemon at the same
  /// alias is another instance, and nothing here survives it.
  final String? instanceId;

  /// The newest operation as the host last reported it, or null when it
  /// reported none.
  final contract.DrainStatus? status;

  /// When the host observed what [status] says, or null without a status. A
  /// failed read keeps it: it is the last time this Studio knew anything.
  final DateTime? confirmedAt;

  /// The restart an older daemon reports through its legacy field, which still
  /// has its own waiting reason.
  final contract.DaemonRestart? legacy;

  /// What this host lets Studio do, from its capabilities.
  final HostDrainControl control;

  /// What this app last asked and has not seen answered.
  final HostDrainAction action;

  /// The pair the sheet displays and the operator confirmed, or null when
  /// nothing is selected. An action sends this one, once.
  final String? targetId;

  /// Why the host refused the last action, in its own words, or null. It
  /// stands until the person selects the host's new target.
  final String? conflict;

  /// Why the last read failed, or null.
  final String? error;

  /// Whether the last read of this host got through. False keeps the facts and
  /// their time, and says they are what was known rather than what is.
  final bool reachable;

  /// Whether a read is in flight now.
  final bool reading;

  /// Whether this Studio asked the operation to yield and has not yet seen the
  /// yield in the host's status (fast restart, R5). The row says "Pausing N
  /// turns" for as long as it holds.
  final bool yieldAsked;

  /// The build this daemon serves, which the agents still on an older one roll
  /// onto (fast restart, R4), or null on a daemon that named none.
  final String? version;

  /// The agents still running a build older than this daemon's, each with what
  /// holds its roll back (fast restart, R4 decision 5). Empty is what the host
  /// reported — nothing is rolling — never that every agent is current, which a
  /// daemon older than the field cannot say.
  final List<contract.DaemonRolling> rolling;

  /// The work owners the host last named as holding activation. Empty is what
  /// the host reported, never a claim that nothing holds it.
  List<contract.DrainBlocker> get blockers => status?.blockers ?? const [];

  /// Whether an operation is still on its way to an outcome: recorded, and not
  /// yet withdrawn, activated, failed or overridden.
  bool get pending => _pendingPhase(status?.phase);

  /// Whether the operation is pausing the turns it waits for: this Studio
  /// asked for a yield and the host has not reported one yet.
  bool get pausing => yieldAsked && status?.yield != true;

  /// Whether the host's own status reports the operation yielding. It is a
  /// getter because `yield` is a keyword inside an async body.
  bool get yielded => status?.yield == true;

  /// The Factory worker turns the operation is still running, summed over the
  /// blockers that reported them.
  int get runningTurns =>
      blockers.fold(0, (turns, blocker) => turns + blocker.running);
}

/// Whether [phase] is an operation still on its way to an outcome.
bool _pendingPhase(contract.DrainPhase? phase) => switch (phase) {
  contract.DrainPhase.drainPhaseInstalling ||
  contract.DrainPhase.drainPhaseDraining ||
  contract.DrainPhase.drainPhaseTargetChanged ||
  contract.DrainPhase.drainPhaseWithdrawing ||
  contract.DrainPhase.drainPhaseActivating => true,
  _ => false,
};

/// One host's update while the Studio runs: the mutable form of [HostDrain],
/// which is what a screen reads.
class _DrainState {
  _DrainState(this.host);

  final String host;

  String? instanceId;
  contract.DrainStatus? status;
  DateTime? confirmedAt;
  contract.DaemonRestart? legacy;
  HostDrainControl control = HostDrainControl.unavailable;
  HostDrainAction action = HostDrainAction.none;
  String? targetId;
  String? conflict;
  String? error;
  bool reachable = false;
  bool reading = false;

  /// The build this daemon serves, and the agents still on an older one: read
  /// from the same answer as the status, so a host that reports neither
  /// carries none (fast restart, R4 decision 5).
  String? version;
  List<contract.DaemonRolling> rolling = const [];

  /// Whether a start or a withdraw is in flight: one action at a time, so a
  /// second click is not a second request.
  bool sending = false;

  /// The drain a yield was asked for, or null. The ask is that operation's
  /// own: a refusal, a request that never reached the host and an operation
  /// the host now reports another of all settle it, so the row never says
  /// "Pausing N turns" about work nobody asked about (fast restart, R5).
  String? yieldAskedFor;

  /// Whether this Studio asked the operation the host reports to yield and has
  /// not yet seen the yield in that status.
  bool get yieldAsked =>
      yieldAskedFor != null && yieldAskedFor == (status?.operationID ?? '');

  /// The read whose answer is still wanted. An answer to an older one is late,
  /// and late is what a host switch, a reconnect and a repointed alias leave
  /// behind.
  int token = 0;

  /// The repeated read a pending operation is watched with.
  Timer? ticker;

  /// Whether this host's value was released — by [PerHost.forget] after a
  /// removal, or by the model's own disposal. A read still in flight then has
  /// nobody to answer: applying its result would rebuild state nothing
  /// disposes and arm a poll nothing cancels.
  bool disposed = false;

  bool get pending => _pendingPhase(status?.phase);

  /// Whether the host's own status already reports the operation yielding. It
  /// is the guard the yield route reads before sending, and it is a getter
  /// because `yield` cannot be named inside an async body.
  bool get yieldReported => status?.yield == true;

  HostDrain snapshot() => HostDrain(
    host: host,
    instanceId: instanceId,
    status: status,
    confirmedAt: confirmedAt,
    legacy: legacy,
    control: control,
    action: action,
    targetId: targetId,
    conflict: conflict,
    error: error,
    reachable: reachable,
    reading: reading,
    yieldAsked: yieldAsked,
    version: version,
    rolling: rolling,
  );
}

/// What the add form holds: a host's name, the SSH destination it is reached
/// at, and — when the operator names one — the remote binary its profile runs
/// (contract.HostAdd.Marshal). A host added by its address fills [url] instead
/// of [destination] (native apps D1).
@immutable
class HostDraft {
  const HostDraft({
    this.name = '',
    this.destination = '',
    this.marshal = '',
    this.url = '',
  });

  final String name, destination, marshal;

  /// The address the host is reached at, when it is added by one, else empty.
  final String url;
}

/// A fleet runner that can name the remote binary a profile runs, for a daemon
/// whose add route takes one (contract.HostAdd.Marshal).
///
/// It is separate from [FleetProfiles] so a build whose runner cannot name one
/// keeps the two-field add: Settings › Hosts offers the field either way, and a
/// marshal path a build cannot carry is refused by name rather than dropped.
abstract interface class MarshalProfiles implements FleetProfiles {
  /// Adds the host [name], reached at [destination], whose profile runs
  /// [marshal] on that machine.
  Future<void> addWithMarshal(String name, String destination, String marshal);
}

/// Settings' Hosts section (F7 decision 7): every host discovery found, with
/// what this app can reach of each.
///
/// A host appears because discovery found it: from the table `marshal fleet`
/// keeps in `fleet.toml`, or — in a browser — because the daemon that served
/// the page forwards to it (one-daemon D10). Both builds add and remove hosts
/// through [add] and [remove], which run on the daemon this app is attached
/// to: the one that keeps the tunnels (one-daemon D15).
class HostsModel extends SectionModel<HostView> {
  HostsModel(
    this._read, {
    this.profiles,
    this.rediscover,
    this.forget,
    this.tunnels,
    this.hosts,
    this.drainClient,
    this.urlHosts,
    this.probeUrl,
    this.drainRefreshEvery = const Duration(seconds: 5),
    this.drainTimer,
    Listenable? fleet,
  }) {
    _fleet = fleet?..addListener(_fleetChanged);
  }

  /// A model already holding [rows], for a test or the gallery, with the
  /// daemon's answer about them already read when [document] is given.
  HostsModel.fixture(
    List<HostView> rows, {
    this.profiles,
    this.rediscover,
    this.forget,
    this.tunnels,
    this.hosts,
    this.drainClient,
    this.urlHosts,
    this.probeUrl,
    this.drainRefreshEvery = const Duration(seconds: 5),
    this.drainTimer,
    contract.HostList? document,
  }) : _read = (() => rows) {
    replaceItems(rows);
    if (document != null) _applyHosts(document);
  }

  /// What tells this model its rows changed: the fleet store, which moves a
  /// host's reach and last contact as the host answers or stops. Null leaves
  /// the rows as the last read made them.
  Listenable? _fleet;

  /// The fleet store's rows, so a host that stops answering keeps its place
  /// and is marked with its last contact rather than dropped (F2 decision 8).
  final List<HostView> Function() _read;

  /// The hosts commands that edit `fleet.toml` (spec D6, D7), as the daemon
  /// this app is attached to runs them, or null in a build whose composition
  /// root gave it none.
  final FleetProfiles? profiles;

  /// Finds the hosts again, so the one just added is listed and the rows are
  /// read afresh.
  final Future<void> Function()? rediscover;

  /// Drops a removed host from the fleet (spec D9).
  final void Function(String host)? forget;

  /// Reads the tunnels the local daemon keeps, by host name (D7). Null in a
  /// browser, which has no daemon of its own to ask.
  final Future<Map<String, HostTunnel>> Function()? tunnels;

  /// Reads the daemon's own account of its hosts — this one's enrolled since
  /// when, why each is not carrying traffic, and what preview links it can
  /// issue for this device — or null in a build with no daemon to ask.
  ///
  /// It is a second read of the same daemon as [tunnels] because the hosts
  /// document answers more than a tunnel's state, and a failure here leaves
  /// the rows as they were: what a host is doing is extra, not a reason to
  /// say the host list failed.
  final Future<contract.HostList> Function()? hosts;

  /// Each host's own client, so the selected host's operation is read and
  /// acted on where it is — the host the switcher names, never another
  /// (durable-restart-drain § Marshal Studio). Null in a build that cannot
  /// reach a host itself, which shows no update controls.
  final BridgeClient Function(String host)? drainClient;

  /// The hosts this device reaches at an address of their own, kept in its
  /// preferences (native apps D1), or null in a build that keeps none — where
  /// a host is added only through the daemon's fleet file, as it was.
  final UrlHosts? urlHosts;

  /// Asks an address for its daemon document, which the add form reads before
  /// it saves a host (native apps D2), or null where a build cannot reach one.
  final Future<UrlHostAnswer> Function(Uri url)? probeUrl;

  /// How often a pending operation is read again, while its panel is open.
  final Duration drainRefreshEvery;

  /// How that repeated read is scheduled. A test hands in its own, so a poll
  /// is a tick it fires rather than a wait it sleeps through.
  final Timer Function(Duration every, void Function() tick)? drainTimer;

  /// One host's update per host name, built when that host is first asked
  /// about and kept: a host's last confirmed status outlives a host switch, a
  /// reconnect and a failed read. Its value cancels the host's pending read on
  /// disposal.
  late final PerHost<_DrainState> _drains = PerHost<_DrainState>(
    (host) => _DrainState(host),
    dispose: (state) {
      // Nothing lands on a released host: a read still in flight and a tick
      // already queued both find their state gone, and a poll armed here would
      // be one nothing left to cancel it.
      state
        ..disposed = true
        ..ticker?.cancel()
        ..ticker = null;
    },
  );

  /// Whether this model was disposed. A read that answers afterwards has
  /// nobody to tell — and a disposed notifier throws when told.
  bool _disposed = false;

  /// Tells this section's listeners, unless the model is gone.
  void _notify() {
    if (_disposed) return;
    notifyListeners();
  }

  Map<String, contract.HostProblem> _problems = const {};
  Map<String, DateTime> _enrolledAt = const {};
  contract.PreviewCapability? _preview;
  bool _reported = false;

  /// The draft the open add form holds, so the shell's guard sees it.
  HostDraft? _draft;

  /// Why [name] is not carrying traffic, as the daemon names it — or null when
  /// it is, when its first attempt has no outcome yet, and in a build that
  /// cannot ask.
  contract.HostProblem? problemFor(String name) => _problems[name];

  /// When the daemon's fleet file first named [name]: the enrollment result,
  /// which is a separate fact from whether the tunnel to it carries anything.
  /// Null when this build cannot ask, or the daemon predates the field.
  DateTime? enrolledAtFor(String name) => _enrolledAt[name];

  /// What preview links this daemon can issue for the device this Studio runs
  /// on, or null when it does not say (an older daemon, or no daemon at all).
  contract.PreviewCapability? get preview => _preview;

  /// Whether the daemon has answered the hosts document at all.
  bool get reported => _reported;

  /// Whether this app can add a host: it can, with the daemon's command
  /// runner to add through.
  bool get canAdd => profiles?.supported ?? false;

  /// Whether this app can add a host by its address (native apps D1): it can,
  /// with a store to keep it in and a way to read what answers there.
  bool get canAddUrl => canKeepUrl && probeUrl != null;

  /// Whether this app can keep a host of its own at all: it needs a store,
  /// which is what a host added by its address lives in (native apps D1).
  bool get canKeepUrl => urlHosts?.supported ?? false;

  /// The address [name] was added at, or null for a host found another way.
  ///
  /// It is the store that answers, not the row: a URL host's row keeps the
  /// address it was discovered with, and a host the person removed is gone
  /// from the store whether or not the fleet has dropped its row yet.
  Uri? urlOf(String name) {
    for (final host in urlHosts?.read() ?? const <UrlHost>[]) {
      if (host.name == name) return host.url;
    }
    return null;
  }

  /// The open add form changed: a draft that holds anything is an edit the
  /// shell's guard asks about (design-system.md §9).
  void draftChanged(HostDraft? draft) {
    _draft = draft;
    notifyListeners();
  }

  @override
  bool get hasUnsavedEdits {
    final draft = _draft;
    final written =
        draft != null &&
        (draft.name.isNotEmpty ||
            draft.destination.isNotEmpty ||
            draft.marshal.isNotEmpty ||
            draft.url.isNotEmpty);
    return written || super.hasUnsavedEdits;
  }

  @override
  void discardEdits() {
    _draft = null;
    super.discardEdits();
  }

  /// Adds a host: `fleet add NAME DEST`, then discovery.
  ///
  /// A failed add throws its words and stores nothing. A marshal path is
  /// passed through where this build's runner can carry one, and refused by
  /// name where it cannot — never dropped.
  Future<void> add(HostDraft draft) async {
    final name = draft.name.trim();
    final destination = draft.destination.trim();
    final marshal = draft.marshal.trim();
    if (name.isEmpty || destination.isEmpty) {
      throw const FleetProfileFailure(
        'A host needs a name and an SSH destination',
      );
    }
    final runner = profiles;
    if (runner == null || !runner.supported) {
      throw const FleetProfileFailure('This build cannot add a host');
    }
    final withMarshal = runner is MarshalProfiles ? runner : null;
    if (marshal.isNotEmpty && withMarshal == null) {
      throw const FleetProfileFailure(
        'This build cannot name the remote marshal binary; '
        'set marshal = "/path/to/marshal" in fleet.toml instead',
      );
    }
    if (withMarshal != null && marshal.isNotEmpty) {
      await withMarshal.addWithMarshal(name, destination, marshal);
    } else {
      await runner.add(name, destination);
    }
    await rediscover?.call();
    await _readHosts();
    // The host just added is a row of the list now, with the tunnel the daemon
    // keeps for it, not on the next time someone opens the app.
    _rereadRows();
    await load();
    _notify();
  }

  /// Adds a host by the address its proxy publishes (native apps D1), after
  /// reading what answers there (D2).
  ///
  /// Nothing is kept until the address has answered: the person sees the
  /// daemon's version and profile, or the reason it could not be reached, in
  /// the words [probeUrl] returns. An address that answers nothing is not
  /// saved — that is the difference between adding a host and finding one
  /// later, which is what [urlOf] and the fleet's own reach are for.
  Future<UrlHostAnswer> addUrl(HostDraft draft) async {
    final (name, url) = _urlDraft(draft);
    final store = urlHosts;
    final probe = probeUrl;
    if (store == null || !store.supported || probe == null) {
      throw const FleetProfileFailure(
        'This build cannot keep a host by its address',
      );
    }
    final answer = await probe(url);
    if (!answer.ok) return answer;
    store.add(UrlHost(name: name, url: url));
    await rediscover?.call();
    _rereadRows();
    await load();
    _notify();
    return answer;
  }

  /// Reads the address [draft] names without keeping anything: what the add
  /// form shows before a host is saved (native apps D2).
  Future<UrlHostAnswer> checkUrl(HostDraft draft) async {
    final (_, url) = _urlDraft(draft);
    final probe = probeUrl;
    if (probe == null || !(urlHosts?.supported ?? false)) {
      throw const FleetProfileFailure(
        'This build cannot keep a host by its address',
      );
    }
    return probe(url);
  }

  /// The name and address [draft] holds, refused when either is missing or the
  /// name is one this app already lists.
  (String, Uri) _urlDraft(HostDraft draft) {
    final name = draft.name.trim();
    final url = urlHostAddress(draft.url);
    if (name.isEmpty) {
      throw const FleetProfileFailure('A host needs a name');
    }
    if (url == null) {
      throw const FleetProfileFailure(
        'A host needs its address: https://box.tailnet.ts.net, as the proxy '
        'publishes it',
      );
    }
    if (_taken(name)) {
      throw FleetProfileFailure('$name is already one of this app’s hosts');
    }
    return (name, url);
  }

  /// Whether [name] is a host this app already lists or keeps: a fleet host's
  /// row, or an address the person added.
  bool _taken(String name) =>
      urlOf(name) != null || items.any((row) => row.name == name);

  /// Removes a host, from where it came from.
  ///
  /// A host the daemon keeps in `fleet.toml` is removed there, on the daemon
  /// this app is attached to. A host the person added by its address is
  /// forgotten in this app only: nothing on its machine changes, and its daemon
  /// keeps running (native apps D1).
  Future<void> remove(String host) async {
    if (urlOf(host) != null) {
      urlHosts?.remove(host);
      forget?.call(host);
      _drains.forget(host);
      // The row and the detail that was open on it go with the host, whether
      // or not the fleet has dropped it yet.
      _rereadRows();
      for (final row in [
        for (final held in items)
          if (held.name == host) held,
      ]) {
        removed(row);
      }
      _notify();
      return;
    }
    final runner = profiles;
    if (runner == null || !runner.supported) {
      throw const FleetProfileFailure('This build cannot remove a host');
    }
    await runner.remove(host);
    forget?.call(host);
    // The removal releases the host's update, which cancels the ticker and
    // makes any read still in flight land on nobody (see [_DrainState]).
    _drains.forget(host);
    await _readHosts();
    // The row and the detail that was open on it go with the host, whether or
    // not the fleet has dropped it yet.
    _rereadRows();
    for (final row in [
      for (final held in items)
        if (held.name == host) held,
    ]) {
      removed(row);
    }
    _notify();
  }

  /// [host]'s daemon update as this Studio last confirmed it.
  ///
  /// A host nothing has read yet answers with [HostDrainControl.unavailable]
  /// and no facts: absence is not "nothing is draining".
  HostDrain drainFor(String host) => _drains.of(host).snapshot();

  /// Reads [host]'s update from that host's own client: on opening its detail,
  /// on a reconnect, and on switching to it.
  ///
  /// The host is the shared truth, so a read is the only way an operation this
  /// app did not start becomes visible. A failed read keeps the last confirmed
  /// status, its time and the fact that it is no longer current.
  Future<void> observeDrain(String host) async {
    if (_disposed) return;
    final client = _drainClientFor(host);
    if (client == null) return;
    final state = _drains.of(host);
    final token = ++state.token;
    state.reading = true;
    _notify();
    final contract.DaemonInfo info;
    try {
      info = await client.daemon();
    } catch (error) {
      if (!_answers(state, token)) return;
      state
        ..reading = false
        ..reachable = false
        ..error = describeFailure(error);
      // The operation is still pending, so the watch stays: it is how a host
      // that comes back is read again without the person asking.
      _notify();
      return;
    }
    if (!_answers(state, token)) return;
    state.reading = false;
    _applyDaemon(state, info);
    _notify();
  }

  /// Whether the read [token] on [state] is still the answer somebody wants.
  ///
  /// A host that was forgotten, a model that was disposed and a read a newer
  /// one replaced are all "nobody": what came back describes a state the app
  /// no longer holds, and applying it would rebuild or re-arm that state.
  bool _answers(_DrainState state, int token) =>
      !_disposed && !state.disposed && token == state.token;

  /// Selects the pair the sheet displays and the operator confirmed on [host],
  /// or clears it with null.
  ///
  /// An action sends the selected pair once; after a conflict the selection is
  /// cleared, so another action waits until the person has seen the host's new
  /// state and selected again.
  void selectDrainTarget(String host, String? targetId) {
    final state = _drains.of(host);
    if (state.targetId == targetId && state.conflict == null) return;
    state
      ..targetId = targetId
      ..conflict = null;
    notifyListeners();
  }

  /// Asks [host] to drain towards the selected staged pair, at the revision of
  /// the status the sheet displays.
  ///
  /// Nothing is sent when the host advertises no Studio control, when no pair
  /// is selected, when an operation has not been read, or while another action
  /// is unconfirmed — a button press is not a request, and a request is not a
  /// drain. Whatever the answer, the host is read again: a lost response, a
  /// refusal and a conflict all leave the outcome to the host's own status.
  Future<void> startDrain(String host) async {
    final state = _drains.of(host);
    final status = state.status;
    final instance = state.instanceId;
    final target = state.targetId;
    if (status == null || instance == null || target == null) return;
    await _mutate(
      host,
      HostDrainAction.starting,
      (client) => client.startDrain(instance, target, status.revision),
    );
  }

  /// Withdraws the operation [host] last reported, naming that instance and
  /// that drain, and reads the host again for the outcome.
  Future<void> withdrawDrain(String host) async {
    final state = _drains.of(host);
    final instance = state.instanceId;
    final drainId = state.status?.operationID ?? '';
    if (instance == null || drainId.isEmpty) return;
    await _mutate(
      host,
      HostDrainAction.withdrawing,
      (client) => client.withdrawDrain(instance, drainId),
    );
  }

  /// Asks the operation [host] last reported to pause its running Factory
  /// worker turns at a safe point rather than wait for them (fast restart,
  /// R5).
  ///
  /// It names only that instance and that drain, and it is sent once: while
  /// the request is in flight, and while a yield has been asked for and the
  /// host has not yet reported it, nothing else is asked. A yield is never the
  /// default — the person pressed the button.
  Future<void> pauseRunningWork(String host) async {
    final state = _drains.of(host);
    final instance = state.instanceId;
    final drainId = state.status?.operationID ?? '';
    if (instance == null || drainId.isEmpty) return;
    if (state.yieldReported || state.yieldAsked) return;
    await _mutate(
      host,
      HostDrainAction.yielding,
      (client) => client.yieldDrain(instance, drainId),
      yieldFor: drainId,
    );
  }

  /// Sends one update route on [host], when that host may take one, and keeps
  /// what came back: the status it answered with, or the unknown outcome a
  /// lost answer leaves.
  ///
  /// [yieldFor] names the drain a yield was asked for, so the ask is that
  /// operation's own rather than a flag that outlives it.
  Future<void> _mutate(
    String host,
    HostDrainAction intent,
    Future<DrainReply> Function(BridgeClient client) send, {
    String? yieldFor,
  }) async {
    final state = _drains.of(host);
    final client = _drainClientFor(host);
    if (client == null ||
        state.control != HostDrainControl.permitted ||
        state.sending ||
        state.action != HostDrainAction.none) {
      return;
    }
    state
      ..sending = true
      ..action = intent
      ..conflict = null;
    // The yield the person asked for is said at once and stands until the host
    // reports it: the row says "Pausing N turns" for as long as that holds.
    if (intent == HostDrainAction.yielding) state.yieldAskedFor = yieldFor;
    _notify();
    var settled = false;
    try {
      settled = _applyReply(state, await send(client));
    } on BridgeFailure catch (failure) {
      if (failure.status == 409 || failure.status == 412) {
        // The host moved on: the target or the operation is not the one the
        // sheet displayed. Show what it says now, and ask for a selection.
        //
        // The refusal settles the request: it was answered, and it was not
        // done. Leaving it "starting" would draw a request still in flight and
        // refuse every later action until a read happened to succeed — which
        // is exactly what a host that has stopped answering never does.
        state
          ..conflict = describeFailure(failure)
          ..targetId = null
          ..action = HostDrainAction.none
          ..yieldAskedFor = null;
      } else {
        state
          ..error = describeFailure(failure)
          ..action = HostDrainAction.unknown
          ..yieldAskedFor = null;
      }
    } catch (error) {
      state
        ..error = describeFailure(error)
        ..action = HostDrainAction.unknown
        ..yieldAskedFor = null;
    }
    if (state.disposed || _disposed) return;
    state.sending = false;
    _notify();
    // An answer that does not say where the operation stands settles nothing:
    // a lost answer, a refusal and a conflict are all read back from the host
    // rather than guessed at.
    if (!settled) await observeDrain(host);
  }

  /// What one update route answered, applied as the host's status, and whether
  /// it settles the action.
  ///
  /// Only a status for this daemon instance says where the operation stands. A
  /// refusal is the host's words with the selection cleared, and an answer
  /// that carries no status leaves the outcome to the read that follows.
  bool _applyReply(_DrainState state, DrainReply reply) {
    final drain = reply.drain;
    if (reply.refused) {
      // A refusal is an answer: the request was not done, and nothing is in
      // flight any more. The sheet asks for a fresh selection for the next one,
      // and the words stay until it gets one.
      state
        ..conflict = reply.error
        ..targetId = null
        ..action = HostDrainAction.none
        ..yieldAskedFor = null;
      if (drain != null) _applyStatus(state, drain);
      return false;
    }
    if (drain == null || !_applyStatus(state, drain)) return false;
    state.action = HostDrainAction.none;
    _watch(state);
    return true;
  }

  /// The daemon document applied to one host: the instance it belongs to, the
  /// capabilities it advertises, its legacy restart, and the operation it
  /// reports.
  void _applyDaemon(_DrainState state, contract.DaemonInfo info) {
    final instance = info.instanceID ?? '';
    if (state.instanceId != null && instance != state.instanceId) {
      // Another daemon answers at this alias. What the first one said is not
      // about this one, so no operation, time or selection survives it.
      state
        ..status = null
        ..confirmedAt = null
        ..legacy = null
        ..targetId = null
        ..conflict = null
        ..yieldAskedFor = null
        ..version = null
        ..rolling = const []
        ..action = HostDrainAction.none;
    }
    state
      ..instanceId = instance.isEmpty ? null : instance
      ..reachable = true
      ..error = null;
    // The build the daemon serves and the agents still on an older one, from
    // this same answer: absent on a daemon older than the field, which rolling
    // nothing rather than "every agent is current" (contract.DaemonInfo).
    final version = info.version.trim();
    state
      ..version = version.isEmpty ? null : version
      ..rolling = info.rolling ?? const [];
    final advertised = info.capabilities ?? const <String>[];
    state.control = advertised.contains(studioDrainControlCapability)
        ? HostDrainControl.permitted
        : advertised.contains(durableRestartDrainCapability)
        ? HostDrainControl.readOnly
        : HostDrainControl.unavailable;
    state.legacy = info.restart;
    final drain = info.drain;
    if (drain != null) {
      _applyStatus(state, drain);
    }
    // A read that answers no status keeps the last confirmed one: the field is
    // absent on a daemon older than it and on one that has never recorded a
    // request, and absence is not "nothing is draining" (contract.DrainStatus).
    if (!state.sending) state.action = HostDrainAction.none;
    _watch(state);
  }

  /// One drain status applied, when it is about the instance this state
  /// describes, and whether it was.
  bool _applyStatus(_DrainState state, contract.DrainStatus status) {
    if (state.instanceId != null && status.instanceID != state.instanceId) {
      // A record for another instance is not this daemon's.
      state
        ..status = null
        ..confirmedAt = null;
      return false;
    }
    state
      ..status = status
      ..confirmedAt = DateTime.fromMillisecondsSinceEpoch(
        status.observedAt,
        isUtc: true,
      )
      ..reachable = true;
    // The host has reported the yield this Studio asked for, or reports an
    // operation that is not the one it asked: either way the ask is settled,
    // and the row stops saying "Pausing N turns".
    if (status.yield == true || state.yieldAskedFor != status.operationID) {
      state.yieldAskedFor = null;
    }
    return true;
  }

  /// Watches [state] while its operation is pending, and stops when it has an
  /// outcome. The read is repeated on the host, never inferred here.
  ///
  /// Nothing is armed for a host whose value was released or a model that was
  /// disposed: a poll there would outlive both, reading a host nobody is
  /// watching, for as long as the process runs.
  void _watch(_DrainState state) {
    if (_disposed || state.disposed) return;
    if (!state.pending) {
      state.ticker?.cancel();
      state.ticker = null;
      return;
    }
    state.ticker ??=
        (drainTimer == null
        ? (every, tick) => Timer.periodic(every, (_) => tick())
        : drainTimer!)(drainRefreshEvery, () {
          // A tick already queued when the host was removed or the model
          // disposed is not a read: rebuilding the state here would put one
          // back that nothing releases, and it would poll forever.
          if (_disposed || state.disposed) return;
          unawaited(observeDrain(state.host));
        });
  }

  /// [host]'s own client, or null when this build cannot name it.
  BridgeClient? _drainClientFor(String host) {
    final read = drainClient;
    if (read == null) return null;
    try {
      return read(host);
    } catch (_) {
      return null;
    }
  }

  @override
  void dispose() {
    // Marked first: releasing each host runs a read's completion later on the
    // event queue, not inline, but anything already queued checks this too.
    _disposed = true;
    _fleet?.removeListener(_fleetChanged);
    _drains.dispose();
    super.dispose();
  }

  /// The rows, each with the tunnel the local daemon keeps for it when a
  /// reader is set. A reader that fails leaves the rows as they are: a tunnel
  /// is an extra fact about a host, not a reason to say the host list failed.
  @override
  Future<List<HostView>> fetch() async {
    final rows = _read();
    await _readHosts();
    final readTunnels = tunnels;
    if (readTunnels == null) return rows;
    final Map<String, HostTunnel> kept;
    try {
      kept = await readTunnels();
    } catch (_) {
      return rows;
    }
    _tunnels = kept;
    return [for (final row in rows) row.withTunnel(kept[row.name])];
  }

  /// The tunnels the daemon last reported, kept for the rows the fleet store
  /// moves between two reads of the daemon.
  Map<String, HostTunnel> _tunnels = const {};

  @override
  @protected
  bool get followsRows => true;

  /// The fleet store moved a host: its reach, its last contact, or whether it
  /// is listed at all.
  void _fleetChanged() {
    if (_disposed) return;
    _rereadRows();
  }

  /// The rows as the fleet holds them now, each with the tunnel last read.
  /// A detail open on a host follows its row (see [followsRows]).
  void _rereadRows() {
    if (_disposed) return;
    final rows = _read();
    replaceItems([
      for (final row in rows)
        _tunnels.containsKey(row.name)
            ? row.withTunnel(_tunnels[row.name])
            : row,
    ]);
  }

  /// Reads the daemon's hosts document into the facts a row shows beside its
  /// tunnel: enrollment, a problem and its remedy, and preview reach.
  Future<void> _readHosts() async {
    final read = hosts;
    if (read == null) return;
    final contract.HostList list;
    try {
      list = await read();
    } catch (_) {
      // A daemon that cannot answer leaves what it last said in place, so a
      // blip does not blank a panel the operator is reading.
      return;
    }
    _applyHosts(list);
  }

  /// The daemon's answer, kept as the facts a row shows beside its tunnel.
  void _applyHosts(contract.HostList list) {
    _reported = true;
    _preview = list.preview;
    final problems = <String, contract.HostProblem>{};
    final enrolled = <String, DateTime>{};
    for (final host in list.hosts) {
      final problem = host.problem;
      if (problem != null) problems[host.name] = problem;
      final at = host.enrolledAt ?? 0;
      if (at > 0) {
        enrolled[host.name] = DateTime.fromMillisecondsSinceEpoch(
          at,
          isUtc: true,
        );
      }
    }
    _problems = problems;
    _enrolledAt = enrolled;
  }

  @override
  Object keyOf(HostView item) => item.name;

  @override
  bool isNew(HostView item) => false;

  /// Nothing to write: the detail of a host states what it is. Adding and
  /// removing are [add] and [remove], which run the fleet's own commands.
  @override
  Future<HostView> persist(HostView item) async => item;
}
