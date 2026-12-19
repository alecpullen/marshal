import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import '../client/transport.dart';
import 'fleet_store.dart' show describeFailure;

/// One origin's grant on this host, as its owner reads it in this host's
/// Settings (multi-host factory design H4, H9): the origin instance it is
/// bound to, the one project it covers, and whether factory work is granted
/// among the authorities it carries.
@immutable
class HostGrantRow {
  const HostGrantRow({
    required this.id,
    required this.origin,
    required this.projectID,
    required this.factoryWorker,
    required this.revoked,
  });

  /// The grant's id, which a revocation names.
  final String id;

  /// The origin instance the grant is bound to, or empty when the bridge
  /// omitted it.
  final String origin;

  /// The one project on this host the grant covers, or empty when the bridge
  /// omitted it.
  final String projectID;

  /// Whether the grant carries the factory authority: this origin may run its
  /// workers and checkouts on this host, for the one project.
  final bool factoryWorker;

  /// Whether the grant was revoked: it is still listed, and grants nothing.
  final bool revoked;

  /// Whether factory work is granted now: the authority is carried and the
  /// grant stands.
  bool get granted => factoryWorker && !revoked;

  /// What the row says of the pair, in words: whether factory work is
  /// granted, or that the grant was revoked.
  String get words => revoked
      ? 'Revoked'
      : factoryWorker
      ? 'Factory work granted'
      : 'No factory work';

  /// Whether the row offers a revocation: a grant that is not revoked is one
  /// the owner can still take back.
  bool get canRevoke => !revoked;
}

/// Settings › Factory's grants (multi-host factory design H4, H9): the origins
/// this host's owner has granted work on this daemon, per origin and project.
///
/// A host's owner grants factory work to a home for one project, and revokes
/// it again. Revoking stops the origin's new work and stops its running
/// factory workers on this host, so the screen confirms it first.
class HostGrantsModel extends ChangeNotifier {
  HostGrantsModel(this._client) : _fixtureGrant = null, _fixtureRevoke = null;

  /// A model already holding rows, for a test or the gallery.
  ///
  /// [onGrant] and [onRevoke] answer the grants the model is asked to make
  /// and take back: a fixture uses them to record what was asked, where a
  /// bridge would be called.
  // The named parameters are public; the fields they fill are private.
  // ignore_for_file: prefer_initializing_formals
  HostGrantsModel.fixture({
    List<HostGrantRow> rows = const [],
    bool loaded = true,
    bool unavailable = false,
    String? error,
    Future<void> Function(String origin, String projectID)? onGrant,
    Future<void> Function(String id)? onRevoke,
  }) : _client = null,
       _loaded = loaded,
       _unavailable = unavailable,
       _error = error,
       _fixtureGrant = onGrant,
       _fixtureRevoke = onRevoke {
    _rows = rows;
  }

  final BridgeClient? _client;
  final Future<void> Function(String origin, String projectID)? _fixtureGrant;
  final Future<void> Function(String id)? _fixtureRevoke;

  List<HostGrantRow> _rows = const [];
  bool _loaded = false;
  bool _loading = false;
  bool _busy = false;
  bool _unavailable = false;
  String? _error;
  String? _failure;
  bool _disposed = false;

  /// The grants this host's owner issued, in origin then project order.
  List<HostGrantRow> get rows => _rows;

  /// Whether the grants have been read at least once.
  bool get loaded => _loaded;

  /// Whether a read is in flight.
  bool get loading => _loading;

  /// Whether a grant or a revocation is in flight.
  bool get busy => _busy;

  /// Whether the bridge cannot serve this host's grants at all: an older
  /// daemon with no coordinator peer interface.
  bool get unavailable => _unavailable;

  /// Why the last read failed, in the bridge's words, or null.
  String? get error => _error;

  /// Why the last grant or revocation was refused, in the bridge's words, or
  /// null. It stands until the next one is asked.
  String? get failure => _failure;

