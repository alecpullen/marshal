import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import '../client/transport.dart';
import 'fleet_store.dart' show describeFailure;

/// Settings' Factory section (F7 decision 7): how many work items this host
/// runs at once — its lanes — read and written against the version it was read
/// with.
///
/// A lane is one work item being worked on at a time; the host may run no more
/// lanes than it has agent slots, so the count is kept between one and the
/// limit the bridge reports. A save names the ETag it read: a write refused
/// with 412 means someone else saved first, so the settings are read again and
/// the section says so rather than overwriting a choice nobody has seen.
class FactorySettingsModel extends ChangeNotifier {
  FactorySettingsModel(this._client);

  /// A model already holding its settings, for a test or the gallery.
  FactorySettingsModel.fixture({int lanes = 2, int slotLimit = 8})
    : _client = null,
      _eTag = 'v1',
      _loaded = true {
    _lanes = lanes;
    _slotLimit = slotLimit;
    _chosen = _clamp(lanes);
    _opened = _chosen;
  }

  final BridgeClient? _client;

  int _lanes = 1;
  int _slotLimit = 1;
  String _eTag = '';
  bool _loaded = false;
  bool _loading = false;
  bool _saving = false;
  String? _error;
  String? _saveError;
  String? _note;
  int _chosen = 1;

  /// Whether this model has been disposed: a read or save that answers after
  /// its section closed has no listener left to tell.
  bool _disposed = false;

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

  /// The count the section opened with: the effective one, which is the
  /// host's own kept between one lane and its slots.
  ///
  /// It is what an unsaved edit is measured against rather than the stored
  /// count, because a stored count above the slot limit is honoured as the
  /// limit (spec §2.2) and preserved: the section is not dirty for showing
  /// the limit, and saving it would write the limit over the stored count
  /// nobody asked to change.
  int _opened = 1;

  /// The lanes the host holds now.
  int get lanes => _lanes;

  /// The host's agent slots, which no lane count may exceed.
  int get slotLimit => _slotLimit;

  /// The count the section is showing: the host's, or one changed and not yet
  /// saved.
  int get chosen => _chosen;

  /// Whether the settings have been read at least once.
  bool get loaded => _loaded;

  /// The first read is in flight.
  bool get loading => _loading;

  /// A save is in flight.
  bool get saving => _saving;

  /// Why the last read failed, in the bridge's words.
  String? get error => _error;

  /// Why the last save failed, in the bridge's words.
  String? get saveError => _saveError;

  /// What the last save did: saved, or reloaded because someone else saved
  /// first.
  String? get note => _note;

  /// Whether the count on screen is one the host has not accepted.
  bool get hasUnsavedEdits => _loaded && _chosen != _opened;

  /// Sets the count to save, kept between one lane and the host's slots: a
  /// lane count the host cannot run is not offered.
  void choose(int lanes) {
    final clamped = _clamp(lanes);
    if (clamped == _chosen) return;
    _chosen = clamped;
    _note = null;
    _saveError = null;
    notifyListeners();
  }

  /// Reads the host's settings. A failed read keeps what it holds and says
  /// why.
  Future<void> load() async {
    if (_loading) return;
    _loading = true;
    _error = null;
    notifyListeners();
    try {
      final client = _client;
      if (client != null) _apply(await client.factoryHostSettings());
    } on BridgeFailure catch (failure) {
      _error = describeFailure(failure);
    } catch (failure) {
      _error = describeFailure(failure);
    } finally {
      _loading = false;
      notifyListeners();
    }
  }

  /// Saves the count on screen with the ETag it was read with.
  Future<void> save() async {
    if (_saving || !_loaded) return;
    final chosen = _chosen;
    // Nothing was changed here: a count above the slot limit is shown as the
    // limit and kept as it is, so saving it would write a value nobody chose.
    if (chosen == _opened) return;
    _saving = true;
    _saveError = null;
    _note = null;
    notifyListeners();
    try {
      final client = _client;
      if (client == null) {
        _lanes = chosen;
        _opened = chosen;
        _note = _saved(chosen);
      } else {
        _apply(
          await client.putFactoryHostSettings(
            FactoryHostSettings(lanes: chosen),
            _eTag,
          ),
        );
        _note = _saved(chosen);
      }
    } on BridgeFailure catch (failure) {
      if (failure.status == 412) {
        // Someone else saved first: the count on screen was decided against
        // settings that no longer exist, so read what the host holds now and
        // say so rather than writing over it.
        await load();
        _note =
            'The lanes were saved somewhere else first, so this shows what '
            'the host holds now. Set them again to run $chosen.';
      } else {
        _saveError = describeFailure(failure);
      }
    } catch (failure) {
      _saveError = describeFailure(failure);
    } finally {
      _saving = false;
      notifyListeners();
    }
  }

  /// What the section says after [lanes] was saved.
  static String _saved(int lanes) =>
      'Saved: this host runs $lanes ${lanes == 1 ? 'lane' : 'lanes'}.';

  /// [lanes] kept between one and the host's agent slots.
  int _clamp(int lanes) {
    final limit = _slotLimit < 1 ? 1 : _slotLimit;
    if (lanes < 1) return 1;
    if (lanes > limit) return limit;
    return lanes;
  }

  /// The settings the bridge answered.
  void _apply(FactoryHostSettingsState state) {
    _lanes = state.settings.lanes;
    _slotLimit = state.slotLimit;
    _eTag = state.eTag;
    _chosen = _clamp(_lanes);
    _opened = _chosen;
    _loaded = true;
  }
}
