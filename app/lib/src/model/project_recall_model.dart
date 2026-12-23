import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import '../client/transport.dart';
import 'fleet_store.dart' show describeFailure;

/// The recall wire types the project view draws, re-exported here so `ui/`
/// reads `model/` and never reaches into `client/` (test/boundary_test.dart).
export '../client/contract.g.dart'
    show
        RecallContextResponse,
        RecallHit,
        RecallRef,
        RecallResponse,
        RecallSnippet,
        RecallTurn;

/// The kinds of failure a project Recall read can answer, classified from the
/// bridge's status and code rather than from its prose.
enum _RecallFailureKind {
  accessDenied,
  capabilityUnavailable,
  sourceUnavailable,
  disconnected,
  retryable,
}

_RecallFailureKind _classifyFailure(Object error) {
  if (error is BridgeUnreachable) return _RecallFailureKind.disconnected;
  if (error is BridgeFailure) {
    if (error.status == 401 || error.status == 403) {
      return _RecallFailureKind.accessDenied;
    }
    if (error.code == 'access_denied') return _RecallFailureKind.accessDenied;
    if (error.code == 'source_unavailable') {
      return _RecallFailureKind.sourceUnavailable;
    }
    if (error.status == 501 || error.code == 'unavailable') {
      return _RecallFailureKind.capabilityUnavailable;
    }
    // An uncoded 404 is a host whose route does not exist (an older daemon, or
    // a bridge that is not a daemon): the capability is missing there, not the
    // turn. Only the coded answer above may claim a source is gone.
    if (error.status == 404) return _RecallFailureKind.capabilityUnavailable;
  }
  return _RecallFailureKind.retryable;
}

/// A fixture seed for [ProjectRecallModel.fixture]: the screen registry pumps
/// each state without a bridge.
@immutable
class ProjectRecallSeed {
  const ProjectRecallSeed({
    this.submitted = '',
    this.hits = const [],
    this.unavailable = const [],
    this.nextCursor,
    this.searched = false,
    this.loadingInitial = false,
    this.loadingPage = false,
    this.loadingDetail = false,
    this.searchFailure,
    this.pageFailure,
    this.detail,
    this.detailRef,
    this.detailFailure,
    this.sourceUnavailable = false,
    this.accessDenied = false,
    this.featureUnavailable = false,
    this.disconnected = false,
  });

  final String submitted;
  final List<RecallHit> hits;
  final List<String> unavailable;
  final String? nextCursor;
  final bool searched;
  final bool loadingInitial;
  final bool loadingPage;
  final bool loadingDetail;
  final String? searchFailure;
  final String? pageFailure;
  final RecallContextResponse? detail;
  final RecallRef? detailRef;
  final String? detailFailure;
  final bool sourceUnavailable;
  final bool accessDenied;
  final bool featureUnavailable;
  final bool disconnected;
}

/// Owns one host/project search; dispose invalidates all results and pending
/// reads.
///
/// Every read belongs to the scope the model was built for. Query and detail
/// generations reject replies from a superseded search, a closed detail or a
/// disposed model, so stale answers never restore snippets or text.
class ProjectRecallModel extends ChangeNotifier {
  ProjectRecallModel({required this.client, required this.project});

  /// A model seeded with [seed] for the screen registry and widget tests: no
  /// bridge is called and no scope can change.
  factory ProjectRecallModel.fixture({
    required String project,
    ProjectRecallSeed seed = const ProjectRecallSeed(),
  }) {
    final model = ProjectRecallModel(
      client: BridgeClient(const _InertTransport()),
      project: project,
    );
    model._applySeed(seed);
    return model;
  }

  /// The client for the host this search is bound to.
  final BridgeClient client;

  /// The project root this search is bound to.
  final String project;

  String _submitted = '';
  List<RecallHit> _hits = const [];
  List<String> _unavailable = const [];
  String? _nextCursor;
  bool _searched = false;
  bool _loadingInitial = false;
  bool _loadingPage = false;
  bool _loadingDetail = false;
  String? _searchFailure;
  String? _pageFailure;
  RecallContextResponse? _detail;
  RecallRef? _detailRef;
  String? _detailFailure;
  Future<void> Function()? _detailRetry;
  bool _sourceUnavailable = false;
  bool _accessDenied = false;
  bool _featureUnavailable = false;
  bool _disconnected = false;
  bool _disposed = false;
  int _queryGen = 0;
  int _detailGen = 0;

