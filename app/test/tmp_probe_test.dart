import 'package:flutter/rendering.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import 'support/screens.dart';

void main() {
  testWidgets('probe shell overflow', (tester) async {
    tester.view.physicalSize = const Size(800, 900);
    tester.view.devicePixelRatio = 1;
    tester.platformDispatcher.textScaleFactorTestValue = 1.0;
    addTearDown(tester.view.reset);
    addTearDown(tester.platformDispatcher.clearTextScaleFactorTestValue);

    final previous = FlutterError.onError;
    FlutterError.onError = (details) {
      previous?.call(details);
    };
    addTearDown(() => FlutterError.onError = previous);

    final screen = screens.firstWhere((s) => s.name == 'shell');
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: screen.ready()),
    );
    for (final element in find
        .descendant(of: find.byType(TopBar), matching: find.byType(Row))
        .evaluate()) {
      final ro = element.renderObject! as RenderFlex;
      // ignore: avoid_print
      print('Row ${ro.size} max=${ro.constraints.maxWidth} '
          '${ro.runtimeType}');
      RenderBox? c = ro.firstChild;
      while (c != null) {
        // ignore: avoid_print
        print('  child ${c.runtimeType} ${c.size}');
        c = ro.childAfter(c);
      }
    }
    tester.takeException();
  });
}
