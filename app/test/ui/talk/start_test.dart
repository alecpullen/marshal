import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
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

    // Send is off, and names why, until there is something to send.
    await tester.enterText(find.byType(EditableText), 'Fix the login');
    await tester.pump();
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

  testWidgets('the model note shows at 390 and 1440 with nothing cut off', (
    tester,
  ) async {
    const note =
        'Ollama is at its limit, so this thread starts on deepseek-chat.';
    for (final width in [390.0, 1440.0]) {
      tester.view.physicalSize = Size(width, 844);
      tester.view.devicePixelRatio = 1;
      await tester.pumpWidget(
        EmberApp(
          brightness: Brightness.light,
          home: newTalkScreen(
            models: const ModelSlots(
              default_: 'deepseek/deepseek-chat',
              thread: 'ollama/qwen3-coder',
            ),
            usage: talkLimitedUsage(),
          ),
        ),
      );
      await settle(tester);

      final finder = find.text(note);
      expect(finder, findsOneWidget, reason: 'at $width wide');
      final rect = tester.getRect(finder);
      expect(rect.left, greaterThanOrEqualTo(0), reason: 'at $width wide');
      expect(rect.right, lessThanOrEqualTo(width), reason: 'at $width wide');
      expect(rect.top, greaterThanOrEqualTo(0), reason: 'at $width wide');
      expect(rect.bottom, lessThanOrEqualTo(844), reason: 'at $width wide');
      expect(tester.takeException(), isNull, reason: 'at $width wide');
    }
    tester.view.reset();
  });
}
