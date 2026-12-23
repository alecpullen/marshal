import 'package:flutter/foundation.dart';

import 'inbox_model.dart' show AskState;
import 'now_model.dart';

/// The deck's order and position (T1, T6, T7). It answers nothing.
class TriageModel extends ChangeNotifier {
  static const _answeredElsewhere = 'That was answered elsewhere.';

  List<NowGroup> _groups = const [];
  bool _loaded = false;
  List<NowEntry> _deck = const [];
  String? _currentKey;
  String? _notice;
  ({String host, String id})? _open;
  ({String host, String id})? _missing;
  final _acted = <String>{};
  final _skipOrder = <String>[];

  static String _keyOf(NowEntry entry) => '${entry.host}\u0000${entry.id}';

  /// Takes the groups as they are now. It is called while a screen builds, so
  /// it never notifies. [loaded] is false until the fleet has answered once.
  void update(List<NowGroup> groups, {required bool loaded}) {
    final previousKey = _currentKey;
    final wasActed = previousKey != null && _acted.contains(previousKey);
    var previousIndex = 0;
    if (previousKey != null) {
      final at = _deck.indexWhere((e) => _keyOf(e) == previousKey);
      if (at >= 0) previousIndex = at;
    }
    _groups = groups;
    _loaded = loaded;

    final present = <String, NowEntry>{};
    for (final group in _groups) {
      if (group.kind != NowGroupKind.needsYou &&
          group.kind != NowGroupKind.stopped) {
        continue;
      }
      for (final entry in group.entries) {
        present[_keyOf(entry)] = entry;
      }
    }
    // Forget acted for an entry whose ask failed: the answer was refused, so
    // its next change is not this device's.
    _acted.removeWhere((key) {
      final entry = present[key];
      return entry == null || entry.ask?.state == AskState.failed;
    });
    // Keep the skipped order for entries still there, and forget the others.
    _skipOrder.removeWhere((key) => !present.containsKey(key));

    _deck = _buildDeck();
    if (_loaded && _open != null) {
      _settleOpen();
    }

    final held =
        _currentKey != null && _deck.any((e) => _keyOf(e) == _currentKey);
    if (!held) {
      if (previousKey != null) {
        _acted.remove(previousKey);
        if (!wasActed) _notice = _answeredElsewhere;
      }
      if (_deck.isEmpty) {
        _currentKey = null;
      } else {
        final at = previousIndex >= _deck.length
            ? _deck.length - 1
            : previousIndex;
        _currentKey = _keyOf(_deck[at]);
      }
    }
  }

  /// Needs you, then Stopped, with skipped entries last in the order skipped.
  List<NowEntry> get deck => _deck;

  /// 0-based; 0 when the deck is empty.
  int get index {
    if (_deck.isEmpty) return 0;
    final at = _indexOfCurrent();
    return at < 0 ? 0 : at;
  }

  NowEntry? get current {
    final at = _indexOfCurrent();
    return at < 0 ? null : _deck[at];
  }

  /// The entries after [current], at most three.
  List<NowEntry> get upNext {
    final at = _indexOfCurrent();
    if (at < 0) return const [];
    final end = at + 4 > _deck.length ? _deck.length : at + 4;
    return _deck.sublist(at + 1, end);
  }

  /// "That was answered elsewhere.", until the person moves or answers.
  String? get notice => _notice;

  /// Moves to the entry [host] and [id] name. Before the fleet has loaded, the
  /// request is kept and settled by a later [update].
  void openAt(String host, String id) {
    _notice = null;
    final link = (host: host, id: id);
    if (!_loaded) {
      _open = link;
      notifyListeners();
      return;
    }
    final target = nowEntryNamed(_deckGroups(), host, id);
    _open = null;
    if (target == null) {
      _missing = link;
      notifyListeners();
      return;
    }
    _skipOrder.remove(_keyOf(target));
    _currentKey = _keyOf(target);
    _deck = _buildDeck();
    notifyListeners();
  }

  /// The link [openAt] was given that the loaded deck does not hold, once: the
  /// caller opens the item's page instead. Null otherwise.
  ({String host, String id})? takeMissing() {
    final missing = _missing;
    _missing = null;
    return missing;
  }

  /// Goes to the first card and forgets what was skipped.
  void restart() {
    _notice = null;
    _open = null;
    _missing = null;
    _skipOrder.clear();
    _deck = _buildDeck();
    _currentKey = _deck.isEmpty ? null : _keyOf(_deck.first);
    notifyListeners();
  }

  void next() {
    _notice = null;
    final at = _indexOfCurrent();
    if (at >= 0 && at < _deck.length - 1) {
      _currentKey = _keyOf(_deck[at + 1]);
    }
    notifyListeners();
  }

  void previous() {
    _notice = null;
    final at = _indexOfCurrent();
    if (at > 0) {
      _currentKey = _keyOf(_deck[at - 1]);
    }
    notifyListeners();
  }

  /// Moves [current] to the end of the deck; the next card takes its place.
  void skip() {
    _notice = null;
    final at = _indexOfCurrent();
    if (at < 0) {
      notifyListeners();
      return;
    }
    final key = _currentKey!;
    _skipOrder.remove(key);
    _skipOrder.add(key);
    _deck = _buildDeck();
    if (_deck.isEmpty) {
      _currentKey = null;
    } else {
      final nextAt = at >= _deck.length ? _deck.length - 1 : at;
      _currentKey = _keyOf(_deck[nextAt]);
    }
    notifyListeners();
  }

  /// Records that this device acted on [entry], so its leaving says nothing.
  void acted(NowEntry entry) {
    _acted.add(_keyOf(entry));
    _notice = null;
    notifyListeners();
  }

  List<NowGroup> _deckGroups() => [
    for (final kind in const [NowGroupKind.needsYou, NowGroupKind.stopped])
      for (final group in _groups)
        if (group.kind == kind) group,
  ];

  void _settleOpen() {
    final link = _open!;
    _open = null;
    final target = nowEntryNamed(_deckGroups(), link.host, link.id);
    if (target == null) {
      _missing = link;
      return;
    }
    final key = _keyOf(target);
    _skipOrder.remove(key);
    _currentKey = key;
    _deck = _buildDeck();
  }

  List<NowEntry> _buildDeck() {
    final all = <String, NowEntry>{};
    final order = <String>[];
    for (final group in _deckGroups()) {
      for (final entry in group.entries) {
        final key = _keyOf(entry);
        all[key] = entry;
        order.add(key);
      }
    }
    final skipped = _skipOrder.toSet();
    final deck = <NowEntry>[];
    for (final key in order) {
      if (skipped.contains(key)) continue;
      deck.add(all[key]!);
    }
    for (final key in _skipOrder) {
      final entry = all[key];
      if (entry != null) deck.add(entry);
    }
    return List.unmodifiable(deck);
  }

  int _indexOfCurrent() {
    final key = _currentKey;
    if (key == null) return -1;
    return _deck.indexWhere((e) => _keyOf(e) == key);
  }
}
