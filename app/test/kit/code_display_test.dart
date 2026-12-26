import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  testWidgets('the code is mono on the code fill and copies whole', (
    tester,
  ) async {
    String? copied;
    final messenger = tester.binding.defaultBinaryMessenger;
    messenger.setMockMethodCallHandler(SystemChannels.platform, (call) async {
      if (call.method == 'Clipboard.setData') {
        copied = (call.arguments as Map)['text'] as String?;
      }
      return null;
    });
    addTearDown(
      () => messenger.setMockMethodCallHandler(SystemChannels.platform, null),
    );

    await pumpKit(tester, const CodeDisplay(code: 'WXKT-4R9QZ'));
    expect(styleOf(tester, 'WXKT-4R9QZ').fontFamily, Ember.monoFamily);
    await tester.tap(find.text('Copy'));
    await tester.pump();
    expect(copied, 'WXKT-4R9QZ');
  });

  testWidgets('a screen reader hears every character on its own', (
    tester,
  ) async {
    final handle = tester.ensureSemantics();
    await pumpKit(tester, const CodeDisplay(code: 'WXKT-4R9QZ'));
    expect(find.bySemanticsLabel('W X K T - 4 R 9 Q Z'), findsOneWidget);
    handle.dispose();
  });

  testWidgets('the code wraps as a whole at 320 and at twice the text size', (
    tester,
  ) async {
    for (final scale in [1.0, 2.0]) {
      await pumpKit(
        tester,
        MediaQuery(
          data: MediaQueryData(textScaler: TextScaler.linear(scale)),
          child: const SizedBox(
            width: 320,
            child: CodeDisplay(code: 'WXKT-4R9QZ'),
          ),
        ),
        width: 320,
      );
      expect(tester.takeException(), isNull);
      final text = tester.widget<Text>(find.text('WXKT-4R9QZ'));
      expect(text.overflow, isNot(TextOverflow.ellipsis));
      expect(text.maxLines, isNull);
    }
  });

  testWidgets('the Copy button wraps below on a narrow width', (tester) async {
    await pumpKit(
      tester,
      const SizedBox(width: 120, child: CodeDisplay(code: 'WXKT-4R9QZ')),
      width: 120,
    );
    final code = tester.getRect(find.text('WXKT-4R9QZ'));
    final copy = tester.getRect(find.text('Copy'));
    expect(copy.top, greaterThanOrEqualTo(code.bottom));
  });
}
