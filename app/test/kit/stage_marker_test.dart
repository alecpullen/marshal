import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  final e = tokens();

  testWidgets('colours segments by progress', (tester) async {
    await pumpKit(
      tester,
      StageMarker(
        stages: 5,
        current: 2,
        status: Status.failed,
        tooltip: 'Checks · round 1 of 3',
      ),
    );
    final segments = decorationsUnder(tester, find.byType(StageMarker));
    expect(segments, hasLength(5));
    expect(
      [for (final d in segments) d.color],
      [e.ok, e.ok, e.err, e.border, e.border],
    );
    for (final d in segments) {
      expect(d.borderRadius, BorderRadius.circular(Radii.bar));
    }
  });

  testWidgets('shows the tooltip', (tester) async {
    await pumpKit(
      tester,
      StageMarker(
        stages: 5,
        current: 1,
        status: Status.running,
        tooltip: 'Implement · round 1 of 3',
      ),
    );
    expect(find.byType(Tip), findsOneWidget);
    expect(
      tester.widget<Tip>(find.byType(Tip)).message,
      'Implement · round 1 of 3',
    );
  });
}
