// The Floor's "Moved" bookkeeping (spec B.2–B.3): one canonical fingerprint
// per work item, the words for how it changed, and what this browser last saw
// of each item under the one store key `floor.seen`.
//
// Pure: no widgets, no `dart:io`, no browser API (test/boundary_test.dart).
// The storage and visibility seams live in `client/seen_watch.dart`; this model
// reads and writes through the `PreferenceStore` closures handed in from
// `main.dart`, so a storage fault stays silent.

import 'dart:convert';

import 'package:flutter/foundation.dart';

import 'age.dart';
import 'floor_model.dart' show FloorOrderSummary;
import 'work_item_model.dart' show Stage;

/// What this device keeps the person's seen stamps under.
const floorSeenKey = 'floor.seen';

/// How long a stamp is kept: older entries are pruned on read, safe because a
/// pruned entry reads exactly like a never-seen one.
const floorSeenRetention = Duration(days: 30);

/// One item's tracked state, canonical: whether two reads differ is
/// `snapshotOf(a) != snapshotOf(b)`, and the same record words the change.
String snapshotOf(FloorOrderSummary order) {
  final item = order.item;
  final decision = item.decision;
  final lastRound = item.rounds.isEmpty ? null : item.rounds.last;
  final ci = lastRound?.ci;
  final hold = order.hold;
  final ask = order.workerAsk;
  final loss = order.hostLoss;
  return jsonEncode({
    'stage': order.stage.name,
    'status': order.status.name,
    'state': item.state,
    'decision': decision == null
        ? null
        : {'kind': decision.kind, 'id': decision.id},
    'prs': [
      for (final pr in item.pRs)
        {
          'head': pr.headSHA,
          'state': pr.state,
          'draft': pr.draft,
          'mergeable': pr.mergeable ?? '',
        },
    ],
    'rounds': item.rounds.length,
    'ci': ci == null
        ? null
        : {
            'head': ci.headSHA,
            'checks': [
              for (final check in ci.checks)
                {'status': check.status, 'conclusion': check.conclusion},
            ],
          },
    'summary': order.summaryLabel,
    'progress': order.progressLabel,
    'held': order.held,
    'handover': order.handover,
    'hold': hold == null
        ? null
        : {
            'reason': hold.reason,
            'step': hold.step,
            'drain': hold.drainID ?? '',
            'provider': hold.provider ?? '',
            'until': hold.until,
          },
    'workerAsk': ask == null
        ? null
        : {
            'agent': ask.agentID,
            'kind': ask.kind.name,
            'request': ask.requestID,
            'since': ask.since,
          },
    'placedHost': order.placedHost,
    'unreachableSince': order.unreachableSince?.toIso8601String(),
    'hostLoss': loss == null
        ? null
        : {
            'host': loss.host,
            'key': loss.key,
            'reason': loss.reason ?? '',
            'revoked': loss.revoked ?? false,
          },
    'priority': {
      'own': order.priority.own.wire,
      'effective': order.priority.effective.wire,
      'inheritedFrom': order.priority.inheritedFrom ?? '',
    },
    'updatedAt': item.updatedAt,
  });
}