  /// The phrase last submitted, trimmed. Kept through a disconnect so Retry
  /// can run a fresh search on the same host.
  String get submitted => _submitted;

  /// The hits loaded for the current search, in the bridge's order.
  List<RecallHit> get hits => _hits;

  /// The corpora the last search could not read ("live", "archived").
  List<String> get unavailable => _unavailable;

  /// The scoped cursor for the next page, or null when the list is complete.
  String? get nextCursor => _nextCursor;

  /// Whether the current search completed successfully at least once.
  bool get searched => _searched;

  bool get loadingInitial => _loadingInitial;
  bool get loadingPage => _loadingPage;
  bool get loadingDetail => _loadingDetail;

  /// Why the initial search failed, in the bridge's words.
  String? get searchFailure => _searchFailure;

  /// Why the next page failed; earlier pages stay shown.
  String? get pageFailure => _pageFailure;

  /// The inspected turn and its bounded neighbours, or null when closed.
  RecallContextResponse? get detail => _detail;

  /// The ref the open detail was opened for.
  RecallRef? get detailRef => _detailRef;

  /// Why a detail read failed without saying the source is gone.
  String? get detailFailure => _detailFailure;

  /// The exact source no longer resolves: the affected snippet was removed
  /// and there is no cached text to show.
  bool get sourceUnavailable => _sourceUnavailable;

  /// The project's recall authorization was lost: the view is cleared.
  bool get accessDenied => _accessDenied;

  /// The connected host does not serve project Recall.
  bool get featureUnavailable => _featureUnavailable;

  /// The connection dropped: only the submitted phrase remains for Retry.
  bool get disconnected => _disconnected;

  /// True when a complete successful search returned no hits and no corpus
  /// was unavailable.
  bool get completeEmpty =>
      _searched &&
      _hits.isEmpty &&
      _unavailable.isEmpty &&
      !_sourceUnavailable &&
      _searchFailure == null &&
      !_accessDenied &&
      !_featureUnavailable &&
      !_disconnected;

  /// Submits a new nonblank phrase or does nothing for whitespace.
  Future<void> search(String phrase) async {
    if (_disposed) return;
    final trimmed = phrase.trim();
    if (trimmed.isEmpty) return;
    _submitted = trimmed;
    _queryGen++;
    final gen = _queryGen;
    _detailGen++;
    _resetDetail();
    _hits = const [];
    _unavailable = const [];
    _nextCursor = null;
    _searched = false;
    _searchFailure = null;
    _pageFailure = null;
    _loadingInitial = true;
    _loadingPage = false;
    _loadingDetail = false;
    _sourceUnavailable = false;
    _disconnected = false;
    _accessDenied = false;
    _featureUnavailable = false;
    notifyListeners();
    try {
      final res = await client.searchProjectRecall(
        project: project,
        query: trimmed,
      );
      if (_disposed || gen != _queryGen) return;
      _loadingInitial = false;
      _searched = true;
      _hits = List.unmodifiable(res.hits ?? const <RecallHit>[]);
      _unavailable = List.unmodifiable(res.unavailable ?? const <String>[]);
      _nextCursor = res.nextCursor;
      notifyListeners();
    } catch (error) {
      if (_disposed || gen != _queryGen) return;
      _loadingInitial = false;
      switch (_classifyFailure(error)) {
        case _RecallFailureKind.accessDenied:
          _clearAccessDenied();
        case _RecallFailureKind.capabilityUnavailable:
          _clearCapabilityUnavailable();
        case _RecallFailureKind.disconnected:
          _clearDisconnected();
        case _RecallFailureKind.sourceUnavailable:
        case _RecallFailureKind.retryable:
          _searchFailure = describeFailure(error);
          _searched = false;
          _hits = const [];
          _unavailable = const [];
          _nextCursor = null;
          _resetDetail();
      }
      notifyListeners();
    }
  }

