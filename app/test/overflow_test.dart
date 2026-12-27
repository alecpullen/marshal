import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import 'support/screens.dart';

/// design-system.md §4 and §11: no screen overflows or scrolls sideways at
/// 390, 800 or 1440 wide, or with the text at twice its size. Each
/// registered screen is pumped in every case at each width and scale; an
/// overflow is a layout error the test binding catches, and a sideways
/// scroll is any horizontal scrollable with somewhere to scroll to — a
/// `DagCanvas` pans inside its own frame itself, so it carries none either.
void main() {
  const widths = [390.0, 800.0, 1440.0];
  const scales = [1.0, 2.0];

  // The views beside the screens: they draw inside another screen and show no
  // data state, but the same shapes apply to them.
  for (final screen in [...screens, ...views]) {
    for (final MapEntry(key: name, value: build) in screen.cases.entries) {
      for (final width in widths) {
        for (final scale in scales) {
          testWidgets('${screen.name} ($name) at $width, text ×$scale, fits', (
            tester,
          ) async {
            tester.view.physicalSize = Size(width, 900);
            tester.view.devicePixelRatio = 1;
            tester.platformDispatcher.textScaleFactorTestValue = scale;
            addTearDown(tester.view.reset);
            addTearDown(
              tester.platformDispatcher.clearTextScaleFactorTestValue,
            );

            await tester.pumpWidget(
              EmberApp(brightness: Brightness.light, home: build()),
            );

            final error = tester.takeException();
            expect(error, isNull, reason: '$error');

            final sideways = [
              for (final s in tester.stateList<ScrollableState>(
                find.byType(Scrollable),
              ))
                if (s.position.axis == Axis.horizontal &&
                    s.position.maxScrollExtent > 0)
                  s.widget,
            ];
            expect(sideways, isEmpty, reason: 'scrolls sideways: $sideways');
          });
        }
      }

      // A phone, held upright and turned, with the system font at 100% and
      // 130%: a phone is not a narrow window, and its landscape shape is
      // only 360 points tall. The order graph's frame pans there, so its
      // fixtures are pumped in all four shapes: a phone-only sideways scroll
      // or overflow would otherwise pass quietly.
      if (!screen.name.startsWith('floor · factory view')) continue;
      testWidgets('${screen.name} ($name) fits a phone, both ways', (
        tester,
      ) async {
        const phones = [
          (size: Size(360, 800), scale: 1.0),
          (size: Size(360, 800), scale: 1.3),
          (size: Size(800, 360), scale: 1.0),
          (size: Size(800, 360), scale: 1.3),
        ];
        for (final phone in phones) {
          final shape = '${phone.size} at text ×${phone.scale}';
          tester.view.physicalSize = phone.size;
          tester.view.devicePixelRatio = 1;
          tester.platformDispatcher.textScaleFactorTestValue = phone.scale;
          addTearDown(tester.view.reset);
          addTearDown(tester.platformDispatcher.clearTextScaleFactorTestValue);

          await tester.pumpWidget(
            EmberApp(brightness: Brightness.light, home: build()),
          );

          final error = tester.takeException();
          expect(error, isNull, reason: '$shape: $error');

          final sideways = [
            for (final s in tester.stateList<ScrollableState>(
              find.byType(Scrollable),
            ))
              if (s.position.axis == Axis.horizontal &&
                  s.position.maxScrollExtent > 0)
                s.widget,
          ];
          expect(sideways, isEmpty, reason: '$shape scrolls sideways');

          // A fresh tree for the next shape: a screen that keeps state must
          // be asked about each one on its own.
          await tester.pumpWidget(const SizedBox.shrink());
        }
      });
    }
  }

  // The phone, held upright and turned, with the system font at 100% and 130%
  // (native apps 3, task 2). A phone is not a narrow window: in landscape it
  // is only 360 points tall, and a person who reads at 130% is not reading at
  // twice the size. Every registered screen is pumped in all four shapes, so a
  // phone-only overflow cannot pass quietly.
  const phones = [
    (size: Size(360, 800), scale: 1.0),
    (size: Size(360, 800), scale: 1.3),
    (size: Size(800, 360), scale: 1.0),
    (size: Size(800, 360), scale: 1.3),
  ];

  for (final screen in [...screens, ...views]) {
    for (final MapEntry(key: name, value: build) in screen.cases.entries) {
      testWidgets('${screen.name} ($name) fits a phone, both ways', (
        tester,
      ) async {
        for (final phone in phones) {
          final shape = '${phone.size} at text ×${phone.scale}';
          tester.view.physicalSize = phone.size;
          tester.view.devicePixelRatio = 1;
          tester.platformDispatcher.textScaleFactorTestValue = phone.scale;
          addTearDown(tester.view.reset);
          addTearDown(tester.platformDispatcher.clearTextScaleFactorTestValue);

          await tester.pumpWidget(
            EmberApp(brightness: Brightness.light, home: build()),
          );

          final error = tester.takeException();
          expect(error, isNull, reason: '$shape: $error');

          final sideways = [
            for (final s in tester.stateList<ScrollableState>(
              find.byType(Scrollable),
            ))
              if (s.position.axis == Axis.horizontal &&
                  s.position.maxScrollExtent > 0)
                s.widget,
          ];
          expect(sideways, isEmpty, reason: '$shape scrolls sideways');

          // A fresh tree for the next shape: a screen that keeps state must
          // be asked about each one on its own.
          await tester.pumpWidget(const SizedBox.shrink());
        }
      });
    }
  }
}