/// The sentences for a change between two snapshots, in a fixed order:
/// `"Stage: Implement → Checks"`, `"Needs you: decision"`,
/// `"PR: new commit"`, `"Checks: failed"`.
List<String> describeMoved(String before, String after) {
  final Map<String, dynamic> a;
  final Map<String, dynamic> b;
  try {
    a = jsonDecode(before) as Map<String, dynamic>;
    b = jsonDecode(after) as Map<String, dynamic>;
  } catch (_) {
    return const [];
  }
  final sentences = <String>[];
  final stageA = a['stage'] as String?;
  final stageB = b['stage'] as String?;
  if (stageA != stageB) {
    sentences.add('Stage: ${_stageLabel(stageA)} → ${_stageLabel(stageB)}');
  }
  if (jsonEncode(a['decision']) != jsonEncode(b['decision'])) {
    sentences.add('Needs you: decision');
  }
  final stateA = a['state'] as String?;
  final stateB = b['state'] as String?;
  if (stateA != stateB) {
    sentences.add('State: ${stateA ?? ''} → ${stateB ?? ''}');
  }
  final prsA = _list(a['prs']);
  final prsB = _list(b['prs']);
  if (jsonEncode(_prHeads(prsA)) != jsonEncode(_prHeads(prsB))) {
    sentences.add('PR: new commit');
  } else if (jsonEncode(prsA) != jsonEncode(prsB)) {
    sentences.add('PR changed');
  }
  final ciA = a['ci'];
  final ciB = b['ci'];
  if (jsonEncode(ciA) != jsonEncode(ciB)) {
    if (_hasFailure(ciB)) {
      sentences.add('Checks: failed');
    } else if (_hasFailure(ciA)) {
      sentences.add('Checks: passed');
    } else {
      sentences.add('Checks changed');
    }
  }
  if (a['rounds'] != b['rounds']) {
    sentences.add('Round ${a['rounds']} → ${b['rounds']}');
  }
  if (a['held'] != b['held']) {
    sentences.add(b['held'] == true ? 'Held' : 'Released');
  }
  if (a['handover'] != b['handover']) {
    sentences.add('Handover');
  }
  final priorityA = a['priority'] as Map<String, dynamic>?;
  final priorityB = b['priority'] as Map<String, dynamic>?;
  if (priorityA?['effective'] != priorityB?['effective']) {
    sentences.add(
      'Priority: ${priorityA?['effective']} → ${priorityB?['effective']}',
    );
  }
  final placedA = a['placedHost'] as String? ?? '';
  final placedB = b['placedHost'] as String? ?? '';
  if (placedA != placedB) {
    sentences.add(
      'Host: ${placedA.isEmpty ? 'none' : placedA} → ${placedB.isEmpty ? 'none' : placedB}',
    );
  }
  final unreachableA = a['unreachableSince'] as String?;
  final unreachableB = b['unreachableSince'] as String?;
  if (unreachableA == null && unreachableB != null) {
    sentences.add('Unreachable: ${unreachableB.split('T').first}');
  } else if (unreachableA != null && unreachableB == null) {
    sentences.add('Reachable');
  }
  if (jsonEncode(a['hostLoss']) != jsonEncode(b['hostLoss']) &&
      b['hostLoss'] != null) {
    sentences.add('Host lost');
  }
  if (a['summary'] != b['summary'] &&
      (b['summary'] as String? ?? '').isNotEmpty) {
    sentences.add(b['summary'] as String);
  }
  return sentences;
}

List<dynamic> _list(Object? value) => value is List ? value : const [];

List<dynamic> _prHeads(List<dynamic> prs) => [
  for (final pr in prs)
    if (pr is Map) pr['head'],
];

bool _hasFailure(Object? ci) {
  if (ci is! Map) return false;
  final checks = ci['checks'];
  if (checks is! List) return false;
  for (final check in checks) {
    if (check is! Map) continue;
    final conclusion = (check['conclusion'] as String? ?? '').toLowerCase();
    final status = (check['status'] as String? ?? '').toLowerCase();
    if (conclusion == 'failure' ||
        conclusion == 'failed' ||
        conclusion == 'timed_out' ||
        status == 'failed') {
      return true;
    }
  }
  return false;
}

String _stageLabel(String? raw) {
  for (final stage in Stage.values) {
    if (stage.name == raw) {
      final name = stage.name;
      return name.isEmpty ? name : name[0].toUpperCase() + name.substring(1);
    }
  }
  return raw ?? '';
}

/// One item's pill: its label and the change words its tooltip carries.
@immutable
class MovedMark {
  const MovedMark({required this.label, required this.tooltip});

  final String label;
  final String tooltip;
}

/// One stored stamp: the item's snapshot and its own last-change time.
@immutable
class _Stamp {
  const _Stamp(this.snapshot, this.at);

  final String snapshot;
  final DateTime at;
}

/// What the person last saw of each item, kept under the store key
/// `floor.seen` as one JSON map: `jsonEncode([host, itemId])` →
/// `{"s": snapshot, "at": updatedAt}`.
class FloorSeenModel extends ChangeNotifier {
  FloorSeenModel({
    String? Function(String key)? read,
    void Function(String key, String value)? write,
    DateTime Function()? now,
  }) : _read = read, // ignore: prefer_initializing_formals
       _write = write, // ignore: prefer_initializing_formals
       _now = now ?? DateTime.now {
    _stamps = _decode(_read?.call(floorSeenKey));
  }

  final String? Function(String key)? _read;
  final void Function(String key, String value)? _write;
  final DateTime Function() _now;

