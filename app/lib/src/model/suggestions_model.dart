import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import '../client/transport.dart' show BridgeFailure;
import 'fleet_store.dart' show describeFailure;

export '../client/contract.g.dart'
    show
        SuggestionCitation,
        SuggestionEntry,
        SuggestionEvidence,
        SuggestionResult,
        SuggestionSource,
        SuggestionsResult;

/// The project's suggestions: pending suggestions to review, and resolved
/// history. It reloads after a committed mutation and keeps the previous
/// lists when an operation fails (ML-02).
///
/// Every async answer is applied only to the request generation and scope
/// that asked for it: a late answer, a superseded refresh or an answer from
/// another scope never changes what is shown. Freshness gates claims about
/// the linked memory and Undo; a citation read is on demand and never cached.
class SuggestionsModel extends ChangeNotifier {
  SuggestionsModel({required BridgeClient this.client, required this.project})
    : _fixture = false,
      _pending = const [],
      _resolved = const [];

  /// A model with no bridge, for the gallery and the screens the
  /// enforcement tests pump.
  SuggestionsModel.fixture(
    List<SuggestionEntry> pending,
    List<SuggestionEntry> resolved, {
    required this.project,
    String? error,
    bool fresh = true,
    bool loading = false,
    SuggestionEvidence? evidence,
    bool evidenceLoading = false,
    String? evidenceError,
    int? evidenceID,
    int? evidenceSourceIndex,
    int? evidenceCitationIndex,
  }) : client = null,
       _fixture = true,
       _loaded = true,
       _pending = List.unmodifiable(pending),
       _resolved = List.unmodifiable(resolved),
       // The named parameters are public; the fields they fill are private.
       // ignore: prefer_initializing_formals
       _error = error,
       // ignore: prefer_initializing_formals
       _fresh = fresh,
       // ignore: prefer_initializing_formals
       _loading = loading,
       // ignore: prefer_initializing_formals
       _evidence = evidence,
       // ignore: prefer_initializing_formals
       _evidenceLoading = evidenceLoading,
       // ignore: prefer_initializing_formals
       _evidenceError = evidenceError,
       // ignore: prefer_initializing_formals
       _evidenceID = evidenceID,
       // ignore: prefer_initializing_formals
       _evidenceSourceIndex = evidenceSourceIndex,
       // ignore: prefer_initializing_formals
       _evidenceCitationIndex = evidenceCitationIndex;

  final BridgeClient? client;

  /// The project whose suggestions these are.
  final String project;
  final bool _fixture;

  List<SuggestionEntry> _pending;
  List<SuggestionEntry> _resolved;
  bool _loading = false;
  bool _busy = false;
  bool _loaded = false;
  String? _error;
  bool _fresh = false;
  bool _disposed = false;

  /// Request generations: only the latest answer of the current scope lands.
  int _listGen = 0;
  int _scopeGen = 0;
  int _evidenceGen = 0;

  /// Ownership tokens for the flags a request sets. A request releases a flag
  /// only while it still owns it, and always releases it when its answer
  /// settles — even a superseded answer — so overlapping requests cannot leave
  /// a flag set forever.
  int _loadingGen = 0;
  int _busyGen = 0;

  SuggestionEvidence? _evidence;
  bool _evidenceLoading = false;
  String? _evidenceError;

  /// The exact citation the visible evidence belongs to.
  int? _evidenceID;
  int? _evidenceSourceIndex;
  int? _evidenceCitationIndex;

  /// The pending suggestions, in the order the bridge sent them.
  List<SuggestionEntry> get pending => _pending;

  /// The resolved history, pending rows excluded.
  List<SuggestionEntry> get resolved => _resolved;

  /// Whether the first read is in flight. A reload keeps the lists it has.
  bool get loading => _loading;

  /// Whether a mutation is in flight.
  bool get busy => _busy;

  /// Whether a read has answered.
  bool get loaded => _loaded;

  /// Whether the last list read can support a current-memory claim or Undo.
  bool get fresh => _fresh && !_loading;

  /// Why the last read or mutation failed, in plain words.
  String? get error => _error;

  /// Latest current-detail citation read, or null when none is displayable.
  SuggestionEvidence? get evidence => _evidence;

  /// Whether a current citation request is running.
  bool get evidenceLoading => _evidenceLoading;

