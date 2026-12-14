import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart' as contract;
import 'package:marshal_app/src/model/floor_list_model.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/floor_timeline_model.dart';
import 'package:marshal_app/src/ui/floor/floor_list.dart';
import 'package:marshal_app/src/ui/floor/floor_screen.dart';
import 'package:marshal_app/src/ui/floor/floor_timeline.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../model/support.dart';
import '../../support/kit.dart';

void main() {
  final now = DateTime.utc(2026, 12, 12, 11, 30);

  /// The morning of 12 December, as a Floor model: one programme's two items
  /// and one that stands alone.
  FloorModel floor() {
    final programme = contract.FactorySubmissionRef.fromJson({
      'id': 'sub-intake',
      'title': 'Intake labels',
      'position': 1,
      'size': 2,
    });
    return buildFloorModel(
      items: [
        (
          host: 'studio-box',
          item: factoryItem(
            id: 'fa-lost',
            title: 'Restack the config loader',
            state: 'needs_input',
            project: '/home/u/marshal',
            repo: 'acme/marshal',
            submission: programme,
            updatedAt: now,
          ),
        ),
        (
          host: 'studio-box',
          item: factoryItem(
            id: 'fa-person',
            title: 'Answer the reviewer',
            state: 'needs_input',
            project: '/home/u/marshal',
            repo: 'acme/marshal',
            submission: programme,
            updatedAt: now,
          ),
        ),
        (
          host: 'studio-box',
          item: factoryItem(
            id: 'fa-alone',
            title: 'Tidy the build scripts',
            state: 'queued',
            project: '/home/u/widgets',
            repo: 'acme/widgets',
            updatedAt: now,
          ),
        ),
      ],
      independentAgents: const [],
      hosts: const [],
      needsYouCount: 0,
      readyPullCount: 0,
      now: now,
    );
  }

  /// One row per item, with the shapes the morning had: a lost span several
  /// hours long, and a person span still open at the right edge.
  List<(String programme, List<FloorTimelineRow> rows)> rows(FloorModel model) {
    final spans = {
      'fa-lost': [
        TimeSpanData(
          kind: TimeSpanKind.lost,
          start: now.subtract(const Duration(hours: 8)),
          end: now.subtract(const Duration(hours: 3)),
          label:
              'Lost: the factory could not tell what happened, 03:30 to '
              '08:30, 5h',
        ),
        TimeSpanData(
          kind: TimeSpanKind.working,
          start: now.subtract(const Duration(hours: 3)),
          end: now.subtract(const Duration(hours: 2)),
          label: 'Working, 08:30 to 09:30, 1h',
        ),
      ],
      'fa-person': [
        TimeSpanData(
          kind: TimeSpanKind.person,
          start: now.subtract(const Duration(hours: 2)),
          end: null,
          label: 'Waiting on you, 09:30 to now, 2h',
        ),
      ],
      'fa-alone': const <TimeSpanData>[],
    };
    return [
      (
        'Intake labels',
        [
          for (final order in model.allOrders.where(
            (order) => order.item.id != 'fa-alone',
          ))
            FloorTimelineRow(
              order: order,
              spans: spans[order.item.id] ?? const [],
              onTap: () {},
            ),
        ],
      ),
      (
        'Other work items',
        [
          for (final order in model.allOrders.where(
            (order) => order.item.id == 'fa-alone',
          ))
            FloorTimelineRow(
              order: order,
              spans: spans[order.item.id] ?? const [],
              onTap: () {},
            ),
        ],
      ),
    ];
  }

  Widget timeline(
    FloorModel model, {
    FloorRange range = FloorRange.twelveHours,
    void Function(FloorRange)? onRange,
  }) => FloorTimeline(
    groups: rows(model),
    range: range,
    now: now,
    onRange: onRange,
  );

  testWidgets('the timeline tab draws a track per item', (tester) async {
    final model = floor();
    await pumpKit(
      tester,
      FloorScreen(
        model: model,
        now: now,
        showTimeline: true,
        timelineGroups: rows(model),
        timelineRange: FloorRange.twelveHours,
        onTimelineRange: (_) {},
        onNewWorkOrder: () {},
        onSelectOrder: (_, _) {},
        onAttachTui: (_) {},
        onOpenTranscript: (_, _) {},
      ),
      width: 1440,
      height: 900,
    );

    // One track for each item, including the one whose span list is empty: a
    // row that waits for its read would move the others underneath a person.
    expect(find.byType(TimeTrack), findsNWidgets(3));
    expect(find.text('INTAKE LABELS'), findsOneWidget);
    expect(find.text('OTHER WORK ITEMS'), findsOneWidget);

    // The list is a tab away, and it draws no tracks.
    await tester.tap(find.text('List'));
    await tester.pump();
    expect(find.byType(TimeTrack), findsNothing);
  });

  testWidgets('the range is remembered', (tester) async {
    final model = floor();
    final chosen = <FloorRange>[];
    await pumpKit(
      tester,
      timeline(model, onRange: chosen.add),
      width: 1440,
      height: 900,
    );

    await tester.tap(find.text('2 h'));
    await tester.pump();

    // The control reports the choice to its host, which is what keeps it in
    // the preference store (D8).
    expect(chosen, [FloorRange.twoHours]);
    // And a stored value is read back the same way it was written, with an
    // unknown one opening on the default rather than failing.
    expect(floorRangeOf('threeDays'), FloorRange.threeDays);
    expect(floorRangeOf('twoHours'), FloorRange.twoHours);
    expect(floorRangeOf(null), FloorRange.twelveHours);
    expect(floorRangeOf('9 h'), FloorRange.twelveHours);
    expect(floorRangePreference, 'floor.range');
  });

  testWidgets('on a phone the title sits above a full-width track', (
    tester,
  ) async {
    final model = floor();
    await pumpKit(tester, timeline(model), width: 390, height: 900);

    // Two rows, each a title above its own track.
    final tracks = find.byType(TimeTrack);
    expect(tracks, findsNWidgets(3));
    final track = tester.getRect(tracks.at(0));
    final title = tester.getRect(find.text('Restack the config loader').first);
    expect(title.top, lessThan(track.top));
    // The track is the row's whole width, and nothing scrolls sideways: a
    // page wider than 390 would fail the overflow suite too (D10).
    expect(track.width, greaterThan(300));
    expect(track.right, lessThanOrEqualTo(390));
  });

  testWidgets('at a desk the title sits beside the track', (tester) async {
    final model = floor();
    await pumpKit(tester, timeline(model), width: 1440, height: 900);

    final track = tester.getRect(find.byType(TimeTrack).at(0));
    final title = tester.getRect(find.text('Restack the config loader').first);
    expect(track.left, greaterThan(title.left));
    expect(track.top, lessThan(title.bottom));
  });

  testWidgets('a span tap shows its words', (tester) async {
    final model = floor();
    await pumpKit(tester, timeline(model), width: 1440, height: 900);

    // The person span of the second row: its label is what the tip says, and
    // tapping it (rather than hovering) is how a phone reaches it (D10). The
    // painted span is under the track's own tap target, which is what the
    // pointer meets, so the tap is taken at the span's place rather than on
    // the box itself.
    await tester.tap(
      find.byKey(const ValueKey('time-span-0')).at(1),
      warnIfMissed: false,
    );
    await tester.pump();

    expect(find.text('Waiting on you, 09:30 to now, 2h'), findsOneWidget);
  });

  testWidgets('lost in 12h appears once every timeline is read', (
    tester,
  ) async {
    final model = floor();
    final orders = model.allOrders;

    // Nothing read yet: the phrase is left out rather than printed as zero.
    expect(floorLostInTwelveHours(orders, (_, _) => null), isNull);

    // One item read is not a sum: it would understate the night.
    final twelve = contract.FactoryTimeline.fromJson({
      'itemId': 'fa-lost',
      'since': '2026-12-11T23:30:00Z',
      'until': '2026-12-12T11:30:00Z',
      'spans': const [],
      'totals': const {'lost': 2400},
    });
    expect(
      floorLostInTwelveHours(
        orders,
        (_, id) => id == 'fa-lost' ? twelve : null,
      ),
      isNull,
    );

    // Every item read over the twelve hours: the sum is the answer.
    final all = {for (final order in orders) order.item.id: twelve};
    expect(
      floorLostInTwelveHours(orders, (_, id) => all[id]),
      const Duration(minutes: 40 * 3),
    );

    // A read over another window says nothing about the last twelve hours.
    final threeDays = contract.FactoryTimeline.fromJson({
      'itemId': 'fa-lost',
      'since': '2026-12-09T11:30:00Z',
      'until': '2026-12-12T11:30:00Z',
      'spans': const [],
      'totals': const {'lost': 2400},
    });
    expect(floorLostInTwelveHours(orders, (_, _) => threeDays), isNull);

    // And the line draws it only when it is known.
    await pumpKit(
      tester,
      FloorHealthBar(
        health: floorHealthLine(
          scheduler: 'running',
          orders: orders,
          lostRecent: const Duration(minutes: 40),
          lostRecentKnown: false,
        ),
      ),
      width: 1440,
      height: 200,
    );
    expect(find.textContaining('Lost in 12h'), findsNothing);

    await pumpKit(
      tester,
      FloorHealthBar(
        health: floorHealthLine(
          scheduler: 'running',
          orders: orders,
          lostRecent: const Duration(minutes: 40),
          lostRecentKnown: true,
        ),
      ),
      width: 1440,
      height: 200,
    );
    expect(find.text('Lost in 12h 40m'), findsOneWidget);
  });
}
