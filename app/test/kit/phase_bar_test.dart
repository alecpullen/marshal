import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  final e = tokens();

  Future<List<ColoredBox>> segments(WidgetTester tester, PhaseBar bar) async {
    await pumpKit(tester, SizedBox(width: 500, child: bar));
    return tester
        .widgetList<ColoredBox>(
          find.descendant(
            of: find.byType(PhaseBar),
            matching: find.byType(ColoredBox),
          ),
        )
        .toList();
  }

  testWidgets('finished phases are ok and the running one is active', (
    tester,
  ) async {
    final boxes = await segments(
      tester,
      const PhaseBar(
        tooltip: 'Build 10m, Review 2m',
        spans: [
          PhaseSpan(Phase.build, 600),
          PhaseSpan(Phase.review, 120, running: true),
        ],
      ),
    );
    expect(boxes.map((box) => box.color), [e.phaseBuild, e.active]);
  });

  testWidgets('a short phase is still seen', (tester) async {
    await pumpKit(
      tester,
      const SizedBox(
        width: 500,
        child: PhaseBar(
          tooltip: 'words',
          spans: [PhaseSpan(Phase.build, 36000), PhaseSpan(Phase.checks, 1)],
        ),
      ),
    );
    final checks = find.byType(ColoredBox).last;
    expect(tester.getSize(checks).width, greaterThanOrEqualTo(Sizes.span));
  });

  testWidgets('an open bar keeps room for what is to come', (tester) async {
    final boxes = await segments(
      tester,
      const PhaseBar(
        tooltip: 'Build 31m',
        open: true,
        spans: [PhaseSpan(Phase.build, 1860, running: true)],
      ),
    );
    expect(boxes.map((box) => box.color), [e.active, e.border]);
  });
}