  /// Reads the next page; preserves earlier pages on recoverable failure.
  Future<void> nextPage() async {
    if (_disposed) return;
    final cursor = _nextCursor;
    final phrase = _submitted;
    if (cursor == null ||
        cursor.isEmpty ||
        phrase.isEmpty ||
        _loadingPage ||
        _loadingInitial) {
      return;
    }
    final gen = _queryGen;
    _loadingPage = true;
    _pageFailure = null;
    notifyListeners();
    try {
      final res = await client.searchProjectRecall(
        project: project,
        query: phrase,
        cursor: cursor,
      );
      if (_disposed || gen != _queryGen) return;
      _loadingPage = false;
      _searched = true;
      _hits = List.unmodifiable([
        ..._hits,
        ...(res.hits ?? const <RecallHit>[]),
      ]);
      _unavailable = List.unmodifiable({
        ..._unavailable,
        ...(res.unavailable ?? const <String>[]),
      });
      _nextCursor = res.nextCursor;
      notifyListeners();
    } catch (error) {
      if (_disposed || gen != _queryGen) return;
      _loadingPage = false;
      switch (_classifyFailure(error)) {
        case _RecallFailureKind.accessDenied:
          _clearAccessDenied();
        case _RecallFailureKind.capabilityUnavailable:
          _clearCapabilityUnavailable();
        case _RecallFailureKind.disconnected:
          _clearDisconnected();
        case _RecallFailureKind.sourceUnavailable:
        case _RecallFailureKind.retryable:
          // Earlier pages stay; the list is not at its end.
          _pageFailure = describeFailure(error);
      }
      notifyListeners();
    }
  }

  /// Reads a result by exact ref; unavailable clears its displayed snippet.
  Future<void> inspect(RecallRef ref) async {
    if (_disposed) return;
    _detailGen++;
    final gen = _detailGen;
    _loadingDetail = true;
    _detail = null;
    _detailRef = ref;
    _detailFailure = null;
    _sourceUnavailable = false;
    _detailRetry = () => inspect(ref);
    notifyListeners();
    try {
      final res = await client.projectRecallContext(project: project, ref: ref);
      if (_disposed || gen != _detailGen) return;
      _loadingDetail = false;
      _detail = res;
      notifyListeners();
    } catch (error) {
      _applyDetailError(error, gen, ref);
    }
  }

  /// Expands current detail on the requested side; no detail means no request.
  Future<void> expand(String direction) async {
    if (_disposed) return;
    final current = _detail;
    if (current == null) return;
    if (direction != 'before' && direction != 'after') return;
    final turns = current.turns ?? const <RecallTurn>[];
    if (turns.isEmpty) return;
    final original = _detailRef ?? current.ref;
    final edge = direction == 'before' ? turns.first.ref : turns.last.ref;
    _detailGen++;
    final gen = _detailGen;
    _loadingDetail = true;
    _detailFailure = null;
    _detailRetry = () => expand(direction);
    notifyListeners();
    try {
      final res = await client.projectRecallContext(
        project: project,
        ref: original,
        edge: edge,
        loadMore: direction,
      );
      if (_disposed || gen != _detailGen) return;
      _loadingDetail = false;
      final shown = _detail;
      if (shown == null) return;
      final shownTurns = shown.turns ?? const <RecallTurn>[];
      final added = res.turns ?? const <RecallTurn>[];
      _detail = RecallContextResponse(
        ref: shown.ref,
        turns: List.unmodifiable(
          direction == 'before'
              ? [...added, ...shownTurns]
              : [...shownTurns, ...added],
        ),
        moreBefore: res.moreBefore,
        moreAfter: res.moreAfter,
      );
      notifyListeners();
    } catch (error) {
      _applyDetailError(error, gen, original);
    }
  }

  /// Retries the last detail read after a retryable failure.
  Future<void> retryDetail() async {
    if (_disposed) return;
    final op = _detailRetry;
    if (op == null) return;
    await op();
  }

  /// Closes detail and invalidates its in-flight reads.
  void closeDetail() {
    _detailGen++;
    _resetDetail();
    _loadingDetail = false;
    if (_disposed) return;
    notifyListeners();
  }

  /// Hides text and invalidates pending work, retaining only the submitted
  /// phrase.
  void disconnect() {
    _queryGen++;
    _detailGen++;
    _clearDisconnected();
    if (_disposed) return;
    notifyListeners();
  }

