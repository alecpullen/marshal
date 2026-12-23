import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/kit/press.dart';

import '../support/kit.dart';

void main() {
  Widget swipe({SwipeAction? leading, List<SwipeAction> trailing = const []}) =>
      SizedBox(
        width: 380,
        child: SwipeRow(
          leading: leading,
          trailing: trailing,
          child: const SizedBox(
            height: 60,
            child: Padding(
              padding: EdgeInsets.all(Space.s12),
              child: Text('Restack after the rebase'),
            ),
          ),
        ),
      );

  List<SwipeAction> trailingActions({
    VoidCallback? deny,
    VoidCallback? approve,
  }) => [
    SwipeAction('Deny', onTap: deny ?? () {}, status: Status.failed),
    SwipeAction('Approve', onTap: approve ?? () {}, status: Status.ready),
  ];

  testWidgets('a left drag reveals the trailing actions', (tester) async {
    var approve = 0;
    await pumpKit(
      tester,
      swipe(trailing: trailingActions(approve: () => approve++)),
    );
    expect(find.text('Deny'), findsNothing);
    expect(find.text('Approve'), findsNothing);

    await tester.drag(find.byType(SwipeRow), const Offset(-140, 0));
    await tester.pumpAndSettle();
    expect(find.text('Deny'), findsOneWidget);
    expect(find.text('Approve'), findsOneWidget);
    final deny = tester.getRect(
      find.ancestor(of: find.text('Deny'), matching: find.byType(Press)),
    );
    final yes = tester.getRect(
      find.ancestor(of: find.text('Approve'), matching: find.byType(Press)),
    );
    expect(yes.left, greaterThan(deny.left));
    expect(deny.width, Sizes.swipeAction);
    expect(yes.width, Sizes.swipeAction);
    await tester.tap(find.text('Approve'));
    expect(approve, 1);
  });

  testWidgets('a full right drag runs the leading action', (tester) async {
    var opened = 0;
    await pumpKit(
      tester,
      swipe(
        leading: SwipeAction(
          'Open',
          onTap: () => opened++,
          status: Status.ready,
        ),
      ),
    );
    await tester.drag(find.byType(SwipeRow), const Offset(250, 0));
    await tester.pumpAndSettle();
    expect(opened, 1);
  });

  testWidgets('a short drag snaps back', (tester) async {
    await pumpKit(tester, swipe(trailing: trailingActions()));
    await tester.drag(find.byType(SwipeRow), const Offset(-20, 0));
    await tester.pumpAndSettle();
    expect(find.text('Deny'), findsNothing);
    expect(find.text('Approve'), findsNothing);
  });

  testWidgets('semantics actions run the same callbacks', (tester) async {
    var opened = 0;
    var deny = 0;
    var approve = 0;
    await pumpKit(
      tester,
      swipe(
        leading: SwipeAction(
          'Open',
          onTap: () => opened++,
          status: Status.ready,
        ),
        trailing: trailingActions(deny: () => deny++, approve: () => approve++),
      ),
    );
    final semantics = tester
        .widgetList<Semantics>(find.byType(Semantics))
        .where((s) => s.properties.customSemanticsActions?.isNotEmpty ?? false)
        .single;
    final actions = semantics.properties.customSemanticsActions!.values;
    for (final action in actions) {
      action();
    }
    expect(opened, 1);
    expect(deny, 1);
    expect(approve, 1);
  });

  testWidgets('reduce motion reveals without animating', (tester) async {
    await pumpKit(
      tester,
      swipe(trailing: trailingActions()),
      reduceMotion: true,
    );
    await tester.drag(find.byType(SwipeRow), const Offset(-10, 0));
    await tester.pump();
    expect(find.text('Deny'), findsOneWidget);
    expect(find.text('Approve'), findsOneWidget);
  });

  testWidgets('a full left swipe runs the outermost action', (tester) async {
    var approve = 0;
    await pumpKit(
      tester,
      swipe(
        trailing: [
          SwipeAction('Deny', onTap: () {}),
          SwipeAction('Approve', onTap: () => approve++, primary: true),
        ],
      ),
    );
    await tester.drag(find.byType(SwipeRow), const Offset(-300, 0));
    await tester.pumpAndSettle();
    expect(approve, 1);
  });

  testWidgets('a full left swipe never runs a destructive action', (
    tester,
  ) async {
    var merged = 0;
    await pumpKit(
      tester,
      swipe(
        trailing: [
          SwipeAction(
            'Merge',
            onTap: () => merged++,
            primary: true,
            destructive: true,
          ),
        ],
      ),
    );
    await tester.drag(find.byType(SwipeRow), const Offset(-300, 0));
    await tester.pumpAndSettle();
    expect(merged, 0);
    await tester.tap(find.text('Merge'));
    expect(merged, 1);
  });
}
