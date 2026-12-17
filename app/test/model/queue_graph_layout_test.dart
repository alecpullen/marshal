import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/queue_graph_layout.dart';

import '../support/queue_fixture.dart';

/// The readable order graph's layout (factory queue page D3): isolated items,
/// ordered columns, gap widths, tracks and the chain query.
void main() {
  test('an item with no needs and no dependents is isolated, not a node', () {
    final layout = layoutQueueGraph(const [
      QueueGraphItem(id: 'base'),
      QueueGraphItem(id: 'stacked', needs: ['base']),
      QueueGraphItem(id: 'lonely'),
    ]);

    expect(layout.columns.expand((column) => column), ['base', 'stacked']);
    expect(layout.isolated, ['lonely']);
    expect(layout.layers.containsKey('lonely'), isFalse);
  });

  test(
    'an item needed by another stays a node, and so does apart-only one',
    () {
      final layout = layoutQueueGraph(const [
        QueueGraphItem(id: 'base'),
        QueueGraphItem(id: 'stacked', needs: ['base']),
        QueueGraphItem(id: 'one', notAlongside: ['two']),
        QueueGraphItem(id: 'two'),
      ]);

      expect(layout.isolated, isEmpty);
      final nodes = layout.columns.expand((column) => column).toList();
      expect(nodes, containsAll(['base', 'stacked', 'one', 'two']));
    },
  );

  test('a graph with no edges is all isolated, no columns, no gaps', () {
    final layout = layoutQueueGraph(const [
      QueueGraphItem(id: 'a'),
      QueueGraphItem(id: 'b'),
    ]);

    expect(layout.columns, isEmpty);
    expect(layout.isolated, ['a', 'b']);
    expect(layout.gaps, isEmpty);
    expect(layout.routes, isEmpty);
  });

  test('the queue fixture has 45 items, about 25 roots, 11 isolated', () {
    final orders = strixQueueFixture();
    expect(orders, hasLength(45));
    expect(orders.where((o) => o.needs.isEmpty), hasLength(25));

    final layout = layoutQueueGraph([
      for (final order in orders)
        QueueGraphItem(
          id: order.id,
          needs: order.needs,
          notAlongside: order.notAlongside,
        ),
    ]);
    expect(layout.isolated, hasLength(11));
    expect(layout.columns, hasLength(4));
    expect(
      layout.columns.expand((column) => column),
      hasLength(34),
      reason: '45 items less the 11 linked to nothing',
    );
  });

  test('ordering is deterministic for a given input', () {
    final items = [
      for (final order in strixQueueFixture())
        QueueGraphItem(
          id: order.id,
          needs: order.needs,
          notAlongside: order.notAlongside,
        ),
    ];
    final first = layoutQueueGraph(items);
    final second = layoutQueueGraph(items);

    expect(second.columns, first.columns);
    expect(
      second.routes.map((r) => '${r.from}>${r.to}:${r.tracks}').toList(),
      first.routes.map((r) => '${r.from}>${r.to}:${r.tracks}').toList(),
    );
  });

  test('ordering reduces crossings on the fixture against the queue order', () {
    final items = [
      for (final order in strixQueueFixture())
        QueueGraphItem(
          id: order.id,
          needs: order.needs,
          notAlongside: order.notAlongside,
        ),
    ];
    final queued = layoutQueueGraph(items, sweeps: 0);
    final ordered = layoutQueueGraph(items);

    expect(queued.columns, isNot(ordered.columns));
    expect(ordered.crossings, lessThan(queued.crossings));
  });

  test('a gap is the base gap plus a track per crossing edge, capped', () {
    // Three orders need the one root: three edges cross the first gap.
    final layout = layoutQueueGraph(
      const [
        QueueGraphItem(id: 'root'),
        QueueGraphItem(id: 'a', needs: ['root']),
        QueueGraphItem(id: 'b', needs: ['root']),
        QueueGraphItem(id: 'c', needs: ['root']),
      ],
      baseGap: 20,
      trackWidth: 6,
      maxGap: 64,
    );

    expect(layout.columns, [
      ['root'],
      ['a', 'b', 'c'],
    ]);
    expect(layout.gaps.first, 20 + 6 * 3);
    // The trailing gap carries no edge of the last column.
    expect(layout.gaps.last, 0);

    // Many edges cap the gap.
    final capped = layoutQueueGraph(
      [
        const QueueGraphItem(id: 'root'),
        for (var i = 0; i < 12; i++) QueueGraphItem(id: 'd$i', needs: ['root']),
      ],
      baseGap: 20,
      trackWidth: 6,
      maxGap: 56,
    );
    expect(capped.gaps.first, 56);
  });

  test('every edge takes a distinct track in each gap it crosses', () {
    final items = [
      for (final order in strixQueueFixture())
        QueueGraphItem(
          id: order.id,
          needs: order.needs,
          notAlongside: order.notAlongside,
        ),
    ];
    final layout = layoutQueueGraph(items);
    // Per gap: which edge takes which track.
    final tracksInGap = <int, Set<int>>{};
    for (final route in layout.routes) {
      final from = layout.layers[route.from]!;
      final to = layout.layers[route.to]!;
      final gaps = from == to ? [from] : [for (var g = from; g < to; g++) g];
      expect(route.tracks, hasLength(gaps.length));
      for (var i = 0; i < gaps.length; i++) {
        final gap = gaps[i];
        final taken = tracksInGap.putIfAbsent(gap, () => <int>{});
        expect(
          taken.add(route.tracks[i]),
          isTrue,
          reason: 'two edges share track ${route.tracks[i]} in gap $gap',
        );
      }
    }
    // Each gap's tracks are 0..n-1, one per edge crossing it.
    for (final MapEntry(key: gap, value: taken) in tracksInGap.entries) {
      expect(taken, {for (var i = 0; i < taken.length; i++) i}, reason: '$gap');
    }
  });

  test('an edge within one column has one track in the gap after it', () {
    final layout = layoutQueueGraph(
      const [
        QueueGraphItem(id: 'a', notAlongside: ['b']),
        QueueGraphItem(id: 'b'),
        QueueGraphItem(id: 'c', needs: ['a']),
      ],
      baseGap: 20,
      trackWidth: 6,
      maxGap: 200,
    );

    expect(layout.columns, [
      ['a', 'b'],
      ['c'],
    ]);
    final alongside = layout.routes.singleWhere((r) => r.notAlongside);
    expect(alongside.from, 'a');
    expect(alongside.to, 'b');
    expect(alongside.tracks, hasLength(1));
    // Both the alongside edge and the need cross the first gap.
    final need = layout.routes.singleWhere((r) => !r.notAlongside);
    expect(need.tracks, hasLength(1));
    expect(alongside.tracks.single, isNot(need.tracks.single));
    expect(layout.gaps.first, 20 + 6 * 2);
  });

  test('the chain query answers transitive needs and dependents', () {
    // a <- b <- c <- d, and e needs c: no cycles, one chain.
    final layout = layoutQueueGraph(const [
      QueueGraphItem(id: 'a'),
      QueueGraphItem(id: 'b', needs: ['a']),
      QueueGraphItem(id: 'c', needs: ['b']),
      QueueGraphItem(id: 'd', needs: ['c']),
      QueueGraphItem(id: 'e', needs: ['c']),
      QueueGraphItem(id: 'unrelated'),
    ]);

    final b = layout.chainOf('b');
    expect(b.needs, {'a'});
    expect(b.dependents, {'c', 'd', 'e'});
    expect(b.all, {'a', 'b', 'c', 'd', 'e'});

    final a = layout.chainOf('a');
    expect(a.needs, isEmpty);
    expect(a.dependents, {'b', 'c', 'd', 'e'});

    final unrelated = layout.chainOf('unrelated');
    expect(unrelated.needs, isEmpty);
    expect(unrelated.dependents, isEmpty);
    expect(unrelated.all, {'unrelated'});

    // A not-alongside pair is not a need.
    final apart = layoutQueueGraph(const [
      QueueGraphItem(id: 'x', notAlongside: ['y']),
      QueueGraphItem(id: 'y'),
      QueueGraphItem(id: 'z', needs: ['x']),
    ]);
    expect(apart.chainOf('x').needs, isEmpty);
    expect(apart.chainOf('x').dependents, {'z'});
  });
}
