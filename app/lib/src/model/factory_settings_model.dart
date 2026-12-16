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
  ///
  /// [ceiling] is the most lanes the host's slots can run, which the bridge
  /// reports; it defaults to the slot limit, which is what a host that could run
  /// one lane per slot answered before the cap existed.
  FactorySettingsModel.fixture({
    int lanes = 2,
    int slotLimit = 8,
    int? ceiling,
    String? reason,
    List<FactoryProviderPool> providerPools = const [],
    Map<String, FactoryProviderBudget> providerBudgets = const {},
  }) : _client = null,
       _eTag = 'v1',
       _loaded = true {
    _lanes = lanes;
    _slotLimit = slotLimit;
    _ceiling = ceiling ?? slotLimit;
    _effectiveReason = reason;
    _providerPools = providerPools;
    _providerBudgets = providerBudgets;
    _chosen = _clamp(lanes);
    _opened = _chosen;
  }

  final BridgeClient? _client;

  int _lanes = 1;
  int _slotLimit = 1;
  int _ceiling = 1;
  String? _effectiveReason;
  String _eTag = '';
  bool _loaded = false;
  bool _loading = false;
  bool _saving = false;
  String? _error;
  String? _saveError;
  String? _note;
  int _chosen = 1;
  List<FactoryProviderPool> _providerPools = const [];
  Map<String, FactoryProviderBudget> _providerBudgets = const {};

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
  /// host's own kept between one lane and its ceiling.
  ///
  /// It is what an unsaved edit is measured against rather than the stored
  /// count, because a stored count above the ceiling is honoured as the
  /// ceiling (spec §2.2) and preserved: the section is not dirty for showing
  /// the ceiling, and saving it would write the ceiling over the stored count
  /// nobody asked to change.
  int _opened = 1;

  /// The lanes the host holds now.
  int get lanes => _lanes;

  /// The host's agent slots. A lane count is kept within the ceiling they
  /// imply, which is these divided by the workers one item may hold at once.
  int get slotLimit => _slotLimit;

  /// The most lanes this host's slots can run. It is lower than [slotLimit]
  /// when one work item can hold more than one worker at once, which is why a
  /// lane count is kept between one and this rather than one and the slots.
  int get ceiling => _ceiling;

  /// Why the host runs fewer lanes than were stored, in the bridge's words, or
  /// null when nothing capped the stored count.
  String? get effectiveReason => _effectiveReason;

  /// The count the section is showing: the host's, or one changed and not yet
  /// saved.
  int get chosen => _chosen;

  /// The host's provider pools: named, ordered inference routes an implementer
  /// turn may draw from (factory provider pools design). Empty when the host
  /// defines none, and when its bridge omits pool support.
  List<FactoryProviderPool> get providerPools => _providerPools;

  /// The host's per-profile turn and request caps, keyed by provider profile
  /// name. Empty when the host caps no profile.
  Map<String, FactoryProviderBudget> get providerBudgets => _providerBudgets;

  /// Whether the host has any pool or cap to show: a bridge that omits pool
  /// support carries neither, and the section then shows the lanes alone.
  bool get hasPools =>
      _loaded && (_providerPools.isNotEmpty || _providerBudgets.isNotEmpty);

  /// Each capped profile in words, in profile order: how many implementer
  /// turns may reserve it, how many requests may be in flight, and the
  /// capacity error codes that mean its provider is saturated.
  List<String> get providerBudgetLines {
    final profiles = _providerBudgets.keys.toList()..sort();
    return [
      for (final profile in profiles)
        _budgetWords(profile, _providerBudgets[profile]!),
    ];
  }

  /// One profile's cap in words. The section renders these lines, so it names
  /// no wire type of its own.
  static String _budgetWords(String profile, FactoryProviderBudget budget) {
    final parts = <String>[];
    final turns = budget.turns ?? 0;
    if (turns > 0) parts.add('$turns ${turns == 1 ? 'turn' : 'turns'}');
    final requests = budget.requests ?? 0;
    if (requests > 0) {
      parts.add(
        '$requests ${requests == 1 ? 'request' : 'requests'} in flight',
      );
    }
    final codes = budget.capacityErrorCodes ?? const <String>[];
    final cap = parts.isEmpty ? 'no cap' : parts.join(' and ');
    return codes.isEmpty
        ? '$profile: $cap'
        : '$profile: $cap · ${codes.join(', ')}';
  }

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

  /// Sets the count to save, kept between one lane and the [ceiling]: a lane
  /// count the host cannot run is not offered.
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
    // Nothing was changed here: a count above the ceiling is shown as the
    // ceiling and kept as it is, so saving it would write a value nobody chose.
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
            FactoryHostSettings(
              lanes: chosen,
              // The section edits the lanes alone: the host's pools and caps
              // are sent back as they were read, so saving the lanes never
              // clears a pool or a cap.
              providerPools: _providerPools.isEmpty ? null : _providerPools,
              providerBudgets: _providerBudgets.isEmpty
                  ? null
                  : _providerBudgets,
            ),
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

  /// [lanes] kept between one and the lanes the host can run.
  int _clamp(int lanes) {
    final limit = _ceiling < 1 ? 1 : _ceiling;
    if (lanes < 1) return 1;
    if (lanes > limit) return limit;
    return lanes;
  }

  /// The settings the bridge answered.
  void _apply(FactoryHostSettingsState state) {
    _lanes = state.settings.lanes;
    _providerPools = state.settings.providerPools ?? const [];
    _providerBudgets = state.settings.providerBudgets ?? const {};
    _slotLimit = state.slotLimit;
    // A bridge that reports no ceiling sends 0 — the zero value, omitted on the
    // wire — and then the slots are the limit, which is the rule the section
    // always had. A bridge old enough to omit the key altogether is refused by
    // the decode, so this reads the field rather than its absence.
    final ceiling = state.laneCeiling;
    _ceiling = ceiling > 0 ? ceiling : state.slotLimit;
    _effectiveReason = state.effectiveReason;
    _eTag = state.eTag;
    _chosen = _clamp(_lanes);
    _opened = _chosen;
    _loaded = true;
  }
}
