import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/work_item_model.dart'
    show FactoryAwaitedCheck;
import 'package:marshal_app/src/ui/factory/awaited_check_block.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../support/kit.dart';

void main() {
  const check = FactoryAwaitedCheck(
    name: 'Approval within Argos',
    detail: '328 added — waiting for your decision',
    url: 'https://argos.example.com/approval/1',
  );

  testWidgets('it names the check, its words and its link', (tester) async {
    await pumpKit(tester, const AwaitedCheckBlock(check: check));

    expect(find.text('Waiting for you'), findsOneWidget);
    expect(find.text('Approval within Argos'), findsOneWidget);
    expect(find.text('328 added — waiting for your decision'), findsOneWidget);
    expect(find.text('https://argos.example.com/approval/1'), findsOneWidget);
    expect(find.text('Copy link'), findsOneWidget);
    expect(
      find.text('Approve it there. The factory carries on by itself.'),
      findsOneWidget,
    );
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

    await pumpKit(tester, const AwaitedCheckBlock(check: check));
    await tester.tap(find.text('Copy link'));
    await tester.pump();

    expect(copied, 'https://argos.example.com/approval/1');
  });

  testWidgets('Open link opens the approval', (tester) async {
    final opened = <Uri>[];
    await pumpKit(
      tester,
      LinkOpener(
        open: opened.add,
        child: const AwaitedCheckBlock(check: check),
      ),
    );

    await tester.tap(find.text('Open link'));
    await tester.pump();

    expect(opened, [Uri.parse('https://argos.example.com/approval/1')]);
  });

  testWidgets('a check with no link offers no copy', (tester) async {
    await pumpKit(
      tester,
      const AwaitedCheckBlock(
        check: FactoryAwaitedCheck(
          name: 'Approval within Argos',
          detail: '328 added — waiting for your decision',
        ),
      ),
    );

    expect(find.text('Copy link'), findsNothing);
    expect(find.text('Waiting for you'), findsOneWidget);
    expect(find.text('Approval within Argos'), findsOneWidget);
  });

  testWidgets('it fits a 390 px phone', (tester) async {
    await pumpKit(
      tester,
      const AwaitedCheckBlock(
        check: FactoryAwaitedCheck(
          name: 'Approval within Argos',
          detail: '328 added — waiting for your decision',
          url: 'https://argos.example.com/projects/neararc/pictures/compare/approval/0123456789abcdef0123456789abcdef?view=all',
        ),
      ),
      width: 390,
      height: 780,
    );

    expect(tester.takeException(), isNull);
  });
}