  /// The stamps this model knows, pruned, by item key.
  Map<String, _Stamp> _stamps = {};

  /// The entries this model changed since it last read the store, overlaid on
  /// every write so two tabs converge rather than clobber each other.
  final Map<String, String> _pending = {};

  /// The latched marks, by item key.
  final Map<String, MovedMark> _marks = {};

  /// The orders from the look in progress, by item key.
  final Map<String, FloorOrderSummary> _latest = {};

  /// Keys opened while no look was running — a link that opened an item on a
  /// cold mount, before the first look. The next look stamps them without
  /// latching: opening an item never draws a pill for the change it was opened
  /// on.
  final Set<String> _opened = {};

  bool _foreground = true;

  /// Whether a look at Work is running: its beginLook and witness own the
  /// marks, so [notice] leaves it alone.
  bool _looking = false;

  /// Whether the document is in front: a look only runs while it is.
  bool get foreground => _foreground;

  /// Sets whether the document is in front. Going behind ends the look.
  void setForeground(bool value) {
    if (_foreground == value) return;
    _foreground = value;
    if (!value) endLook();
    notifyListeners();
  }

  /// The pill for the item, when a change latched one and it is still shown.
  MovedMark? movedFor(String host, String itemId) => _marks[_key(host, itemId)];

  /// Starts a look: the stored stamp of each item is compared with its
  /// current snapshot, a difference latches `Moved`, then every item is
  /// stamped. An item with no stamp is stamped silently.
  void beginLook(List<FloorOrderSummary> orders) {
    if (!_foreground) return;
    _looking = true;
    var changed = false;
    for (final order in orders) {
      final key = _key(order.host, order.item.id);
      final current = snapshotOf(order);
      final old = _stamps[key];
      if (_opened.remove(key)) {
        // The item was opened on a cold mount, before any look: stamp it
        // silently, never latching a pill for the change it was opened on.
        _marks.remove(key);
        _stamp(key, current, order.item.updatedAt);
        _latest[key] = order;
        continue;
      }
      if (old != null && old.snapshot != current) {
        if (_latch(key, order, old.snapshot, current)) changed = true;
      }
      _stamp(key, current, order.item.updatedAt);
      _latest[key] = order;
    }
    _flush();
    if (changed) notifyListeners();
  }

  /// Latches a mark for each item whose stored stamp differs from [orders],
  /// and stamps nothing: Now shows what moved without the person having looked
  /// (W3). An item with no stamp gets no mark.
  void notice(List<FloorOrderSummary> orders) {
    if (!_foreground || _looking) return;
    var changed = false;
    for (final order in orders) {
      final key = _key(order.host, order.item.id);
      // Opened on a cold mount before any look: the next look stamps it
      // silently, so it never draws a pill for the change it was opened on.
      if (_opened.contains(key)) continue;
      final current = snapshotOf(order);
      final old = _stamps[key];
      if (old == null || old.snapshot == current) continue;
      if (_latch(key, order, old.snapshot, current)) changed = true;
    }
    if (changed) notifyListeners();
  }

  /// Latches the moved mark for [order] between [before] and [after],
  /// answering whether the mark changed.
  bool _latch(
    String key,
    FloorOrderSummary order,
    String before,
    String after,
  ) {
    final at = DateTime.tryParse(order.item.updatedAt) ?? _now();
    final words = describeMoved(before, after);
    final tooltip = words.isEmpty
        ? (order.summaryLabel.isEmpty ? 'Updated' : order.summaryLabel)
        : words.join('\n');
    final mark = MovedMark(label: _label(at), tooltip: tooltip);
    if (_marks[key]?.label == mark.label &&
        _marks[key]?.tooltip == mark.tooltip) {
      return false;
    }
    _marks[key] = mark;
    return true;
  }

  /// Keeps up while the person is looking: stamps each item silently,
  /// clearing any mark whose item changed again on screen. Never latches.
  void witness(List<FloorOrderSummary> orders) {
    if (!_foreground) return;
    var changed = false;
    for (final order in orders) {
      final key = _key(order.host, order.item.id);
      final current = snapshotOf(order);
      final old = _stamps[key];
      _opened.remove(key);
      if (old != null && old.snapshot != current) {
        if (_marks.remove(key) != null) changed = true;
      }
      _stamp(key, current, order.item.updatedAt);
      _latest[key] = order;
    }
    _flush();
    if (changed) notifyListeners();
  }

