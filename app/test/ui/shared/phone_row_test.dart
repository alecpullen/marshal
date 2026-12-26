import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/work_item_outline.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/shared/phone_row.dart';
import 'package:marshal_app/src/ui/shared/work_item_outline_view.dart';

import '../../support/kit.dart';

WorkItemOutline _outline() => const WorkItemOutline(
  title: 'Checks station on the assembly line',
  now: 'Implementing · 12m',
  goal: 'The assembly line shows its checks as a station of their own.',
  facts: [
    OutlineFact(
      'Builder',
      'deepseek-v4.1-flash',
      note: 'Openscale · low effort',
    ),
    OutlineFact(
      'Reviewer',
      'deepseek-v4.1-flash',
      note: 'Opencode Go · default effort',
    ),
    OutlineFact(
      'Plan',
      '4 of 6 steps done',
      note: 'Now: each page uses its shape',
    ),
    OutlineFact('Rounds', '4 of 10', note: 'Round 3 was sent back: 1 fault'),
    OutlineFact(
      'Pull request',
      '#857 draft',
      note: '6 of 6 checks passed',
      passed: true,
    ),
    OutlineFact('Holds up', '1 queued item'),
  ],
);

void main() {
  Widget row({
    WidgetBuilder? outline,
    VoidCallback? onHold,
    VoidCallback? onOpen,
    VoidCallback? onAction,
  }) => PhoneRow(
    status: Status.ready,
    title: 'Checks station on the assembly line',
    sentence: 'Implementing',
    age: '12m',
    onOpen: onOpen ?? () {},
    actions: [
      AskAction('Retry', primary: true, onTap: onAction ?? () {}),
      AskAction('Pause', onTap: () {}),
    ],
    outline: outline,
    onHold: onHold,
  );

  testWidgets('holding a row shows the outline above its actions', (
    tester,
  ) async {
    var held = 0;
    var opened = 0;
    await pumpKit(
      tester,
      row(
        outline: (context) => WorkItemOutlineView(
          _outline(),
          status: Status.ready,
          showTitle: false,
        ),
        onHold: () => held++,
        onOpen: () => opened++,
      ),
      width: 390,
      height: 900,
    );
    await tester.longPress(find.text('Checks station on the assembly line'));
    await tester.pumpAndSettle();

    expect(held, 1);
    expect(find.byType(Sheet), findsOneWidget);
    expect(find.text('Builder'), findsOneWidget);
    final fact = tester.getRect(find.text('Builder'));
    final open = tester.getRect(find.widgetWithText(Btn, 'Open'));
    final retry = tester.getRect(find.widgetWithText(Btn, 'Retry'));
    expect(fact.top, lessThan(open.top));
    expect(open.top, lessThan(retry.top));

    await tester.tap(find.widgetWithText(Btn, 'Open'));
    await tester.pumpAndSettle();
    expect(opened, 1);
    expect(find.byType(Sheet), findsNothing);
  });

  testWidgets('a row with no outline opens the same sheet as before', (
    tester,
  ) async {
    await pumpKit(tester, row(), width: 390, height: 900);
    await tester.longPress(find.text('Checks station on the assembly line'));
    await tester.pumpAndSettle();
    expect(find.byType(Sheet), findsOneWidget);
    expect(find.text('Builder'), findsNothing);
    expect(find.widgetWithText(Btn, 'Open'), findsOneWidget);
    expect(find.widgetWithText(Btn, 'Retry'), findsOneWidget);
  });

  testWidgets('every action can be reached at 390 with a long outline and a '
      'text scale of two', (tester) async {
    // The sheet is pushed on the root navigator, so the scale is set on the
    // platform so both the row and the sheet laid out by that route see it.
    tester.platformDispatcher.textScaleFactorTestValue = 2;
    addTearDown(tester.platformDispatcher.clearTextScaleFactorTestValue);
    final actions = <String>['Retry', 'Pause', 'Hold', 'Close'];
    final tapped = <String>[];
    await pumpKit(
      tester,
      PhoneRow(
        status: Status.ready,
        title: 'Checks station on the assembly line',
        sentence: 'Implementing',
        age: '12m',
        onOpen: () {},
        actions: [AskAction('Retry', primary: true, onTap: () {})],
        outline: (context) => Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            for (var i = 0; i < 20; i++)
              Padding(
                padding: const EdgeInsets.only(bottom: Space.s12),
                child: Text('A fact of the outline $i'),
              ),
          ],
        ),
        allActions: (context) => [
          for (final action in actions)
            AskAction(action, onTap: () => tapped.add(action)),
        ],
      ),
      width: 390,
      height: 900,
    );
    await tester.longPress(find.text('Checks station on the assembly line'));
    await tester.pumpAndSettle();
    expect(tester.takeException(), isNull);
    for (final action in actions) {
      // Choosing an action closes the sheet, so each is reached from a fresh
      // hold.
      final button = find.widgetWithText(Btn, action);
      await tester.ensureVisible(button);
      await tester.pump();
      expect(tester.takeException(), isNull);
      await tester.tap(button);
      await tester.pumpAndSettle();
      expect(tapped, contains(action));
      if (action != actions.last) {
        await tester.longPress(
          find.text('Checks station on the assembly line'),
        );
        await tester.pumpAndSettle();
      }
    }
    await tester.longPress(find.text('Checks station on the assembly line'));
    await tester.pumpAndSettle();
    await tester.ensureVisible(find.widgetWithText(Btn, 'Open'));
    await tester.pump();
    await tester.tap(find.widgetWithText(Btn, 'Open'));
    await tester.pumpAndSettle();
    expect(find.byType(Sheet), findsNothing);
  });
}