  /// Current citation read failure, or null if there is none.
  String? get evidenceError => _evidenceError;

  /// Whether the current evidence or request belongs to this exact citation.
  bool citationActive(int id, int sourceIndex, int citationIndex) =>
      _evidenceID == id &&
      _evidenceSourceIndex == sourceIndex &&
      _evidenceCitationIndex == citationIndex;

  @override
  void notifyListeners() {
    if (_disposed) return;
    super.notifyListeners();
  }

  @override
  void dispose() {
    _disposed = true;
    _listGen++;
    _scopeGen++;
    _evidenceGen++;
    _loadingGen++;
    _busyGen++;
    super.dispose();
  }

  /// Reads the lists from the bridge, showing loading while the first read
  /// is in flight. A reload starts by giving up freshness and any visible
  /// source text, then applies only the answer of this request.
  Future<void> load() async {
    if (_fixture) {
      _loaded = true;
      _loading = false;
      notifyListeners();
      return;
    }
    final bridge = client;
    if (bridge == null) return;
    final scope = _scopeGen;
    final gen = ++_listGen;
    final loadingGen = ++_loadingGen;
    _loading = true;
    _fresh = false;
    _error = null;
    _dropCitation();
    notifyListeners();

    bool current() => !_disposed && scope == _scopeGen && gen == _listGen;

    try {
      final result = await bridge.suggestions(project: project);
      if (!current()) return;
      _pending = List.unmodifiable(result.pending);
      _resolved = List.unmodifiable(result.resolved);
      _loaded = true;
      _fresh = true;
    } catch (error) {
      if (!current()) return;
      final message = describeFailure(error);
      if (_isUnauthorized(error)) {
        _clearAfterUnauthorized(message);
        return;
      }
      _fresh = false;
      _error = message;
    } finally {
      // Release the loading flag whenever this request settles — even when a
      // later request (a mutation or another read) superseded it — so an
      // overlapping mutation cannot leave `loading` set forever.
      if (loadingGen == _loadingGen) {
        _loading = false;
        notifyListeners();
      }
    }
  }

  /// PATCH /api/library/suggestions/{id}: changes a pending suggestion's
  /// lesson and kind at the revision last read.
  Future<void> edit(
    SuggestionEntry entry, {
    required String lesson,
    required String kind,
  }) => _mutate(
    (b) => b.editSuggestion(
      project: project,
      id: entry.id,
      revision: entry.revision,
      lesson: lesson,
      kind: kind,
    ),
  );

  /// POST /api/library/suggestions/{id}/approve.
  Future<void> approve(SuggestionEntry entry) => _mutate(
    (b) => b.approveSuggestion(
      project: project,
      id: entry.id,
      revision: entry.revision,
    ),
  );

  /// POST /api/library/suggestions/{id}/dismiss.
  Future<void> dismiss(SuggestionEntry entry) => _mutate(
    (b) => b.dismissSuggestion(
      project: project,
      id: entry.id,
      revision: entry.revision,
    ),
  );

  /// POST /api/library/suggestions/{id}/undo.
  Future<void> undo(SuggestionEntry entry) =>
      _mutate((b) => b.undoSuggestion(project: project, id: entry.id));

  /// Reads a citation and applies it only to the current detail and scope.
  Future<void> openCitation(int id, int sourceIndex, int citationIndex) async {
    final bridge = client;
    final same = citationActive(id, sourceIndex, citationIndex);
    if (_fixture || bridge == null) {
      // In a fixture, opening the citation a seeded answer describes keeps
      // that answer (evidence, loading or error); any other citation has no
      // source to show.
      _evidenceID = id;
      _evidenceSourceIndex = sourceIndex;
      _evidenceCitationIndex = citationIndex;
      if (!same) {
        _evidence = const SuggestionEvidence(available: false);
        _evidenceError = null;
        _evidenceLoading = false;
      }
      notifyListeners();
      return;
    }
    final scope = _scopeGen;
    final gen = ++_evidenceGen;
    _evidence = null;
    _evidenceError = null;
    _evidenceID = id;
    _evidenceSourceIndex = sourceIndex;
    _evidenceCitationIndex = citationIndex;
    _evidenceLoading = true;
    notifyListeners();
    bool current() => !_disposed && scope == _scopeGen && gen == _evidenceGen;
    try {
      final result = await bridge.suggestionEvidence(
        project: project,
        id: id,
        sourceIndex: sourceIndex,
        citationIndex: citationIndex,
      );
      if (!current()) return;
      _evidence = result;
      _evidenceError = null;
    } catch (error) {
      if (!current()) return;
      final message = describeFailure(error);
      if (_isUnauthorized(error)) {
        _clearAfterUnauthorized(message);
        return;
      }
      _evidence = null;
      _evidenceError = message;
    }
    if (current()) {
      _evidenceLoading = false;
      notifyListeners();
    }
  }

