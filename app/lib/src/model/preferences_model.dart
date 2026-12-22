import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import '../client/transport.dart' show BridgeFailure;
import 'fleet_store.dart' show describeFailure;

export '../client/contract.g.dart'
    show
        PreferenceCitation,
        PreferenceEntry,
        PreferenceMutationResult,
        PreferenceSource,
        PreferencesResult;

/// The host-local personal preferences (ML-03): pending proposals, active
/// preferences and resolved history. It reloads after a committed mutation and
/// keeps the previous list when a read or mutation fails.
class PreferencesModel extends ChangeNotifier {
  PreferencesModel({required BridgeClient this.client, this.project = ''})
    : suggestionId = null,
      _fixture = false;

  /// A model with no bridge, for the gallery and the state fixtures.
  PreferencesModel.fixture(
    List<PreferenceEntry> entries, {
    this.project = '',
    this.suggestionId,
    String? unavailable,
    String? error,
    bool stale = false,
  }) : client = null,
       _fixture = true,
       _loaded = true,
       // ignore: prefer_initializing_formals
       _stale = stale,
       // The named parameters are public; the fields they fill are private.
       // ignore: prefer_initializing_formals
       _entries = List.unmodifiable(entries),
       // ignore: prefer_initializing_formals
       _unavailable = unavailable,
       // ignore: prefer_initializing_formals
       _error = error;

  final BridgeClient? client;

  /// The project whose preference ledger is read.
  final String project;

  /// The ML-02 suggestion a Convert action applies to, when one was named.
  final int? suggestionId;
  final bool _fixture;

  List<PreferenceEntry> _entries = const [];
  String? _unavailable;
  bool _loading = false;
  bool _busy = false;
  bool _loaded = false;
  String? _error;
  bool _stale = false;
  bool _disposed = false;

  List<PreferenceEntry> get entries => _entries;
  List<PreferenceEntry> get pending => [
    for (final e in _entries)
      if (e.state == 'pending') e,
  ];
  List<PreferenceEntry> get active => [
    for (final e in _entries)
      if (e.state == 'active') e,
  ];
  List<PreferenceEntry> get resolved => [
    for (final e in _entries)
      if (e.state != 'pending' && e.state != 'active') e,
  ];
  String? get unavailable => _unavailable;
  bool get loading => _loading;
  bool get busy => _busy;
  bool get loaded => _loaded;
  String? get error => _error;

  /// Whether the last refusal said a record changed since it was read (a stale
  /// revision). The section disables its actions until a read succeeds, so an
  /// action is never sent against a version the ledger no longer holds.
  bool get stale => _stale;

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

  Future<void> load() async {
    if (_loading || _fixture) return;
    final bridge = client;
    if (bridge == null) return;
    _loading = true;
    _error = null;
    notifyListeners();
    try {
      final result = await bridge.preferences(project: project);
      _entries = List.unmodifiable(result.entries);
      _unavailable = result.unavailable;
      _loaded = true;
      _stale = false;
    } catch (error) {
      _error = describeFailure(error);
      if (_isStale(error)) _stale = true;
    } finally {
      _loading = false;
      notifyListeners();
    }
  }

  Future<void> create(String text) =>
      _mutate((b) => b.createPreference(project: project, text: text));

  Future<void> edit(PreferenceEntry e, String text) => _mutate(
    (b) => b.editPreference(
      project: project,
      id: e.id,
      revision: e.revision,
      text: text,
    ),
  );

  Future<void> approve(PreferenceEntry e, String text) => _mutate(
    (b) => b.approvePreference(
      project: project,
      id: e.id,
      revision: e.revision,
      text: text,
    ),
  );

  Future<void> dismiss(PreferenceEntry e) => _mutate(
    (b) =>
        b.dismissPreference(project: project, id: e.id, revision: e.revision),
  );

  Future<void> forget(PreferenceEntry e) => _mutate(
    (b) => b.forgetPreference(project: project, id: e.id, revision: e.revision),
  );

  Future<void> convert(int suggestionID) => _mutate(
    (b) => b.convertSuggestionToPreference(
      project: project,
      suggestionID: suggestionID,
    ),
  );

  Future<void> _mutate(
    Future<PreferenceMutationResult> Function(BridgeClient) call,
  ) async {
    if (_fixture || _busy) return;
    final bridge = client;
    if (bridge == null) return;
    _busy = true;
    _error = null;
    notifyListeners();
    try {
      final result = await call(bridge);
      final fresh = await bridge.preferences(project: project);
      _entries = List.unmodifiable([
        for (final e in fresh.entries)
          if (e.id == result.entry.id) result.entry else e,
        if (!fresh.entries.any((e) => e.id == result.entry.id)) result.entry,
      ]);
      _unavailable = fresh.unavailable;
      _loaded = true;
      _stale = false;
    } catch (error) {
      _error = describeFailure(error);
      if (_isStale(error)) _stale = true;
    } finally {
      _busy = false;
      notifyListeners();
    }
  }

  /// Whether the bridge's refusal was a stale revision: the ledger's `ErrStale`
  /// message, or a 409 conflict.
  static bool _isStale(Object error) =>
      error is BridgeFailure &&
      (error.status == 409 || error.message.contains('stale'));
}
