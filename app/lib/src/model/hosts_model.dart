import 'package:flutter/foundation.dart';

import '../client/contract.g.dart' as contract;
import '../client/fleet_profiles.dart';
import 'fleet_store.dart' show HostTunnel, HostView;
import 'section_model.dart';

// A host's own wire types reach its screens through the model, so `ui/` reads
// `model/` and never `client/` (test/boundary_test.dart).
export '../client/contract.g.dart'
    show HostProblem, HostProblemKind, PreviewCapability;

/// What the add form holds: a host's name, the SSH destination it is reached
/// at, and — when the operator names one — the remote binary its profile runs
/// (contract.HostAdd.Marshal).
@immutable
class HostDraft {
  const HostDraft({
    this.name = '',
    this.destination = '',
    this.marshal = '',
  });

  final String name, destination, marshal;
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
  Future<void> addWithMarshal(
    String name,
    String destination,
    String marshal,
  );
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
  });

  /// A model already holding [rows], for a test or the gallery, with the
  /// daemon's answer about them already read when [document] is given.
  HostsModel.fixture(
    List<HostView> rows, {
    this.profiles,
    this.rediscover,
    this.forget,
    this.tunnels,
    this.hosts,
    contract.HostList? document,
  }) : _read = (() => rows) {
    replaceItems(rows);
    if (document != null) _applyHosts(document);
  }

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
            draft.marshal.isNotEmpty);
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
    notifyListeners();
  }

  /// Removes a host and its table, then drops it from the fleet (spec D9).
  Future<void> remove(String host) async {
    final runner = profiles;
    if (runner == null || !runner.supported) {
      throw const FleetProfileFailure('This build cannot remove a host');
    }
    await runner.remove(host);
    forget?.call(host);
    await _readHosts();
    notifyListeners();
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
    return [for (final row in rows) row.withTunnel(kept[row.name])];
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