  /// Invalidates outstanding evidence reads and removes visible source content.
  void closeCitation() {
    _dropCitation();
    notifyListeners();
  }

  /// Drops evidence and freshness; clears decisions as well when access is lost.
  void invalidate({required bool clearDecisions}) {
    _dropCitation();
    _fresh = false;
    // Withdrawing freshness also supersedes a list read already in flight: its
    // answer would otherwise re-assert the freshness this call withdrew.
    _listGen++;
    _loadingGen++;
    _loading = false;
    if (clearDecisions) {
      _scopeGen++;
      _busyGen++;
      _busy = false;
      _pending = const [];
      _resolved = const [];
      _loaded = false;
      _error = null;
    }
    notifyListeners();
  }

  void _dropCitation() {
    _evidenceGen++;
    _evidence = null;
    _evidenceLoading = false;
    _evidenceError = null;
    _evidenceID = null;
    _evidenceSourceIndex = null;
    _evidenceCitationIndex = null;
  }

  /// Clears every decision and any visible source after access is lost.
  void _clearAfterUnauthorized(String message) {
    _scopeGen++;
    _listGen++;
    _loadingGen++;
    _busyGen++;
    _dropCitation();
    _pending = const [];
    _resolved = const [];
    _loaded = false;
    _fresh = false;
    _busy = false;
    _loading = false;
    _error = message;
    notifyListeners();
  }

  /// Runs one mutation, then reloads to show the ledger's current state. A
  /// refusal is kept as feedback while the refresh runs and is never shown
  /// as success.
  Future<void> _mutate(
    Future<SuggestionResult> Function(BridgeClient) call,
  ) async {
    if (_busy || _fixture) return;
    final bridge = client;
    if (bridge == null) return;
    final scope = _scopeGen;
    final busyGen = ++_busyGen;
    // A mutation supersedes any list read already in flight: its pre-mutation
    // answer must not land, and it hands the loading flag over to this
    // request. The mutation's post-write reload claims the newest list
    // generation.
    _listGen++;
    _loadingGen++;
    _loading = false;
    _busy = true;
    _error = null;
    _fresh = false;
    _dropCitation();
    notifyListeners();
    bool alive() => !_disposed && scope == _scopeGen;
    try {
      String? refusal;
      try {
        await call(bridge);
      } catch (error) {
        if (!alive()) return;
        final message = describeFailure(error);
        if (_isUnauthorized(error)) {
          _clearAfterUnauthorized(message);
          return;
        }
        refusal = message;
        _fresh = false;
      }
      if (!alive()) return;

      final gen = ++_listGen;
      bool current() => alive() && gen == _listGen;
      try {
        final result = await bridge.suggestions(project: project);
        if (!current()) return;
        _pending = List.unmodifiable(result.pending);
        _resolved = List.unmodifiable(result.resolved);
        _loaded = true;
        _fresh = true;
        _error = refusal;
      } catch (error) {
        if (!current()) return;
        final message = describeFailure(error);
        if (_isUnauthorized(error)) {
          _clearAfterUnauthorized(message);
          return;
        }
        _fresh = false;
        _error = refusal ?? message;
      }
    } finally {
      // Release busy whenever this mutation settles — even when its reload was
      // superseded by a refresh — so a reconnect during the reload cannot
      // leave every action disabled forever.
      if (busyGen == _busyGen) {
        _busy = false;
        notifyListeners();
      }
    }
  }

  /// Whether the bridge's refusal was an authorization failure.
  static bool _isUnauthorized(Object error) =>
      error is BridgeFailure && (error.status == 401 || error.status == 403);
}
