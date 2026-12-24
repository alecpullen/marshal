import 'package:flutter/foundation.dart';

import 'bridge_client.dart';
import 'event_stream.dart';

/// Which bridge a host is (F1 decision 8).
enum HostKind { local, server }

/// What the app can reach of one host. `stale` is a host that is talking less
/// often than it should; `unreachable` is one nothing answers on; and
/// `unauthorized` is one the operator's proxy refused — a signed-out page,
/// which is terminal (one-daemon D13) rather than a state to retry out of.
enum HostReach { connecting, live, stale, unreachable, unauthorized }

/// Builds the fleet stream a host follows. It is a parameter so a test can
/// hand a host a clock and a scripted connection.
typedef FleetFor = EventStream Function(BridgeClient client);

/// One host discovery found: its name, its kind, and the client that reaches
/// it.
class HostSpec {
  const HostSpec({
    required this.name,
    required this.kind,
    required this.client,
    this.via,
    this.destination,
    this.url,
  });

  final String name;
  final HostKind kind;
  final BridgeClient client;

  /// The daemon this host is reached through, or null.
  final String? via;

  /// The SSH destination this host is reached over, or null.
  final String? destination;

  /// The address this host is reached at, when the person added it by one —
  /// `https://box.tailnet.ts.net` — or null for a host found through a daemon
  /// (native apps D1).
  final Uri? url;
}

/// Finds the hosts this build can reach.
typedef HostDiscovery = Future<List<HostSpec>> Function();

/// One host: a name, a kind, the client that reaches it, and what the app can
/// reach of it right now.
///
/// Its reach follows its fleet stream: a live stream is a live host, silence
/// is `stale`, a request the proxy refused is `unauthorized`, and a stream that
/// is reconnecting to a host that has answered before is `unreachable` — with
/// the time of its last contact kept, so a screen can say when it was last seen
/// (design-system.md §7).
class Host extends ChangeNotifier {
  Host({
    required this.name,
    required this.kind,
    required this.client,
    required this.fleet,
    this.via,
    this.destination,
    this.url,
  });

  final String name;
  final HostKind kind;
  final BridgeClient client;

  /// The daemon this host is reached through, or null.
  final String? via;

  /// The SSH destination this host is reached over, or null.
  final String? destination;

  /// The address this host is reached at, when the person added it by one —
  /// `https://box.tailnet.ts.net` — or null for a host found through a daemon
  /// (native apps D1).
  final Uri? url;

  /// The fleet stream this host follows.
  final EventStream fleet;

  Future<String>? _daemonIdentity;
  int _identityGeneration = 0;

  /// Bumped on every reach transition after first contact: anything read from
  /// the endpoint before it (the daemon identity, the caller identity) belongs
  /// to the host that answered then and is dropped when it changes.
  int get identityGeneration => _identityGeneration;

  /// The stable identity shared by this host's fleet reports. Drop it on a
  /// reach transition after first contact, when the endpoint could be replaced.
  Future<String> daemonIdentity() async {
    final generation = _identityGeneration;
    final pending = _daemonIdentity ??= _readDaemonIdentity();
    final String identity;
    try {
      identity = await pending;
    } catch (_) {
      if (generation != _identityGeneration) return daemonIdentity();
      if (identical(_daemonIdentity, pending)) _daemonIdentity = null;
      rethrow;
    }
    return generation == _identityGeneration ? identity : daemonIdentity();
  }

  Future<String> _readDaemonIdentity() async =>
      (await client.daemon()).instanceID ?? '';

  /// What the app can reach of this host now.
  HostReach get reach => _reach;
  HostReach _reach = HostReach.connecting;

  /// When the host last said anything, or null when it never has.
  DateTime? get lastContact => _lastContact;
  DateTime? _lastContact;

  /// Starts following the host's stream.
  void start() {
    fleet.state.addListener(_follow);
    fleet.start();
    _follow();
  }

  /// Stops following it: nothing more is retried for this host.
  void stop() {
    fleet.state.removeListener(_follow);
    fleet.stop();
  }

  /// Dials the host's stream again, for an app that was in the background: an
  /// Android app's connections are dropped under it, and a stream waiting out
  /// its backoff on a socket the platform already closed is a Floor that goes
  /// stale for no reason (native apps 3, task 2).
  ///
  /// It is stop-then-start rather than a second reader: one stream owns a
  /// host's events, and the fleet store's own reconnect is what fills in what
  /// was missed.
  void reconnect() {
    fleet.stop();
    fleet.start();
    _follow();
  }

