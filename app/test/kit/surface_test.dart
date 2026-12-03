import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/kit/press.dart';

import '../support/kit.dart';

void main() {
  testWidgets(
    'each SurfaceLevel resolves its exact Ember colour in light and dark',
    (tester) async {
      for (final brightness in [Brightness.light, Brightness.dark]) {
        final e = tokens(brightness);
        for (final (level, expected) in [
          (SurfaceLevel.bg, e.bg),
          (SurfaceLevel.surface, e.surface),
          (SurfaceLevel.card, e.card),
        ]) {
          await pumpKit(
            tester,
            Surface(level: level, child: const Text('x')),
            brightness: brightness,
          );
          final d = decorationUnder(tester, find.byType(Surface));
          expect(d.color, expected, reason: '$brightness $level');
        }
      }
    },
  );

  testWidgets('each SurfaceTone resolves its exact border colour', (
    tester,
  ) async {
    final e = tokens();
    for (final (tone, expected) in [
      (SurfaceTone.plain, e.border),
      (SurfaceTone.selected, e.accent),
      (SurfaceTone.active, e.activeBorder),
      (SurfaceTone.ok, e.okBorder),
      (SurfaceTone.attention, e.attention),
      (SurfaceTone.failing, e.failing),
    ]) {
      await pumpKit(tester, Surface(tone: tone, child: const Text('x')));
      final d = decorationUnder(tester, find.byType(Surface));
      expect(borderColour(d), expected, reason: '$tone');
    }
  });

  testWidgets('Surface.flush omits padding and bordered=false omits border', (
    tester,
  ) async {
    await pumpKit(
      tester,
      const Surface.flush(
        bordered: false,
        child: SizedBox(width: 12, height: 12),
      ),
    );
    expect(tester.getSize(find.byType(Surface)), const Size(12, 12));
    final d = decorationUnder(tester, find.byType(Surface));
    expect(d.border, isNull);
  });

  testWidgets('tapping fires onTap and hovers with hover fill', (tester) async {
    final e = tokens();
    var taps = 0;
    await pumpKit(
      tester,
      Surface(onTap: () => taps++, child: const Text('open')),
    );
    expect(find.byType(Press), findsOneWidget);
    expect(decorationsUnder(tester, find.byType(Surface)).length, 1);

    await hover(tester, find.text('open'));
    expect(decorationsUnder(tester, find.byType(Surface)).first.color, e.hover);

    await tester.tap(find.text('open'));
    expect(taps, 1);
  });

  testWidgets('a Surface without onTap has no Press', (tester) async {
    await pumpKit(tester, const Surface(child: Text('static')));
    expect(find.byType(Press), findsNothing);
  });
}
