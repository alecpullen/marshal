import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/floor_list_model.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/floor_timeline_model.dart';
import 'package:marshal_app/src/model/overview_model.dart';
import 'package:marshal_app/src/ui/kit/time_track.dart';

import 'support.dart';

/// The Timeline model (floor-attention D4, D7, D8): the bridge's spans, not
/// inferred history, in the same programme and Waiting on orders as the list.
void main() {
  // A local clock keeps HH:mm expectations independent of the test host's zone.
  final now = DateTime(2026, 12, 12, 13, 5);

  FactoryTimelineSpan span(
    String kind,
    DateTime start, {
    DateTime? end,
    String? rawEnd,
  }) => FactoryTimelineSpan(
    kind: kind,
    start: start.toIso8601String(),
    end: rawEnd ?? end?.toIso8601String() ?? '',
  );

  FactoryTimeline timeline(String id, List<FactoryTimelineSpan> spans) =>
      FactoryTimeline(
        itemID: id,
        since: now.subtract(const Duration(hours: 12)).toIso8601String(),
        until: now.toIso8601String(),
        spans: spans,
        totals: const {},
      );

  FactorySubmissionRef submission(
    String id,
    String title,
    int position,
    int size,
  ) => FactorySubmissionRef(
    id: id,
    title: title,
    position: position,
    size: size,
  );

  ({String host, FactoryItem item}) item(
    String id, {
    String state = 'implementing',
    String? rank,
    FactorySubmissionRef? submission,
    List<FactoryPR> prs = const [],
    DateTime? updatedAt,
  }) => (
    host: 'strix',
    item: factoryItem(
      id: id,
      title: 'Work item $id',
      state: state,
      rank: rank,
      submission: submission,
      prs: prs,
      updatedAt: updatedAt,
    ),
  );

  List<FloorOrderSummary> ordersOf(
    List<({String host, FactoryItem item})> items,
  ) => buildFloorModel(
    items: items,
    independentAgents: const [],
    hosts: const <HostCapacity>[],
    needsYouCount: 0,
    readyPullCount: 0,
    now: now,
  ).allOrders;

  test('span kinds map one to one', () {
    final mergedAt = now.subtract(const Duration(minutes: 1));
    const contractKinds = [
      'working',
      'reviewing',
      'checks',
      'person',
      'lost',
      'queued',
    ];
    final spans = [
      for (final (index, kind) in contractKinds.indexed)
        span(
          kind,
          mergedAt.subtract(Duration(hours: 6 - index)),
          end: mergedAt.subtract(Duration(hours: 5 - index)),
        ),
    ];
    final orders = ordersOf([
      item(
        'item-merged',
        state: 'ready',
        prs: [factoryPR(number: 412, state: 'merged')],
        updatedAt: mergedAt,
      ),
    ]);

    final row = floorTimelineRows(
      orders,
      (host, id) => timeline(id, spans),
      FloorRange.twelveHours,
      now,
      (host, id) {},
    ).single.$2.single;

    expect(row.spans.map((span) => span.kind), [
      TimeSpanKind.working,
      TimeSpanKind.reviewing,
      TimeSpanKind.checks,
      TimeSpanKind.person,
      TimeSpanKind.lost,
      TimeSpanKind.queued,
      TimeSpanKind.merged,
    ]);
    // The merge is a moment the item itself reports, not another inferred span.
    expect(row.spans.last.start, mergedAt);
    expect(row.spans.last.end, mergedAt);
    expect(row.spans.last.label, 'Merged, 13:04');
  });

  test('a label reads as a sentence with times and duration', () {
    final personStart = DateTime(2026, 12, 12, 4, 42);
    const personWords = 'Waiting on you, 04:42 to now, 8h 23m';
    expect(spanLabel(span('person', personStart), now), personWords);
    expect(
      spanLabel(
        span('person', personStart, rawEnd: '0001-01-01T00:00:00Z'),
        now,
      ),
      personWords,
    );

    final start = DateTime(2026, 12, 12, 4);
    final after45 = start.add(const Duration(minutes: 45));
    final afterHour = start.add(const Duration(hours: 1));
    expect(
      spanLabel(span('working', start, end: after45), now),
      'Working, 04:00 to 04:45, 45m',
    );
    expect(
      spanLabel(span('reviewing', start, end: afterHour), now),
      'Reviewing, 04:00 to 05:00, 1h',
    );
    expect(
      spanLabel(span('checks', start, end: after45), now),
      'Checks, 04:00 to 04:45, 45m',
    );
    expect(
      spanLabel(span('queued', start, end: after45), now),
      'Queued, 04:00 to 04:45, 45m',
    );
    expect(
      spanLabel(span('lost', start, end: after45), now),
      'Lost: the factory could not tell what happened, '
      '04:00 to 04:45, 45m',
    );
    expect(
      spanLabel(
        span(
          'working',
          now.subtract(const Duration(days: 2, hours: 3)),
          end: now,
        ),
        now,
      ),
      'Working, 10:05 to 13:05, 2d 3h',
    );

    expect(
      floorRangeSince(FloorRange.twoHours, now),
      now.subtract(const Duration(hours: 2)),
    );
    expect(
      floorRangeSince(FloorRange.twelveHours, now),
      now.subtract(const Duration(hours: 12)),
    );
    expect(
      floorRangeSince(FloorRange.threeDays, now),
      now.subtract(const Duration(days: 3)),
    );
    expect(floorRangePreference, 'floor.range');
  });

  test('rows group by programme in the list\'s order', () {
    final orders = ordersOf([
      // A merged head must not rank its programme ahead of an open one whose
      // queue rank is later; the first open item is the queue's next move.
      item(
        'slow-merged',
        state: 'ready',
        rank: 'a0',
        submission: submission('sub-slow', 'Slow programme', 1, 3),
        prs: [factoryPR(number: 410, state: 'merged')],
        updatedAt: now.subtract(const Duration(hours: 1)),
      ),
      item(
        'fast-work',
        rank: 'a1',
        submission: submission('sub-fast', 'Fast programme', 1, 1),
      ),
      item(
        'slow-queued',
        state: 'queued',
        rank: 'a2',
        submission: submission('sub-slow', 'Slow programme', 2, 3),
      ),
      item(
        'slow-draft',
        state: 'draft',
        rank: 'a3',
        submission: submission('sub-slow', 'Slow programme', 3, 3),
      ),
      item('loose', rank: 'z1'),
    ]);

    final groups = floorTimelineRows(
      orders,
      (host, id) => null,
      FloorRange.twelveHours,
      now,
      (host, id) {},
    );

    final listGroups = floorListGroups(
      orders,
      const {},
      FloorGrouping.programme,
      now,
    );
    expect(groups.map((group) => group.$1), [
      'Fast programme',
      'Slow programme',
      'Other work items',
    ]);
    expect(
      groups.map((group) => group.$1),
      listGroups.map((group) => group.title),
    );
    expect(
      groups
          .singleWhere((group) => group.$1 == 'Slow programme')
          .$2
          .map((row) => row.order.item.id),
      // Waiting on order, not submission position: you, queued, then merged.
      ['slow-draft', 'slow-queued', 'slow-merged'],
    );
    expect(groups.last.$2.single.order.item.id, 'loose');
  });

  test('rows follow the served waiting times, as the list does', () {
    // The bridge's `waitingSince` is the only source of an age, so a Timeline
    // built without the statuses orders by item id while the list beside it
    // reads oldest-wait-first. The two must be given the same map.
    final orders = ordersOf([
      item(
        'item-young',
        submission: submission('sub-one', 'One programme', 1, 2),
      ),
      item(
        'item-old',
        submission: submission('sub-one', 'One programme', 2, 2),
      ),
    ]);
    FactoryItemStatus waiting(String id, Duration forHowLong) =>
        FactoryItemStatus(
          itemID: id,
          retryNeedsRounds: false,
          unpushed: 0,
          unpushedKnown: false,
          observedAt: now.toIso8601String(),
          waitingOn: 'person',
          waitingSince: now.subtract(forHowLong).toIso8601String(),
        );
    final statuses = {
      ('strix', 'item-young'): waiting(
        'item-young',
        const Duration(minutes: 5),
      ),
      ('strix', 'item-old'): waiting('item-old', const Duration(hours: 6)),
    };

    final groups = floorTimelineRows(
      orders,
      (host, id) => null,
      FloorRange.twelveHours,
      now,
      (host, id) {},
      statuses: statuses,
    );

    // Oldest wait first, which is not the id order.
    expect(groups.single.$2.map((row) => row.order.item.id), [
      'item-old',
      'item-young',
    ]);
    // And exactly the Waiting on order the plan's step 3 names — the grouping
    // the list opens on, not a programme's own position order.
    final waitingRows = floorListGroups(
      orders,
      statuses,
      FloorGrouping.waitingOn,
      now,
    ).expand((group) => group.rows);
    expect(groups.single.$2.map((row) => row.order.item.id), [
      for (final row in waitingRows) row.order.item.id,
    ]);
  });

  test('an unread item has an empty row', () {
    final orders = ordersOf([item('item-unread')]);
    final lookups = <(String, String)>[];
    final opened = <(String, String)>[];

    final groups = floorTimelineRows(
      orders,
      (host, id) {
        lookups.add((host, id));
        return null;
      },
      FloorRange.twoHours,
      now,
      (host, id) => opened.add((host, id)),
    );

    final row = groups.single.$2.single;
    expect(row.order.item.id, 'item-unread');
    expect(row.spans, isEmpty);
    expect(lookups, [('strix', 'item-unread')]);

    // The view opens the carried row callback without rebuilding host and id.
    row.onTap();
    expect(opened, [('strix', 'item-unread')]);
  });

  test('a merge inside the range draws a row, one outside it does not', () {
    ({String host, FactoryItem item}) merged(String id, Duration ago) => (
      host: 'strix',
      item: factoryItem(
        id: id,
        title: 'Work item $id',
        state: 'closed',
        prs: [factoryPR(number: 288, state: 'merged')],
        updatedAt: now.subtract(ago),
      ),
    );
    final model = buildFloorModel(
      items: [
        item('wo-open'),
        merged('wo-recent', const Duration(hours: 1)),
        merged('wo-yesterday', const Duration(hours: 30)),
      ],
      independentAgents: const [],
      hosts: const <HostCapacity>[],
      needsYouCount: 0,
      readyPullCount: 0,
      now: now,
    );

    // The model keeps every merge the widest axis can reach (D8), which is
    // what gives a 3 d view the item merged yesterday afternoon.
    List<String> rowsAt(FloorRange range) => [
      for (final group in floorTimelineRows(
        model.timelineOrders,
        (host, id) => null,
        range,
        now,
        (host, id) {},
      ))
        for (final row in group.$2) row.order.item.id,
    ];

    expect(
      floorTimelineOrders(
        model.timelineOrders,
        FloorRange.twelveHours,
        now,
      ).map((order) => order.item.id),
      unorderedEquals(['wo-open', 'wo-recent']),
    );
    expect(
      floorTimelineOrders(
        model.timelineOrders,
        FloorRange.threeDays,
        now,
      ).map((order) => order.item.id),
      unorderedEquals(['wo-open', 'wo-recent', 'wo-yesterday']),
    );

    // The rows agree: an item merged before the range started has no track on
    // that axis, and the open item always has one.
    expect(
      rowsAt(FloorRange.twelveHours),
      unorderedEquals(['wo-open', 'wo-recent']),
    );
    expect(
      rowsAt(FloorRange.threeDays),
      unorderedEquals(['wo-open', 'wo-recent', 'wo-yesterday']),
    );
  });

  test('the reads cover the items the health line sums, even off the axis', () {
    ({String host, FactoryItem item}) merged(String id, Duration ago) => (
      host: 'strix',
      item: factoryItem(
        id: id,
        title: 'Work item $id',
        state: 'closed',
        prs: [factoryPR(number: 288, state: 'merged')],
        updatedAt: now.subtract(ago),
      ),
    );
    final model = buildFloorModel(
      items: [
        item('wo-open'),
        // Merged earlier today but before the twelve-hour window opened: the
        // list owns it, while a 12 h axis cannot draw it.
        merged('wo-before-range', const Duration(hours: 12, minutes: 35)),
        merged('wo-yesterday', const Duration(hours: 30)),
      ],
      independentAgents: const [],
      hosts: const <HostCapacity>[],
      needsYouCount: 0,
      readyPullCount: 0,
      now: now,
    );

    List<String> idsOf(List<FloorOrderSummary> orders) => [
      for (final order in orders) order.item.id,
    ];

    expect(
      idsOf(
        floorTimelineOrders(model.timelineOrders, FloorRange.twelveHours, now),
      ),
      ['wo-open'],
    );
    // The read set keeps that item, so the health line's twelve-hour sum has
    // every item it is gated on instead of going blank at the default range.
    expect(
      idsOf(
        floorTimelineReads(
          model.timelineOrders,
          model.allOrders,
          FloorRange.twelveHours,
          now,
        ),
      ),
      unorderedEquals(['wo-open', 'wo-before-range']),
    );
    // At three days the axis already draws every merge the model holds, so the
    // union adds nothing it would not have read anyway.
    expect(
      idsOf(
        floorTimelineReads(
          model.timelineOrders,
          model.allOrders,
          FloorRange.threeDays,
          now,
        ),
      ),
      unorderedEquals(['wo-open', 'wo-before-range', 'wo-yesterday']),
    );
  });
}
