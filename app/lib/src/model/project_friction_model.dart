import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import '../client/transport.dart';
import 'fleet_store.dart' show describeFailure;

/// The friction wire types the project view draws, re-exported here so `ui/`
/// reads `model/` and never reaches into `client/` (test/boundary_test.dart).
export '../client/contract.g.dart'
    show FrictionBucket, FrictionExcerpt, FrictionRef, FrictionReview;

/// The kinds of failure a project friction read can answer, classified from
/// the bridge's status and code rather than from its prose.
enum _FrictionFailureKind {
  accessDenied,
  capabilityUnavailable,
  sourceUnavailable,
  disconnected,
  retryable,
}

_FrictionFailureKind _classifyFailure(Object error) {
  if (error is BridgeUnreachable) return _FrictionFailureKind.disconnected;
  if (error is BridgeFailure) {
    if (error.status == 401 || error.status == 403) {
      return _FrictionFailureKind.accessDenied;
    }
    if (error.code == 'access_denied') return _FrictionFailureKind.accessDenied;
    if (error.code == 'source_unavailable') {
      return _FrictionFailureKind.sourceUnavailable;
    }
    if (error.status == 501 || error.code == 'unavailable') {
      return _FrictionFailureKind.capabilityUnavailable;
    }
    // An uncoded 404 is a host whose route does not exist (an older daemon, or
    // a bridge that is not a daemon): the capability is missing there.
    if (error.status == 404) return _FrictionFailureKind.capabilityUnavailable;
  }
  return _FrictionFailureKind.retryable;
}

/// A fixture seed for [ProjectFrictionModel.fixture]: the screen registry
/// pumps each state without a bridge.
@immutable
class ProjectFrictionSeed {
  const ProjectFrictionSeed({
    this.review,
    this.started = false,
    this.loadingReview = false,
    this.reviewFailure,
    this.accessDenied = false,
    this.featureUnavailable = false,
    this.disconnected = false,
    this.detail,
    this.detailRef,
    this.loadingDetail = false,
    this.detailFailure,
    this.sourceUnavailable = false,
  });

  final FrictionReview? review;
  final bool started;
  final bool loadingReview;
  final String? reviewFailure;
  final bool accessDenied;
  final bool featureUnavailable;
  final bool disconnected;
  final FrictionExcerpt? detail;
  final FrictionRef? detailRef;
  final bool loadingDetail;
  final String? detailFailure;
  final bool sourceUnavailable;
}

/// Owns one host/project's harness friction review and open example.
///
/// Every review and example read is tagged with both the model's scope
/// generation and its own request generation, so a reply from a superseded
/// review, a closed detail, a disconnect or a prior scope never restores
/// evidence. Excerpts are never cached: closing or refreshing drops them, and
/// reopening always reads the exact saved revision again.
class ProjectFrictionModel extends ChangeNotifier {
  ProjectFrictionModel({required this.client, required this.project});

  /// A model seeded with [seed] for the screen registry and widget tests: no
  /// bridge is called and no review starts itself.
  factory ProjectFrictionModel.fixture({
    required String project,
    ProjectFrictionSeed seed = const ProjectFrictionSeed(),
  }) {
    final model = ProjectFrictionModel(
      client: BridgeClient(const _FrictionInertTransport()),
      project: project,
    );
    model._fixture = true;
    model._applySeed(seed);
    return model;
  }

  /// The client for the host this review is bound to.
  final BridgeClient client;

  /// The project root this review is bound to.
  final String project;

  bool _fixture = false;
  FrictionReview? _review;
  bool _started = false;
  bool _loadingReview = false;
  String? _reviewFailure;
  bool _accessDenied = false;
  bool _featureUnavailable = false;
  bool _disconnected = false;
  FrictionExcerpt? _detail;
  FrictionRef? _detailRef;
  bool _loadingDetail = false;
  String? _detailFailure;
  bool _sourceUnavailable = false;
  bool _disposed = false;
  int _scopeGen = 0;
  int _reviewGen = 0;
  int _detailGen = 0;

  /// The last successful review, or null before one succeeds in this scope.
  FrictionReview? get review => _review;

  /// Whether a review has been started in this scope.
  bool get started => _started;

  bool get loadingReview => _loadingReview;

  /// Why the last review failed, in the bridge's words.
  String? get reviewFailure => _reviewFailure;

  /// The project's friction review authorization was lost: the view is
  /// cleared.
  bool get accessDenied => _accessDenied;

  /// The connected host does not serve project friction review.
  bool get featureUnavailable => _featureUnavailable;

  /// The connection dropped: all displayed evidence is hidden until a fresh
  /// review succeeds.
  bool get disconnected => _disconnected;

  /// The opened example excerpt, or null when none is open.
  FrictionExcerpt? get detail => _detail;

  /// The ref the open detail was opened for.
  FrictionRef? get detailRef => _detailRef;

  bool get loadingDetail => _loadingDetail;

  /// Why an example read failed without confirming the source is gone.
  String? get detailFailure => _detailFailure;

  /// The exact source no longer verifies: no cached text is shown.
  bool get sourceUnavailable => _sourceUnavailable;

