import 'package:flutter/gestures.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  final e = tokens();

  Future<void> pump(
    WidgetTester tester, {
    bool selected = false,
    VoidCallback? onTap,
    VoidCallback? onIntent,
    ThreadKind kind = ThreadKind.workItem,
  }) => pumpKit(
    tester,
    SizedBox(
      width: 236,
      child: ThreadRow(
        status: Status.needsYou,
        title: 'Reliable session recovery',
        kind: kind,
        selected: selected,
        onTap: onTap,
        onIntent: onIntent,
      ),
    ),
  );

  testWidgets('dot, title, kind icon named by its tooltip', (tester) async {
    for (final kind in ThreadKind.values) {
      await pump(tester, kind: kind);
      expect(tester.widget<Dot>(find.byType(Dot)).status, Status.needsYou);
      expect(find.byIcon(kind.icon), findsOneWidget);
      expect(hasTip(tester, find.byIcon(kind.icon), kind.word), isTrue);
      expect(
        tester.widget<Icon>(find.byIcon(kind.icon)).color,
        e.muted,
        reason: 'kinds are never told apart by colour',
      );
    }
    expect(tester.getSize(find.byType(ThreadRow)).height, Sizes.row);
  });

  testWidgets("a session row's kind has its tooltip", (tester) async {
    await pump(tester, kind: ThreadKind.session);
    expect(find.byIcon(ThreadKind.session.icon), findsOneWidget);
    expect(
      hasTip(tester, find.byIcon(ThreadKind.session.icon), 'Other agent'),
      isTrue,
    );
  });

  testWidgets('selected fills with selected; hover with hover', (tester) async {
    await pump(tester, selected: true, onTap: () {});
    expect(decorationUnder(tester, find.byType(ThreadRow)).color, e.selected);

    await pump(tester, onTap: () {});
    expect(decorationUnder(tester, find.byType(ThreadRow)).color, isNull);
    await hover(tester, find.text('Reliable session recovery'));
    expect(decorationUnder(tester, find.byType(ThreadRow)).color, e.hover);
  });

  testWidgets('a tap opens it; a long title ellipsizes', (tester) async {
    var opened = 0;
    await pump(tester, onTap: () => opened++);
    await tester.tap(find.byType(ThreadRow));
    expect(opened, 1);

    await pumpKit(
      tester,
      const SizedBox(
        width: 120,
        child: ThreadRow(
          status: Status.idle,
          title: 'A thread whose title runs on for a long while',
          kind: ThreadKind.agent,
        ),
      ),
    );
    expect(tester.takeException(), isNull);
  });

  testWidgets('resting on a row tells it once', (tester) async {
    var told = 0;
    await pump(tester, onTap: () {}, onIntent: () => told++);
    await hover(tester, find.byType(ThreadRow));
    expect(told, 0, reason: 'not before the pointer has rested');

    await tester.pump(Motion.fast);
    expect(told, 1);
    await tester.pump(Motion.fast);
    await tester.pump(Motion.fast);
    expect(told, 1, reason: 'told once while the pointer stays');
  });

  testWidgets('passing over a row tells nothing', (tester) async {
    var told = 0;
    await pump(tester, onTap: () {}, onIntent: () => told++);
    final mouse = await tester.createGesture(kind: PointerDeviceKind.mouse);
    await mouse.addPointer(location: Offset.zero);
    addTearDown(mouse.removePointer);
    await mouse.moveTo(tester.getCenter(find.byType(ThreadRow)));
    await tester.pump();
    await mouse.moveTo(const Offset(400, 400));
    await tester.pump();
    await tester.pump(Motion.fast);
    expect(told, 0);
  });

  testWidgets('a press tells it before the tap', (tester) async {
    final order = <String>[];
    await pump(
      tester,
      onTap: () => order.add('tap'),
      onIntent: () => order.add('intent'),
    );
    final mouse = await tester.createGesture(kind: PointerDeviceKind.mouse);
    await mouse.addPointer(location: Offset.zero);
    addTearDown(mouse.removePointer);
    final centre = tester.getCenter(find.byType(ThreadRow));
    await mouse.moveTo(centre);
    await tester.pump();
    await mouse.down(centre);
    await mouse.up();
    await tester.pump();
    expect(order, ['intent', 'tap']);
  });

  testWidgets('a row that goes away tells nothing', (tester) async {
    var told = 0;
    await pump(tester, onTap: () {}, onIntent: () => told++);
    await hover(tester, find.byType(ThreadRow));
    await pumpKit(tester, const SizedBox.shrink());
    await tester.pump(Motion.fast);
    expect(told, 0);
  });

  testWidgets('a disabled row tells nothing', (tester) async {
    var told = 0;
    await pump(tester, onIntent: () => told++);
    final mouse = await tester.createGesture(kind: PointerDeviceKind.mouse);
    await mouse.addPointer(location: Offset.zero);
    addTearDown(mouse.removePointer);
    final centre = tester.getCenter(find.byType(ThreadRow));
    await mouse.moveTo(centre);
    await tester.pump();
    await mouse.down(centre);
    await mouse.up();
    await tester.pump(Motion.fast);
    expect(told, 0);
  });

  testWidgets('a second rest tells it again', (tester) async {
    var told = 0;
    await pump(tester, onTap: () {}, onIntent: () => told++);
    final mouse = await tester.createGesture(kind: PointerDeviceKind.mouse);
    await mouse.addPointer(location: Offset.zero);
    addTearDown(mouse.removePointer);
    await mouse.moveTo(tester.getCenter(find.byType(ThreadRow)));
    await tester.pump();
    await tester.pump(Motion.fast);
    expect(told, 1);

    await mouse.moveTo(const Offset(400, 400));
    await tester.pump();
    await mouse.moveTo(tester.getCenter(find.byType(ThreadRow)));
    await tester.pump();
    await tester.pump(Motion.fast);
    expect(told, 2, reason: 'the pointer left and came back');
  });

  testWidgets('a secondary click tells nothing', (tester) async {
    var told = 0;
    await pump(tester, onTap: () {}, onIntent: () => told++);
    final centre = tester.getCenter(find.byType(ThreadRow));
    tester.binding.handlePointerEvent(
      PointerDownEvent(
        position: centre,
        buttons: kSecondaryButton,
        kind: PointerDeviceKind.mouse,
      ),
    );
    tester.binding.handlePointerEvent(
      PointerUpEvent(
        position: centre,
        buttons: kSecondaryButton,
        kind: PointerDeviceKind.mouse,
      ),
    );
    await tester.pump();
    expect(told, 0);
  });
}