  void _follow() {
    final contact = fleet.lastEventAt;
    if (contact != null) {
      _lastContact = contact;
    }
    final next = switch (fleet.state.value) {
      StreamState.live => HostReach.live,
      StreamState.stale => HostReach.stale,
      StreamState.stopped => HostReach.unauthorized,
      // Reconnecting: the host answers nothing at this instant. Before its
      // first contact that is still the first attempt; after one it has
      // become unreachable.
      StreamState.connecting =>
        _lastContact == null ? HostReach.connecting : HostReach.unreachable,
    };
    if (next == _reach) return;
    if (_reach != HostReach.connecting) {
      _identityGeneration++;
      _daemonIdentity = null;
    }
    _reach = next;
    notifyListeners();
  }

  @override
  void dispose() {
    stop();
    super.dispose();
  }

  @override
  String toString() => 'Host($name, ${kind.name}, ${reach.name})';
}

/// Every host the app knows, discovered rather than assumed.
///
/// A host that cannot be reached is kept: it is marked unreachable with its
/// last contact, never dropped for being down (decision 8).
class HostRegistry extends ChangeNotifier {
  HostRegistry({required this.discovery, FleetFor? fleetFor})
    : _fleetFor = fleetFor ?? _fleet;

  /// Finds the hosts to show. Read-only data, so a test supplies its own.
  final HostDiscovery discovery;
  final FleetFor _fleetFor;
  final _hosts = <Host>[];
  bool _discovered = false;

  /// Every host found so far, in discovery order.
  List<Host> get hosts => List.unmodifiable(_hosts);

  /// Whether a discovery pass has come back: before it has, an empty [hosts]
  /// means nothing is known yet rather than that no host is listed.
  bool get discovered => _discovered;

  /// Finds the hosts again, and starts the ones that are new. A host already
  /// known is left alone: its stream is the fresher truth, and a host being
  /// down is not a reason to forget it.
  Future<void> discover() async {
    var added = false;
    try {
      final specs = await discovery();
      for (final spec in specs) {
        final known = _hosts.any(
          (host) => host.name == spec.name && host.kind == spec.kind,
        );
        if (known) continue;
        final host = Host(
          name: spec.name,
          kind: spec.kind,
          client: spec.client,
          fleet: _fleetFor(spec.client),
          via: spec.via,
          destination: spec.destination,
          url: spec.url,
        );
        host.start();
        _hosts.add(host);
        added = true;
      }
    } finally {
      // The pass is over either way: a discovery that failed has still
      // answered, so a page waiting on it must not keep waiting.
      final first = !_discovered;
      _discovered = true;
      if (added || first) notifyListeners();
    }
  }

  /// Stops, disposes and drops [name], and notifies (spec D9).
  ///
  /// It is the one way a host leaves the fleet: discovery never forgets one,
  /// however long it stays down (decision 8), so a host whose profile was
  /// removed is dropped here and nowhere else. A name this fleet does not list
  /// does nothing.
  void forget(String name) {
    final at = _hosts.indexWhere((host) => host.name == name);
    if (at < 0) return;
    final host = _hosts.removeAt(at);
    host.dispose();
    notifyListeners();
  }

  /// Drops every host that a daemon found: this machine's daemon, and each
  /// host reached through one of its tunnels. The addresses the person added
  /// stay (native apps D3).
  ///
  /// It is what leaves *run here* mean something in the list. A daemon host is
  /// a socket this machine's daemon answers on, so in *connect* there is
  /// nothing behind it — and the mode row can be switched at run time, which
  /// is why the drop is asked for then rather than only by a discovery pass
  /// that would never remove a host it already listed. A URL host is reached
  /// at an address of its own ([Host.url] names it), so it is not one of
  /// these and is kept.
  void forgetDaemonHosts() {
    final daemonFound = [
      for (final host in _hosts)
        if (host.url == null) host,
    ];
    if (daemonFound.isEmpty) return;
    for (final host in daemonFound) {
      _hosts.remove(host);
      host.dispose();
    }
    notifyListeners();
  }

  @override
  void dispose() {
    for (final host in _hosts) {
      host.dispose();
    }
    super.dispose();
  }
}

/// The production fleet stream: the host's own.
EventStream _fleet(BridgeClient client) => client.fleetEvents();