  /// Runs a fresh review, clearing the previous summary and excerpt.
  Future<void> refresh() async {
    if (_disposed || _fixture) return;
    final scopeGen = _scopeGen;
    _reviewGen++;
    final gen = _reviewGen;
    // A refresh closes any open detail and invalidates its pending read.
    _detailGen++;
    _resetDetail();
    _loadingDetail = false;
    _started = true;
    _loadingReview = true;
    _review = null;
    _reviewFailure = null;
    _accessDenied = false;
    _featureUnavailable = false;
    _disconnected = false;
    notifyListeners();
    try {
      final res = await client.projectFriction(project: project);
      if (_disposed || scopeGen != _scopeGen || gen != _reviewGen) return;
      _loadingReview = false;
      _review = res;
      notifyListeners();
    } catch (error) {
      if (_disposed || scopeGen != _scopeGen || gen != _reviewGen) return;
      _loadingReview = false;
      switch (_classifyFailure(error)) {
        case _FrictionFailureKind.accessDenied:
          _clearAccessDenied();
        case _FrictionFailureKind.capabilityUnavailable:
          _clearCapabilityUnavailable();
        case _FrictionFailureKind.disconnected:
          _clearDisconnected();
        case _FrictionFailureKind.sourceUnavailable:
        case _FrictionFailureKind.retryable:
          _review = null;
          _reviewFailure = describeFailure(error);
          _resetDetail();
      }
      notifyListeners();
    }
  }

  /// Opens a selected example without caching old excerpt text.
  Future<void> inspect(FrictionRef ref) async {
    if (_disposed || _fixture) return;
    final scopeGen = _scopeGen;
    _detailGen++;
    final gen = _detailGen;
    _loadingDetail = true;
    _detail = null;
    _detailRef = ref;
    _detailFailure = null;
    _sourceUnavailable = false;
    notifyListeners();
    try {
      final res = await client.projectFrictionExample(
        project: project,
        ref: ref,
      );
      if (_disposed || scopeGen != _scopeGen || gen != _detailGen) return;
      _loadingDetail = false;
      if (!res.available) {
        _detail = null;
        _sourceUnavailable = true;
      } else {
        _detail = res;
      }
      notifyListeners();
    } catch (error) {
      if (_disposed || scopeGen != _scopeGen || gen != _detailGen) return;
      _loadingDetail = false;
      switch (_classifyFailure(error)) {
        case _FrictionFailureKind.accessDenied:
          _clearAccessDenied();
        case _FrictionFailureKind.capabilityUnavailable:
          _clearCapabilityUnavailable();
        case _FrictionFailureKind.disconnected:
          _clearDisconnected();
        case _FrictionFailureKind.sourceUnavailable:
          _resetDetail();
          _sourceUnavailable = true;
        case _FrictionFailureKind.retryable:
          _detailFailure = describeFailure(error);
      }
      notifyListeners();
    }
  }

  /// Removes excerpt text and invalidates outstanding example reads.
  void closeDetail() {
    _detailGen++;
    _resetDetail();
    _loadingDetail = false;
    if (_disposed) return;
    notifyListeners();
  }

  /// Clears all displayed evidence until another review succeeds.
  void disconnect() {
    _scopeGen++;
    _reviewGen++;
    _detailGen++;
    _clearDisconnected();
    if (_disposed) return;
    notifyListeners();
  }

  void _clearAccessDenied() {
    _scopeGen++;
    _reviewGen++;
    _detailGen++;
    _accessDenied = true;
    _clearEvidence();
  }

  void _clearCapabilityUnavailable() {
    _scopeGen++;
    _reviewGen++;
    _detailGen++;
    _featureUnavailable = true;
    _clearEvidence();
  }

  void _clearDisconnected() {
    _disconnected = true;
    _clearEvidence();
  }

  /// Clears every displayed result and detail, keeping only the flags that
  /// name why the view emptied.
  void _clearEvidence() {
    _review = null;
    _loadingReview = false;
    _reviewFailure = null;
    _resetDetail();
    _loadingDetail = false;
  }

  void _resetDetail() {
    _detail = null;
    _detailRef = null;
    _detailFailure = null;
    _sourceUnavailable = false;
  }

  void _applySeed(ProjectFrictionSeed seed) {
    _review = seed.review;
    _started = seed.started;
    _loadingReview = seed.loadingReview;
    _reviewFailure = seed.reviewFailure;
    _accessDenied = seed.accessDenied;
    _featureUnavailable = seed.featureUnavailable;
    _disconnected = seed.disconnected;
    _detail = seed.detail;
    _detailRef = seed.detailRef;
    _loadingDetail = seed.loadingDetail;
    _detailFailure = seed.detailFailure;
    _sourceUnavailable = seed.sourceUnavailable;
  }

  @override
  void dispose() {
    _disposed = true;
    _scopeGen++;
    _reviewGen++;
    _detailGen++;
    super.dispose();
  }
}

/// The transport a fixture model never reaches: every call fails loudly if a
/// test ever lets a seeded screen make one.
class _FrictionInertTransport implements Transport {
  const _FrictionInertTransport();

  @override
  Future<Response> send(Request request) => throw StateError(
    'a fixture ProjectFrictionModel does not call the bridge',
  );

  @override
  Stream<String> lines(Request request) =>
      throw StateError('a fixture ProjectFrictionModel opens no stream');
}