  @override
  void notifyListeners() {
    if (_disposed) return;
    super.notifyListeners();
  }

  @override
  void dispose() {
    _disposed = true;
    super.dispose();
  }

  /// Reads the grants again.
  Future<void> load() async {
    if (_loading) return;
    _loading = true;
    notifyListeners();
    try {
      final client = _client;
      if (client == null) return;
      final list = await client.coordinatorPeerGrants();
      if (_disposed) return;
      _rows = _sorted([
        for (final grant in list.grants)
          HostGrantRow(
            id: grant.id,
            origin: grant.origin,
            projectID: grant.projectID,
            factoryWorker: grant.factoryWorker ?? false,
            revoked: grant.revoked ?? false,
          ),
      ]);
      _loaded = true;
      _unavailable = false;
      _error = null;
    } catch (failure) {
      if (_disposed) return;
      if (_cannotServe(failure)) {
        _unavailable = true;
        _error = null;
      } else {
        _error = describeFailure(failure);
      }
    } finally {
      _loading = false;
      notifyListeners();
    }
  }

  /// Grants factory work to [origin] over [projectID] on this host, and reads
  /// the grants again. True when the bridge accepted it.
  Future<bool> grant({
    required String origin,
    required String projectID,
  }) async {
    final boundOrigin = origin.trim();
    final boundProject = projectID.trim();
    if (boundOrigin.isEmpty || boundProject.isEmpty || _busy) return false;
    _busy = true;
    _failure = null;
    notifyListeners();
    try {
      final client = _client;
      if (client == null) {
        await _fixtureGrant?.call(boundOrigin, boundProject);
      } else {
        await client.issueCoordinatorPeerGrant(
          CoordinatorPeerGrantRequest(
            origin: boundOrigin,
            projectID: boundProject,
            factoryWorker: true,
            approvalAuthority: ApprovalAuthority.approvalAuthorityStanding,
          ),
        );
      }
      _busy = false;
      notifyListeners();
      await load();
      return true;
    } catch (failure) {
      if (!_disposed) {
        // The refusal is kept and the section says it: a grant that failed
        // changed nothing on the host.
        _failure = describeFailure(failure);
        _busy = false;
        notifyListeners();
      }
      return false;
    }
  }

  /// Revokes one grant. Revoking stops that origin's new work and stops its
  /// running factory workers on this host. True when the bridge accepted it.
  Future<bool> revoke(String id) async {
    if (id.trim().isEmpty || _busy) return false;
    _busy = true;
    _failure = null;
    notifyListeners();
    try {
      final client = _client;
      if (client == null) {
        await _fixtureRevoke?.call(id);
      } else {
        await client.revokeCoordinatorPeerGrant(id);
      }
      _busy = false;
      notifyListeners();
      await load();
      return true;
    } catch (failure) {
      if (!_disposed) {
        _failure = describeFailure(failure);
        _busy = false;
        notifyListeners();
      }
      return false;
    }
  }

  /// A bridge that answers 404, 501 or 503 cannot serve the grants at all,
  /// which is a different thing from a failure this Studio cannot explain.
  bool _cannotServe(Object failure) {
    if (failure is! BridgeFailure) return false;
    final status = failure.status;
    return status == 404 || status == 501 || status == 503;
  }

  List<HostGrantRow> _sorted(List<HostGrantRow> rows) {
    final out = [...rows];
    out.sort((a, b) {
      final byOrigin = a.origin.toLowerCase().compareTo(
        b.origin.toLowerCase(),
      );
      if (byOrigin != 0) return byOrigin;
      final byProject = a.projectID.toLowerCase().compareTo(
        b.projectID.toLowerCase(),
      );
      if (byProject != 0) return byProject;
      // A standing grant is listed before a revoked one for the same pair.
      if (a.revoked != b.revoked) return a.revoked ? 1 : -1;
      return a.id.compareTo(b.id);
    });
    return out;
  }
}
