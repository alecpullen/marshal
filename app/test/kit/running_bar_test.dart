import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  testWidgets('renders 2px bar with default and custom tooltips', (
    tester,
  ) async {
    await pumpKit(tester, const SizedBox(width: 240, child: RunningBar()));
    expect(tester.getSize(find.byType(RunningBar)), const Size(240, Space.s2));
    expect(hasTip(tester, find.byType(CustomPaint), 'Running'), isTrue);

    await pumpKit(
      tester,
      const SizedBox(width: 240, child: RunningBar(tooltip: 'Worker active')),
    );
    expect(hasTip(tester, find.byType(CustomPaint), 'Worker active'), isTrue);
  });

  testWidgets('animates when motion is enabled', (tester) async {
    await pumpKit(tester, const SizedBox(width: 240, child: RunningBar()));
    expect(tester.hasRunningAnimations, isTrue);

    final firstPainter = tester
        .widget<CustomPaint>(
          find.descendant(
            of: find.byType(RunningBar),
            matching: find.byType(CustomPaint),
          ),
        )
        .painter;

    await tester.pump(const Duration(milliseconds: 400));

    final nextPainter = tester
        .widget<CustomPaint>(
          find.descendant(
            of: find.byType(RunningBar),
            matching: find.byType(CustomPaint),
          ),
        )
        .painter;

    expect(nextPainter!.shouldRepaint(firstPainter!), isTrue);
  });

  testWidgets('stops immediately when disableAnimations is true', (
    tester,
  ) async {
    await pumpKit(
      tester,
      const SizedBox(width: 240, child: RunningBar()),
      reduceMotion: true,
    );
    expect(tester.hasRunningAnimations, isFalse);

    final firstPainter = tester
        .widget<CustomPaint>(
          find.descendant(
            of: find.byType(RunningBar),
            matching: find.byType(CustomPaint),
          ),
        )
        .painter;

    await tester.pump(const Duration(milliseconds: 800));
    expect(tester.hasRunningAnimations, isFalse);

    final nextPainter = tester
        .widget<CustomPaint>(
          find.descendant(
            of: find.byType(RunningBar),
            matching: find.byType(CustomPaint),
          ),
        )
        .painter;

    expect(nextPainter!.shouldRepaint(firstPainter!), isFalse);
  });
}
