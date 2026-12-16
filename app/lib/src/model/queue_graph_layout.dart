/// The readable order graph's layout (factory queue page D3, design-system.md
/// §10): which orders are nodes, how each column is ordered, how wide each
/// gap is and which track each edge takes in every gap it crosses.
///
/// Pure Dart — no widget, no display — so every rule here is a unit test
/// (`app/lib/src/model/README.md`).
library;

import 'dart:math' as math;

import 'package:flutter/foundation.dart';

/// The least gap between two columns: `Space.s24` (§4).
const double queueGraphBaseGap = 24;

/// The width one edge track adds to its gap: `Space.s8` (§4).
const double queueGraphTrackWidth = 8;

/// The widest a gap grows, however many edges cross it (§10).
const double queueGraphMaxGap = 128;

/// One order the order graph can draw: its id, the orders it needs and the
/// ones it may not run alongside.
///
/// The list of these is the queue's own order, which breaks every tie so a
/// given input always lays out the same way.
@immutable
class QueueGraphItem {
  const QueueGraphItem({
    required this.id,
    this.needs = const [],
    this.notAlongside = const [],
  });

  final String id;

  /// The orders it needs, by id. Ids outside the graph are ignored.
  final List<String> needs;

  /// The orders it may not run alongside, by id.
  final List<String> notAlongside;
}

/// One edge of a laid-out order graph: a need (`from` is needed by `to`) or a
/// pair that may not run alongside each other, with the track it takes in
/// every gap it crosses.
@immutable
class QueueGraphRoute {
  const QueueGraphRoute({
    required this.from,
    required this.to,
    required this.notAlongside,
    required this.tracks,
  });

  /// Where the edge leaves: the lower column, or the earlier row when both
  /// ends share a column.
  final String from;

  /// Where the edge arrives.
  final String to;

  /// Whether the edge is a not-alongside pair rather than a need.
  final bool notAlongside;

  /// The track in each gap the edge crosses, starting with the gap after
  /// [from]'s column: one track per gap between two columns, and one track in
  /// the gap after the column for an edge within one column.
  final List<int> tracks;
}

/// The chain of one order: what it needs and what needs it, transitively.
@immutable
class QueueGraphChain {
  const QueueGraphChain({
    required this.item,
    required this.needs,
    required this.dependents,
  });

  final String item;

  /// Everything [item] needs, transitively.
  final Set<String> needs;

  /// Everything that needs [item], transitively.
  final Set<String> dependents;

  /// The whole chain, [item] included.
  Set<String> get all => {item, ...needs, ...dependents};
}

/// The queue's order graph laid out for reading (factory queue page D3).
@immutable
class QueueGraphLayout {
  const QueueGraphLayout({
    required this.columns,
    required this.isolated,
    required this.layers,
    required this.rows,
    required this.gaps,
    required this.routes,
    required this.crossings,
  });

  /// The node ids of each column, top to bottom, ordered to cross fewer lines.
  final List<List<String>> columns;

  /// The ids with no edge of any kind in the graph: chips, never nodes.
  final List<String> isolated;

  /// The column each node sits in.
  final Map<String, int> layers;

  /// The row each node sits in within its column.
  final Map<String, int> rows;

  /// The width of the gap to the right of each column: `gaps[c]` separates
  /// column `c` from `c + 1`, and the last trails the last column for its
  /// own edges (0 when it carries none).
  final List<double> gaps;

  /// Every edge, in a deterministic order, with its tracks.
  final List<QueueGraphRoute> routes;

  /// How many pairs of edges cross between adjacent columns.
  final int crossings;

  /// The chain of [id]: its transitive needs and dependents, over the need
  /// edges alone (a not-alongside pair is not a need).
  QueueGraphChain chainOf(String id) {
    final needsOf = <String, Set<String>>{};
    final dependentsOf = <String, Set<String>>{};
    for (final route in routes) {
      if (route.notAlongside) continue;
      needsOf.putIfAbsent(route.to, () => <String>{}).add(route.from);
      dependentsOf.putIfAbsent(route.from, () => <String>{}).add(route.to);
    }
    return QueueGraphChain(
      item: id,
      needs: _closure(id, needsOf),
      dependents: _closure(id, dependentsOf),
    );
  }
}

Set<String> _closure(String id, Map<String, Set<String>> adjacency) {
  final seen = <String>{};
  final pending = <String>[...?adjacency[id]];
  while (pending.isNotEmpty) {
    final next = pending.removeLast();
    if (next == id || !seen.add(next)) continue;
    pending.addAll(adjacency[next] ?? const {});
  }
  return seen;
}

