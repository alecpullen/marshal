import 'package:flutter/gestures.dart';
import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

/// `TimeTrack` (design-system.md §5, §10): one row of an item's time by kind
/// on a shared axis. Every span says where it sits, what it was, and is
/// reachable without a hover.
void main() {
  final since = DateTime.utc(2026, 12, 12);
  final until = since.add(const Duration(hours: 4));
  DateTime at(int hours, [int minutes = 0]) =>
      since.add(Duration(hours: hours, minutes: minutes));

  TimeSpanData span(
    TimeSpanKind kind,
    DateTime start,
    DateTime? end,
    String label, {
    VoidCallback? onTap,
  }) => TimeSpanData(
    kind: kind,
    start: start,
    end: end,
    label: label,
    onTap: onTap,
  );

  Finder painted(int index) => find.byKey(ValueKey('time-span-$index'));

  testWidgets('spans sit where their times say', (tester) async {
    // Middle half of a 400 wide track: 100 in, 200 wide.
    await pumpKit(
      tester,
      SizedBox(
        width: 400,
        child: TimeTrack(
          since: since,
          until: until,
          spans: [
            span(
              TimeSpanKind.working,
              at(1),
              at(3),
              'Implementing, 01:00–03:00',
            ),
          ],
        ),
      ),
    );

    final track = tester.getRect(find.byType(TimeTrack));
    final bar = tester.getRect(painted(0));
    expect(bar.left - track.left, moreOrLessEquals(100));
    expect(bar.width, moreOrLessEquals(200));
  });

  testWidgets('a tiny span is still visible', (tester) async {
    // One minute of a four hour range is under two pixels.
    await pumpKit(
      tester,
      SizedBox(
        width: 400,
        child: TimeTrack(
          since: since,
          until: until,
          spans: [span(TimeSpanKind.working, at(2), at(2, 1), 'A minute')],
        ),
      ),
    );

    expect(tester.getSize(painted(0)).width, Sizes.span);
  });

  testWidgets('an open span runs to until', (tester) async {
    await pumpKit(
      tester,
      SizedBox(
        width: 400,
        child: TimeTrack(
          since: since,
          until: until,
          spans: [span(TimeSpanKind.person, at(2), null, 'Waiting on you')],
        ),
      ),
    );

    final track = tester.getRect(find.byType(TimeTrack));
    final bar = tester.getRect(painted(0));
    expect(bar.left - track.left, moreOrLessEquals(200));
    expect(bar.right, moreOrLessEquals(track.right));
  });

  testWidgets('spans outside the range are not drawn', (tester) async {
    await pumpKit(
      tester,
      SizedBox(
        width: 400,
        child: TimeTrack(
          since: since,
          until: until,
          spans: [
            // Ended before the range began.
            span(
              TimeSpanKind.working,
              at(0).subtract(const Duration(hours: 2)),
              at(0).subtract(const Duration(hours: 1)),
              'Yesterday',
            ),
            // Starts after it ends.
            span(TimeSpanKind.working, at(5), at(6), 'Tomorrow'),
          ],
        ),
      ),
    );

    expect(painted(0), findsNothing);
    expect(painted(1), findsNothing);
  });

  testWidgets('each span is labelled', (tester) async {
    final handle = tester.ensureSemantics();
    await pumpKit(
      tester,
      SizedBox(
        width: 400,
        child: TimeTrack(
          since: since,
          until: until,
          spans: [
            span(
              TimeSpanKind.working,
              at(0),
              at(2),
              'Working, 00:00 to 02:00, 2h',
            ),
            span(
              TimeSpanKind.person,
              at(2),
              null,
              'Waiting on you, 02:00 to now, 2h',
            ),
          ],
        ),
      ),
    );

    expect(
      find.bySemanticsLabel('Working, 00:00 to 02:00, 2h'),
      findsOneWidget,
    );
    expect(
      find.bySemanticsLabel('Waiting on you, 02:00 to now, 2h'),
      findsOneWidget,
    );
    handle.dispose();
  });

  testWidgets('a tap on a span calls its onTap', (tester) async {
    var tapped = 0;
    await pumpKit(
      tester,
      SizedBox(
        width: 400,
        child: TimeTrack(
          since: since,
          until: until,
          spans: [
            span(
              TimeSpanKind.working,
              at(0),
              at(2),
              'Implementing',
              onTap: () => tapped++,
            ),
          ],
        ),
      ),
    );

    await tester.tapAt(tester.getCenter(painted(0)));
    await tester.pump();
    expect(tapped, 1);
  });

  testWidgets('a span without an onTap opens its tip on a tap', (tester) async {
    await pumpKit(
      tester,
      SizedBox(
        width: 400,
        child: TimeTrack(
          since: since,
          until: until,
          spans: [
            span(
              TimeSpanKind.person,
              at(0),
              at(2),
              'Waiting on you, 00:00 to 02:00, 2h',
            ),
          ],
        ),
      ),
    );

    await tester.tapAt(
      tester.getCenter(painted(0)),
      kind: PointerDeviceKind.touch,
    );
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 200));
    expect(find.text('Waiting on you, 00:00 to 02:00, 2h'), findsOneWidget);
  });

  testWidgets('the now line is drawn only inside the range', (tester) async {
    Future<void> pump({DateTime? now}) => pumpKit(
      tester,
      SizedBox(
        width: 400,
        child: TimeTrack(
          since: since,
          until: until,
          now: now,
          spans: [span(TimeSpanKind.working, at(0), at(4), 'Working')],
        ),
      ),
    );

    await pump(now: at(2));
    final track = tester.getRect(find.byType(TimeTrack));
    final line = tester.getRect(find.byKey(const ValueKey('time-now')));
    expect(line.left - track.left, moreOrLessEquals(200));
    expect(line.width, Sizes.border);

    await pump(now: at(0).subtract(const Duration(hours: 1)));
    expect(find.byKey(const ValueKey('time-now')), findsNothing);

    await pump(now: at(0).add(const Duration(hours: 5)));
    expect(find.byKey(const ValueKey('time-now')), findsNothing);

    await pump();
    expect(find.byKey(const ValueKey('time-now')), findsNothing);
  });

  testWidgets('each kind is its own colour, and two are hatched', (
    tester,
  ) async {
    final e = tokens();
    await pumpKit(
      tester,
      SizedBox(
        width: 400,
        child: Column(
          children: [
            for (final kind in TimeSpanKind.values)
              TimeTrack(
                since: since,
                until: until,
                spans: [span(kind, at(0), at(4), '$kind')],
              ),
          ],
        ),
      ),
    );

    // One track per kind, each holding a single span.
    final tracks = find.byType(TimeTrack);
    Finder paintedFor(TimeSpanKind kind) =>
        find.descendant(of: tracks.at(kind.index), matching: painted(0));

    Color? fillOf(TimeSpanKind kind) {
      final box = find.descendant(
        of: paintedFor(kind),
        matching: find.byType(ColoredBox),
      );
      if (box.evaluate().isEmpty) return null;
      return tester.widget<ColoredBox>(box.first).color;
    }

    bool hasPattern(TimeSpanKind kind) => tester
        .widgetList<CustomPaint>(
          find.descendant(
            of: paintedFor(kind),
            matching: find.byType(CustomPaint),
          ),
        )
        .any((paint) => paint.painter != null);

    expect(fillOf(TimeSpanKind.working), e.active);
    expect(fillOf(TimeSpanKind.reviewing), e.fg);
    expect(fillOf(TimeSpanKind.checks), e.muted);

    // Needs you and lost: coloured, and hatched as well, so they differ by
    // more than hue (§10).
    expect(fillOf(TimeSpanKind.person), e.warn);
    expect(hasPattern(TimeSpanKind.person), isTrue);
    expect(fillOf(TimeSpanKind.lost), e.err);
    expect(hasPattern(TimeSpanKind.lost), isTrue);

    // Queued is a dashed line and merged a diamond: a mark, not a bar.
    expect(fillOf(TimeSpanKind.queued), isNull);
    expect(hasPattern(TimeSpanKind.queued), isTrue);
    expect(fillOf(TimeSpanKind.merged), isNull);
    expect(hasPattern(TimeSpanKind.merged), isTrue);
  });

  testWidgets('no kind’s fill erases the now line', (tester) async {
    // The line is a hairline of `accent` drawn over the spans, so a span
    // filled in `accent` would hide it wherever the two overlap. Every kind
    // therefore paints something else (repair round 2).
    await pumpKit(
      tester,
      SizedBox(
        width: 400,
        child: Column(
          children: [
            for (final kind in TimeSpanKind.values)
              TimeTrack(
                since: since,
                until: until,
                now: at(2),
                spans: [span(kind, at(0), at(4), '$kind')],
              ),
          ],
        ),
      ),
    );

    final tracks = find.byType(TimeTrack);
    for (final kind in TimeSpanKind.values) {
      final track = tracks.at(kind.index);
      final line = tester
          .widget<ColoredBox>(
            find.descendant(
              of: track,
              matching: find.byKey(const ValueKey('time-now')),
            ),
          )
          .color;
      expect(line, tokens().accent);
      final box = find.descendant(
        of: find.descendant(of: track, matching: painted(0)),
        matching: find.byType(ColoredBox),
      );
      if (box.evaluate().isEmpty) continue;
      expect(
        tester.widget<ColoredBox>(box.first).color,
        isNot(line),
        reason: 'a $kind span would erase the now line',
      );
    }
  });

  testWidgets('the drawn bar keeps its height and a tap gets 44 on narrow', (
    tester,
  ) async {
    await pumpKit(
      tester,
      SizedBox(
        width: 390,
        child: TimeTrack(
          since: since,
          until: until,
          spans: [span(TimeSpanKind.working, at(0), at(4), 'Working')],
        ),
      ),
      width: 390,
    );

    expect(tester.getSize(find.byType(TimeTrack)).height, Sizes.touch);
    expect(tester.getSize(painted(0)).height, Sizes.track);
  });
}
