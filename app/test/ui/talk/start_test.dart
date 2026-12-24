import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../support/talk_screens.dart';

/// The start page on a phone: its settings sit in one row with Send at the
/// end.
void main() {
  Future<void> settle(WidgetTester tester) async {
    for (var i = 0; i < 8; i++) {
      await tester.pump();
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 20)),
      );
    }
    await tester.pump();
  }

  testWidgets('three settings and Send take one row at 390', (tester) async {
    tester.view.physicalSize = const Size(390, 844);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: newTalkScreen()),
    );
    await settle(tester);

    final labels = ['Any project', 'Marshal', 'qwen3-coder'];
    for (final label in labels) {
      expect(find.text(label), findsOneWidget, reason: label);
    }
    final send = find.byTooltip('Send');
    expect(send, findsOneWidget);

    // One row: every setting sits on the same line, and Send shares it.
    final tops = [
      for (final label in labels) tester.getRect(find.text(label)).top,
    ];
    for (final top in tops.skip(1)) {
      expect((top - tops.first).abs(), lessThan(1));
    }
    final sendRect = tester.getRect(send);
    for (final label in labels) {
      final rect = tester.getRect(find.text(label));
      expect(rect.top, lessThan(sendRect.bottom));
      expect(rect.bottom, greaterThan(sendRect.top));
      // H2: a shortened pick still keeps a few letters, not a single one.
      expect(rect.width, greaterThanOrEqualTo(Sizes.pickLabel));
    }
    // The tooltips carry the full name a shortened chip cuts off.
    expect(find.byTooltip('Project: Any project'), findsOneWidget);
    expect(find.byTooltip('Who runs it: Marshal'), findsOneWidget);
    expect(
      find.byTooltip('Model and effort: qwen3-coder · Default'),
      findsOneWidget,
    );
    expect(tester.takeException(), isNull);
  });
}