  /// Retries the submitted query from page one or does nothing without a
  /// query.
  Future<void> retry() async {
    if (_disposed) return;
    final phrase = _submitted.trim();
    if (phrase.isEmpty) return;
    await search(phrase);
  }

  void _applyDetailError(Object error, int gen, RecallRef ref) {
    if (_disposed || gen != _detailGen) return;
    _loadingDetail = false;
    switch (_classifyFailure(error)) {
      case _RecallFailureKind.accessDenied:
        _clearAccessDenied();
      case _RecallFailureKind.capabilityUnavailable:
        _clearCapabilityUnavailable();
      case _RecallFailureKind.disconnected:
        _clearDisconnected();
      case _RecallFailureKind.sourceUnavailable:
        _hits = List.unmodifiable([
          for (final hit in _hits)
            if (!_sameRef(hit.ref, ref)) hit,
        ]);
        _resetDetail();
        _sourceUnavailable = true;
      case _RecallFailureKind.retryable:
        _detailFailure = describeFailure(error);
    }
    notifyListeners();
  }

  void _clearAccessDenied() {
    _queryGen++;
    _detailGen++;
    _accessDenied = true;
    _submitted = '';
    _clearScopeText();
  }

  void _clearCapabilityUnavailable() {
    _queryGen++;
    _detailGen++;
    _featureUnavailable = true;
    _submitted = '';
    _clearScopeText();
  }

  void _clearDisconnected() {
    _queryGen++;
    _detailGen++;
    _disconnected = true;
    _hits = const [];
    _unavailable = const [];
    _nextCursor = null;
    _searched = false;
    _searchFailure = null;
    _pageFailure = null;
    _sourceUnavailable = false;
    _loadingInitial = false;
    _loadingPage = false;
    _loadingDetail = false;
    _resetDetail();
  }

  /// Clears every displayed result and detail, keeping only the flags that
  /// name why the view emptied.
  void _clearScopeText() {
    _hits = const [];
    _unavailable = const [];
    _nextCursor = null;
    _searched = false;
    _searchFailure = null;
    _pageFailure = null;
    _sourceUnavailable = false;
    _loadingInitial = false;
    _loadingPage = false;
    _loadingDetail = false;
    _resetDetail();
  }

  void _resetDetail() {
    _detail = null;
    _detailRef = null;
    _detailFailure = null;
    _detailRetry = null;
  }

  void _applySeed(ProjectRecallSeed seed) {
    _submitted = seed.submitted;
    _hits = List.unmodifiable(seed.hits);
    _unavailable = List.unmodifiable(seed.unavailable);
    _nextCursor = seed.nextCursor;
    _searched = seed.searched;
    _loadingInitial = seed.loadingInitial;
    _loadingPage = seed.loadingPage;
    _loadingDetail = seed.loadingDetail;
    _searchFailure = seed.searchFailure;
    _pageFailure = seed.pageFailure;
    _detail = seed.detail;
    _detailRef = seed.detailRef;
    _detailFailure = seed.detailFailure;
    _sourceUnavailable = seed.sourceUnavailable;
    _accessDenied = seed.accessDenied;
    _featureUnavailable = seed.featureUnavailable;
    _disconnected = seed.disconnected;
  }

  static bool _sameRef(RecallRef a, RecallRef b) =>
      a.sessionID == b.sessionID &&
      a.generationID == b.generationID &&
      a.generationSeq == b.generationSeq &&
      a.turnSeq == b.turnSeq &&
      a.messageID == b.messageID &&
      a.role == b.role &&
      a.live == b.live;

  @override
  void dispose() {
    _disposed = true;
    _queryGen++;
    _detailGen++;
    super.dispose();
  }
}

/// The transport a fixture model never reaches: every call fails loudly if a
/// test ever lets a seeded screen make one.
class _InertTransport implements Transport {
  const _InertTransport();

  @override
  Future<Response> send(Request request) =>
      throw StateError('a fixture ProjectRecallModel does not call the bridge');

  @override
  Stream<String> lines(Request request) =>
      throw StateError('a fixture ProjectRecallModel opens no stream');
}