  /// The look is over — the Floor left, or the window went behind. Marks
  /// stay latched.
  void endLook() {
    _looking = false;
    _latest.clear();
  }

  /// The item was opened: clear its pill and stamp what is current now.
  ///
  /// An item opened while no look is running (a link on a cold mount) has no
  /// order here to stamp: it is remembered so the next look stamps it without
  /// latching, and opening never draws a pill for the change it opened.
  void markSeen(String host, String itemId) {
    final key = _key(host, itemId);
    final had = _marks.remove(key) != null;
    final order = _latest[key];
    if (order != null) {
      _opened.remove(key);
      _stamp(key, snapshotOf(order), order.item.updatedAt);
    } else {
      _opened.add(key);
    }
    _flush();
    if (had) notifyListeners();
  }

  /// Another tab wrote the store: reload the stamps, leaving every latched
  /// marker alone and never re-deciding a look.
  void reread() {
    _stamps = _decode(_read?.call(floorSeenKey));
    for (final entry in _pending.entries) {
      final stamp = _parseStamp(entry.value);
      if (stamp != null) _stamps[entry.key] = stamp;
    }
    notifyListeners();
  }

  void _stamp(String key, String snapshot, String at) {
    final parsed = DateTime.tryParse(at) ?? _now();
    _stamps[key] = _Stamp(snapshot, parsed);
    _pending[key] = jsonEncode({'s': snapshot, 'at': at});
  }

  /// Reads the stored map and overlays this model's changed entries, then
  /// writes the whole map back. A `write` that throws is swallowed: the
  /// in-memory map is still right for this visit.
  void _flush() {
    final merged = <String, String>{};
    final stored = _read?.call(floorSeenKey);
    final decoded = _decodeMap(stored);
    for (final entry in decoded.entries) {
      final stamp = _parseStamp(entry.value);
      if (stamp == null) continue;
      final raw = _rawEntry(entry.value);
      if (raw != null) merged[entry.key] = raw;
    }
    for (final entry in _pending.entries) {
      merged[entry.key] = entry.value;
      final stamp = _parseStamp(entry.value);
      if (stamp != null) _stamps[entry.key] = stamp;
    }
    try {
      _write?.call(floorSeenKey, jsonEncode(merged));
    } catch (_) {
      // A refused write keeps nothing: the in-memory map still works.
    }
    _pending.clear();
  }

  Map<String, _Stamp> _decode(String? raw) {
    final decoded = _decodeMap(raw);
    final stamps = <String, _Stamp>{};
    for (final entry in decoded.entries) {
      final stamp = _parseStamp(entry.value);
      if (stamp != null) stamps[entry.key] = stamp;
    }
    return stamps;
  }

  /// The raw map stored under the key: a malformed whole value reads as no
  /// stamps, and a non-object JSON value as none too.
  Map<String, String> _decodeMap(String? raw) {
    if (raw == null || raw.isEmpty) return {};
    try {
      final decoded = jsonDecode(raw);
      if (decoded is! Map) return {};
      return {
        for (final entry in decoded.entries)
          if (entry.key is String && entry.value is String)
            entry.key as String: entry.value as String,
      };
    } catch (_) {
      return {};
    }
  }

  /// The entry's canonical JSON, or null when it is malformed or older than
  /// the retention window.
  String? _rawEntry(String raw) {
    final stamp = _parseStamp(raw);
    if (stamp == null) return null;
    return jsonEncode({'s': stamp.snapshot, 'at': stamp.at.toIso8601String()});
  }

  /// Parses one entry: an entry that is not an object with a string `s` and a
  /// parseable ISO-8601 `at` is dropped, and one older than 30 days is pruned.
  _Stamp? _parseStamp(String raw) {
    try {
      final decoded = jsonDecode(raw);
      if (decoded is! Map) return null;
      final s = decoded['s'];
      final rawAt = decoded['at'];
      if (s is! String || rawAt is! String) return null;
      final at = DateTime.tryParse(rawAt);
      if (at == null) return null;
      if (_now().difference(at) > floorSeenRetention) return null;
      return _Stamp(s, at);
    } catch (_) {
      return null;
    }
  }

  String _key(String host, String itemId) => jsonEncode([host, itemId]);

  String _label(DateTime at) {
    final age = relativeAge(at, _now());
    return age == 'now' ? 'Moved · now' : 'Moved · $age ago';
  }
}
