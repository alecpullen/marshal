import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import '../client/transport.dart' show BridgeFailure;
import 'fleet_store.dart' show describeFailure;

// The routes are named for what they do and their fields stay private, so the
// parameters cannot be initializing formals: Dart has no private named
// parameter.
// ignore_for_file: prefer_initializing_formals

// The removal's own types reach the sheet through the model, so `ui/` reads
// `model/` and never `client/` (test/boundary_test.dart).
export '../client/contract.g.dart'
    show
        ProjectRemoval,
        ProjectRemovalItem,
        ProjectRemovalRepo,
        ProjectStatus,
        RemoveProjectRequest;

/// Where a project's removal is on its way to being.
enum RemoveProjectState {
  /// What removing it would do is being read.
  loading,

  /// The read failed, so nothing can be offered.
  unread,

  /// What it would do is known and nothing blocks it.
  ready,

  /// Unfinished work items block the removal.
  blocked,

  /// The removal is being sent.
  removing,

  /// The host refused the removal, for a reason not about open work.
  failed,

  /// The project is gone from this Studio.
  removed,
}

/// What a project's removal reads and does, so a test or the screen registry
/// can seed one without a bridge.
typedef ProjectRemovalRead = Future<ProjectRemoval> Function(String root);
typedef ProjectRemovalWrite = Future<List<ProjectStatus>> Function(
  RemoveProjectRequest request,
);

/// One project's removal: what it would do, and doing it
/// (docs/remove-project/feature-spec.md).
///
/// [load] reads what removing the project would do. Unfinished work puts the
/// model in [RemoveProjectState.blocked] and a failed read in
/// [RemoveProjectState.unread]. [remove] sends the removal once; a second call
/// while one is on its way does nothing. A 409 carries a fresh [ProjectRemoval]
/// in its body, which the model takes and shows as [RemoveProjectState.blocked]
/// once more.
class RemoveProjectModel extends ChangeNotifier {
  RemoveProjectModel({
    required this.root,
    required ProjectRemovalRead read,
    required ProjectRemovalWrite remove,
  }) : _read = read,
       _remove = remove;

  /// The model for one project over a bridge client.
  factory RemoveProjectModel.forClient(
    BridgeClient client, {
    required String root,
  }) => RemoveProjectModel(
    root: root,
    read: client.projectRemoval,
    remove: client.removeProject,
  );

  /// A model in [state] for the screen registry and widget tests: no bridge is
  /// called and nothing starts itself.
  factory RemoveProjectModel.fixture({
    String root = '/home/u/kardexis',
    RemoveProjectState state = RemoveProjectState.ready,
    ProjectRemoval? removal,
    String? failure,
    bool disconnect = false,
  }) {
    final model = RemoveProjectModel(
      root: root,
      read: (_) async => removal ?? removalFixture(root: root),
      remove: (_) async => const [],
    );
    model._state = state;
    model._removal = removal ?? removalFixture(root: root);
    model._failure = failure;
    model._disconnect = disconnect;
    return model;
  }

  /// The project folder whose removal this is.
  final String root;

  final ProjectRemovalRead _read;
  final ProjectRemovalWrite _remove;

  RemoveProjectState _state = RemoveProjectState.loading;
  ProjectRemoval? _removal;
  bool _disconnect = false;
  String? _failure;
  bool _disposed = false;

  RemoveProjectState get state => _state;

  /// What removing the project would do, once it has been read.
  ProjectRemoval? get removal => _removal;

  /// Whether its repository is disconnected too; false until chosen.
  bool get disconnect => _disconnect;

  set disconnect(bool value) {
    if (_disconnect == value) return;
    _disconnect = value;
    _notify();
  }

  /// Why the last try failed, in words a person can read.
  String? get failure => _failure;

  /// Reads what removing the project would do. Open work blocks it; a read
  /// that fails leaves it unread.
  Future<void> load() async {
    if (_state == RemoveProjectState.removing) return;
    _state = RemoveProjectState.loading;
    _failure = null;
    _notify();
    try {
      final removal = await _read(root);
      if (_disposed) return;
      _removal = removal;
      _state = removal.openItems.isEmpty
          ? RemoveProjectState.ready
          : RemoveProjectState.blocked;
    } catch (error) {
      if (_disposed) return;
      _state = RemoveProjectState.unread;
      _failure = describeFailure(error);
    }
    _notify();
  }

  /// Sends the removal. A call while one is on its way does nothing; a
  /// refusal for open work keeps the fresh list the host sent and goes back to
  /// blocked, while any other refusal is a failure with the choice kept.
  Future<void> remove() async {
    if (_state == RemoveProjectState.removing) return;
    if (_state != RemoveProjectState.ready &&
        _state != RemoveProjectState.failed) {
      return;
    }
    _state = RemoveProjectState.removing;
    _failure = null;
    _notify();
    try {
      await _remove(
        RemoveProjectRequest(root: root, disconnect: _disconnect ? true : null),
      );
      if (_disposed) return;
      _state = RemoveProjectState.removed;
    } on BridgeFailure catch (error) {
      if (_disposed) return;
      // A 409 names the open work that blocked it. The body is decoded
      // defensively: a partial or reshaped `removal` (a host on another
      // version) must still end in `blocked` or `failed`, never leave the
      // sheet stuck on "Removing…".
      ProjectRemoval? fresh;
      final raw = error.body?['removal'];
      if (error.status == 409 && raw is Map<String, dynamic>) {
        try {
          fresh = ProjectRemoval.fromJson(raw);
        } catch (_) {
          fresh = null;
        }
      }
      if (fresh != null) {
        _removal = fresh;
        _state = RemoveProjectState.blocked;
        _failure = null;
      } else {
        _state = RemoveProjectState.failed;
        _failure = describeFailure(error);
      }
    } catch (error) {
      if (_disposed) return;
      _state = RemoveProjectState.failed;
      _failure = describeFailure(error);
    }
    _notify();
  }

  void _notify() {
    if (!_disposed) notifyListeners();
  }

  @override
  void dispose() {
    _disposed = true;
    super.dispose();
  }
}

/// A removal fixture: finished work, threads and an idle agent, with one
/// repository to disconnect and no open work.
ProjectRemoval removalFixture({
  String root = '/home/u/kardexis',
  List<ProjectRemovalItem> openItems = const [],
  List<String> agents = const ['hello claude'],
  int finishedItems = 4,
  int threads = 1,
  bool accessEnds = false,
  List<ProjectRemovalRepo> repos = const [
    ProjectRemovalRepo(
      id: 'repo-1',
      url: 'https://github.com/kardexis-collective/kardexis',
      hasToken: true,
    ),
  ],
}) => ProjectRemoval(
  root: root,
  openItems: openItems,
  agents: agents,
  finishedItems: finishedItems,
  threads: threads,
  accessEnds: accessEnds,
  repos: repos,
);
