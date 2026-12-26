import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  const address = 'https://argos.example.com/approval/1';

  Future<void> pump(
    WidgetTester tester, {
    required Widget child,
    void Function(Uri)? open,
    bool withScope = true,
    double width = 800,
    double height = 600,
  }) => pumpKit(
    tester,
    withScope ? LinkOpener(open: open, child: child) : child,
    width: width,
    height: height,
  );

  testWidgets('Open link opens the address', (tester) async {
    final opened = <Uri>[];
    await pump(
      tester,
      open: opened.add,
      child: const LinkActions(address: address),
    );

    await tester.tap(find.text('Open link'));
    await tester.pump();

    expect(opened, [Uri.parse(address)]);
  });

  testWidgets('Copy link copies the address', (tester) async {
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

    await pump(
      tester,
      open: (_) {},
      child: const LinkActions(address: address),
    );
    await tester.tap(find.text('Copy link'));
    await tester.pump();

    expect(copied, address);
  });

  testWidgets('a build with no opener offers only Copy link', (tester) async {
    await pump(
      tester,
      withScope: false,
      child: const LinkActions(address: address),
    );
    expect(find.text('Open link'), findsNothing);
    expect(find.text('Copy link'), findsOneWidget);

    await pump(tester, child: const LinkActions(address: address), open: null);
    expect(find.text('Open link'), findsNothing);
    expect(find.text('Copy link'), findsOneWidget);
  });

  testWidgets('an address that is not http is never opened', (tester) async {
    for (final bad in [
      'javascript:alert(1)',
      'file:///etc/passwd',
      '/jobs/2',
      'https://',
    ]) {
      await pump(
        tester,
        open: (_) {},
        child: LinkActions(address: bad),
      );
      expect(find.text('Open link'), findsNothing, reason: bad);
      expect(find.text('Copy link'), findsOneWidget, reason: bad);
    }
  });

  testWidgets('both buttons and a long address fit a 390 px phone', (
    tester,
  ) async {
    await pump(
      tester,
      open: (_) {},
      width: 390,
      height: 780,
      child: const LinkActions(
        address:
            'https://argos.example.com/projects/neararc/pictures/compare/'
            'approval/0123456789abcdef0123456789abcdef?view=all',
      ),
    );

    expect(tester.takeException(), isNull);
    expect(find.text('Open link'), findsOneWidget);
    expect(find.text('Copy link'), findsOneWidget);
  });
}
