import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import 'fleet_store.dart' show describeFailure;

export '../client/contract.g.dart'
    show
        SuggestionCitation,
        SuggestionEntry,
        SuggestionResult,
        SuggestionSource,
        SuggestionsResult;

/// The project's suggestions: pending suggestions to review, and resolved
/// history. It reloads after a committed mutation and keeps the previous
/// lists when an operation fails (ML-02).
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
  }) : client = null,
       _fixture = true,
       _loaded = true,
       _pending = List.unmodifiable(pending),
       _resolved = List.unmodifiable(resolved),
       // The named parameter is public; the field it fills is private.
       // ignore: prefer_initializing_formals
       _error = error;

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
  bool _disposed = false;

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

  /// Why the last read or mutation failed, in plain words.
  String? get error => _error;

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

  /// Reads the lists from the bridge, showing loading while the first read
  /// is in flight. A failed read keeps the previous lists and sets [error].
  Future<void> load() async {
    if (_loading) return;
    _loading = true;
    _error = null;
    notifyListeners();
    try {
      if (_fixture) {
        _loaded = true;
      } else {
        await _reload();
      }
    } catch (error) {
      _error = describeFailure(error);
    } finally {
      _loading = false;
      notifyListeners();
    }
  }

  /// PATCH /api/library/suggestions/{id}: changes a pending suggestion's
  /// lesson and kind at the revision last read.
  Future<void> edit(
    SuggestionEntry entry, {
    required String lesson,
    required String kind,
  }) => _mutate(
    () => client!.editSuggestion(
      project: project,
      id: entry.id,
      revision: entry.revision,
      lesson: lesson,
      kind: kind,
    ),
  );

  /// POST /api/library/suggestions/{id}/approve.
  Future<void> approve(SuggestionEntry entry) => _mutate(
    () => client!.approveSuggestion(
      project: project,
      id: entry.id,
      revision: entry.revision,
    ),
  );

  /// POST /api/library/suggestions/{id}/dismiss.
  Future<void> dismiss(SuggestionEntry entry) => _mutate(
    () => client!.dismissSuggestion(
      project: project,
      id: entry.id,
      revision: entry.revision,
    ),
  );

  /// POST /api/library/suggestions/{id}/undo.
  Future<void> undo(SuggestionEntry entry) =>
      _mutate(() => client!.undoSuggestion(project: project, id: entry.id));

  Future<void> _reload() async {
    final result = await client!.suggestions(project: project);
    _pending = List.unmodifiable(result.pending);
    _resolved = List.unmodifiable(result.resolved);
    _loaded = true;
  }

  /// Runs one mutation, reloads on success, and keeps the previous lists
  /// when it fails.
  Future<void> _mutate(Future<SuggestionResult> Function() call) async {
    if (_busy) return;
    _busy = true;
    _error = null;
    notifyListeners();
    try {
      if (!_fixture) await call();
    } catch (error) {
      _error = describeFailure(error);
      _busy = false;
      notifyListeners();
      return;
    }
    try {
      if (!_fixture) await _reload();
    } catch (error) {
      _error = describeFailure(error);
    } finally {
      _busy = false;
      notifyListeners();
    }
  }
}