/// Lays the queue's order graph out for reading (factory queue page D3).
///
/// - An order with no edge of any kind in [items] is isolated: it is listed
///   in [QueueGraphLayout.isolated] and is not a node.
/// - The rest sit in columns by what they need, ordered by a few alternating
///   barycentre sweeps so fewer edges cross. A given input always lays out
///   the same way; [sweeps] of 0 keeps the queue's own order in each column,
///   which is what the ordering is measured against.
/// - Each gap's width is [baseGap] plus [trackWidth] per edge crossing it,
///   capped at [maxGap].
/// - Each edge gets a track of its own in every gap it crosses.
QueueGraphLayout layoutQueueGraph(
  List<QueueGraphItem> items, {
  double baseGap = queueGraphBaseGap,
  double trackWidth = queueGraphTrackWidth,
  double maxGap = queueGraphMaxGap,
  int sweeps = 4,
}) {
  final byId = <String, QueueGraphItem>{};
  final order = <String, int>{};
  for (final item in items) {
    if (byId.containsKey(item.id)) continue;
    order[item.id] = order.length;
    byId[item.id] = item;
  }

  // The edges: a need runs from the order needed to the order that needs it;
  // a not-alongside pair is one edge, taken once, from the earlier in the
  // queue.
  final needPairs = <(String, String)>[];
  final needKeys = <String>{};
  for (final item in items) {
    for (final need in item.needs) {
      if (need == item.id || !byId.containsKey(need)) continue;
      if (needKeys.add('$need>${item.id}')) needPairs.add((need, item.id));
    }
  }
  final alongsidePairs = <(String, String)>[];
  final alongsideKeys = <String>{};
  for (final item in items) {
    for (final other in item.notAlongside) {
      if (other == item.id || !byId.containsKey(other)) continue;
      final (a, b) = order[item.id]! <= order[other]!
          ? (item.id, other)
          : (other, item.id);
      if (alongsideKeys.add('$a|$b')) alongsidePairs.add((a, b));
    }
  }

  final incident = <String>{};
  for (final (a, b) in [...needPairs, ...alongsidePairs]) {
    incident
      ..add(a)
      ..add(b);
  }
  final isolated = [
    for (final id in byId.keys)
      if (!incident.contains(id)) id,
  ];
  final nodes = [
    for (final id in byId.keys)
      if (incident.contains(id)) id,
  ];
  if (nodes.isEmpty) {
    return QueueGraphLayout(
      columns: const [],
      isolated: isolated,
      layers: const {},
      rows: const {},
      gaps: const [],
      routes: const [],
      crossings: 0,
    );
  }

  // The layer of each node: one past the deepest order it needs, walking the
  // needs among nodes only, with a cycle counted as layer zero.
  final layer = <String, int>{};
  int layerOf(String id, Set<String> visiting) {
    final known = layer[id];
    if (known != null) return known;
    if (!visiting.add(id)) return 0;
    final item = byId[id]!;
    var deepest = 0;
    for (final need in item.needs) {
      if (need == id || !byId.containsKey(need)) continue;
      final needLayer = layerOf(need, visiting) + 1;
      if (needLayer > deepest) deepest = needLayer;
    }
    visiting.remove(id);
    layer[id] = deepest;
    return deepest;
  }

  for (final id in nodes) {
    layerOf(id, <String>{});
  }
  final columnCount = layer.values.fold(0, (m, v) => v > m ? v : m) + 1;
  var columns = <List<String>>[
    for (var c = 0; c < columnCount; c++)
      [
        for (final id in nodes)
          if (layer[id] == c) id,
      ],
  ].where((column) => column.isNotEmpty).toList();

  final neighbours = <String, Set<String>>{};
  for (final (a, b) in [...needPairs, ...alongsidePairs]) {
    neighbours.putIfAbsent(a, () => <String>{}).add(b);
    neighbours.putIfAbsent(b, () => <String>{}).add(a);
  }

  // The number of pairs of edges that cross between adjacent columns: the
  // measure the ordering reduces.
  int crossingsOf(List<List<String>> cols) {
    final col = <String, int>{};
    final row = <String, int>{};
    for (var c = 0; c < cols.length; c++) {
      for (var r = 0; r < cols[c].length; r++) {
        col[cols[c][r]] = c;
        row[cols[c][r]] = r;
      }
    }
    final perGap = <int, List<(int, int)>>{};
    void add(String a, String b) {
      final ca = col[a], cb = col[b];
      if (ca == null || cb == null || (ca - cb).abs() != 1) return;
      final gap = ca < cb ? ca : cb;
      final left = ca < cb ? row[a]! : row[b]!;
      final right = ca < cb ? row[b]! : row[a]!;
      perGap.putIfAbsent(gap, () => []).add((left, right));
    }

    for (final (a, b) in needPairs) {
      add(a, b);
    }
    for (final (a, b) in alongsidePairs) {
      add(a, b);
    }
    var count = 0;
    for (final edges in perGap.values) {
      for (var i = 0; i < edges.length; i++) {
        for (var j = i + 1; j < edges.length; j++) {
          final (l1, r1) = edges[i];
          final (l2, r2) = edges[j];
          if ((l1 - l2) * (r1 - r2) < 0) count++;
        }
      }
    }
    return count;
  }

  var best = [
    for (final column in columns) [...column],
  ];
  var bestCrossings = crossingsOf(best);
  final current = [
    for (final column in columns) [...column],
  ];
  for (var s = 0; s < sweeps; s++) {
    final forward = s.isEven;
    final refIndex = forward ? -1 : 1;
    final range = forward
        ? [for (var c = 1; c < current.length; c++) c]
        : [for (var c = current.length - 2; c >= 0; c--) c];
    for (final c in range) {
      final ref = current[c + refIndex];
      final refRow = <String, int>{for (final (i, id) in ref.indexed) id: i};
      final column = current[c];
      final entries = <({String id, int at, double bary})>[];
      for (final (i, id) in column.indexed) {
        final around = [
          for (final n in neighbours[id] ?? const <String>{})
            if (refRow.containsKey(n)) refRow[n]!,
        ];
        final bary = around.isEmpty
            ? i.toDouble()
            : around.reduce((a, b) => a + b) / around.length;
        entries.add((id: id, at: i, bary: bary));
      }
      entries.sort((a, b) {
        final byBary = a.bary.compareTo(b.bary);
        if (byBary != 0) return byBary;
        return a.at.compareTo(b.at);
      });
      current[c] = [for (final entry in entries) entry.id];
    }
    final crossings = crossingsOf(current);
    if (crossings < bestCrossings) {
      bestCrossings = crossings;
      best = [
        for (final column in current) [...column],
      ];
    }
  }
  columns = best;

  final layers = <String, int>{};
  final rows = <String, int>{};
  for (var c = 0; c < columns.length; c++) {
    for (var r = 0; r < columns[c].length; r++) {
      layers[columns[c][r]] = c;
      rows[columns[c][r]] = r;
    }
  }

  // Every edge runs left to right; a not-alongside pair takes the lower
  // column (or the earlier row in one column) as its source.
  final oriented = <({String from, String to, bool notAlongside})>[];
  for (final (need, item) in needPairs) {
    oriented.add((from: need, to: item, notAlongside: false));
  }
  for (final (a, b) in alongsidePairs) {
    final la = layers[a]!, lb = layers[b]!;
    final forward = la < lb || (la == lb && rows[a]! <= rows[b]!);
    oriented.add(
      forward
          ? (from: a, to: b, notAlongside: true)
          : (from: b, to: a, notAlongside: true),
    );
  }
  oriented.sort((p, q) {
    final byFromLayer = layers[p.from]!.compareTo(layers[q.from]!);
    if (byFromLayer != 0) return byFromLayer;
    final byFromRow = rows[p.from]!.compareTo(rows[q.from]!);
    if (byFromRow != 0) return byFromRow;
    final byToLayer = layers[p.to]!.compareTo(layers[q.to]!);
    if (byToLayer != 0) return byToLayer;
    final byToRow = rows[p.to]!.compareTo(rows[q.to]!);
    if (byToRow != 0) return byToRow;
    final byFrom = p.from.compareTo(q.from);
    if (byFrom != 0) return byFrom;
    return p.to.compareTo(q.to);
  });

  // Each gap carries one track per edge using it, in a deterministic order,
  // so no two edges run on top of each other.
  final gapCount = columns.length;
  final usingGap = <int, List<int>>{
    for (var g = 0; g < gapCount; g++) g: <int>[],
  };
  for (final (i, edge) in oriented.indexed) {
    final a = layers[edge.from]!, b = layers[edge.to]!;
    if (a == b) {
      usingGap[a]!.add(i);
    } else {
      for (var g = a; g < b; g++) {
        usingGap[g]!.add(i);
      }
    }
  }
  final tracksByEdge = <int, List<int>>{
    for (var i = 0; i < oriented.length; i++) i: <int>[],
  };
  for (var g = 0; g < gapCount; g++) {
    final using = usingGap[g]!;
    using.sort((i, j) {
      final p = oriented[i], q = oriented[j];
      final byFromRow = rows[p.from]!.compareTo(rows[q.from]!);
      if (byFromRow != 0) return byFromRow;
      final byToRow = rows[p.to]!.compareTo(rows[q.to]!);
      if (byToRow != 0) return byToRow;
      final byFrom = p.from.compareTo(q.from);
      if (byFrom != 0) return byFrom;
      return p.to.compareTo(q.to);
    });
    for (final (track, i) in using.indexed) {
      tracksByEdge[i]!.add(track);
    }
  }

  final gaps = <double>[
    for (var g = 0; g < gapCount; g++)
      if (g == gapCount - 1 && usingGap[g]!.isEmpty)
        0
      else
        math.min(
          baseGap + trackWidth * usingGap[g]!.length,
          math.max(baseGap, maxGap),
        ),
  ];

  return QueueGraphLayout(
    columns: List<List<String>>.unmodifiable(
      [for (final column in columns) List<String>.unmodifiable(column)],
    ),
    isolated: List<String>.unmodifiable(isolated),
    layers: Map<String, int>.unmodifiable(layers),
    rows: Map<String, int>.unmodifiable(rows),
    gaps: List<double>.unmodifiable(gaps),
    routes: List<QueueGraphRoute>.unmodifiable([
      for (final (i, edge) in oriented.indexed)
        QueueGraphRoute(
          from: edge.from,
          to: edge.to,
          notAlongside: edge.notAlongside,
          tracks: List<int>.unmodifiable(tracksByEdge[i]!),
        ),
    ]),
    crossings: bestCrossings,
  );
}
