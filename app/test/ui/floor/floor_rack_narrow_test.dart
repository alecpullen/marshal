import 'package:flutter/rendering.dart';
import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/floor/floor_screen.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import 'rack_fixture.dart';

/// The Floor's "Lanes & workers" section on a phone (factory-floor.md §3.2):
/// each lane and worker is a full-width row whose lines wrap, says its state
/// in a word, and opens what it opens on the desktop.
void main() {
  final now = DateTime.utc(2026, 11, 17, 12);

  Future<void> pumpFloor(
    WidgetTester tester, {
    double width = 390,
    double height = 3200,
    double textScale = 1,
    void Function(String host, String id)? onOpenTranscript,
    void Function(String host, String id)? onSelectOrder,
  }) async {
    tester.view.devicePixelRatio = 1;
    tester.view.physicalSize = Size(width, height);
    tester.platformDispatcher.textScaleFactorTestValue = textScale;
    addTearDown(tester.view.reset);
    addTearDown(tester.platformDispatcher.clearTextScaleFactorTestValue);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: FloorScreen(
          model: busyRackFloor(now: now),
          now: now,
          onNewWorkOrder: () {},
          onSelectOrder: onSelectOrder ?? (_, _) {},
          onSelectProject: (_) {},
          onSelectHost: (_) {},
          onAttachTui: (_) {},
          onOpenTranscript: onOpenTranscript ?? (_, _) {},
        ),
      ),
    );
  }

  final rack = find.byType(WorkerRack);

  /// The lane and worker cards of the rack: every Surface under it but the
  /// rack's own frame.
  Finder slots() => find.descendant(of: rack, matching: find.byType(Surface));

  List<Rect> slotRects(WidgetTester tester) => [
    for (final element in slots().evaluate().skip(1))
      tester.getRect(find.byWidget(element.widget)),
  ];

  testWidgets('every lane and worker is a full-width row at 390', (
    tester,
  ) async {
    await pumpFloor(tester);

    final frame = tester.getRect(slots().first);
    final rects = slotRects(tester);
    // Four lanes and five workers (four live, one parked).
    expect(rects, hasLength(9));
    for (final r in rects) {
      expect(r.left, frame.left + Space.s12);
      expect(r.right, frame.right - Space.s12);
    }
    // Stacked, none beside another.
    for (var i = 1; i < rects.length; i++) {
      expect(rects[i].top, greaterThan(rects[i - 1].top));
    }
  });

  testWidgets('long titles, summaries and hosts are not cut off', (
    tester,
  ) async {
    await pumpFloor(tester);

    for (final text in [
      // A lane's title, a worker's order title and what it is waiting on.
      'Make the Factory Floor lanes and workers section read well on a phone',
      'Telemetry host reachability chips and a long name beside them',
      'Waiting on you: keep the inspector docked at 1080px?',
      'shell.run go test ./... -run TestSomethingVeryLongIndeed',
    ]) {
      final line = find.descendant(of: rack, matching: find.text(text));
      expect(line, findsWidgets, reason: text);
      for (final element in line.evaluate()) {
        final paragraph = element.renderObject! as RenderParagraph;
        expect(paragraph.didExceedMaxLines, isFalse, reason: 'cut: $text');
      }
    }
  });

  testWidgets('each row says its state in a word, not only a colour', (
    tester,
  ) async {
    await pumpFloor(tester);

    expect(
      find.descendant(of: rack, matching: find.text('Needs you')),
      findsOneWidget,
    );
    expect(
      find.descendant(of: rack, matching: find.text('Running')),
      findsNWidgets(6),
    );
    // The empty lane is free; the parked worker is idle.
    expect(
      find.descendant(of: rack, matching: find.text('Free')),
      findsOneWidget,
    );
    expect(
      find.descendant(of: rack, matching: find.text('Idle')),
      findsOneWidget,
    );
  });

  testWidgets('a row that opens something is at least as tall as a touch', (
    tester,
  ) async {
    await pumpFloor(tester);

    for (final r in slotRects(tester)) {
      expect(r.height, greaterThanOrEqualTo(Sizes.touch));
      expect(r.width, greaterThanOrEqualTo(Sizes.touch));
    }
  });

  testWidgets('tapping a lane at 390 opens its order in the inspector Sheet', (
    tester,
  ) async {
    String? selected;
    await pumpFloor(tester, onSelectOrder: (host, id) => selected = id);

    final lane = find.descendant(
      of: rack,
      matching: find.text(
        'Telemetry host reachability chips and a long name '
        'beside them',
      ),
    );
    await tester.tap(lane.first);
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 400));

    expect(selected, 'wo-13');
    expect(find.byType(Sheet), findsOneWidget);
    expect(find.byType(StageStrip), findsOneWidget);
  });

  testWidgets('tapping a worker at 390 opens its transcript', (tester) async {
    (String, String)? opened;
    await pumpFloor(
      tester,
      onOpenTranscript: (host, id) => opened = (host, id),
    );

    await tester.tap(
      find.descendant(
        of: rack,
        matching: find.text(
          'Waiting on you: keep the '
          'inspector docked at 1080px?',
        ),
      ),
    );
    expect(opened, ('studio-box-under-the-stairs', 'ag-impl-2'));
  });

  testWidgets('an empty lane is not a button', (tester) async {
    String? selected;
    await pumpFloor(tester, onSelectOrder: (_, id) => selected = id);

    await tester.tap(
      find.descendant(of: rack, matching: find.text('Empty')),
      warnIfMissed: false,
    );
    await tester.pump();
    expect(selected, isNull);
    expect(find.byType(Sheet), findsNothing);
  });

  for (final scale in [1.0, 2.0]) {
    testWidgets('the rack fits at 390 with the text ×$scale', (tester) async {
      await pumpFloor(tester, textScale: scale);

      expect(tester.takeException(), isNull);
      final sideways = [
        for (final s in tester.stateList<ScrollableState>(
          find.byType(Scrollable),
        ))
          if (s.position.axis == Axis.horizontal &&
              s.position.maxScrollExtent > 0)
            s.widget,
      ];
      expect(sideways, isEmpty);
    });
  }

  testWidgets('at 800 and 1440 the rack stays a wrap of tiles', (tester) async {
    for (final width in [800.0, 1440.0]) {
      await pumpFloor(tester, width: width, height: 1200);

      final rects = slotRects(tester);
      expect(rects, hasLength(9));
      for (final r in rects) {
        expect(r.width, lessThanOrEqualTo(Layout.rackSlotMax), reason: '$r');
      }
      // More than one tile in a row.
      expect(rects.map((r) => r.top).toSet().length, lessThan(rects.length));
    }
  });
}
